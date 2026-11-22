package view

import (
	"image/png"
	"os"
	"path/filepath"
	"testing"

	"github.com/egoist/mygo/ui"

	"phroura/internal/proto"
	"phroura/internal/ui/locales"
	"phroura/internal/ui/widget"
)

// As the agent runs and its process takes the submit chord, text in the box goes into
// its TUI's queue, and an empty box interrupts; the queue shows over the box with the
// TUI's own send-now and withdraw (ADR-0098).
func TestChatSteerAndQueue(t *testing.T) {
	tx := locales.In("en")
	tt, m, actions := chatRun(t, func(m *Model) {
		chatIdle(m)
		session := &m.Groups[0].Sessions[0]
		session.Icon = AgentInfoOf(proto.AgentCodex).Icon
		session.Title = "Check the build and tests"
		session.Status = "Codex"
		session.State = widget.SessionRunning
		p := m.Chats[m.Shown]
		p.Agent = proto.AgentCodex
		p.Send = ChatSendRunning
		p.Steer = proto.SteerReady
		p.Reset([]proto.ChatRow{
			{Offset: 10, Kind: proto.ChatKindUser, Text: "Run the integration tests."},
			{Offset: 20, Kind: proto.ChatKindToolUse, Tool: "exec_command", Title: "go test ./...", ToolID: "c1"},
		})
	})
	p := m.Chats[m.Shown]
	if _, ok := tt.Find(tx.ChatInterrupt()); !ok {
		t.Fatalf("an empty box offers no interrupt: %q", tt.Texts())
	}
	p.Draft = "skip the slow tests"
	tt.Frame()
	tt.Advance(chatPromptArm)
	tt.Frame()
	if _, ok := tt.Find(tx.ChatInterrupt()); ok {
		t.Fatal("text in the box still offers the interrupt")
	}
	tt.Key(0, ui.KeyEnter)
	tt.Frame()
	if got := chatActed(actions, DoChatSend); len(got) != 1 || got[0].Name != "skip the slow tests" || got[0].On {
		t.Fatalf("steer: %+v", got)
	}
	if err := tt.Click(tx.ChatSendAfterTurn()); err != nil {
		t.Fatal(err)
	}
	tt.Frame()
	if got := chatActed(actions, DoChatSend); len(got) != 2 || !got[1].On {
		t.Fatalf("after this turn: %+v", got)
	}

	p.Draft = ""
	p.Queue = proto.ChatQueue{Items: []proto.ChatQueueItem{
		{Text: "Don't touch the fixtures", When: proto.ChatRunningStep},
		{Text: "Then update the CHANGELOG\nand bump the version", When: proto.ChatRunningTurn, Withdrawable: true},
	}}
	tt.Frame()
	tt.Advance(chatPromptArm)
	tt.Frame()
	for _, want := range []string{tx.ChatQueueTitle(2), "Don't touch the fixtures", tx.ChatQueueStep(), tx.ChatQueueTurn()} {
		if !tt.HasText(want) {
			t.Errorf("no %q in %q", want, tt.Texts())
		}
	}
	if _, ok := tt.Find(tx.ChatQueueSendNow()); ok {
		t.Error("Codex offers send-now with a follow-up queued")
	}
	if _, ok := tt.Find(tx.ChatInterruptFollowUps()); !ok {
		t.Errorf("the interrupt doesn't say what becomes of the follow-up: %q", tt.Texts())
	}
	if err := tt.Click(tx.ChatQueueWithdraw()); err != nil {
		t.Fatal(err)
	}
	tt.Frame()
	if got := chatActed(actions, DoChatWithdraw); len(got) != 1 || got[0].Session != m.Shown {
		t.Fatalf("withdraw: %+v", got)
	}
	if dir := os.Getenv("PHROURA_STEER_SHOTS"); dir != "" {
		chatSteerShot(t, tt, filepath.Join(dir, "codex-queue.png"))
	}

	// Claude: all of its queue goes at the next step, sent now or withdrawn whole.
	p.Agent = proto.AgentClaude
	m.Groups[0].Sessions[0].Icon = AgentInfoOf(proto.AgentClaude).Icon
	p.Queue = proto.ChatQueue{SendNow: true, Items: []proto.ChatQueueItem{
		{Text: "Also check the Windows build", When: proto.ChatRunningStep, Withdrawable: true},
		{Text: "a", When: proto.ChatRunningStep, Withdrawable: true},
		{Text: "b", When: proto.ChatRunningStep, Withdrawable: true},
		{Text: "c", When: proto.ChatRunningStep, Withdrawable: true},
	}}
	tt.Frame()
	if tt.HasText(tx.ChatQueueStep()) || !tt.HasText(tx.ChatQueueMore(1)) {
		t.Errorf("Claude's queue: %q", tt.Texts())
	}
	if err := tt.Click(tx.ChatQueueSendNow()); err != nil {
		t.Fatal(err)
	}
	tt.Frame()
	if got := chatActed(actions, DoChatSendNow); len(got) != 1 {
		t.Fatalf("send now: %+v", got)
	}
	if _, ok := tt.Find(tx.ChatInterruptQueued()); !ok {
		t.Errorf("the interrupt doesn't say that the queue goes: %q", tt.Texts())
	}
	if dir := os.Getenv("PHROURA_STEER_SHOTS"); dir != "" {
		chatSteerShot(t, tt, filepath.Join(dir, "claude-queue.png"))
	}

	// Without the chord, text waits for the turn's end and the line says how to turn it on.
	p.Queue = proto.ChatQueue{Items: []proto.ChatQueueItem{}}
	p.Steer = proto.SteerSetup
	p.Draft = "one more thing"
	tt.Frame()
	if !tt.HasText(tx.ChatSteerSetup()) {
		t.Errorf("no %q in %q", tx.ChatSteerSetup(), tt.Texts())
	}
	if _, ok := tt.Find(tx.ChatSteerSetupOpen()); !ok {
		t.Error("no way to the settings")
	}
	tt.Key(0, ui.KeyEnter)
	tt.Frame()
	if got := chatActed(actions, DoChatSend); len(got) != 2 {
		t.Fatalf("sent without the chord: %+v", got)
	}
	if dir := os.Getenv("PHROURA_STEER_SHOTS"); dir != "" {
		chatSteerShot(t, tt, filepath.Join(dir, "claude-setup.png"))
	}
}

func chatSteerShot(t *testing.T, tt *ui.Tester, name string) {
	t.Helper()
	f, err := os.Create(name)
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	if err := png.Encode(f, tt.Image()); err != nil {
		t.Fatal(err)
	}
}

func TestChatQueueUnknownShowsTerminalMessage(t *testing.T) {
	tx := locales.In("en")
	tt, _, _ := chatRun(t, func(m *Model) {
		chatIdle(m)
		m.Chats[m.Shown].Send = ChatQueueUnknown
	})
	if !tt.HasText(tx.ChatQueueUnknown()) {
		t.Fatalf("withdrawal status missing from %q", tt.Texts())
	}
	if dir := os.Getenv("PHROURA_STEER_SHOTS"); dir != "" {
		chatSteerShot(t, tt, filepath.Join(dir, "withdraw-unknown.png"))
	}
}
