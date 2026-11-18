package e2e

import (
	"encoding/json"
	"os"
	"path"
	"slices"
	"strings"
	"testing"

	"phroura/internal/drive"
)

type openCodeE2EIdentity struct {
	SessionID     string `json:"sessionID"`
	TmuxSessionID string `json:"tmuxSessionID"`
	TUIPID        int    `json:"tuiPID"`
	ServerPID     int    `json:"serverPID"`
}

type openCodeE2EState struct {
	openCodeE2EIdentity
	BeginRecorded     bool     `json:"beginRecorded"`
	GapRecorded       bool     `json:"gapRecorded"`
	ResumeRecorded    bool     `json:"resumeRecorded"`
	EndRecorded       bool     `json:"endRecorded"`
	UserMessages      []string `json:"userMessages"`
	AssistantMessages []string `json:"assistantMessages"`
	PromptCount       int      `json:"promptCount"`
}

// TestOpenCodeHomeModelPicker uses the native TUI for OpenCode's home model
// menu and returns to the same Chat draft to select a custom variant.
func TestOpenCodeHomeModelPicker(t *testing.T) {
	control := os.Getenv("PHROURA_OPENCODE_E2E_CONTROL")
	if control == "" {
		t.Skip("set PHROURA_OPENCODE_E2E_CONTROL to the fixture on the dedicated host")
	}
	if !path.IsAbs(control) {
		t.Fatal("PHROURA_OPENCODE_E2E_CONTROL must be an absolute server path")
	}
	r := newRig(t)
	r.quietRight()
	s := r.srv
	w := r.connect(session)
	fixture := func(action string) string { return shellQuote(control) + " " + action + " " + shellQuote(session) }
	t.Cleanup(func() { s.must(fixture("stop")) })
	s.must(fixture("start-home") + " " + paneDir)

	picker := drive.ByLabel(tx.ChatModelPicker()).Role("button")
	model := func(want string) {
		t.Helper()
		w.WaitFor("active OpenCode model "+want, func(tree *drive.Tree) bool {
			nodes := tree.Find(picker)
			return len(nodes) == 1 && nodes[0].Description == want
		})
	}
	chat := drive.ByLabel(tx.ChatViewChat())
	openChat := func() {
		t.Helper()
		w.Shown("OpenCode home Chat", chat)
		w.Click(chat)
		w.showsNone(session)
	}
	openChat()
	draft := "Keep this OpenCode home draft"
	w.FocusOn("Chat composer", func(n drive.Node) bool { return n.Label == tx.ChatComposer() })
	if err := w.C.Type(draft); err != nil {
		t.Fatal(err)
	}
	w.Click(picker)
	native := drive.ByLabel(tx.ChatModelNativeMenu()).Role("button")
	w.Shown("native model menu action", native)
	model("Spike Model")
	w.Click(native)
	w.showsAll(session)
	s.until("native menu with both fixture models", func() bool {
		screen := s.screen(session)
		return strings.Contains(screen, "Spike Model") && strings.Contains(screen, "Second Model")
	})
	w.snap("opencode-home-model-menu")
	w.FocusOn("OpenCode native model picker", isTerm(session))
	if err := w.C.Type("Second Model"); err != nil {
		t.Fatal(err)
	}
	w.Key("Enter")
	// A model with variants can enter a second native picker. Select the
	// default there, leaving the custom variant to the Chat control below.
	s.until("selected native model or its variant picker", func() bool {
		screen := s.screen(session)
		return strings.Contains(screen, "Second Model") && !strings.Contains(screen, "Spike Model")
	})
	if strings.Contains(s.screen(session), "review-deep") {
		w.Key("Enter")
	}
	openChat()
	w.Click(picker)
	variant := drive.ByLabel("review-deep").Role("button")
	w.Shown("the chosen model's custom variant", variant)
	model("Second Model")
	w.Click(variant)
	model("Second Model · review-deep")
	if got := w.One(drive.ByLabel(tx.ChatComposer())).Value; got != draft {
		t.Fatalf("Chat draft after native menu and variant: %q", got)
	}
	w.snap("opencode-home-model-variant")
}

// TestOpenCodeChatReconnect switches the Windows window between the real
// OpenCode TUI and Chat during the same turn. The mock model waits at known
// response chunks so the relay drops and restores SSH before the turn ends.
func TestOpenCodeChatReconnect(t *testing.T) {
	control := os.Getenv("PHROURA_OPENCODE_E2E_CONTROL")
	if control == "" {
		t.Skip("no OpenCode fixture: set PHROURA_OPENCODE_E2E_CONTROL to its absolute path on the test host")
	}
	if !path.IsAbs(control) {
		t.Fatal("PHROURA_OPENCODE_E2E_CONTROL must name an absolute path on the test host")
	}
	r := newRig(t)
	r.quietRight()
	relay := r.throughRelay()
	srv := r.srv
	fixture := func(action string) string {
		return shellQuote(control) + " " + action + " " + shellQuote(session)
	}
	decode := func(out string, result any) {
		t.Helper()
		if err := json.Unmarshal([]byte(out), result); err != nil {
			t.Fatalf("reading the OpenCode fixture response: %v", err)
		}
	}
	inspect := func() openCodeE2EState {
		var state openCodeE2EState
		decode(srv.must(fixture("inspect")), &state)
		return state
	}
	release := func(stage string) {
		srv.must(fixture("release") + " " + shellQuote(stage))
	}

	t.Cleanup(func() {
		if out, code, err := srv.run(fixture("stop")); err != nil || code != 0 {
			t.Errorf("stopping the isolated OpenCode fixture: status %d, %v, %s", code, err, out)
		}
	})
	w := r.connect(session)
	var identity openCodeE2EIdentity
	decode(srv.must(fixture("start")+" "+paneDir), &identity)
	if !strings.HasPrefix(identity.SessionID, "ses_") || !strings.HasPrefix(identity.TmuxSessionID, "$") ||
		identity.TUIPID <= 0 || identity.ServerPID <= 0 {
		t.Fatalf("invalid OpenCode fixture identity: %+v", identity)
	}
	assertIdentity := func(state openCodeE2EState) {
		t.Helper()
		if state.openCodeE2EIdentity != identity {
			t.Fatalf("OpenCode or tmux identity changed: got %+v, want %+v", state.openCodeE2EIdentity, identity)
		}
	}

	const (
		tuiPrompt  = "SPIKE_TUI_PROMPT"
		tuiAnswer  = "TUI_OUTPUT_BEGIN TUI_OUTPUT_GAP TUI_OUTPUT_END"
		httpPrompt = "SPIKE_HTTP_PROMPT"
		httpBegin  = "HTTP_OUTPUT_BEGIN"
		httpGap    = "HTTP_OUTPUT_GAP"
		httpResume = "HTTP_OUTPUT_RESUMED"
		httpEnd    = "HTTP_OUTPUT_END"
		httpAnswer = httpBegin + " " + httpGap + " " + httpResume + " " + httpEnd
	)
	screenHas := func(text string) bool {
		return strings.Contains(srv.screen(session), text)
	}
	treeHas := func(tree *drive.Tree, text string) bool {
		return slices.ContainsFunc(tree.Nodes, func(node drive.Node) bool {
			return node.Role == "text" && strings.Contains(node.Label, text)
		})
	}
	waitChatText := func(text string) {
		t.Helper()
		w.WaitFor("Chat text "+text, func(tree *drive.Tree) bool { return treeHas(tree, text) })
	}
	chat := drive.ByLabel(tx.ChatViewChat())
	terminal := drive.ByLabel(tx.ChatViewTerminal())
	generation := drive.ByLabel(tx.ChatInterrupt()).Role("button")

	w.FocusOn("the real OpenCode TUI", isTerm(session))
	if err := w.C.Type(tuiPrompt); err != nil {
		t.Fatal(err)
	}
	srv.until("the TUI's typed prompt", func() bool { return screenHas(tuiPrompt) })
	w.Key("Enter")
	srv.until("the native session's first reply", func() bool {
		state := inspect()
		assertIdentity(state)
		return slices.Contains(state.AssistantMessages, tuiAnswer)
	})
	w.Shown("the OpenCode Chat choice", chat)
	w.showsAll(session)
	w.Click(chat)
	w.showsNone(session)
	waitChatText(tuiAnswer)

	composer := drive.ByLabel(tx.ChatComposer())
	send := drive.ByLabel(tx.ChatSend()).Role("button")
	w.FocusOn("the Chat composer", func(node drive.Node) bool { return node.Label == tx.ChatComposer() })
	if err := w.C.Type(httpPrompt); err != nil {
		t.Fatal(err)
	}
	w.WaitFor("the typed Chat prompt and enabled Send", func(tree *drive.Tree) bool {
		boxes, buttons := tree.Find(composer), tree.Find(send)
		return len(boxes) == 1 && boxes[0].Value == httpPrompt && len(buttons) == 1 && !buttons[0].Has("disabled")
	})
	w.Click(send)
	waitChatText(httpBegin)
	w.Shown("the generation in progress", generation)
	if state := inspect(); !state.BeginRecorded || state.GapRecorded || state.EndRecorded {
		t.Fatalf("mock model didn't stop at the first reply chunk: %+v", state)
	}
	w.snap("opencode-chat-1-live")

	w.Click(terminal)
	w.showsAll(session)
	srv.until("the Chat prompt and live reply in the real TUI", func() bool {
		screen := srv.screen(session)
		return strings.Contains(screen, httpPrompt) && strings.Contains(screen, httpBegin)
	})
	assertIdentity(inspect())
	w.snap("opencode-chat-2-terminal")
	w.Click(chat)
	w.showsNone(session)
	waitChatText(httpBegin)
	w.Shown("the same generation after switching to Chat", generation)

	mark := w.App.Mark()
	relay.cut()
	w.reconnecting()
	offline := drive.ByLabel(tx.TerminalOffline())
	w.Shown("the Chat's offline banner", offline)
	waitChatText(tuiAnswer)
	release("gap")
	srv.until("the same OpenCode generation to advance while Windows is offline", func() bool {
		state := inspect()
		assertIdentity(state)
		if state.ResumeRecorded || state.EndRecorded {
			t.Fatalf("the HTTP turn finished before reconnect: %+v", state)
		}
		return state.GapRecorded && screenHas(httpGap)
	})
	w.WaitFor("the offline Chat to retain history without the new delta", func(tree *drive.Tree) bool {
		return len(tree.Find(offline)) != 0 && treeHas(tree, tuiAnswer) && !treeHas(tree, httpGap)
	})
	w.snap("opencode-chat-3-offline")

	relay.restore()
	w.WaitLog(mark, "connection state connected")
	w.connected()
	w.Gone("the Chat's offline banner", offline)
	w.showsNone(session)
	w.Shown("the still-running generation after the Chat resubscribes", generation)
	assertIdentity(inspect())
	release("resume")
	waitChatText(httpResume)
	if state := inspect(); !state.ResumeRecorded || state.EndRecorded {
		t.Fatalf("the Chat did not resume partway through generation: %+v", state)
	}
	w.snap("opencode-chat-4-resumed")

	release("end")
	waitChatText(httpAnswer)
	w.Gone("the completed generation's interrupt", generation)
	final := inspect()
	assertIdentity(final)
	if !final.EndRecorded || final.PromptCount != 2 ||
		!slices.Equal(final.UserMessages, []string{tuiPrompt, httpPrompt}) ||
		!slices.Equal(final.AssistantMessages, []string{tuiAnswer, httpAnswer}) {
		t.Fatalf("unexpected native OpenCode history: %+v", final)
	}
	tree, err := w.C.Tree()
	if err != nil {
		t.Fatal(err)
	}
	for _, text := range []string{tuiPrompt, tuiAnswer, httpPrompt, httpAnswer} {
		count := 0
		for _, node := range tree.Nodes {
			if node.Role == "text" {
				count += strings.Count(node.Label, text)
			}
		}
		if count != 1 {
			t.Errorf("Chat shows %q %d times, want one", text, count)
		}
	}
	srv.until("one tmux client after reconnect", func() bool { return srv.clients(session) == 1 })
	w.snap("opencode-chat-5-completed")
	w.Click(terminal)
	w.showsAll(session)
	srv.until("the completed reply in the same TUI", func() bool { return screenHas(httpEnd) })
	assertIdentity(inspect())
	t.Logf("same OpenCode session %s, tmux session %s, TUI PID %d, server PID %d", identity.SessionID, identity.TmuxSessionID, identity.TUIPID, identity.ServerPID)
}
