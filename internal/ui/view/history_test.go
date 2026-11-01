package view

import (
	"fmt"
	"testing"

	"glaterm/internal/ui/icons"
	"glaterm/internal/ui/locales"
)

// TestHistoryRows checks a project's history (§9.13): it opens listing its
// conversations and asks for them again, and closes; a row's Resume shows
// over its day while the pointer is on it, and the row or the button
// resumes the conversation once; without tmux nothing resumes; past
// maxHistoryRows the rest are counted.
func TestHistoryRows(t *testing.T) {
	tx := locales.In("en")
	var got []Action
	tt, m := formsModel(t, &got)
	const title = "Empty state for search results"
	if tt.HasText(title) {
		t.Fatal("a closed history lists its conversations")
	}
	if err := tt.Click(tx.SidebarHistory(3)); err != nil {
		t.Fatal(err)
	}
	tt.Frame()
	if len(got) != 1 || got[0] != (Action{Kind: DoHistory, Project: "atlas-web", Dir: "/home/dev/atlas-web"}) {
		t.Fatalf("opening the history sent %v", got)
	}
	if !tt.HasText(title) || !tt.HasText(tx.SidebarHistoryUntitled()) {
		t.Fatalf("the open history shows %q", tt.Texts())
	}

	// The pointer on the row; the button at the row's end.
	row, ok := tt.Find(tx.SidebarHistoryResume(title))
	if !ok {
		t.Fatal("no row labeled for resuming")
	}
	y := row.Y + row.H/2
	tt.Move(row.X+row.W/2, y)
	tt.Frame()
	tt.ClickAt(row.X+row.W-12, y)
	tt.Frame()
	want := Action{Kind: DoResume, Project: "atlas-web", Dir: "/home/dev/atlas-web", Agent: AgentClaude,
		ID: "3f1c9a2e-0b7d-4c55-9e21-6a8f0d4b7c11"}
	if len(got) != 2 || got[1] != want {
		t.Fatalf("Resume sent %v, want one %v", got[1:], want)
	}
	if err := tt.Click(tx.SidebarHistoryResume(tx.SidebarHistoryUntitled())); err != nil {
		t.Fatal(err)
	}
	tt.Frame()
	if len(got) != 3 || got[2].Kind != DoResume || got[2].ID != "b9a07c3d-5e6f-4a12-8d34-1f2e3d4c5b6a" {
		t.Fatalf("the row sent %v", got[2:])
	}

	m.NoTmux = true
	tt.Frame()
	if err := tt.Click(tx.SidebarHistoryResume(title)); err != nil {
		t.Fatal(err)
	}
	tt.Frame()
	if len(got) != 3 {
		t.Fatalf("resumed without tmux: %v", got[3:])
	}
	// The line saying there is no tmux goes, and the rows move up.
	m.NoTmux = false
	tt.Frame()

	if err := tt.Click(tx.SidebarHistory(3)); err != nil {
		t.Fatal(err)
	}
	tt.Frame()
	if tt.HasText(title) || len(got) != 3 {
		t.Fatalf("closing the history: texts %q, actions %v", tt.Texts(), got[3:])
	}

	many := make([]Conversation, maxHistoryRows+5)
	for i := range many {
		many[i] = Conversation{Agent: AgentCodex, Mark: icons.OpenAI, ID: fmt.Sprintf("x-%d", i), Title: fmt.Sprintf("round %d", i)}
	}
	m.Groups[1].History = many
	tt.Frame()
	if err := tt.Click(tx.SidebarHistory(len(many))); err != nil {
		t.Fatal(err)
	}
	tt.Frame()
	if !tt.HasText(tx.SidebarHistoryMore(5)) || !tt.HasText("round 19") || tt.HasText("round 20") {
		t.Errorf("a long history shows %q", tt.Texts())
	}
}
