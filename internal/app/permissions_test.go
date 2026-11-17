package app

import (
	"context"
	"encoding/json"
	"reflect"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/egoist/mygo/ui"

	"phroura/internal/chana"
	"phroura/internal/proto"
	"phroura/internal/ui/view"
	"phroura/internal/ui/widget"
)

func testPermission(t *testing.T, h *harness, id, name string) (chana.PendingRequest, func(chana.Resolution)) {
	t.Helper()
	closed := make(chan struct{})
	var mu sync.Mutex
	var resolved bool
	var outcome chana.Resolution
	finish := func(r chana.Resolution) {
		mu.Lock()
		defer mu.Unlock()
		if !resolved {
			resolved = true
			outcome = r
			close(closed)
		}
	}
	r := chana.PendingRequest{ID: id, Kind: proto.RequestConfirm, Method: proto.MethodPreviewOpen, Target: "http://example.com/", GrantKey: "example.com",
		Origin: proto.Origin{CWD: "/srv/web", Agent: &proto.AgentOrigin{Kind: proto.AgentClaude}}, Arrived: h.tt.Now(), Expires: h.tt.Now().Add(10 * time.Minute), Closed: closed}
	if name != "" {
		r.Session = &proto.SessionInfo{Name: name}
	}
	r.Resolution = func() chana.Resolution { mu.Lock(); defer mu.Unlock(); return outcome }
	r.End = func(reason chana.EndReason) chana.Resolution {
		mu.Lock()
		defer mu.Unlock()
		if !resolved {
			resolved = true
			outcome = chana.Resolution{Decision: chana.Cancel, Reason: string(reason)}
			close(closed)
		}
		return outcome
	}
	r.Decide = func(d chana.Decision) bool {
		mu.Lock()
		defer mu.Unlock()
		if resolved {
			return false
		}
		resolved = true
		outcome.Decision = d
		switch d {
		case chana.Deny:
			outcome.Reason = "denied"
		case chana.Cancel:
			outcome.Reason = "cancelled"
		}
		close(closed)
		return true
	}
	return r, finish
}
func permissionConnection(t *testing.T, h *harness) *connection {
	t.Helper()
	ctx, cancel := context.WithCancel(h.a.ctx)
	t.Cleanup(cancel)
	c := &connection{ctx: ctx, cancel: cancel}
	h.a.current = c
	return c
}

func TestPermissionRequestsDoNotTakeOver(t *testing.T) {
	for _, hidden := range []bool{false, true} {
		t.Run(map[bool]string{false: "visible", true: "hidden"}[hidden], func(t *testing.T) {
			h := newHarness(t)
			c := permissionConnection(t, h)
			h.a.m.Shown = "ph-app-1"
			h.a.m.Mounted = []string{"ph-app-1"}
			h.a.m.Terminal = func(ctx *ui.Context, slot ui.Element, session string) ui.Element {
				var terminal ui.Element
				slot.Children(func() { terminal = ui.Box(ctx).Fill().Label("permission terminal").Focusable() })
				return terminal
			}
			h.a.AfterFrame()
			h.a.m.Right = view.RightPane{Tabs: []view.RightTab{{ID: "chosen", Kind: view.TabFile, Title: "User content"}}, Chosen: 0}
			h.a.m.Panes.RightHidden = hidden
			h.frame()
			h.frame()
			if !h.tt.Focused("permission terminal") {
				t.Fatal("terminal did not start focused")
			}
			shown, right, drawer, panes := h.a.m.Shown, h.a.m.Right.Chosen, h.a.m.Drawer, h.a.m.Panes
			r, _ := testPermission(t, h, "rq_focus", "ph-app-1")
			h.a.channelOptions(c).OnRequest(r)
			if len(h.a.m.Pending) != 0 {
				t.Fatal("channel callback wrote outside Post")
			}
			h.frame()
			if len(h.a.m.Pending) != 1 || h.a.m.Pending[0].Confirm.Why != "" || h.a.m.Pending[0].Confirm.Grant != "example.com" {
				t.Fatalf("card %+v", h.a.m.Pending)
			}
			if h.a.m.Shown != shown || h.a.m.Right.Chosen != right || !reflect.DeepEqual(h.a.m.Drawer, drawer) || !reflect.DeepEqual(h.a.m.Panes, panes) || !h.tt.Focused("permission terminal") {
				t.Fatal("request changed focus, selection, drawer or layout")
			}
			if len(h.p.pages) != 0 {
				t.Fatal("unapproved page created")
			}
			if h.a.row(t, "ph-app-1").State != widget.SessionPending {
				t.Fatal("session not pending")
			}
			// The existing view enforces the 500 ms arming delay with real app actions.
			if err := h.tt.Click("Allow"); err != nil {
				t.Fatal(err)
			}
			h.frame()
			if len(h.a.m.Pending) != 1 {
				t.Fatal("unarmed click approved")
			}
			h.tt.Advance(501 * time.Millisecond)
			h.frame()
			if err := h.tt.Click("Allow"); err != nil {
				t.Fatal(err)
			}
			h.frame()
			if len(h.a.m.Pending) != 0 || h.a.m.Activity[len(h.a.m.Activity)-1].Outcome != view.OutcomeAllowed {
				t.Fatal("armed click did not resolve")
			}
		})
	}
}

// wantIcons checks what the app icon was told to show, in order.
func wantIcons(t *testing.T, h *harness, calls ...IconState) {
	t.Helper()
	if !slices.Equal(h.p.icons, calls) {
		t.Fatalf("SetIcon calls %v, want %v", h.p.icons, calls)
	}
}

// The app icon is lit while a request waits (DESIGN §9.18), through
// "later", and whichever way the last one ends.
func TestAppIconRequests(t *testing.T) {
	want := wantIcons
	allowed := chana.Resolution{}

	t.Run("first to last", func(t *testing.T) {
		h := newHarness(t)
		c := permissionConnection(t, h)
		first, endFirst := testPermission(t, h, "rq_first", "ph-app-1")
		second, endSecond := testPermission(t, h, "rq_second", "ph-app-2")
		h.a.presentRequest(c, first)
		h.frame()
		want(t, h, IconLit)
		h.a.presentRequest(c, second)
		h.frame()
		want(t, h, IconLit)
		h.a.m.Drawer.Later = map[string]bool{"rq_first": true}
		h.frame()
		want(t, h, IconLit)
		endFirst(allowed)
		until(t, h.frame, func() bool { return len(h.a.m.Pending) == 1 })
		want(t, h, IconLit)
		endSecond(allowed)
		until(t, h.frame, func() bool { return len(h.a.m.Pending) == 0 })
		want(t, h, IconLit, IconIdle)
		if h.p.activations != 0 {
			t.Fatal("the icon activated the window")
		}
	})

	t.Run("ended before it showed", func(t *testing.T) {
		h := newHarness(t)
		c := permissionConnection(t, h)
		r, end := testPermission(t, h, "rq_gone", "ph-app-1")
		end(allowed)
		h.a.presentRequest(c, r)
		h.frame()
		if len(h.a.m.Pending) != 0 {
			t.Fatalf("pending %+v", h.a.m.Pending)
		}
		want(t, h)
	})

	t.Run("connection lost", func(t *testing.T) {
		h := newHarness(t)
		c := permissionConnection(t, h)
		r, _ := testPermission(t, h, "rq_lost", "ph-app-1")
		h.a.presentRequest(c, r)
		h.frame()
		h.a.closePermissionCards(c)
		want(t, h, IconLit, IconIdle)
	})

	// Switching hosts: the App that follows starts from the idle icon, and
	// what ends late in the old one must not put out the new one's.
	t.Run("shutdown", func(t *testing.T) {
		h := newHarness(t)
		c := permissionConnection(t, h)
		r, _ := testPermission(t, h, "rq_shut", "ph-app-1")
		h.a.presentRequest(c, r)
		h.frame()
		h.a.Shutdown()
		want(t, h, IconLit, IconIdle)
		h.a.closePermissionCards(c)
		h.p.drain()
		want(t, h, IconLit, IconIdle)
	})
}

func TestPermissionAgentNames(t *testing.T) {
	for _, tc := range []struct{ kind, name string }{
		{proto.AgentClaude, "Claude Code"},
		{"unregistered", "Agent"},
		{proto.AgentOther, "Agent"},
	} {
		t.Run(tc.kind, func(t *testing.T) {
			h := newHarness(t)
			c := permissionConnection(t, h)
			h.a.m.Shown = "ph-app-1"
			h.a.m.Mounted = []string{"ph-app-1"}
			h.frame()
			r, _ := testPermission(t, h, "rq_source", "ph-app-1")
			r.Origin.Agent.Kind = tc.kind
			h.a.presentRequest(c, r)
			h.frame()
			if len(h.a.m.Pending) != 1 || h.a.m.Pending[0].Agent != tc.name || !h.tt.HasText("ph-app-1 · "+tc.name+" · /srv/web") {
				t.Fatalf("wrong source name: %+v, texts %q", h.a.m.Pending, h.tt.Texts())
			}
			if h.tt.HasText(tc.kind) || h.a.permissionCards[r.ID].request.Origin.Agent.Kind != tc.kind {
				t.Fatal("source display exposed a kind or changed the request identity")
			}
		})
	}
}

func TestPermissionActionsAndOutcomes(t *testing.T) {
	for _, tc := range []struct {
		action   view.ActionKind
		decision chana.Decision
		outcome  view.RequestOutcome
	}{
		{view.DoAllow, chana.Allow, view.OutcomeAllowed}, {view.DoAllowAlways, chana.AllowAlways, view.OutcomeAllowed},
		{view.DoDeny, chana.Deny, view.OutcomeDenied}, {view.DoCancel, chana.Cancel, view.OutcomeUserCancelled},
	} {
		h := newHarness(t)
		c := permissionConnection(t, h)
		r, _ := testPermission(t, h, "rq_action", "ph-app-1")
		h.a.presentRequest(c, r)
		h.frame()
		h.a.do(view.Action{Kind: tc.action, Request: r.ID})
		h.frame()
		if len(h.a.m.Pending) != 0 || r.Resolution().Decision != tc.decision || len(h.a.m.Activity) != 1 || h.a.m.Activity[0].Outcome != tc.outcome {
			t.Fatalf("action %d %+v", tc.action, h.a.m.Activity)
		}
		if h.a.row(t, "ph-app-1").State == widget.SessionPending {
			t.Fatal("pending marker stayed")
		}
		h.a.do(view.Action{Kind: view.DoAllow, Request: r.ID})
		h.frame()
		if len(h.a.m.Activity) != 1 {
			t.Fatal("duplicate resolution")
		}
	}
	for _, tc := range []struct {
		reason  string
		outcome view.RequestOutcome
	}{{"expired", view.OutcomeExpired}, {"cancelled", view.OutcomeCancelled}} {
		h := newHarness(t)
		c := permissionConnection(t, h)
		r, finish := testPermission(t, h, "rq_external", "ph-app-1")
		h.a.presentRequest(c, r)
		h.frame()
		finish(chana.Resolution{Decision: chana.Cancel, Reason: tc.reason})
		until(t, h.frame, func() bool { return len(h.a.m.Pending) == 0 })
		if h.a.m.Activity[0].Outcome != tc.outcome || len(h.p.pages) != 0 {
			t.Fatal("external resolution")
		}
		// Only an expired card stays in the stream, dimmed (DESIGN §9.3);
		// the agent's withdrawal leaves an entry.
		card := h.a.m.Activity[0].Card
		if expired := tc.outcome == view.OutcomeExpired; expired != (card != nil) {
			t.Fatalf("%s: card left in the stream %+v", tc.reason, card)
		}
		if card != nil && (!card.Expired || card.ID != r.ID || card.Session != "ph-app-1" || card.Agent == "" || card.Dir != "/srv/web" ||
			card.Confirm == nil || card.Confirm.Method != view.ConfirmPreview || card.Confirm.Target != "http://example.com/") {
			t.Fatalf("expired card %+v %+v", card, card.Confirm)
		}
	}
}

// The card a private input leaves as it expires names what it asked for,
// and keeps none of the values typed into it (AGENTS.md invariant 3),
// nor the reason's place for them: the copy is built field by field.
func TestSentinelExpiredCardKeepsNoValues(t *testing.T) {
	h := newHarness(t)
	c := permissionConnection(t, h)
	logs := recordAppSentinels(t, h.a, h.p)
	r := appSecretRequest(t, h, c, "ph-app-1", proto.SecretRequestParams{Names: []string{"KEY"}, Why: "why"})
	s := h.a.pendingSecret(r.ID)
	s.Names[0].Value = appSentinels[1]
	r.End(chana.EndReason("expired"))
	until(t, h.p.drain, func() bool { return len(h.a.m.Pending) == 0 })
	if len(h.a.m.Activity) != 1 || h.a.m.Activity[0].Outcome != view.OutcomeExpired {
		t.Fatalf("activity %+v", h.a.m.Activity)
	}
	card := h.a.m.Activity[0].Card
	if card == nil || !card.Expired || card.Secret == nil || len(card.Secret.Names) != 1 || card.Secret.Names[0].Name != "KEY" || card.Secret.Names[0].Value != "" {
		t.Fatalf("expired card %+v", card)
	}
	checkAppSentinels(t, h.a, logs)

	// Every kind, filled with what a card may hold while it waits.
	for _, model := range []view.Request{
		{ID: "copy", Kind: view.ReqCopy, Copy: &view.Copy{Label: "token", Text: appSentinels[0], Count: 12}},
		{ID: "pick", Kind: view.ReqPick, Pick: &view.Pick{Why: "a file", Files: []view.PickedFile{{Name: appSentinels[2]}}}},
		{ID: "secret", Kind: view.ReqSecret, Secret: &view.Secret{Names: []view.SecretName{{Name: "KEY", Value: appSentinels[1]}},
			Saved: []view.SavedSecret{{Name: "KEY", Why: appSentinels[3]}}, Error: appSentinels[3]}},
	} {
		b, err := json.Marshal(expiredCard(model))
		if err != nil {
			t.Fatal(err)
		}
		for _, sentinel := range appSentinels {
			if strings.Contains(string(b), sentinel) {
				t.Errorf("%s: the expired card keeps a value", model.ID)
			}
		}
	}
}

func TestPermissionDisconnectAndStaleCallbacks(t *testing.T) {
	h := newHarness(t)
	c := permissionConnection(t, h)
	r, _ := testPermission(t, h, "rq_old", "ph-app-1")
	h.a.presentRequest(c, r)
	h.frame()
	h.a.retire(c)
	if len(h.a.m.Pending) != 0 || h.a.m.Activity[0].Outcome != view.OutcomeDisconnected {
		t.Fatal("disconnect left a card")
	}
	// A queued presentation from the retired connection is discarded.
	h.a.presentRequest(c, r)
	h.frame()
	if len(h.a.m.Pending) != 0 || len(h.a.m.Activity) != 1 {
		t.Fatal("stale callback revived a card")
	}
	next := permissionConnection(t, h)
	if h.a.channelOptions(c).Policy != h.a.channelOptions(next).Policy {
		t.Fatal("reconnect discarded grant storage")
	}
	r2, finish := testPermission(t, h, "rq_new", "")
	h.a.presentRequest(next, r2)
	h.frame()
	if h.a.m.Pending[0].Confirm.Grant != "" {
		t.Fatal("unknown session offered a grant")
	}
	finish(chana.Resolution{Decision: chana.Deny, Reason: "denied"})
	until(t, h.frame, func() bool { return len(h.a.m.Pending) == 0 })
}

func TestPermissionMarkerAndRenameFollowSession(t *testing.T) {
	h := newHarness(t)
	c := permissionConnection(t, h)
	snapshot := proto.TmuxSnapshot{Sessions: []proto.TmuxSession{tmuxSession("ph-app-1", "/srv/web", 1, window(true, pane("%1", "claude", proto.AgentClaude, true)))}}
	h.a.applyTmux(snapshot)
	r, finish := testPermission(t, h, "rq_rename", "ph-app-1")
	h.a.presentRequest(c, r)
	h.frame()
	h.a.applyTmux(snapshot)
	if h.a.row(t, "ph-app-1").State != widget.SessionPending {
		t.Fatal("snapshot lost pending marker")
	}
	h.a.applyStatus(status("ph-app-1", proto.StateRunning, proto.AgentClaude, ""))
	h.a.renamed("ph-app-1", "renamed")
	if h.a.m.Pending[0].Session != "renamed" {
		t.Fatal("card did not rename")
	}
	finish(chana.Resolution{Decision: chana.Deny, Reason: "denied"})
	until(t, h.frame, func() bool { return len(h.a.m.Pending) == 0 })
	if h.a.m.Activity[len(h.a.m.Activity)-1].Session != "renamed" || h.a.row(t, "renamed").State == widget.SessionPending {
		t.Fatal("renamed resolution")
	}
}

func TestPermissionSnapshotRenameBeforeRPCAnswer(t *testing.T) {
	h := newHarness(t)
	c := permissionConnection(t, h)
	old := tmuxSession("ph-app-1", "/srv/web", 1, window(true, pane("%1", "claude", proto.AgentClaude, true)))
	old.ID = "$stable"
	h.a.applyTmux(proto.TmuxSnapshot{Sessions: []proto.TmuxSession{old}})
	r, finish := testPermission(t, h, "rq_snapshot", "ph-app-1")
	h.a.presentRequest(c, r)
	h.frame()
	next := old
	next.Name = "renamed"
	h.a.applyTmux(proto.TmuxSnapshot{Sessions: []proto.TmuxSession{next}})
	if h.a.m.Pending[0].Session != "renamed" {
		t.Fatal("snapshot treated rename as deletion")
	}
	h.a.renamed("ph-app-1", "renamed")
	finish(chana.Resolution{Decision: chana.Deny, Reason: "denied"})
	until(t, h.frame, func() bool { return len(h.a.m.Pending) == 0 })
	if h.a.m.Activity[0].Session != "renamed" {
		t.Fatal("RPC answer undid snapshot rename")
	}
}
