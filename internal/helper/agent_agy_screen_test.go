package helper

import (
	"encoding/json"
	"os"
	"path"
	"strings"
	"testing"

	"phroura/internal/proto"
)

type agyScreenFixture struct {
	Name                         string
	Cols, Rows, CursorX, CursorY int
	CursorVisible, EmptyComposer bool
	State, Waiting               string
	// Images is the count of attachments waiting above the composer and Draft
	// whether they keep a send back (ADR-0063); given for the screens that have them.
	Images *int
	Draft  *bool
}

func agyScreenFixtures(t *testing.T) []agyScreenFixture {
	t.Helper()
	data, err := os.ReadFile("testdata/agy/screens/screens.json")
	if err != nil {
		t.Fatal(err)
	}
	var fixtures []agyScreenFixture
	if err := json.Unmarshal(data, &fixtures); err != nil {
		t.Fatal(err)
	}
	return fixtures
}

func agyScreenRows(t *testing.T, f agyScreenFixture) []string {
	t.Helper()
	data, err := os.ReadFile(path.Join("testdata/agy/screens", f.Name+".ansi"))
	if err != nil {
		t.Fatal(err)
	}
	rows := chatReadyRows(string(data), f.Rows)
	if rows == nil {
		t.Fatal("fixture has wrong row count")
	}
	return rows
}

func agyPlainRows(rows []string) []string {
	plain := make([]string, len(rows))
	for i, row := range rows {
		plain[i] = plainStyledRow(row)
	}
	return plain
}

func TestAgyScreenFixtures(t *testing.T) {
	fixtures := agyScreenFixtures(t)
	if len(fixtures) != 57 {
		t.Fatalf("got %d fixtures, want 57", len(fixtures))
	}
	for _, f := range fixtures {
		t.Run(f.Name, func(t *testing.T) {
			rows := agyScreenRows(t, f)
			state, waiting := (agyAgent{}).ReadScreenState(agyPlainRows(rows), f.Cols, f.CursorX, f.CursorY, f.CursorVisible)
			if state != f.State || waiting != f.Waiting {
				t.Errorf("state/waiting = %q/%q, want %q/%q", state, waiting, f.State, f.Waiting)
			}
			// Visibility is deliberately guarded by the caller, as in chat.ready.
			empty := f.CursorVisible && (agyAgent{}).EmptyChatComposer(rows, f.Cols, f.CursorX, f.CursorY)
			if empty != f.EmptyComposer {
				t.Errorf("emptyComposer = %v, want %v", empty, f.EmptyComposer)
			}
			count, ok := (agyAgent{}).ChatImageChips(rows, f.Cols, f.CursorY)
			draft := (agyAgent{}).ChatDraft(rows, f.Cols, f.CursorY)
			if f.Images != nil && (!ok || count != *f.Images) {
				t.Errorf("attachments = %d, %v, want %d", count, ok, *f.Images)
			}
			if f.Draft != nil && draft != *f.Draft {
				t.Errorf("draft = %v, want %v", draft, *f.Draft)
			}
			// The screens from before attachments show none: nothing there keeps a send back.
			if f.Images == nil && empty && (draft || !ok || count != 0) {
				t.Errorf("attachments on an empty composer = %d, %v, draft %v", count, ok, draft)
			}
		})
	}
}

func TestAgyScreenRules(t *testing.T) {
	const cols = 80
	rule := strings.Repeat("─", cols)
	for _, tc := range []struct {
		name  string
		above []string
		want  string
	}{
		{"spinner", []string{"⣷  Running"}, proto.StateRunning},
		{"tip and queue", []string{"> history", "⣷  Running", "└ Tip: tip", "▸ queued", "▸ queued again"}, proto.StateRunning},
		{"blank stops", []string{"⣷  Running", ""}, proto.StateIdle},
		{"rule stops", []string{"⣷  Running", rule}, proto.StateIdle},
		{"column zero only", []string{" ⣷  Running"}, proto.StateIdle},
		{"two spaces", []string{"⣷ Running"}, proto.StateIdle},
		{"nonspace required", []string{"⣷   Running"}, proto.StateIdle},
		{"blank spinner", []string{"⣷  "}, proto.StateIdle},
		{"ten rows", append([]string{"⣷  Running"}, strings.Split(strings.Repeat("tip\n", 8)+"tip", "\n")...), proto.StateRunning},
		{"eleven rows", append([]string{"⣷  Running"}, strings.Split(strings.Repeat("tip\n", 9)+"tip", "\n")...), proto.StateIdle},
	} {
		t.Run(tc.name, func(t *testing.T) {
			rows := append(append([]string{}, tc.above...), rule, "> ", rule)
			state, waiting := (agyAgent{}).ReadScreenState(rows, cols, 2, len(tc.above)+1, true)
			if state != tc.want || waiting != "" {
				t.Fatalf("state/waiting = %q/%q, want %q/empty", state, waiting, tc.want)
			}
		})
	}
	for _, tc := range []struct {
		name, title, want  string
		visible, extraRule bool
	}{
		{"permission", "Requesting permission for: command", proto.AgentWaitingPermission, false, false},
		{"question", "Question 12/20: pick", proto.AgentWaitingQuestion, false, false},
		{"unknown", "Unknown dialog", "", false, false},
		{"not numbers", "Question N/M:", "", false, false},
		{"visible cursor", "Requesting permission for:", "", true, false},
		{"closed box", "Requesting permission for:", "", false, true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			rows := []string{rule, "", tc.title, ""}
			if tc.extraRule {
				rows = append(rows, rule)
			}
			state, waiting := (agyAgent{}).ReadScreenState(rows, cols, 2, 3, tc.visible)
			wantState := ""
			if tc.want != "" {
				wantState = proto.StateWaiting
			}
			if state != wantState || waiting != tc.want {
				t.Fatalf("got %q/%q, want %q/%q", state, waiting, wantState, tc.want)
			}
		})
	}
}

func TestAgyEmptyComposerRules(t *testing.T) {
	const cols = 80
	rule := strings.Repeat("─", cols)
	empty := "\x1b[32m>\x1b[39m \x1b[34mPlaceholder"
	for _, tc := range []struct {
		name, row string
		below     []string
		want      bool
	}{
		{"colored placeholder", empty, nil, true},
		{"bare marker", "\x1b[32m>", nil, true},
		{"bold marker", "\x1b[1;32m>\x1b[22m ", nil, false},
		{"reset bold", "\x1b[1;32m\x1b[22m> ", nil, true},
		{"default marker", "> ", nil, false},
		{"home draft", "\x1b[32m>\x1b[39m draft", nil, false},
		{"folded paste", "\x1b[32m>\x1b[39m [Pasted text #1 +25 lines]", nil, false},
		{"slash home no popup", "\x1b[32m> /help", nil, false},
		{"at home no popup", "\x1b[32m> @ref", nil, false},
		{"completion candidate", empty, []string{"> /help", "", "  ↑/↓ Navigate"}, false},
		{"navigation alone", empty, []string{"", "  ↑/↓ Navigate"}, false},
		{"background third rule", empty, []string{"  ● [16:12:36] task running", rule, "footer"}, true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			rows := append([]string{rule, tc.row, rule}, tc.below...)
			if got := (agyAgent{}).EmptyChatComposer(rows, cols, 2, 1); got != tc.want {
				t.Fatalf("emptyComposer = %v, want %v", got, tc.want)
			}
		})
	}
	// History's fixed 60-column rules are not an 80-column input box.
	rows := []string{strings.Repeat("─", 60), empty, strings.Repeat("─", 60)}
	if state, _ := (agyAgent{}).ReadScreenState(agyPlainRows(rows), cols, 2, 1, true); state != "" {
		t.Fatal("history became a state")
	}
	if (agyAgent{}).EmptyChatComposer(rows, cols, 2, 1) {
		t.Fatal("history became a composer")
	}
	// At width 60, history rules shrink to 57 cells.
	rows = []string{strings.Repeat("─", 57), empty, strings.Repeat("─", 57)}
	if (agyAgent{}).EmptyChatComposer(rows, 60, 2, 1) {
		t.Fatal("narrow history became a composer")
	}
}
