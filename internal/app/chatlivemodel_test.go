package app

import (
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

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

// ADR-0080: a home screen whose plugin can change the model lists the whole
// catalog and goes without the native menu; a conflict can adopt the TUI's
// selection, and nothing else.
func TestOpenCodeHomeCatalogAndAdoption(t *testing.T) {
	h := chatApp(t)
	binding := strings.Repeat("b", 64)
	writes := make(chan proto.ChatModelParams, 4)
	var conflict, restaged atomic.Bool
	written := func() proto.ChatModelParams {
		t.Helper()
		select {
		case p := <-writes:
			return p
		case <-time.After(5 * time.Second):
			t.Fatal("no chat.model went")
			return proto.ChatModelParams{}
		}
	}
	h.f.mu.Lock()
	h.f.models = func(p proto.ChatModelsParams) (proto.ChatModelsResult, error) {
		r := proto.ChatModelsResult{Models: []proto.ChatModelOption{}, Binding: binding,
			Current: &proto.ChatModelSelection{ID: "local/deep", Name: "Deep", Effort: "fast"}}
		if p.AgentSessionID != "" && conflict.Load() {
			r.Reason = proto.ChatReasonModelConflict
			// Staged again in the TUI, as the light poll tells.
			if p.CurrentOnly && restaged.Load() {
				r.Current.Effort, r.Binding = "slow", strings.Repeat("c", 64)
			}
		}
		if !p.CurrentOnly && r.Reason == "" {
			r.Models = []proto.ChatModelOption{{ID: "local/smart", Efforts: []string{}}, {ID: "local/deep", Efforts: []string{"fast"}}}
		}
		return r, nil
	}
	h.f.model = func(p proto.ChatModelParams) (proto.ChatModelResult, error) {
		writes <- p
		conflict.Store(false)
		return proto.ChatModelResult{Sent: true, Current: &proto.ChatModelSelection{ID: p.Model, Effort: p.Effort}}, nil
	}
	h.f.mu.Unlock()
	h.openCode(proto.StateIdle, "")
	h.a.do(view.Action{Kind: view.DoChatShow, Session: "one", On: true})
	pane := h.a.m.Chats["one"]
	h.a.do(view.Action{Kind: view.DoChatModels, Session: "one"})
	until(t, h.p.drain, func() bool { return len(pane.ModelOptions) == 2 })
	if pane.ModelMenuReady {
		t.Fatal("native menu offered with a home catalog the plugin can switch")
	}
	h.a.do(view.Action{Kind: view.DoChatModelChoose, Session: "one", ID: "local/smart"})
	if p := written(); p.NativeMenu || p.AgentPID != 4712 || p.Model != "local/smart" || p.Effort != "" || p.Binding != binding {
		t.Fatalf("home switch %+v", p)
	}
	until(t, h.p.drain, func() bool { return pane.AgentModel.ID == "local/smart" && !h.a.chats["one"].send.busy })

	conflict.Store(true)
	h.openCode(proto.StateIdle, openCodeChatSession)
	h.a.do(view.Action{Kind: view.DoChatShow, Session: "one", On: true})
	until(t, h.p.drain, func() bool { return len(h.f.subscribes()) == 1 })
	h.f.rows(t, proto.ChatRowsParams{SubscriptionID: h.subID(), Reset: true, File: openCodeChatSession, State: proto.StateIdle})
	h.a.do(view.Action{Kind: view.DoChatModels, Session: "one"})
	until(t, h.p.drain, func() bool {
		return pane.ModelConflict && !pane.ModelsLoading && pane.AgentModel.ID == "local/deep" && pane.Send == view.ChatModelConflict
	})
	// Only the TUI's own selection can go while the two disagree.
	h.a.do(view.Action{Kind: view.DoChatModelChoose, Session: "one", ID: "local/smart"})
	h.p.drain()
	select {
	case p := <-writes:
		t.Fatalf("conflict sent another model: %+v", p)
	default:
	}
	// The user stages another variant meanwhile: adopting what the row now
	// shows sends the binding read with it.
	poll := func() {
		t.Helper()
		for _, timer := range *h.timers {
			if !timer.stopped && timer.d == chatModelPoll {
				timer.stopped = true
				timer.fn()
				return
			}
		}
		t.Fatal("no model poll pending")
	}
	restaged.Store(true)
	poll()
	until(t, h.p.drain, func() bool { return pane.AgentModel.Effort == "slow" })
	h.a.do(view.Action{Kind: view.DoChatModelChoose, Session: "one", ID: "local/deep", Name: "slow"})
	if p := written(); p.AgentSessionID != openCodeChatSession || p.AgentPID != 0 || p.Model != "local/deep" || p.Effort != "slow" || p.Binding != strings.Repeat("c", 64) {
		t.Fatalf("adoption %+v", p)
	}
	until(t, h.p.drain, func() bool { return !pane.ModelConflict && pane.Send == view.ChatSendReady })

	// A disagreement that goes away by itself gives the catalog its binding back.
	h.a.do(view.Action{Kind: view.DoChatModels, Session: "one"})
	until(t, h.p.drain, func() bool { return len(pane.ModelOptions) == 2 && !pane.ModelsLoading })
	conflict.Store(true)
	poll()
	until(t, h.p.drain, func() bool { return pane.ModelConflict && pane.AgentModel.Effort == "slow" })
	conflict.Store(false)
	poll()
	until(t, h.p.drain, func() bool { return !pane.ModelConflict && pane.Send == view.ChatSendReady })
	h.a.do(view.Action{Kind: view.DoChatModelChoose, Session: "one", ID: "local/smart"})
	if p := written(); p.Model != "local/smart" || p.Binding != binding {
		t.Fatalf("after the disagreement %+v", p)
	}
}

// A light read that does not name the model keeps the name told before, in
// another session of the same agent too.
func TestLiveModelNameOutlivesTheRead(t *testing.T) {
	a := &App{}
	one := &chatState{agent: proto.AgentOpenCode, pane: &view.ChatPane{}}
	a.applyLiveSelection(one, &proto.ChatModelSelection{ID: "openai/gpt-6.2-sol", Name: "GPT-6.2 Sol", Effort: "high"})
	two := &chatState{agent: proto.AgentOpenCode, pane: &view.ChatPane{}}
	a.applyLiveSelection(two, &proto.ChatModelSelection{ID: "openai/gpt-6.2-sol"})
	if got := two.pane.AgentModel; got.Name != "GPT-6.2 Sol" || got.Effort != "" {
		t.Fatalf("another session %+v", got)
	}
	pi := &chatState{agent: proto.AgentPi, pane: &view.ChatPane{}}
	a.applyLiveSelection(pi, &proto.ChatModelSelection{ID: "openai/gpt-6.2-sol"})
	if got := pi.pane.AgentModel.Name; got != "" {
		t.Fatalf("another agent took the name %q", got)
	}
	a.applyLiveSelection(two, &proto.ChatModelSelection{ID: "openai/gpt-6.2-sol", Name: "Sol"})
	a.applyLiveSelection(one, &proto.ChatModelSelection{ID: "openai/gpt-6.2-sol"})
	if got := one.pane.AgentModel.Name; got != "Sol" {
		t.Fatalf("the newer name went %q", got)
	}
}

// TestLiveWindowFromStatusLine: agy's picker reads a selection with no window;
// the one its status line told (agent.model, ADR-0090 §4) stays as the selection
// is read again, changes, or goes unread, and only agents whose status line
// tells it take one this way.
func TestLiveWindowFromStatusLine(t *testing.T) {
	a := &App{}
	cs := &chatState{agent: proto.AgentAgy, pane: &view.ChatPane{Available: true}}
	cs.live = &proto.ChatModel{Window: 1048576}
	a.applyLiveSelection(cs, &proto.ChatModelSelection{ID: "gemini-4-neon", Effort: "xhigh"})
	if got := cs.pane.AgentModel; got.ID != "gemini-4-neon" || got.Window != 1048576 {
		t.Fatalf("selection %+v", got)
	}
	a.applyLiveSelection(cs, &proto.ChatModelSelection{ID: "claude-sonnet-5-5", Effort: "high"})
	if got := cs.pane.AgentModel.Window; got != 1048576 {
		t.Fatalf("window %d after another selection, before the status line tells", got)
	}
	cs.live = &proto.ChatModel{Window: 1000000}
	cs.liveWindowTake()
	if got := cs.pane.AgentModel; got.ID != "claude-sonnet-5-5" || got.Window != 1000000 {
		t.Fatalf("after the status line %+v", got)
	}
	a.applyLiveSelection(cs, nil)
	if got := cs.pane.AgentModel; got.ID != "" || got.Window != 1000000 {
		t.Fatalf("unread selection %+v", got)
	}
	// Another watch (its record bound) forgets what the picker read, not the window.
	cs.modelWatch = &chatModelWatch{}
	cs.stopModelWatch()
	if got := cs.pane.AgentModel; got.Window != 1000000 {
		t.Fatalf("window %d after the watch stopped", got.Window)
	}
	open := &chatState{agent: proto.AgentOpenCode, pane: &view.ChatPane{Available: true}, live: &proto.ChatModel{Window: 1000}}
	a.applyLiveSelection(open, &proto.ChatModelSelection{ID: "local/deep"})
	if got := open.pane.AgentModel.Window; got != 0 {
		t.Fatalf("an agent whose status line tells no window took %d", got)
	}
}

// TestAgyPickerBeforeRecordRolesAndMode: agy's picker reads its process before the first
// message (protocol §6.16), shows the TUI's mode, and sends the Orchestrator's two roles
// together, only ones among its candidates; a plain model goes with no level, and agy's
// own level for it counts as taken (§6.23, ADR-0090).
func TestAgyPickerBeforeRecordRolesAndMode(t *testing.T) {
	h := chatApp(t)
	binding := strings.Repeat("c", 64)
	neon := proto.ChatModelOption{ID: "gemini-4-neon", Name: "Gemini 4 Neon", Efforts: []string{"low", "high", "xhigh"}}
	hydrogen := proto.ChatModelOption{ID: "gemini-4-hydrogen", Name: "Gemini 4 Hydrogen", Efforts: []string{"low", "xhigh"}}
	orch := proto.ChatModelOption{ID: proto.ChatModelOrchestrator, Name: "Orchestrator", Efforts: []string{}}
	role := func(o proto.ChatModelOption, effort string) *proto.ChatModelRole {
		return &proto.ChatModelRole{ID: o.ID, Name: o.Name, Effort: effort}
	}
	var mu sync.Mutex
	current := proto.ChatModelSelection{ID: proto.ChatModelOrchestrator, Name: "Orchestrator", Planner: role(neon, "xhigh"), Executor: role(hydrogen, "xhigh")}
	writes := make(chan proto.ChatModelParams, 4)
	h.f.mu.Lock()
	h.f.models = func(p proto.ChatModelsParams) (proto.ChatModelsResult, error) {
		if p.Agent != proto.AgentAgy || p.AgentPID != 4712 || p.TranscriptPath != "" || p.AgentSessionID != "" {
			return proto.ChatModelsResult{}, proto.Errorf(proto.CodeInvalidParams, "unexpected target")
		}
		mu.Lock()
		value := current
		mu.Unlock()
		r := proto.ChatModelsResult{Models: []proto.ChatModelOption{}, Current: &value, Binding: binding, Mode: "plan"}
		if !p.CurrentOnly {
			r.Models = []proto.ChatModelOption{neon, orch, hydrogen}
			r.Orchestrator = &proto.ChatModelRoleOptions{Planners: []proto.ChatModelOption{neon}, Executors: []proto.ChatModelOption{hydrogen, neon}}
		}
		return r, nil
	}
	h.f.model = func(p proto.ChatModelParams) (proto.ChatModelResult, error) {
		writes <- p
		mu.Lock()
		defer mu.Unlock()
		if p.Model == proto.ChatModelOrchestrator {
			current.Planner, current.Executor = role(neon, p.Planner.Effort), role(neon, p.Executor.Effort)
		} else {
			current = proto.ChatModelSelection{ID: neon.ID, Name: neon.Name, Effort: "high"}
		}
		value := current
		return proto.ChatModelResult{Sent: true, Current: &value}, nil
	}
	h.f.mu.Unlock()
	h.agy(agySelf(4712, proto.StateIdle, ""))
	h.a.do(view.Action{Kind: view.DoChatShow, Session: "one", On: true})
	pane := h.a.m.Chats["one"]
	until(t, h.p.drain, func() bool { return pane.AgentModel.ID == proto.ChatModelOrchestrator && pane.Mode == "plan" })
	if pane.AgentModel.Planner.Name != "Gemini 4 Neon" || pane.AgentModel.Executor.Effort != "xhigh" || pane.ModelRoles != nil {
		t.Fatalf("model %+v, roles %+v", pane.AgentModel, pane.ModelRoles)
	}
	h.a.do(view.Action{Kind: view.DoChatModels, Session: "one"})
	until(t, h.p.drain, func() bool { return pane.ModelRoles != nil && !pane.ModelsLoading })
	choose := func(id, effort string, roles *[2]proto.ChatModelRole) {
		h.a.do(view.Action{Kind: view.DoChatModelChoose, Session: "one", ID: id, Name: effort, Roles: roles})
		h.p.drain()
	}
	choose(proto.ChatModelOrchestrator, "", nil)                                                                      // no roles
	choose(proto.ChatModelOrchestrator, "", &[2]proto.ChatModelRole{{ID: hydrogen.ID, Effort: "low"}, {ID: neon.ID}}) // not a planner
	choose(proto.ChatModelOrchestrator, "", &[2]proto.ChatModelRole{{ID: neon.ID, Effort: "max"}, {ID: neon.ID}})     // no such level
	choose(proto.ChatModelOrchestrator, "", &[2]proto.ChatModelRole{{ID: neon.ID, Effort: "xhigh"}, {ID: hydrogen.ID, Effort: "xhigh"}})
	choose(neon.ID, "", &[2]proto.ChatModelRole{{ID: neon.ID, Effort: "low"}, {ID: neon.ID, Effort: "low"}}) // roles on a plain model
	if len(writes) != 0 || pane.Sending {
		t.Fatalf("%d writes, sending %v", len(writes), pane.Sending)
	}
	choose(proto.ChatModelOrchestrator, "", &[2]proto.ChatModelRole{{ID: neon.ID, Effort: "low"}, {ID: neon.ID, Effort: "high"}})
	until(t, h.p.drain, func() bool { return len(writes) == 1 && !pane.Sending })
	p := <-writes
	if p.AgentPID != 4712 || p.TranscriptPath != "" || p.Binding != binding || p.Model != proto.ChatModelOrchestrator || p.Effort != "" ||
		p.Planner == nil || *p.Planner != (proto.ChatModelRole{ID: neon.ID, Effort: "low"}) || p.Executor == nil || *p.Executor != (proto.ChatModelRole{ID: neon.ID, Effort: "high"}) {
		t.Fatalf("applied %+v", p)
	}
	if pane.Send == view.ChatSendSwitchLost || pane.AgentModel.Executor.ID != neon.ID || pane.AgentModel.Planner.Effort != "low" {
		t.Fatalf("send %v, model %+v", pane.Send, pane.AgentModel)
	}
	// A write ends its catalog's binding: the picker opens again for the next.
	h.a.do(view.Action{Kind: view.DoChatModels, Session: "one"})
	until(t, h.p.drain, func() bool { return h.a.chats["one"].modelWatch.binding != "" && !pane.ModelsLoading })
	choose(neon.ID, "", nil)
	until(t, h.p.drain, func() bool { return len(writes) == 1 && !pane.Sending })
	if p := <-writes; p.Model != neon.ID || p.Effort != "" || p.Planner != nil || p.Executor != nil {
		t.Fatalf("applied %+v", p)
	}
	if pane.Send == view.ChatSendSwitchLost || pane.AgentModel.ID != neon.ID || pane.AgentModel.Effort != "high" {
		t.Fatalf("send %v, model %+v", pane.Send, pane.AgentModel)
	}
}
