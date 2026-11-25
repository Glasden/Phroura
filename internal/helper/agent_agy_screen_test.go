package helper

import (
	"encoding/json"
	"os"
	"path"
	"slices"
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

func agySubagentScreen(t *testing.T, name string) chatReadyPane {
	t.Helper()
	data, err := os.ReadFile(path.Join("testdata/agy/screens", name+".txt"))
	if err != nil {
		t.Fatal(err)
	}
	rows := chatReadyRows(string(data), 50)
	y := slices.Index(rows, ">")
	if y < 1 {
		t.Fatal("fixture has no composer")
	}
	return chatReadyPane{rows: rows, cols: 160, cursorX: 2, cursorY: y, cursorVisible: true}
}

func agyWithSubagentActivity(pane chatReadyPane, activity ...string) chatReadyPane {
	// The captured notice has six lines immediately above the upper composer rule.
	pane.rows = slices.Insert(slices.Clone(pane.rows), pane.cursorY-7, activity...)
	pane.cursorY += len(activity)
	return pane
}

func TestAgyScreenSubagentApproval(t *testing.T) {
	agent := agyAgent{}
	blocked := proto.PaneBlocked{Type: "self", Role: "Writer2", Tool: "Bash", Detail: "mkdir -p notes && echo hello > notes/hello.txt"}
	worker := proto.PaneBlocked{Type: "worker", Role: "Swarm Worker (adddoc)", Tool: "Write File"}
	truncated := strings.Repeat("x", 148) + "…"
	fallback := blocked
	fallback.Role = ""
	withoutDetail := blocked
	withoutDetail.Detail = ""
	for _, tc := range []struct {
		name  string
		state string
		items []proto.PaneBlocked
	}{
		{"captured", proto.StateWaiting, []proto.PaneBlocked{blocked}},
		{"parent running", proto.StateWaiting, []proto.PaneBlocked{blocked}},
		{"two blocked", proto.StateWaiting, []proto.PaneBlocked{worker, blocked}},
		{"ordinary row beside blocked row", proto.StateWaiting, []proto.PaneBlocked{blocked}},
		{"tray has no matching type and tool", proto.StateWaiting, []proto.PaneBlocked{worker}},
		{"detail only on first match", proto.StateWaiting, []proto.PaneBlocked{blocked, {Type: "self", Role: "Writer3", Tool: "Bash"}}},
		{"tray missing", proto.StateWaiting, []proto.PaneBlocked{fallback}},
		{"malformed tray", proto.StateWaiting, []proto.PaneBlocked{fallback}},
		{"past tray rule", proto.StateWaiting, []proto.PaneBlocked{fallback}},
		{"truncated detail", proto.StateWaiting, []proto.PaneBlocked{{Type: blocked.Type, Role: blocked.Role, Tool: blocked.Tool, Detail: truncated}}},
		{"detail tool mismatch", proto.StateWaiting, []proto.PaneBlocked{withoutDetail}},
		{"ordinary quote", proto.StateIdle, nil},
		{"notice separated from composer", proto.StateIdle, nil},
		{"footer followed by empty bar", proto.StateWaiting, []proto.PaneBlocked{blocked}},
		{"cursor hidden", "", nil},
		{"ordinary subagent tray", proto.StateRunning, nil},
		{"ordinary swarm tray", proto.StateRunning, nil},
	} {
		t.Run(tc.name, func(t *testing.T) {
			pane := agySubagentScreen(t, "subagent-needs-approval")
			rows, y := pane.rows, pane.cursorY
			switch tc.name {
			case "parent running":
				pane = agyWithSubagentActivity(pane, "⣟  Working...")
			case "two blocked":
				pane.rows = slices.Insert(rows, y+2, "  ● Agent(worker: Swarm Worker (adddoc))  Blocked · Write File")
			case "ordinary row beside blocked row":
				ordinary := agySubagentScreen(t, "tray-subagent-rows")
				pane.rows = slices.Insert(rows, y+2, ordinary.rows[ordinary.cursorY+2])
			case "tray has no matching type and tool":
				rows[y+2] = "  ● Agent(worker: Swarm Worker (adddoc))  Blocked · Write File"
			case "detail only on first match":
				pane.rows = slices.Insert(rows, y+3, "  ● Agent(self: Writer3)  Blocked · Bash")
			case "tray missing":
				pane.rows = slices.Delete(rows, y+2, y+4)
			case "malformed tray":
				rows[y+2] = "  ● Agent(self: Writer2 (helper)  Blocked · Bash"
			case "past tray rule":
				rows[y+2], rows[y+3] = rows[y+3], rows[y+2]
			case "truncated detail":
				rows[y-4] = " ┃ ● Bash(" + truncated
			case "detail tool mismatch":
				rows[y-4] = " ┃ ● Other(different detail)"
				rows[y-3] = " ┃ ● Bash(matching but second)"
			case "ordinary quote":
				rows[y-2] = " ┃ the rest of the quoted text"
			case "notice separated from composer":
				pane.rows = slices.Insert(rows, y-1, "")
				pane.cursorY++
			case "footer followed by empty bar":
				pane.rows = slices.Insert(rows, y-1, " ┃")
				pane.cursorY++
			case "cursor hidden":
				pane.cursorVisible = false
			case "ordinary subagent tray":
				pane = agySubagentScreen(t, "tray-subagent-rows")
			case "ordinary swarm tray":
				pane = agySubagentScreen(t, "swarm-tray-running")
			}
			state, waiting := agent.ReadScreenState(pane.rows, pane.cols, pane.cursorX, pane.cursorY, pane.cursorVisible)
			wantWaiting := ""
			if tc.state == proto.StateWaiting {
				wantWaiting = proto.AgentWaitingSubagent
			}
			if state != tc.state || waiting != wantWaiting {
				t.Fatalf("state = %q/%q, want %q/%q", state, waiting, tc.state, wantWaiting)
			}
			if items := agent.ReadScreenBlocked(pane.plainScreen()); !slices.Equal(items, tc.items) {
				t.Fatalf("blocked items did not match expected entries (%d got, %d want)", len(items), len(tc.items))
			}
		})
	}
}

func TestAgyScreenSubagentApprovalLimits(t *testing.T) {
	const cols = 400
	rule := strings.Repeat("─", cols)
	toolCall := "┃ ● Bash(" + strings.Repeat("界", 90) + ")"
	block := append([]string{"┃ self needs approval for Bash", toolCall}, make([]string, 13)...)
	for i := 2; i < len(block); i++ {
		block[i] = "┃"
	}
	block = append(block, "┃ "+agyApprovalFooter)
	rows := append(slices.Clone(block), rule, ">", rule,
		"● Agent(self: invalid)  Blocked · B\x01ash",
		"● Agent(self: "+strings.Repeat("界", 50)+")  Blocked · Bash")
	for range 16 {
		rows = append(rows, "● Agent(self: another)  Blocked · Bash")
	}
	rows = append(rows, rule)
	screen := &agentScreen{rows: rows, cols: cols, cursorX: 2, cursorY: len(block) + 1, cursorVisible: true}
	got := (agyAgent{}).ReadScreenBlocked(screen)
	if len(got) != 16 || got[0].Role != strings.Repeat("界", 42) || got[0].Detail != strings.Repeat("界", 85) {
		t.Fatalf("blocked normalization did not preserve rune boundaries and item limit (items = %d)", len(got))
	}
	rows = slices.Insert(rows, 2, "┃")
	if state, waiting := (agyAgent{}).ReadScreenState(rows, cols, 2, screen.cursorY+1, true); state != proto.StateIdle || waiting != "" {
		t.Fatalf("oversized block state = %q/%q, want idle", state, waiting)
	}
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

func TestAgyScreenFileApprovalRules(t *testing.T) {
	const cols = 120
	adapter := agyAgent{}
	top := []string{"Pending edit", strings.Repeat("─", cols), "/work/file.py", "  1  +      return 1"}
	for _, tc := range []struct {
		name    string
		rows    []string
		waiting string
	}{
		{"edit with rule", append(slices.Clone(top), "Accept this file edit?", "> 1. Yes, apply", "  2. No, reject", "", "  ↑/↓ Navigate · f full diff"), proto.AgentWaitingPermission},
		{"create without rule or selection", []string{"/work/new.py", "Allow creation of this file?", "  1. Yes, allow", "  2. No, deny", "", "  ↑/↓ Navigate · f full diff"}, proto.AgentWaitingPermission},
		{"missing question mark", append(slices.Clone(top), "Accept this file edit", "> 1. Yes, apply", "  2. No, reject", "", "  ↑/↓ Navigate · f full diff"), ""},
		{"missing footer", append(slices.Clone(top), "Accept this file edit?", "> 1. Yes, apply", "  2. No, reject"), ""},
		{"full diff without rule", append(slices.Clone(top[2:]), "", "  n/N next/prev diff · / search · ←/→ cycle file · c comment · d delete comment · esc back"), proto.AgentWaitingPermission},
		{"incomplete diff footer", append(slices.Clone(top[2:]), "", "  n/N next/prev diff · / search"), ""},
	} {
		t.Run(tc.name, func(t *testing.T) {
			wantState := ""
			if tc.waiting != "" {
				wantState = proto.StateWaiting
			}
			state, waiting := adapter.ReadScreenState(tc.rows, cols, 0, len(tc.rows)-1, false)
			if state != wantState || waiting != tc.waiting {
				t.Fatalf("state/waiting = %q/%q, want %q/%q", state, waiting, wantState, tc.waiting)
			}
		})
	}
}

func TestAgyScreenRejectsMisplacedDiffFooter(t *testing.T) {
	const cols = 80
	rule := strings.Repeat("─", cols)
	footer := "  n/N next/prev diff · / search · ←/→ cycle file · c comment · d delete comment · esc back"
	adapter := agyAgent{}
	for _, tc := range []struct {
		name string
		rows []string
	}{
		{"composer with footer as status", []string{rule, ">", rule, footer}},
		{"body below footer", []string{"src/file.py", "  2  +      return 1", "", footer, "The review is complete.", "Gemini 4 Carbon · medium"}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			if state, waiting := adapter.ReadScreenState(tc.rows, cols, 0, 2, false); state != "" || waiting != "" {
				t.Errorf("state/waiting = %q/%q, want empty", state, waiting)
			}
			if first, open := adapter.LocatePrompt(tc.rows, cols); open {
				t.Errorf("misplaced diff footer opened a prompt at %d", first)
			}
		})
	}
}

func TestAgyScreenFullDiffWithSixFooterRows(t *testing.T) {
	const cols = 24
	rows := []string{
		"src/add.py", "  2  +      return 1", "",
		"  n/N next/prev diff", "  / search", "  ←/→ cycle file",
		"  c comment", "  d delete comment", "  esc back",
		"Gemini 4 Carbon · medium",
	}
	adapter := agyAgent{}
	if state, waiting := adapter.ReadScreenState(rows, cols, 0, 9, false); state != proto.StateWaiting || waiting != proto.AgentWaitingPermission {
		t.Errorf("state/waiting = %q/%q, want waiting/permission", state, waiting)
	}
	if first, open := adapter.LocatePrompt(rows, cols); !open || first != 0 {
		t.Errorf("first/open = %d/%v, want 0/true", first, open)
	}
	if last := adapter.LocatePromptEnd(rows, cols, 0); last != 8 {
		t.Errorf("last = %d, want 8", last)
	}
	if form := adapter.ChatPromptForm(rows, cols); form != nil {
		t.Errorf("full diff produced a form: %+v", form)
	}
	assertAgyPromptKeys(t, rows, cols, "Escape", "Up", "Down")
}

func TestAgyScreenRejectsMisplacedFileFooter(t *testing.T) {
	const cols = 80
	rows := []string{
		"Accept this file edit?", "> 1. Yes, accept this change", "  2. No, reject this change",
		"", "  ↑/↓ Navigate · f full diff",
		"Esc disabled during file edits", "", "Additional conversation text", "Gemini 4 Carbon · medium",
	}
	adapter := agyAgent{}
	if state, waiting := adapter.ReadScreenState(rows, cols, 0, 4, false); state != "" || waiting != "" {
		t.Errorf("state/waiting = %q/%q, want empty", state, waiting)
	}
	if first, open := adapter.LocatePrompt(rows, cols); open {
		t.Errorf("misplaced file footer opened a prompt at %d", first)
	}
}

func TestAgyScreenRejectsUnrecognizedFileFooterNotice(t *testing.T) {
	const cols = 80
	rows := []string{
		strings.Repeat("─", cols), "Earlier output:",
		"Accept this file edit?", "> 1. Yes, accept this change", "  2. No, reject this change",
		"", "  ↑/↓ Navigate · f full diff",
		"The review is complete.", "Build finished.",
	}
	adapter := agyAgent{}
	if state, waiting := adapter.ReadScreenState(rows, cols, 0, 6, false); state != "" || waiting != "" {
		t.Errorf("state/waiting = %q/%q, want empty", state, waiting)
	}
	if first, open := adapter.LocatePrompt(rows, cols); open {
		t.Errorf("footer with an unrecognized notice opened a prompt at %d", first)
	}
	if form := adapter.ChatPromptForm(rows, cols); form != nil {
		t.Errorf("footer with an unrecognized notice produced a form: %+v", form)
	}
	assertAgyPromptKeys(t, rows, cols)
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

func TestAgyScreenAttachmentsAboveApproval(t *testing.T) {
	pane := agySubagentScreen(t, "subagent-needs-approval")
	a := agyAgent{}
	for _, tt := range []struct {
		name  string
		rows  []string
		count int
		ok    bool
	}{
		{"empty gap", []string{""}, 0, true},
		{"spinner", []string{"⣟  Working..."}, 0, true},
		{"collapsed", []string{"  ▸ 📎 2 media attached (ctrl+o to expand)"}, 2, true},
		{"expanded", []string{"  ▾ 📎 2 Media(s) attached", "    first.png", "    second.png", agyAttachedCollapse}, 2, true},
		{"truncated", []string{"  ▸ 📎 2 media att…"}, 0, false},
		{"unknown", []string{"    indented text beside the approval notice"}, 0, false},
	} {
		t.Run(tt.name, func(t *testing.T) {
			screen := agyWithSubagentActivity(pane, tt.rows...)
			count, ok := a.ChatImageChips(screen.rows, screen.cols, screen.cursorY)
			if count != tt.count || ok != tt.ok {
				t.Fatalf("attachment check = %d, %t; want %d, %t", count, ok, tt.count, tt.ok)
			}
			if draft := a.ChatDraft(screen.rows, screen.cols, screen.cursorY); draft != (!tt.ok || tt.count > 0) {
				t.Fatalf("draft=%t for count=%d, recognized=%t", draft, tt.count, tt.ok)
			}
		})
	}
}
