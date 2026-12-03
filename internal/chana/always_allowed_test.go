package chana

import (
	"context"
	"encoding/json"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"phroura/internal/localsettings"
	"phroura/internal/proto"
)

const grantAlias = "devbox"

func TestAlwaysAllowedRequestAuthorization(t *testing.T) {
	browser := &fakeBrowser{}
	shots := &fakeShots{}
	shots.add(ShotTarget{PreviewID: "pv_1", URL: "https://example.org/"})
	policy := &Policy{}
	policy.SetAlwaysAllowed([]localsettings.AlwaysAllowed{
		{Host: grantAlias, Method: proto.MethodPreviewOpen, Key: "example.org"},
		{Host: grantAlias, Method: proto.MethodPreviewScreenshot, Key: "example.org"},
		{Host: grantAlias, Method: proto.MethodTunnelOpen, Key: "db.internal"},
		{Host: grantAlias, Method: proto.MethodFileDownload, Key: "/reports"},
		{Host: grantAlias, Method: proto.MethodBrowserAttach, Key: browserGrantKey},
	})
	h, cards, _ := permissionHarness(t, func(a *Channel) {
		a.opts.Policy, a.opts.SSHAlias = policy, grantAlias
		a.opts.Browser, a.opts.Shots = browser, shots
		a.opts.AgentTunnels, a.opts.Downloader = &fakeTunnels{}, &filesHost{}
		a.opts.Session = func(o proto.Origin) *proto.SessionInfo {
			if o.Tmux == nil {
				return nil
			}
			switch o.Tmux.Pane {
			case "%3":
				return &proto.SessionInfo{Name: "ph-test-1"}
			case "%4":
				return &proto.SessionInfo{Name: "ph-test-2"}
			default:
				return nil
			}
		}
	})
	other, otherCards, _ := permissionHarness(t, func(a *Channel) {
		a.opts.Policy, a.opts.SSHAlias = policy, "other-alias"
	})
	second := h.dial(t)
	if err := call(t, second, proto.MethodHello, proto.HelloParams{Protocol: proto.Version, Token: testToken,
		Origin: proto.Origin{Via: proto.ViaCLI, Tmux: &proto.TmuxOrigin{Pane: "%4", Socket: "/tmp/tmux-1000/default"}}}, nil); err != nil {
		t.Fatal(err)
	}
	first := h.helloed(t)
	for _, c := range []*proto.Conn{first, second} {
		for _, tc := range []struct {
			method, resultField string
			params              any
		}{
			{proto.MethodPreviewOpen, "previewId", proto.PreviewOpenParams{URL: "https://Example.Org./page"}},
			{proto.MethodPreviewScreenshot, "path", proto.PreviewScreenshotParams{PreviewID: "pv_1"}},
			{proto.MethodTunnelOpen, "id", proto.TunnelOpenParams{RemoteHost: "DB.Internal.", RemotePort: 5432}},
			{proto.MethodFileDownload, "localPath", proto.FileDownloadParams{Path: "/reports/report.pdf"}},
			{proto.MethodBrowserAttach, "created", proto.BrowserAttachParams{}},
		} {
			var result map[string]json.RawMessage
			if err := call(t, c, tc.method, tc.params, &result); err != nil || len(result[tc.resultField]) == 0 {
				t.Fatalf("%s did not use the server grant: %v, result fields %d", tc.method, err, len(result))
			}
			if tc.method == proto.MethodBrowserAttach && string(result["created"]) != "true" {
				t.Fatal("attach did not create a new endpoint for the session")
			}
		}
		noCard(t, cards)
	}

	for _, tc := range []proto.FileDownloadParams{
		{Path: "/reports/report.pdf", Open: true},
		{Path: "/reports/report.EXE"},
		{Path: "/reports/child/report.pdf"},
	} {
		var pending proto.PendingResult
		if err := call(t, first, proto.MethodFileDownload, tc, &pending); err != nil || !pending.Pending {
			t.Fatalf("download outside grant bypassed confirmation: %+v, %v", tc, err)
		}
		r := receiveCard(t, cards)
		if tc.Open || ExecutableDownload(tc.Path) {
			if r.GrantKey != "" || !r.Decide(AllowAlwaysAll) || r.Resolution().Decision != Allow {
				t.Fatal("a download with no grant key did not treat the click as Allow")
			}
			if err := call(t, first, proto.MethodRequestWait, waitParams(r.ID, 1), nil); err != nil {
				t.Fatal(err)
			}
		} else {
			r.Decide(Deny)
		}
	}

	raw := "https://example.org/page"
	pendingPreview(t, other.helloed(t), raw)
	receiveCard(t, otherCards).Decide(Deny)
	unknown := h.dial(t)
	if err := call(t, unknown, proto.MethodHello, proto.HelloParams{Protocol: proto.Version, Token: testToken,
		Origin: proto.Origin{PID: 10, Via: proto.ViaCLI}}, nil); err != nil {
		t.Fatal(err)
	}
	pendingPreview(t, unknown, raw)
	r := receiveCard(t, cards)
	if r.Session != nil || !r.Decide(AllowAlwaysAll) || r.Resolution().Decision != Allow {
		t.Fatal("a request with no verified session did not treat the click as Allow")
	}

	policy.SetLevel(proto.MethodPreviewOpen, Disabled)
	wantCode(t, call(t, first, proto.MethodPreviewOpen, proto.PreviewOpenParams{URL: raw}, nil), proto.CodePolicyDenied)
	browser.set(BrowserOff)
	if e := wantCode(t, call(t, first, proto.MethodBrowserAttach, proto.BrowserAttachParams{}, nil), proto.CodePolicyDenied); e.Data["cause"] != proto.SpawnCauseOff {
		t.Fatalf("browser off did not take priority: %+v", e)
	}
	noCard(t, cards)
	policy.SetLevel(proto.MethodPreviewOpen, Auto)
	policy.SetAlwaysAllowed(nil)
	pendingPreview(t, first, raw)
	receiveCard(t, cards).Decide(Deny)
}

func TestAlwaysAllowedScreenshotChecks(t *testing.T) {
	start := ShotTarget{PreviewID: "pv_1", URL: "https://initial.example/"}
	before := ShotTarget{PreviewID: "pv_1", URL: "https://before.example/"}
	after := ShotTarget{PreviewID: "pv_1", URL: "http://127.0.0.1:8080/"}
	shots := &fakeShots{moved: map[string]ShotTarget{"pv_1": before}, after: map[string]ShotTarget{"pv_1": after}}
	shots.add(start)
	h, cards, _ := permissionHarness(t, func(a *Channel) {
		a.opts.SSHAlias, a.opts.Shots = grantAlias, shots
		a.opts.Previewer = previewerFunc(func(_ context.Context, p Preview) ([]string, error) {
			// The preview opened on a different host, so screenshotURL
			// must check screenshot permission after the allowed open.
			shots.add(ShotTarget{PreviewID: p.ID, URL: "https://redirected.example/"})
			return nil, nil
		})
	})
	c := h.helloed(t)
	policy := h.a.opts.Policy
	grants := []localsettings.AlwaysAllowed{
		{Host: grantAlias, Method: proto.MethodPreviewScreenshot, Key: "initial.example"},
		{Host: grantAlias, Method: proto.MethodPreviewScreenshot, Key: "before.example"},
		{Host: grantAlias, Method: proto.MethodPreviewScreenshot, Key: "127.0.0.1:8080"},
	}
	args := proto.PreviewScreenshotParams{PreviewID: "pv_1"}
	policy.SetAlwaysAllowed(grants)
	var shot proto.PreviewScreenshotResult
	if err := call(t, c, proto.MethodPreviewScreenshot, args, &shot); err != nil || shot.URL != after.URL {
		t.Fatalf("redirected screenshot: %+v, %v", shot, err)
	}
	policy.SetAlwaysAllowed(grants[:2])
	wantCode(t, call(t, c, proto.MethodPreviewScreenshot, args, nil), proto.CodePolicyDenied)
	policy.SetAlwaysAllowed([]localsettings.AlwaysAllowed{grants[0], grants[2]})
	wantCode(t, call(t, c, proto.MethodPreviewScreenshot, args, nil), proto.CodePolicyDenied)
	if len(shots.captured()) != 1 {
		t.Fatal("a rejected redirect was captured")
	}
	openGrant := localsettings.AlwaysAllowed{Host: grantAlias, Method: proto.MethodPreviewOpen, Key: "initial.example"}
	shotGrant := localsettings.AlwaysAllowed{Host: grantAlias, Method: proto.MethodPreviewScreenshot, Key: "redirected.example"}
	args = proto.PreviewScreenshotParams{URL: start.URL}
	policy.SetAlwaysAllowed([]localsettings.AlwaysAllowed{openGrant, shotGrant})
	if err := call(t, c, proto.MethodPreviewScreenshot, args, &shot); err != nil || shot.URL != "https://redirected.example/" {
		t.Fatalf("screenshot with URL: %+v, %v", shot, err)
	}
	policy.SetAlwaysAllowed([]localsettings.AlwaysAllowed{openGrant})
	if e := wantCode(t, call(t, c, proto.MethodPreviewScreenshot, args, nil), proto.CodePolicyDenied); e.Data["previewId"] == nil {
		t.Fatal("opened preview ID missing after permission denial")
	}
	noCard(t, cards)
}

func TestAlwaysAllowedBrowserHost(t *testing.T) {
	h, cards, _ := permissionHarness(t, func(a *Channel) { a.opts.SSHAlias, a.opts.Browser = grantAlias, &fakeBrowser{state: BrowserOn} })
	caller := BrowserCaller{Session: &proto.SessionInfo{Name: "ph-test-1"}, SessionIdentity: fixtureSessionIdentity("ph-test-1"),
		Identity: proto.Origin{Tmux: &proto.TmuxOrigin{Socket: "/tmp/tmux-1000/default", Pane: "%3"}}}
	policy := h.a.opts.Policy
	g := localsettings.AlwaysAllowed{Host: grantAlias, Method: proto.MethodBrowserNavigate, Key: "nas.local"}
	policy.SetAlwaysAllowed([]localsettings.AlwaysAllowed{g})
	hosts := fakeHosts{}
	url := "http://nas.local/dir"
	reachable := func() bool { return h.a.BrowserReachable(caller, hosts, url, nil) }
	if !reachable() || h.a.BrowserReachable(BrowserCaller{}, hosts, url, nil) {
		t.Fatal("LAN navigation grant did not require a verified session")
	}
	otherOptions := h.a.opts
	otherOptions.SSHAlias = "other-alias"
	other := &Channel{opts: otherOptions}
	if other.BrowserReachable(caller, hosts, url, nil) {
		t.Fatal("LAN navigation grant crossed SSH aliases")
	}
	if got, _, err := h.a.BrowserLoad(t.Context(), caller, hosts, url); err != nil || got != url {
		t.Fatalf("LAN navigation command: %q, %v", got, err)
	}
	noCard(t, cards)
	policy.SetLevel(proto.MethodBrowserNavigate, Disabled)
	if reachable() {
		t.Fatal("LAN navigation grant bypassed disabled")
	}
	policy.SetLevel(proto.MethodBrowserNavigate, Confirm)
	policy.SetAlwaysAllowed(nil)
	if reachable() {
		t.Fatal("LAN navigation still granted after removal")
	}
	if _, _, err := h.a.BrowserLoad(t.Context(), caller, hosts, url); err == nil {
		t.Fatal("revoked LAN navigation did not ask")
	}
	r := receiveCard(t, cards)
	if r.Method != proto.MethodBrowserNavigate || r.GrantKey != g.Key || !r.Decide(Deny) {
		t.Fatalf("LAN navigation card: method %q, key %q", r.Method, r.GrantKey)
	}
}

func TestAlwaysAllowedDecisionWinner(t *testing.T) {
	h, cards, _ := permissionHarness(t, func(a *Channel) {
		a.opts.SSHAlias = grantAlias
	})
	c := h.helloed(t)
	raw := "https://example.org/"
	for _, mode := range []string{"allowed", "expired", "ended"} {
		t.Run(mode, func(t *testing.T) {
			h.a.opts.Policy.SetAlwaysAllowed(nil)
			pendingPreview(t, c, raw)
			r := receiveCard(t, cards)
			switch mode {
			case "expired":
				h.a.requestsMu.Lock()
				h.a.requests[r.ID].info.Expires = time.Now().Add(-time.Second)
				h.a.requestsMu.Unlock()
			case "ended":
				r.End(EndSessionClosed)
			}
			accepted := r.Decide(AllowAlwaysAll)
			res := r.Resolution()
			switch mode {
			case "allowed":
				if !accepted || res.Decision != AllowAlwaysAll || res.Reason != "" {
					t.Fatalf("decision: accepted %v, resolution %+v", accepted, res)
				}
				if res.AlwaysAllowed != (localsettings.AlwaysAllowed{Host: grantAlias, Method: proto.MethodPreviewOpen, Key: "example.org"}) {
					t.Fatalf("decision grant %+v", res.AlwaysAllowed)
				}
				if err := call(t, c, proto.MethodRequestWait, waitParams(r.ID, 1), nil); err != nil {
					t.Fatal(err)
				}
				var result proto.PreviewOpenResult
				if err := call(t, c, proto.MethodPreviewOpen, proto.PreviewOpenParams{URL: raw}, &result); err != nil || result.PreviewID == "" {
					t.Fatalf("next preview did not use the grant: %v", err)
				}
			case "expired":
				if !accepted || res.Decision != Cancel || res.Reason != "expired" {
					t.Fatalf("expired decision: accepted %v, resolution %+v", accepted, res)
				}
			case "ended":
				if accepted || res.Decision != Cancel || res.Reason != string(EndSessionClosed) {
					t.Fatalf("ended decision: accepted %v, resolution %+v", accepted, res)
				}
			}
			if r.Decide(AllowAlwaysAll) || len(h.a.opts.Policy.Grants()) != 0 {
				t.Fatal("a second click won or the server decision remembered a session grant")
			}
			if mode != "allowed" && res.AlwaysAllowed != (localsettings.AlwaysAllowed{}) {
				t.Fatal("expired or finished approval tried to publish")
			}
		})
	}
}

func TestAlwaysAllowedSpawnIsOneTime(t *testing.T) {
	h, cards, _ := spawnHarness(t, func(a *Channel, f *fakeSpawner) {
		a.opts.SSHAlias = grantAlias
		f.presets[0].Level = Confirm
	})
	c := h.helloed(t)
	var pending proto.PendingResult
	if err := call(t, c, proto.MethodAgentSpawn, spawnParams(1), &pending); err != nil || !pending.Pending {
		t.Fatalf("spawn did not ask: %+v, %v", pending, err)
	}
	r := receiveCard(t, cards)
	if !r.Decide(AllowAlwaysAll) || r.Resolution().Decision != Allow {
		t.Fatal("the spawn card did not treat the click as a one-time Allow")
	}
	result := waitSpawn(t, c, r.ID)
	if len(result.Children) != 1 || result.Children[0].Error != nil || len(h.a.opts.Policy.Grants()) != 0 {
		t.Fatal("the one-time approval failed to run the spawn or added a session grant")
	}
}

func TestAlwaysAllowedScreenshotRedirectRequiresSameLiveSession(t *testing.T) {
	for _, phase := range []string{"before", "after"} {
		for _, state := range []string{"gone", "replaced"} {
			t.Run(phase+"/"+state, func(t *testing.T) {
				var changed atomic.Bool
				const name = "ph-test-1"
				start := ShotTarget{PreviewID: "pv_1", URL: "http://localhost:5173/", Tunneled: true}
				redirect := ShotTarget{PreviewID: "pv_1", URL: "https://redirect.example/"}
				shots := &fakeShots{moved: map[string]ShotTarget{"pv_1": start}, after: map[string]ShotTarget{"pv_1": redirect}}
				if phase == "before" {
					shots.moved["pv_1"] = redirect
				}
				shots.add(start)
				h, cards, _ := permissionHarness(t, func(a *Channel) {
					a.opts.SSHAlias, a.opts.Shots = grantAlias, shots
					a.opts.Session = func(proto.Origin) *proto.SessionInfo {
						if state == "gone" && changed.Load() {
							return nil
						}
						return &proto.SessionInfo{Name: name}
					}
					a.opts.SessionIdentity = func(name string) SessionIdentity {
						id := fixtureSessionIdentity(name)
						if state == "replaced" && changed.Load() {
							id.Created = "1700000001"
						}
						return id
					}
					shots.beforeCheck = func(after bool) {
						if after == (phase == "after") {
							changed.Store(true)
							a.opts.Policy.InvalidateRoutes()
						}
					}
				})
				h.a.opts.Policy.SetAlwaysAllowed([]localsettings.AlwaysAllowed{{Host: grantAlias,
					Method: proto.MethodPreviewScreenshot, Key: "redirect.example"}})
				err := call(t, h.helloed(t), proto.MethodPreviewScreenshot, proto.PreviewScreenshotParams{PreviewID: start.PreviewID}, nil)
				wantCode(t, err, proto.CodePolicyDenied)
				noCard(t, cards)
				if len(shots.captured()) != 0 {
					t.Fatal("redirected page was saved after session identity changed")
				}
			})
		}
	}
}

func TestAlwaysAllowedBrowserHostDoesNotCacheEndpointApproval(t *testing.T) {
	for _, tc := range []struct {
		name     string
		decision Decision
	}{{"once", Allow}, {"session", AllowAlways}, {"server", AllowAlwaysAll}} {
		t.Run(tc.name, func(t *testing.T) {
			h, cards, _ := permissionHarness(t, func(a *Channel) { a.opts.SSHAlias, a.opts.Browser = grantAlias, &fakeBrowser{state: BrowserOn} })
			c := h.helloed(t)
			caller := BrowserCaller{Session: &proto.SessionInfo{Name: "ph-test-1"}, SessionIdentity: fixtureSessionIdentity("ph-test-1"),
				Identity: proto.Origin{Tmux: &proto.TmuxOrigin{Socket: "/tmp/tmux-1000/default", Pane: "%3"}}}
			hosts := fakeHosts{}
			const host, raw = "nas.local", "http://nas.local/"
			ask := func() PendingRequest {
				t.Helper()
				if _, _, err := h.a.BrowserLoad(t.Context(), caller, hosts, raw); err == nil {
					t.Fatal("navigation did not ask")
				}
				return receiveCard(t, cards)
			}
			r := ask()
			if !r.Decide(tc.decision) {
				t.Fatal("decision rejected")
			}
			if err := call(t, c, proto.MethodRequestWait, waitParams(r.ID, 1), nil); err != nil {
				t.Fatalf("approval did not complete: %v", err)
			}
			policy := h.a.opts.Policy
			if hosts.Allowed(host) != (tc.decision == Allow) || !h.a.BrowserReachable(caller, hosts, raw, nil) {
				t.Fatal("approval scope did not match the decision")
			}
			policy.Revoke(Grant{Session: caller.Session.Name, Method: proto.MethodBrowserNavigate, Key: host})
			policy.SetAlwaysAllowed(nil)
			if tc.decision != Allow {
				ask().Decide(Deny)
			} else if !h.a.BrowserReachable(caller, hosts, raw, nil) {
				t.Fatal("plain approval lost its endpoint scope")
			}
		})
	}
}

func TestAlwaysAllowedBrowserAttachDisabledDoesNotCallAttach(t *testing.T) {
	var called atomic.Bool
	browser := &fakeBrowser{attachFn: func(BrowserCaller) error { called.Store(true); return nil }}
	h, cards, _ := permissionHarness(t, func(a *Channel) {
		a.opts.SSHAlias, a.opts.Browser = grantAlias, browser
		a.opts.Policy.SetAlwaysAllowed([]localsettings.AlwaysAllowed{{Host: grantAlias, Method: proto.MethodBrowserAttach, Key: "*"}})
		a.opts.Policy.SetLevel(proto.MethodBrowserAttach, Disabled)
	})
	err := call(t, h.helloed(t), proto.MethodBrowserAttach, proto.BrowserAttachParams{}, nil)
	wantCode(t, err, proto.CodePolicyDenied)
	noCard(t, cards)
	if called.Load() {
		t.Fatal("disabled attach reached the browser")
	}
}

func TestAlwaysAllowedBrowserOffEndsQueuedAttach(t *testing.T) {
	browser := &fakeBrowser{}
	h, cards, _ := permissionHarness(t, func(a *Channel) {
		a.opts.SSHAlias, a.opts.Browser = grantAlias, browser
	})
	c := h.helloed(t)
	var pending proto.PendingResult
	if err := call(t, c, proto.MethodBrowserAttach, proto.BrowserAttachParams{}, &pending); err != nil || !pending.Pending {
		t.Fatalf("attach did not ask: %v", err)
	}
	r := receiveCard(t, cards)
	browser.set(BrowserOff)
	h.a.EndBrowserRequests()
	browser.set(BrowserOn)
	if r.Decide(AllowAlwaysAll) || r.Resolution().AlwaysAllowed.Host != "" {
		t.Fatal("ended attach could still grant browser control")
	}
	err := call(t, c, proto.MethodRequestWait, waitParams(r.ID, 1), nil)
	wantCode(t, err, proto.CodePolicyDenied)
}

func TestAlwaysAllowedBrowserHostRequiresReadyControl(t *testing.T) {
	browser := &fakeBrowser{}
	h, cards, _ := permissionHarness(t, func(a *Channel) {
		a.opts.SSHAlias, a.opts.Browser = grantAlias, browser
		a.opts.Policy.SetAlwaysAllowed([]localsettings.AlwaysAllowed{{Host: grantAlias, Method: proto.MethodBrowserNavigate, Key: "nas.local"}})
	})
	caller := BrowserCaller{SessionIdentity: fixtureSessionIdentity("ph-test-1")}
	hosts := fakeHosts{}
	const host, raw = "nas.local", "http://nas.local/"
	if !h.a.BrowserHostAllowed(caller, host) {
		t.Fatal("ready browser did not use the grant")
	}
	for _, state := range []BrowserState{BrowserOff, BrowserRestart} {
		browser.set(state)
		if h.a.BrowserHostAllowed(caller, host) || h.a.BrowserReachable(caller, hosts, raw, nil) {
			t.Fatalf("browser state %v used a grant", state)
		}
		if _, _, err := h.a.BrowserLoad(t.Context(), caller, hosts, raw); err == nil {
			t.Fatalf("browser state %v loaded the host", state)
		}
		noCard(t, cards)
	}
}

func TestAlwaysAllowedPreviewGrantSurvivesScreenshotDenial(t *testing.T) {
	shots := &fakeShots{}
	h, cards, _ := permissionHarness(t, func(a *Channel) {
		a.opts.SSHAlias, a.opts.Shots = grantAlias, shots
		a.opts.Previewer = previewerFunc(func(_ context.Context, p Preview) ([]string, error) {
			shots.add(ShotTarget{PreviewID: p.ID, URL: "https://redirect.example/"})
			return nil, nil
		})
	})
	c := h.helloed(t)
	const raw = "https://example.org/"
	var pending proto.PendingResult
	if err := call(t, c, proto.MethodPreviewScreenshot, proto.PreviewScreenshotParams{URL: raw}, &pending); err != nil || !pending.Pending {
		t.Fatalf("preview open did not ask: %+v, %v", pending, err)
	}
	r := receiveCard(t, cards)
	if r.Method != proto.MethodPreviewOpen || !r.Decide(AllowAlwaysAll) || r.Resolution().AlwaysAllowed.Key != "example.org" {
		t.Fatal("the preview approval did not remember its grant")
	}
	err := call(t, c, proto.MethodRequestWait, waitParams(r.ID, 1), nil)
	if e := wantCode(t, err, proto.CodePolicyDenied); e.Data["previewId"] == nil {
		t.Fatal("the opened preview was missing from the screenshot denial")
	}
	var result proto.PreviewOpenResult
	if err := call(t, c, proto.MethodPreviewOpen, proto.PreviewOpenParams{URL: raw}, &result); err != nil || result.PreviewID == "" {
		t.Fatalf("preview grant did not survive the screenshot denial: %v", err)
	}
	noCard(t, cards)
}

type pausedGrantDownloads struct {
	filesHost
	started chan struct{}
	resume  chan struct{}
}

func (f *pausedGrantDownloads) DownloadFile(ctx context.Context, p proto.FileDownloadParams, expected DownloadInfo) (proto.FileDownloadResult, error) {
	if p.Path == "/reports/slow.pdf" {
		close(f.started)
		select {
		case <-f.resume:
		case <-ctx.Done():
			return proto.FileDownloadResult{}, ctx.Err()
		}
	}
	return f.filesHost.DownloadFile(ctx, p, expected)
}

func TestAlwaysAllowedDownloadApprovalsDoNotRecreateRevokedGrant(t *testing.T) {
	files := &pausedGrantDownloads{started: make(chan struct{}), resume: make(chan struct{})}
	var paneGone atomic.Bool
	h, cards, _ := permissionHarness(t, func(a *Channel) {
		a.opts.SSHAlias, a.opts.Downloader = grantAlias, files
		a.opts.Session = func(o proto.Origin) *proto.SessionInfo {
			if o.Tmux == nil || o.Tmux.Pane == "%3" && paneGone.Load() {
				return nil
			}
			return &proto.SessionInfo{Name: "session-" + o.Tmux.Pane}
		}
	})
	slow := h.helloed(t)
	fast := h.dial(t)
	if err := call(t, fast, proto.MethodHello, proto.HelloParams{Protocol: proto.Version, Token: testToken,
		Origin: proto.Origin{Via: proto.ViaCLI, Tmux: &proto.TmuxOrigin{Pane: "%4", Socket: "/tmp/tmux-1000/default"}}}, nil); err != nil {
		t.Fatal(err)
	}
	ask := func(c *proto.Conn, filename string) PendingRequest {
		t.Helper()
		var pending proto.PendingResult
		if err := call(t, c, proto.MethodFileDownload, proto.FileDownloadParams{Path: filename}, &pending); err != nil || !pending.Pending {
			t.Fatalf("download %q did not ask: %+v, %v", filename, pending, err)
		}
		return receiveCard(t, cards)
	}
	slowCard := ask(slow, "/reports/slow.pdf")
	fastCard := ask(fast, "/reports/fast.pdf")

	// The originating pane closes, but its session and card remain.
	paneGone.Store(true)
	h.a.opts.Policy.InvalidateRoutes()
	want := localsettings.AlwaysAllowed{Host: grantAlias, Method: proto.MethodFileDownload, Key: "/reports"}
	for _, r := range []PendingRequest{slowCard, fastCard} {
		if !r.Decide(AllowAlwaysAll) || r.Resolution().AlwaysAllowed != want {
			t.Fatal("a live card lost its verified scope at decision time")
		}
	}
	select {
	case <-files.started:
	case <-time.After(time.Second):
		t.Fatal("the approved download stopped when the originating pane closed")
	}
	if err := call(t, fast, proto.MethodRequestWait, waitParams(fastCard.ID, 1), nil); err != nil {
		t.Fatal(err)
	}
	var result proto.FileDownloadResult
	if err := call(t, fast, proto.MethodFileDownload, proto.FileDownloadParams{Path: "/reports/next.pdf"}, &result); err != nil || result.LocalPath == "" {
		t.Fatalf("the grant was not visible while the slow download was running: %v", err)
	}
	h.a.opts.Policy.SetAlwaysAllowed(nil)
	close(files.resume)
	if err := call(t, slow, proto.MethodRequestWait, waitParams(slowCard.ID, 1), nil); err != nil {
		t.Fatalf("the first approval did not download: %v", err)
	}
	ask(fast, "/reports/next.pdf").Decide(Deny)
}

// TestAlwaysAllowedTokenKeyNotKept: a grant key holding the channel's token is
// never kept; the click allows this request only (ADR-0136, invariant 3). The
// CLI methods turn such keys away before a card, so the card is a local
// network host's, raised directly.
func TestAlwaysAllowedTokenKeyNotKept(t *testing.T) {
	h, cards, _ := permissionHarness(t, func(a *Channel) { a.opts.SSHAlias, a.opts.Browser = grantAlias, &fakeBrowser{state: BrowserOn} })
	c := h.helloed(t)
	caller := BrowserCaller{Session: &proto.SessionInfo{Name: "ph-test-1"}, SessionIdentity: fixtureSessionIdentity("ph-test-1"),
		Identity: proto.Origin{Tmux: &proto.TmuxOrigin{Socket: "/tmp/tmux-1000/default", Pane: "%3"}}}
	host := strings.ToLower(testToken)
	id, err := h.a.AskBrowserHost(caller, host, nil)
	if err != nil {
		t.Fatal(err)
	}
	r := receiveCard(t, cards)
	if r.ID != id || r.GrantKey != host {
		t.Fatalf("card %q with key %q: the test proves nothing", r.ID, r.GrantKey)
	}
	if !r.Decide(AllowAlwaysAll) {
		t.Fatal("the click was not accepted")
	}
	if res := r.Resolution(); res.Decision != Allow || res.AlwaysAllowed != (localsettings.AlwaysAllowed{}) {
		t.Fatalf("a key holding the token was kept: %+v", res)
	}
	if err := call(t, c, proto.MethodRequestWait, waitParams(id, 1), nil); err != nil {
		t.Fatal(err)
	}
	policy := h.a.opts.Policy
	policy.mu.Lock()
	n := len(policy.alwaysAllowed)
	policy.mu.Unlock()
	if n != 0 {
		t.Fatalf("the policy keeps %d grants", n)
	}
}
