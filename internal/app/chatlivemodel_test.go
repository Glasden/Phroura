package app

import (
	"strings"
	"sync"
	"sync/atomic"
	"testing"

	"github.com/egoist/mygo/ui"

	"phroura/internal/proto"
	"phroura/internal/ui/locales"
	"phroura/internal/ui/theme"
	"phroura/internal/ui/uitest"
	"phroura/internal/ui/view"
)

func TestLivePickerRetriesAnOpenUnavailableCatalogOnce(t *testing.T) {
	h := chatApp(t)
	var catalogs, reads atomic.Int32
	h.f.mu.Lock()
	h.f.models = func(p proto.ChatModelsParams) (proto.ChatModelsResult, error) {
		reads.Add(1)
		r := proto.ChatModelsResult{Models: []proto.ChatModelOption{}}
		if p.CurrentOnly {
			r.Current = &proto.ChatModelSelection{ID: "mock/first"}
			r.Binding = strings.Repeat("a", 64)
		} else {
			catalogs.Add(1)
			r.Reason = proto.ChatReasonUnknown
		}
		return r, nil
	}
	h.f.mu.Unlock()
	h.openCode(proto.StateIdle, "")
	h.a.do(view.Action{Kind: view.DoChatShow, Session: "one", On: true})
	h.a.m.Start = false
	tt := uitest.New(t, uitest.Env{Dark: true, Locale: "en"}, 1440, 880, func(c *ui.Context, _ *theme.Tokens) {
		view.Window(c, h.a.Model())
	})
	p := h.a.chats["one"].pane
	until(t, h.p.drain, func() bool { return p.AgentModel.ID == "mock/first" })
	tt.Frame()
	if err := tt.Click(locales.In("en").ChatModelPicker()); err != nil {
		t.Fatal(err)
	}
	tt.Frame()
	until(t, h.p.drain, func() bool { return catalogs.Load() == 1 && !p.ModelsLoading })
	for _, wantCatalogs := range []int32{2, 2} {
		before := reads.Load()
		for _, timer := range *h.timers {
			if !timer.stopped && timer.d == chatModelPoll {
				timer.stopped = true
				timer.fn()
				break
			}
		}
		until(t, h.p.drain, func() bool { return reads.Load() > before && h.a.chats["one"].modelWatch.cancel != nil })
		if got := catalogs.Load(); got != wantCatalogs {
			t.Fatalf("fetched the full catalog %d times, want %d", got, wantCatalogs)
		}
	}
}

func TestPiPickerUsesCatalogBindingAndReadback(t *testing.T) {
	h := chatApp(t)
	const id = "local/smart"
	binding := strings.Repeat("b", 64)
	current := proto.ChatModelSelection{ID: id, Name: "Smart", Effort: "high"}
	var mu sync.Mutex
	writes := make(chan proto.ChatModelParams, 1)
	holdWrite := make(chan struct{})
	releaseWrite := sync.OnceFunc(func() { close(holdWrite) })
	defer releaseWrite()
	h.f.mu.Lock()
	h.f.models = func(p proto.ChatModelsParams) (proto.ChatModelsResult, error) {
		if p.Agent != proto.AgentPi || p.TranscriptPath != piChatRecord || p.Session != "one" || p.SubscriptionID != "" {
			return proto.ChatModelsResult{}, proto.Errorf(proto.CodeInvalidParams, "unexpected target")
		}
		mu.Lock()
		value := current
		mu.Unlock()
		r := proto.ChatModelsResult{Models: []proto.ChatModelOption{}, Current: &value, Binding: strings.Repeat("a", 64)}
		if !p.CurrentOnly {
			r.Binding = binding
			r.Models = []proto.ChatModelOption{{ID: id, Name: "Smart", Efforts: []string{"off", "high"}}}
		}
		return r, nil
	}
	h.f.model = func(p proto.ChatModelParams) (proto.ChatModelResult, error) {
		writes <- p
		<-holdWrite
		mu.Lock()
		current.Effort = "off"
		value := current
		mu.Unlock()
		return proto.ChatModelResult{Sent: true, Current: &value}, nil
	}
	h.f.mu.Unlock()
	h.a.applySelf("one", proto.PaneAgent{Kind: proto.AgentPi, PID: 4712, State: proto.StateIdle,
		SessionID: "019a65de-02c0-7890-9012-345678901234", TranscriptPath: piChatRecord}, h.a.now())
	h.a.do(view.Action{Kind: view.DoChatShow, Session: "one", On: true})
	pane := h.a.m.Chats["one"]
	until(t, h.p.drain, func() bool { return pane.AgentModel.Effort == "high" })
	if len(pane.ModelOptions) > 0 {
		t.Fatal("fetched catalog before opening picker")
	}
	pane.Draft = "review the plan"
	h.a.do(view.Action{Kind: view.DoChatModels, Session: "one"})
	until(t, h.p.drain, func() bool { return len(pane.ModelOptions) == 1 })
	h.a.do(view.Action{Kind: view.DoChatModelChoose, Session: "one", ID: id, Name: "not-in-catalog"})
	h.a.do(view.Action{Kind: view.DoChatModelChoose, Session: "one", ID: id, Name: "off"})
	until(t, h.p.drain, func() bool { return len(writes) == 1 })
	h.a.do(view.Action{Kind: view.DoChatModels, Session: "one"})
	if !pane.ModelsLoading || !pane.Sending {
		t.Fatalf("reopened during write: catalog loading %v, sending %v", pane.ModelsLoading, pane.Sending)
	}
	releaseWrite()
	until(t, h.p.drain, func() bool { return pane.AgentModel.Effort == "off" && !pane.Sending && !pane.ModelsLoading })
	if len(pane.ModelOptions) != 1 || h.a.chats["one"].modelWatch.binding != binding {
		t.Fatal("reopened picker lost its catalog or binding")
	}
	select {
	case p := <-writes:
		if p.Binding != binding || p.TranscriptPath != piChatRecord || p.Model != id || p.Effort != "off" {
			t.Fatalf("applied %+v", p)
		}
	default:
		t.Fatal("no model write")
	}
	if pane.Draft != "review the plan" || pane.Sent != 0 || len(h.f.readyChecks()) != 0 {
		t.Fatalf("draft %q, sent %d, PTY checks %v", pane.Draft, pane.Sent, h.f.readyChecks())
	}
	// A change at the TUI comes back even if nothing was appended to the transcript.
	until(t, h.p.drain, func() bool { return h.a.chats["one"].modelWatch.cancel != nil })
	mu.Lock()
	current.Name, current.Effort = "", "high"
	mu.Unlock()
	for _, timer := range *h.timers {
		if !timer.stopped && timer.d == chatModelPoll {
			timer.stopped = true
			timer.fn()
		}
	}
	until(t, h.p.drain, func() bool { return pane.AgentModel.Effort == "high" })
	if pane.AgentModel.Name != "Smart" {
		t.Fatal("a current-only reply dropped the known display name")
	}
	h.a.do(view.Action{Kind: view.DoChatShow, Session: "one", On: false})
	for _, timer := range *h.timers {
		if !timer.stopped && timer.d == chatModelPoll {
			t.Fatal("poll timer survived switching away from Chat")
		}
	}
}

func TestLivePickerDropsHomeCatalogAfterRouteChange(t *testing.T) {
	h := chatApp(t)
	homeRead, sessionRead := make(chan struct{}, 1), make(chan struct{}, 1)
	homeHold, sessionHold := make(chan struct{}), make(chan struct{})
	releaseHome := sync.OnceFunc(func() { close(homeHold) })
	releaseSession := sync.OnceFunc(func() { close(sessionHold) })
	defer releaseHome()
	defer releaseSession()
	h.f.mu.Lock()
	h.f.models = func(p proto.ChatModelsParams) (proto.ChatModelsResult, error) {
		r := proto.ChatModelsResult{Models: []proto.ChatModelOption{}, Current: &proto.ChatModelSelection{ID: "local/home"}, Binding: strings.Repeat("a", 64)}
		if p.AgentSessionID != "" {
			sessionRead <- struct{}{}
			<-sessionHold
			r.Current.ID = "local/session"
		} else if !p.CurrentOnly {
			homeRead <- struct{}{}
			<-homeHold
			r.Models = []proto.ChatModelOption{{ID: "local/home"}}
		}
		return r, nil
	}
	h.f.mu.Unlock()
	h.openCode(proto.StateIdle, "")
	h.a.do(view.Action{Kind: view.DoChatShow, Session: "one", On: true})
	p := h.a.m.Chats["one"]
	until(t, h.p.drain, func() bool { return p.AgentModel.ID == "local/home" })
	h.a.do(view.Action{Kind: view.DoChatModels, Session: "one"})
	until(t, h.p.drain, func() bool { return len(homeRead) == 1 })
	h.openCode(proto.StateIdle, openCodeChatSession)
	releaseHome()
	until(t, h.p.drain, func() bool { return len(sessionRead) == 1 })
	if p.ModelMenuReady || len(p.ModelOptions) != 0 || p.AgentModel.ID == "local/home" {
		t.Fatalf("old home choices %v, model %+v, native menu %v", p.ModelOptions, p.AgentModel, p.ModelMenuReady)
	}
	releaseSession()
	until(t, h.p.drain, func() bool { return p.AgentModel.ID == "local/session" })
}

func TestOpenCodeHomeModelMenuAndSessionConflict(t *testing.T) {
	h := chatApp(t)
	binding := strings.Repeat("c", 64)
	writes := make(chan proto.ChatModelParams, 1)
	h.f.mu.Lock()
	h.f.models = func(p proto.ChatModelsParams) (proto.ChatModelsResult, error) {
		r := proto.ChatModelsResult{Models: []proto.ChatModelOption{}, Binding: binding,
			Current: &proto.ChatModelSelection{ID: "local/code", Name: "Code"}}
		if p.AgentSessionID != "" {
			r.Reason = proto.ChatReasonModelConflict
		} else if p.AgentPID != 4712 {
			return proto.ChatModelsResult{}, proto.Errorf(proto.CodeInvalidParams, "missing home PID")
		}
		if !p.CurrentOnly {
			r.Models = []proto.ChatModelOption{{ID: "local/code", Efforts: []string{"custom"}}}
		}
		return r, nil
	}
	h.f.model = func(p proto.ChatModelParams) (proto.ChatModelResult, error) {
		writes <- p
		return proto.ChatModelResult{Sent: true}, nil
	}
	h.f.mu.Unlock()
	h.openCode(proto.StateIdle, "")
	h.a.do(view.Action{Kind: view.DoChatShow, Session: "one", On: true})
	pane := h.a.m.Chats["one"]
	pane.Draft = "my next message"
	h.a.do(view.Action{Kind: view.DoChatModels, Session: "one"})
	until(t, h.p.drain, func() bool { return pane.ModelMenuReady })
	h.a.do(view.Action{Kind: view.DoChatModelMenu, Session: "one"})
	until(t, h.p.drain, func() bool { return !pane.On })
	if p := <-writes; !p.NativeMenu || p.AgentPID != 4712 || p.Model != "" || p.Binding != binding || pane.Draft != "my next message" {
		t.Fatalf("menu %+v, draft %q", p, pane.Draft)
	}
	h.openCode(proto.StateIdle, openCodeChatSession)
	h.a.do(view.Action{Kind: view.DoChatShow, Session: "one", On: true})
	until(t, h.p.drain, func() bool { return pane.ModelConflict && len(h.f.subscribes()) == 1 })
	h.f.rows(t, proto.ChatRowsParams{SubscriptionID: h.subID(), Reset: true, File: openCodeChatSession, State: proto.StateIdle})
	until(t, h.p.drain, func() bool { return pane.Send == view.ChatModelConflict })
	h.a.do(view.Action{Kind: view.DoChatSend, Session: "one", Name: pane.Draft})
	if h.a.chats["one"].send.busy || pane.Draft != "my next message" || pane.ModelMenuReady {
		t.Fatalf("conflict on session: sending %v, draft %q, menu %v", pane.Sending, pane.Draft, pane.ModelMenuReady)
	}
}
