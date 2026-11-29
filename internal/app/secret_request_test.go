package app

import (
	"context"
	"encoding/json"
	"io"
	"net"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/egoist/mygo/i18n"

	"phroura/internal/chana"
	"phroura/internal/chanb"
	"phroura/internal/proto"
	"phroura/internal/ui/locales"
	"phroura/internal/ui/view"
)

type requestSecretServer struct {
	mu       sync.Mutex
	stores   []proto.SecretStoreParams
	metadata []proto.SecretMetadata
	fail     bool
	lists    int
	failName string
	deletes  []proto.SecretDeleteParams
	// The dotenv file (ADR-0132): what inspect answers, or the error it
	// fails with; the writes asked for, values checked and dropped, and
	// the error the next write fails with.
	env         proto.SecretEnvInspectResult
	envFail     *proto.Error
	inspects    int
	envWrites   []proto.SecretEnvWriteParams
	envWriteErr *proto.Error
}

func (f *requestSecretServer) dial(ctx context.Context) (io.ReadWriteCloser, error) {
	left, right := net.Pipe()
	conn := proto.NewConn(right, proto.ConnOptions{Handler: func(_ context.Context, req *proto.Request) (any, error) {
		f.mu.Lock()
		defer f.mu.Unlock()
		switch req.Method {
		case proto.MethodHello:
			return proto.ServeHelloResult{Protocol: proto.Version, ShmDir: "/dev/shm/phroura-1000", Home: "/home/u"}, nil
		case proto.MethodSecretEnvInspect:
			var p proto.SecretEnvInspectParams
			if err := req.Decode(&p); err != nil {
				return nil, err
			}
			f.inspects++
			if f.envFail != nil {
				return nil, f.envFail
			}
			return f.env, nil
		case proto.MethodSecretEnvWrite:
			var p proto.SecretEnvWriteParams
			if err := req.Decode(&p); err != nil {
				return nil, err
			}
			for i := range p.Set {
				if p.Set[i].Value != appSentinels[1] {
					return nil, proto.Errorf(proto.CodeInvalidParams, "unexpected fixture")
				}
				p.Set[i].Value = ""
			}
			f.envWrites = append(f.envWrites, p)
			if err := f.envWriteErr; err != nil {
				f.envWriteErr = nil
				return nil, err
			}
			return proto.SecretEnvWriteResult{Path: p.Path, Created: !f.env.Exists}, nil
		case proto.MethodTmuxSubscribe:
			return proto.TmuxSnapshot{}, nil
		case proto.MethodSecretList:
			f.lists++
			return proto.SecretListResult{Secrets: append([]proto.SecretMetadata{}, f.metadata...)}, nil
		case proto.MethodSecretDelete:
			var p proto.SecretDeleteParams
			if err := req.Decode(&p); err != nil {
				return nil, err
			}
			f.deletes = append(f.deletes, p)
			return proto.SecretDeleteResult{Deleted: 1}, nil
		case proto.MethodSecretStore:
			var p proto.SecretStoreParams
			if err := req.Decode(&p); err != nil {
				return nil, err
			}
			// Retain only metadata in the test recorder.
			if p.Value != appSentinels[1] {
				return nil, proto.Errorf(proto.CodeInvalidParams, "unexpected fixture")
			}
			p.Value = ""
			f.stores = append(f.stores, p)
			if f.fail || p.Name == f.failName {
				return nil, proto.Errorf(proto.CodeInternalError, "%s", appSentinels[1]).With("detail", appSentinels[1])
			}
			return proto.SecretStoreResult{Path: "/dev/shm/phroura-1000/secrets/" + proto.SecretScopeDir(p.Scope) + "/" + p.Name, ExpiresAt: time.Now().Add(time.Hour).UTC().Format(time.RFC3339)}, nil
		}
		return nil, proto.Errorf(proto.CodeMethodNotFound, "unknown method")
	}})
	go conn.Run()
	go func() { <-ctx.Done(); conn.Close() }()
	return left, nil
}
func requestSecretApp(t *testing.T, f *requestSecretServer) (*harness, *connection) {
	t.Helper()
	h := newHarness(t)
	c := permissionConnection(t, h)
	client := chanb.Start(c.ctx, nil, chanb.Options{Dial: f.dial})
	c.mu.Lock()
	c.serve = client
	c.mu.Unlock()
	t.Cleanup(func() { client.Close() })
	until(t, h.p.drain, func() bool { _, ready := client.Hello(); return ready })
	c.routesReady.Store(true)
	return h, c
}
func appSecretRequest(t *testing.T, h *harness, c *connection, scope string, params proto.SecretRequestParams) chana.PendingRequest {
	t.Helper()
	r, finish := testPermission(t, h, "rq_secret", scope)
	r.Kind = proto.RequestInput
	r.Method = proto.MethodSecretRequest
	r.Target = "KEY"
	r.GrantKey = ""
	r.Params, _ = json.Marshal(params)
	r.Submit = func(input any) bool {
		in := input.(*chana.SecretSubmission)
		h.a.worker(func() {
			_, err := h.a.channelOptions(c).SecretStore(c.ctx, r.Session, params, in)
			for i := range in.Names {
				in.Names[i].Value = ""
			}
			if in.Done != nil {
				in.Done(err)
			}
			if err == nil {
				finish(chana.Resolution{Decision: chana.Allow})
			}
		})
		return true
	}
	h.a.presentRequest(c, r)
	until(t, h.p.drain, func() bool { return h.a.pendingSecret(r.ID) != nil })
	return r
}
func TestSentinelSecretRequestFailureRetryAndCleanup(t *testing.T) {
	f := &requestSecretServer{fail: true}
	h, c := requestSecretApp(t, f)
	logs := recordAppSentinels(t, h.a, h.p)
	r := appSecretRequest(t, h, c, "ph-app-1", proto.SecretRequestParams{Names: []string{"KEY"}, Why: "plain **untrusted** reason", Multiline: true})
	s := h.a.pendingSecret(r.ID)
	if !s.Multiline || s.Global || s.Why != "plain **untrusted** reason" {
		t.Fatal("wrong card adapter")
	}
	s.Names[0].Value = appSentinels[1]
	h.a.Model().Do(view.Action{Kind: view.DoSaveSecret, Request: r.ID})
	if !s.Saving {
		t.Fatal("submit did not begin")
	}
	until(t, h.p.drain, func() bool { return s.Error != "" && !s.Saving })
	if strings.Contains(s.Error, appSentinels[1]) || s.Names[0].Value != appSentinels[1] || len(h.a.m.Pending) != 1 {
		t.Fatal("failed submission leaked or discarded private input")
	}
	checkAppSentinels(t, h.a, logs)
	f.mu.Lock()
	f.fail = false
	f.mu.Unlock()
	h.a.Model().Do(view.Action{Kind: view.DoSaveSecret, Request: r.ID})
	until(t, h.p.drain, func() bool { return len(h.a.m.Pending) == 0 })
	if s.Names[0].Value != "" {
		t.Fatal("successful card retained private input")
	}
	if len(h.a.m.Activity) != 1 || h.a.m.Activity[0].Kind != view.ActSecret || h.a.m.Activity[0].Detail != "KEY" || h.a.m.Activity[0].Title != "ph-app-1" {
		t.Fatal("secret activity metadata missing")
	}
	checkAppSentinels(t, h.a, logs)
}
func TestSecretRequestKeepSavedAndVerifiedScope(t *testing.T) {
	now := time.Now().UTC()
	f := &requestSecretServer{metadata: []proto.SecretMetadata{
		{Scope: "ph-app-1", Name: "KEY", CreatedAt: now.Add(-time.Hour).Format(time.RFC3339), ExpiresAt: now.Add(time.Hour).Format(time.RFC3339)},
		{Scope: "global", Name: "KEY", CreatedAt: now.Add(-time.Hour).Format(time.RFC3339), ExpiresAt: now.Add(-time.Minute).Format(time.RFC3339)},
	}}
	h, c := requestSecretApp(t, f)
	r := appSecretRequest(t, h, c, "ph-app-1", proto.SecretRequestParams{Names: []string{"KEY"}, Why: "why", TTL: 7200})
	s := h.a.pendingSecret(r.ID)
	until(t, h.p.drain, func() bool { return !s.Names[0].Saved.IsZero() })
	if s.Expiry != time.Hour || s.Names[0].SavedScope != "ph-app-1" {
		t.Fatal("TTL or saved metadata mismatch")
	}
	h.a.permissionAction(view.Action{Kind: view.DoSaveSecret, Request: r.ID})
	until(t, h.p.drain, func() bool { return len(h.a.m.Pending) == 0 })
	f.mu.Lock()
	writes := len(f.stores)
	f.mu.Unlock()
	if writes != 0 {
		t.Fatal("keeping saved value wrote a secret")
	}
	// An unresolved request may be shown alongside the selected session, but
	// neither submission layer may borrow that session as a storage scope.
	r = appSecretRequest(t, h, c, "", proto.SecretRequestParams{Names: []string{"KEY"}, Why: "why"})
	s = h.a.pendingSecret(r.ID)
	s.Names[0].Value = appSentinels[1]
	h.a.permissionAction(view.Action{Kind: view.DoSaveSecret, Request: r.ID})
	if s.Error == "" || s.Saving {
		t.Fatal("unverified session scope allowed")
	}
	_, err := h.a.channelOptions(c).SecretStore(c.ctx, nil, proto.SecretRequestParams{Names: []string{"KEY"}, Why: "why"}, &chana.SecretSubmission{Names: []chana.SecretInput{{Name: "KEY", Value: appSentinels[1]}}, TTL: 60})
	if err == nil {
		t.Fatal("worker allowed unverified session")
	}
	s.Global = true
	h.a.permissionAction(view.Action{Kind: view.DoSaveSecret, Request: r.ID})
	until(t, h.p.drain, func() bool { return len(h.a.m.Pending) == 0 })
	f.mu.Lock()
	defer f.mu.Unlock()
	if len(f.stores) != 1 || f.stores[0].Scope != "global" {
		t.Fatal("explicit global scope failed")
	}
}
func TestSentinelSecretCancellationClearsInput(t *testing.T) {
	h := newHarness(t)
	c := permissionConnection(t, h)
	logs := recordAppSentinels(t, h.a, h.p)
	r := appSecretRequest(t, h, c, "", proto.SecretRequestParams{Names: []string{"KEY"}, Why: "why"})
	s := h.a.pendingSecret(r.ID)
	s.Names[0].Value = appSentinels[1]
	h.a.permissionAction(view.Action{Kind: view.DoCancel, Request: r.ID})
	if len(h.a.m.Pending) != 0 || s.Names[0].Value != "" {
		t.Fatal("cancel retained input")
	}
	checkAppSentinels(t, h.a, logs)
}

func TestSecretRequestScopeChangeAndRawReason(t *testing.T) {
	now := time.Now().UTC()
	f := &requestSecretServer{metadata: []proto.SecretMetadata{{Scope: "ph-app-1", Name: "KEY", CreatedAt: now.Add(-time.Hour).Format(time.RFC3339), ExpiresAt: now.Add(time.Hour).Format(time.RFC3339)}}}
	h, c := requestSecretApp(t, f)
	reason := "first\nsecond\u202e"
	r := appSecretRequest(t, h, c, "ph-app-1", proto.SecretRequestParams{Names: []string{"KEY"}, Why: reason})
	s := h.a.pendingSecret(r.ID)
	until(t, h.p.drain, func() bool { return !s.Names[0].Saved.IsZero() })
	s.Global = true
	h.a.permissionAction(view.Action{Kind: view.DoSaveSecret, Request: r.ID})
	if s.Error == "" || s.Saving {
		t.Fatal("scope change reused a selection from another scope")
	}
	s.Names[0].Update = true
	s.Names[0].Value = appSentinels[1]
	h.a.permissionAction(view.Action{Kind: view.DoSaveSecret, Request: r.ID})
	until(t, h.p.drain, func() bool { return len(h.a.m.Pending) == 0 })
	if s.Why != reason {
		t.Fatal("raw reason in card changed")
	}
	f.mu.Lock()
	defer f.mu.Unlock()
	if len(f.stores) != 1 || f.stores[0].Why != "first second " {
		t.Fatal("channel B metadata control characters were not normalized")
	}
}

func TestSecretRequestRollsBackOnlyNewValues(t *testing.T) {
	for _, existing := range []bool{false, true} {
		name := "new"
		if existing {
			name = "overwrite"
		}
		t.Run(name, func(t *testing.T) {
			f := &requestSecretServer{failName: "B"}
			if existing {
				f.metadata = []proto.SecretMetadata{{Scope: "global", Name: "A", ExpiresAt: time.Now().Add(time.Hour).Format(time.RFC3339)}}
			}
			h, c := requestSecretApp(t, f)
			ctx, cancel := context.WithCancel(c.ctx)
			defer cancel()
			_, err := h.a.channelOptions(c).SecretStore(ctx, nil, proto.SecretRequestParams{Names: []string{"A", "B"}, Why: "why"}, &chana.SecretSubmission{Global: true, TTL: 60, Names: []chana.SecretInput{{Name: "A", Value: appSentinels[1]}, {Name: "B", Value: appSentinels[1]}}})
			if err == nil {
				t.Fatal("partial failure succeeded")
			}
			f.mu.Lock()
			defer f.mu.Unlock()
			if len(f.stores) != 2 {
				t.Fatal("partial write fixture did not execute both stores")
			}
			if existing {
				if len(f.deletes) != 0 {
					t.Fatal("overwritten value deleted")
				}
			} else {
				if len(f.deletes) != 1 || f.deletes[0] != (proto.SecretDeleteParams{Scope: "global", Name: "A"}) {
					t.Fatal("newly created value not rolled back")
				}
			}
		})
	}
}

func TestSecretClosedDuringSaveArchivesOnlyFinalOutcome(t *testing.T) {
	for _, success := range []bool{false, true} {
		label := "failed"
		if success {
			label = "saved"
		}
		t.Run(label, func(t *testing.T) {
			h := newHarness(t)
			c := permissionConnection(t, h)
			logs := recordAppSentinels(t, h.a, h.p)
			closed, completed := make(chan struct{}), make(chan struct{})
			gate := make(chan struct{})
			var mu sync.Mutex
			var resolution chana.Resolution
			cardClosed, finished := false, false
			closeCard := func() {
				if !cardClosed {
					cardClosed = true
					close(closed)
				}
			}
			r := chana.PendingRequest{ID: "rq_deferred", Method: proto.MethodSecretRequest, Kind: proto.RequestInput, Closed: closed, Completed: completed, Arrived: h.a.now(), Expires: h.a.now().Add(30 * time.Minute)}
			r.Params, _ = json.Marshal(proto.SecretRequestParams{Names: []string{"KEY"}, Why: "test", Scope: "global"})
			r.Resolution = func() chana.Resolution { mu.Lock(); defer mu.Unlock(); return resolution }
			r.Decide = func(d chana.Decision) bool {
				mu.Lock()
				defer mu.Unlock()
				if finished || resolution.Deferred || d != chana.Cancel {
					return false
				}
				resolution = chana.Resolution{Decision: d, Reason: "cancelled", Deferred: true}
				closeCard()
				return true
			}
			r.End = func(reason chana.EndReason) chana.Resolution {
				mu.Lock()
				defer mu.Unlock()
				if !finished {
					resolution = chana.Resolution{Decision: chana.Cancel, Reason: string(reason)}
					closeCard()
					finished = true
					close(completed)
				}
				return resolution
			}
			r.Submit = func(input any) bool {
				in := input.(*chana.SecretSubmission)
				h.a.worker(func() {
					select {
					case <-gate:
					case <-c.ctx.Done():
					}
					for i := range in.Names {
						in.Names[i].Value = ""
					}
					mu.Lock()
					if !finished {
						if success {
							resolution = chana.Resolution{Decision: chana.Allow}
						} else {
							resolution = chana.Resolution{Decision: chana.Cancel, Reason: "cancelled"}
						}
						closeCard()
						finished = true
						close(completed)
					}
					mu.Unlock()
					if in.Done != nil {
						var err error
						if !success {
							err = proto.Errorf(proto.CodeNotReady, "storage unavailable")
						}
						in.Done(err)
					}
				})
				return true
			}
			h.a.presentRequest(c, r)
			until(t, h.p.drain, func() bool { return h.a.pendingSecret(r.ID) != nil })
			s := h.a.pendingSecret(r.ID)
			s.Names[0].Value = appSentinels[1]
			h.a.Model().Do(view.Action{Kind: view.DoSaveSecret, Request: r.ID})
			h.a.Model().Do(view.Action{Kind: view.DoCancel, Request: r.ID})
			h.p.drain()
			if len(h.a.m.Pending) != 0 || s.Names[0].Value != "" {
				t.Fatal("closing running card retained private input")
			}
			if len(h.a.m.Activity) != 0 {
				t.Fatal("provisional cancellation archived")
			}
			close(gate)
			until(t, h.p.drain, func() bool { return len(h.a.m.Activity) == 1 })
			h.a.resolveCard(r.ID, c, r.Resolution(), false)
			if len(h.a.m.Activity) != 1 {
				t.Fatal("request archived twice")
			}
			want := view.OutcomeUserCancelled
			if success {
				want = view.OutcomeAllowed
			}
			if h.a.m.Activity[0].Outcome != want {
				t.Fatal("activity disagrees with final storage result")
			}
			checkAppSentinels(t, h.a, logs)
		})
	}
}

// TestSecretRequestFile writes into the request's dotenv file: the card
// shows it from "~", offers to keep what the file has of the names asked
// for only, and one write keeps those and sets the rest, without a
// session or a value in memory (ADR-0132).
func TestSecretRequestFile(t *testing.T) {
	f := &requestSecretServer{env: proto.SecretEnvInspectResult{Exists: true, Present: []string{"A", "Z"}, Git: proto.SecretEnvUntracked}}
	h, c := requestSecretApp(t, f)
	logs := recordAppSentinels(t, h.a, h.p)
	params := proto.SecretRequestParams{Names: []string{"A", "B"}, Why: "why", File: "/home/u/proj/.env"}
	r := appSecretRequest(t, h, c, "", params)
	s := h.a.pendingSecret(r.ID)
	until(t, h.p.drain, func() bool { return s.File.Read })
	if s.File.Path != "~/proj/.env" || !s.File.Exists || s.File.Git != view.SecretGitUntracked || s.File.Problem != view.SecretFileFine {
		t.Fatalf("file: %+v", *s.File)
	}
	if len(s.Names) != 2 || !s.Names[0].InFile || s.Names[0].Update || s.Names[1].InFile {
		t.Fatalf("names: %+v", s.Names)
	}
	s.Names[1].Value = appSentinels[1]
	h.a.Model().Do(view.Action{Kind: view.DoSaveSecret, Request: r.ID})
	until(t, h.p.drain, func() bool { return len(h.a.m.Pending) == 0 })
	f.mu.Lock()
	writes, stores, lists := f.envWrites, len(f.stores), f.lists
	f.mu.Unlock()
	if len(writes) != 1 || writes[0].Path != "/home/u/proj/.env" || len(writes[0].Keep) != 1 || writes[0].Keep[0] != "A" || len(writes[0].Set) != 1 || writes[0].Set[0].Name != "B" {
		t.Fatalf("write: %+v", writes)
	}
	if stores != 0 || lists != 0 {
		t.Fatal("a file request used the server's memory")
	}
	if s.Names[1].Value != "" {
		t.Fatal("saved card retained private input")
	}
	if a := h.a.m.Activity; len(a) != 1 || a[0].Kind != view.ActSecret || a[0].Detail != "A, B" || a[0].Title != "~/proj/.env" {
		t.Fatalf("activity: %+v", a)
	}
	// The agent's result: the file, each name's path and whether it was
	// kept, never a value.
	result, err := h.a.channelOptions(c).SecretStore(c.ctx, nil, params, &chana.SecretSubmission{Names: []chana.SecretInput{{Name: "A", Keep: true}, {Name: "B", Value: appSentinels[1]}}})
	if err != nil {
		t.Fatal(err)
	}
	b, _ := json.Marshal(result)
	if result.File != "/home/u/proj/.env" || len(result.Secrets) != 2 || !result.Secrets[0].Kept || result.Secrets[1].Kept ||
		result.Secrets[1].Path != "/home/u/proj/.env" || result.Secrets[1].Scope != "" || !strings.Contains(result.Usage, "/home/u/proj/.env") ||
		strings.Contains(string(b), appSentinels[1]) {
		t.Fatalf("result: %s", b)
	}
	checkAppSentinels(t, h.a, logs)
}

// TestSentinelSecretRequestFileFailures says why a file was not written
// from the code alone, never the server's text, and keeps what was typed:
// a kept value gone reads the file again, a file that cannot be written
// turns saving off, and a line break never leaves the card.
func TestSentinelSecretRequestFileFailures(t *testing.T) {
	f := &requestSecretServer{env: proto.SecretEnvInspectResult{Present: []string{}}}
	h, c := requestSecretApp(t, f)
	logs := recordAppSentinels(t, h.a, h.p)
	r := appSecretRequest(t, h, c, "ph-app-1", proto.SecretRequestParams{Names: []string{"A"}, Why: "why", File: "/srv/app/.env"})
	s := h.a.pendingSecret(r.ID)
	until(t, h.p.drain, func() bool { return s.File.Read })
	if s.File.Path != "/srv/app/.env" || s.File.Exists {
		t.Fatalf("file: %+v", *s.File)
	}
	tx := locales.In(i18n.Locale())
	s.Names[0].Value = appSentinels[1] + "\nB=1"
	h.a.Model().Do(view.Action{Kind: view.DoSaveSecret, Request: r.ID})
	if s.Saving || s.Error != tx.SecretFileBreak("A") {
		t.Fatalf("line break: %q", s.Error)
	}
	s.Names[0].Value = appSentinels[1]
	for _, tc := range []struct {
		code int
		want string
	}{
		{proto.CodeNotFound, tx.SecretFileGone()},
		{proto.CodeBusy, tx.SecretFileBusy()},
		{proto.CodeInternalError, tx.SecretStoreUnavailable()},
	} {
		f.mu.Lock()
		f.envWriteErr = proto.Errorf(tc.code, "%s", appSentinels[1]).With("detail", appSentinels[1])
		inspects := f.inspects
		f.mu.Unlock()
		h.a.Model().Do(view.Action{Kind: view.DoSaveSecret, Request: r.ID})
		until(t, h.p.drain, func() bool { return !s.Saving && s.Error != "" })
		if s.Error != tc.want || s.Names[0].Value != appSentinels[1] || len(h.a.m.Pending) != 1 {
			t.Fatalf("code %d: %q", tc.code, s.Error)
		}
		if tc.code == proto.CodeNotFound {
			until(t, h.p.drain, func() bool { f.mu.Lock(); defer f.mu.Unlock(); return f.inspects > inspects })
		}
	}
	f.mu.Lock()
	f.envWriteErr = proto.Errorf(proto.CodeUnsupported, "%s", appSentinels[1])
	f.mu.Unlock()
	h.a.Model().Do(view.Action{Kind: view.DoSaveSecret, Request: r.ID})
	until(t, h.p.drain, func() bool { return !s.Saving && s.File.Problem == view.SecretFileNotRegular })
	if s.Error != "" {
		t.Fatalf("a file that cannot be written also failed: %q", s.Error)
	}
	f.mu.Lock()
	writes := len(f.envWrites)
	f.mu.Unlock()
	h.a.Model().Do(view.Action{Kind: view.DoSaveSecret, Request: r.ID})
	h.p.drain()
	f.mu.Lock()
	defer f.mu.Unlock()
	if s.Saving || len(f.envWrites) != writes {
		t.Fatal("saved into a file that cannot be written")
	}
	checkAppSentinels(t, h.a, logs)
}

// TestSecretRequestFileInspectFailures turns saving off for a file that is
// no regular file or too large, and takes an unread file as unknown.
func TestSecretRequestFileInspectFailures(t *testing.T) {
	for _, tc := range []struct {
		err  *proto.Error
		want view.SecretFileProblem
		read bool
	}{
		{proto.Errorf(proto.CodeUnsupported, "x"), view.SecretFileNotRegular, true},
		{proto.Errorf(proto.CodeTooLarge, "x"), view.SecretFileTooLarge, true},
		{proto.Errorf(proto.CodeInternalError, "x"), view.SecretFileFine, false},
	} {
		f := &requestSecretServer{envFail: tc.err}
		h, c := requestSecretApp(t, f)
		r := appSecretRequest(t, h, c, "ph-app-1", proto.SecretRequestParams{Names: []string{"A"}, Why: "why", File: "/home/u/.env"})
		s := h.a.pendingSecret(r.ID)
		until(t, h.p.drain, func() bool { f.mu.Lock(); defer f.mu.Unlock(); return f.inspects == 1 })
		h.p.drain()
		if s.File.Problem != tc.want || s.File.Read != tc.read {
			t.Fatalf("%v: %+v", tc.err.Code, *s.File)
		}
	}
}
