package helper

import (
	"context"
	"crypto/sha256"
	"encoding/json"
	"fmt"
	"os"
	"os/exec"
	"path"
	"reflect"
	"slices"
	"strings"
	"testing"
	"time"

	"phroura/internal/proto"
)

const agyPickerRawModels = agyAgentModelFixture + `gemini-4-neon-medium	Gemini 4 Neon (Medium)
gemini-4-neon-high	Gemini 4 Neon (High)
gemini-4-neon-xhigh	Gemini 4 Neon (XHigh)
gemini-4-carbon-medium	Gemini 4 Carbon (Medium)
gemini-pro-orchestrator-neon	Orchestrator (Neon)
gemini-pro-orchestrator	Orchestrator (Carbon)
single	Single Model
`

func agyPickerFixtureCapture(t *testing.T, name string) string {
	t.Helper()
	base := path.Join("testdata/agy-picker", name)
	data, err := os.ReadFile(base + ".meta.json")
	if err != nil {
		t.Fatal(err)
	}
	var meta struct {
		Cols, Rows    int
		CursorX       int  `json:"cursor_x"`
		CursorY       int  `json:"cursor_y"`
		CursorVisible bool `json:"cursor_visible"`
	}
	if err := json.Unmarshal(data, &meta); err != nil {
		t.Fatal(err)
	}
	screen, err := os.ReadFile(base + ".ansi")
	if err != nil {
		t.Fatal(err)
	}
	visible := 0
	if meta.CursorVisible {
		visible = 1
	}
	return fmt.Sprintf("100 0 0 %d %d %d %d %d %%1 1\n", meta.Cols, meta.Rows, meta.CursorX, meta.CursorY, visible) + string(screen)
}

func TestAgyPickerScreenAndRoles(t *testing.T) {
	catalog := makeAgyPickerCatalog(parseAgyAgentModelCatalog(agyPickerRawModels))
	spec, _ := proto.LookupAgent(proto.AgentAgy)
	env := testMethodEnv(t)
	home, _ := env.homeDir()
	writeTestFile(t, path.Join(home, ".gemini/antigravity-cli/settings.json"), `{"orchestrator":{"planner":"Gemini 4 Neon (HIGH)","executor":"Claude Sonnet 5.5 (HIGH)"}}`)
	target := agyPickerTarget{home: home, start: "123456", conversation: agyTestID}
	for _, tc := range []struct {
		fixture string
		want    proto.ChatModelSelection
		mode    string
	}{
		{"m1_01_slash_model_full_id", proto.ChatModelSelection{ID: "gemini-4-argon", Name: "Gemini 4 Argon", Effort: "high"}, ""},
		{"orch_01_orch_carbon_sonnet", proto.ChatModelSelection{
			ID: "orchestrator", Name: "Orchestrator",
			Planner:  &proto.ChatModelRole{ID: "gemini-4-carbon", Name: "Gemini 4 Carbon", Effort: "medium"},
			Executor: &proto.ChatModelRole{ID: "claude-sonnet-5-5", Name: "Claude Sonnet 5.5", Effort: "high"},
		}, "auto"},
	} {
		pane, err := parseChatPaneCapture([]byte(agyPickerFixtureCapture(t, tc.fixture)), true, true)
		if err != nil {
			t.Fatal(err)
		}
		pane.agentPID = 200
		target.pane = pane
		got := target.snapshot(env, catalog, agyPanelNames{}, false)
		if !got.ValidLiveFor(spec) || !reflect.DeepEqual(got.Current, &tc.want) || got.Mode != tc.mode {
			t.Fatalf("%s: got current %+v, mode %q, reason %q", tc.fixture, got.Current, got.Mode, got.Reason)
		}
		digest := "agy\n%1\n200\n123456\n" + agyTestID + "\n" + tc.want.ID + "\n" + tc.want.Effort
		if tc.want.Planner != nil {
			digest += "\nGemini 4 Carbon\nmedium\nClaude Sonnet 5.5\nhigh"
		}
		if got.Binding != fmt.Sprintf("%x", sha256.Sum256([]byte(digest))) {
			t.Fatalf("%s: wrong binding", tc.fixture)
		}
		if got.Models[2].ID != "orchestrator" || len(got.Models[2].Efforts) != 0 {
			t.Fatal("orchestrator presets did not collapse at their first catalog position")
		}
		if !slices.Equal(agyTestModelIDs(got.Orchestrator.Planners), []string{"gemini-4-argon", "claude-opus-5-5", "gemini-4-neon", "gemini-4-carbon"}) ||
			!slices.Equal(agyTestModelIDs(got.Orchestrator.Executors), []string{"gemini-4-hydrogen", "claude-sonnet-5-5"}) {
			t.Fatal("role candidates differ from the catalog's preset families")
		}
		only := target.snapshot(env, catalog, agyPanelNames{}, true)
		if !only.ValidLiveFor(spec) || len(only.Models) != 0 || only.Orchestrator != nil || only.Binding != got.Binding {
			t.Fatal("currentOnly has a directory or different binding")
		}
	}

	pane, err := parseChatPaneCapture([]byte(agyPickerFixtureCapture(t, "m1_04_panel_open")), true, true)
	if err != nil || pane.plainScreen() == nil || agyPanelSearch(pane.plainScreen().rows) < 0 {
		t.Fatal("real Switch Model fixture did not match")
	}
}

func agyTestModelIDs(options []proto.ChatModelOption) []string {
	ids := make([]string, 0, len(options))
	for _, m := range options {
		ids = append(ids, m.ID)
	}
	return ids
}

func agyPickerTestScreen(input, footer string) string {
	rule := strings.Repeat("─", 120)
	x := len(plainStyledRow(input)) + 2
	if input == "" || strings.HasPrefix(input, "\x1b[") {
		x = 2
	}
	return fmt.Sprintf("100 0 0 120 8 %d 3 1 %%1 1\n\n\n%s\n\x1b[38;5;111m>\x1b[39m %s\n%s\n%s\n\n\n", x, rule, input, rule, footer)
}

func TestAgyPickerFooterModesAndDefaults(t *testing.T) {
	spec, _ := proto.LookupAgent(proto.AgentAgy)
	catalog := makeAgyPickerCatalog(parseAgyAgentModelCatalog(agyPickerRawModels))
	env := testMethodEnv(t)
	home, _ := env.homeDir()
	settings := path.Join(home, ".gemini/antigravity-cli/settings.json")
	writeTestFile(t, settings, `{"orchestrator":{"planner":42,"executor":"Other Model (experimental)"}}`)
	for _, tc := range []struct {
		input, footer, id, effort, mode string
	}{
		{"\x1b[38;5;109mPlan mode: placeholder\x1b[39m", "? for shortcuts    GPT-OSS 120B (Medium) ", "gpt-oss-120b", "medium", "plan"},
		{"\x1b[38;5;109mAccept-edits mode: placeholder\x1b[39m", "Single Model", "single", "", "accept-edits"},
		{"", "Orchestrator", "orchestrator", "", ""},
		{"", "plan · Orchestrator · New Planner · UNKNOWN", "orchestrator", "", "plan"},
		{"", "? for shortcuts    Auto · model that is not loaded", "", "", ""},
		{"", "Gemini 4 Argon · MAX", "", "", ""},
		{"", "accept-edits · Gemini 4 Argon · HIGH", "gemini-4-argon", "high", "accept-edits"},
	} {
		pane, err := parseChatPaneCapture([]byte(agyPickerTestScreen(tc.input, tc.footer)), true, true)
		if err != nil {
			t.Fatal(err)
		}
		target := agyPickerTarget{pane: pane, home: home, start: "123"}
		got := target.snapshot(env, catalog, agyPanelNames{}, false)
		if !got.ValidLiveFor(spec) || got.Mode != tc.mode {
			t.Fatalf("%q: invalid result or mode: %+v", tc.footer, got)
		}
		if tc.id == "" {
			if got.Current != nil || got.Binding != "" || got.Reason != proto.ChatReasonUnknown {
				t.Fatalf("%q accepted: %+v", tc.footer, got)
			}
		} else if got.Reason != "" || got.Current == nil || got.Current.ID != tc.id || got.Current.Effort != tc.effort {
			t.Fatalf("%q: current = %+v, reason %q", tc.footer, got.Current, got.Reason)
		} else if tc.id == "orchestrator" {
			wantPlanner := proto.ChatModelRole{ID: "gemini-4-neon", Name: "Gemini 4 Neon", Effort: "xhigh"}
			if tc.mode == "plan" {
				wantPlanner = proto.ChatModelRole{Name: "New Planner"}
			}
			if *got.Current.Planner != wantPlanner || *got.Current.Executor != (proto.ChatModelRole{Name: "Other Model"}) {
				t.Fatalf("%q: unexpected roles: %+v, %+v", tc.footer, got.Current.Planner, got.Current.Executor)
			}
		}
	}
}

type agyPickerTestTarget struct {
	*chatActionFixture
	home, exe, catalogCalls string
}

func newAgyPickerTestTarget(t *testing.T) agyPickerTestTarget {
	t.Helper()
	f := newChatActionFixture(t)
	writeTestFile(t, f.noTurn, "")
	writeTestFile(t, f.interrupt, "100 0 0 %1 1\n")
	env := &f.s.cli.env
	root := env.ProcRoot
	home := t.TempDir()
	proc := path.Join(root, "200")
	writeTestFile(t, path.Join(proc, "stat"), "200 (agy) S 100 200 100 34817 200"+strings.Repeat(" 0", 13)+" 123456\n")
	writeTestFile(t, path.Join(proc, "cmdline"), "agy\x00")
	writeTestFile(t, path.Join(proc, "environ"), "HOME="+home+"\x00")
	exe, calls := path.Join(t.TempDir(), "agy"), path.Join(home, "catalog-calls")
	writeTestFile(t, exe, "#!/bin/sh\n[ \"$1\" = models ] && [ \"$HOME\" = "+shellQuote(home)+" ] && [ \"$PWD\" = \"$HOME\" ] || exit 5\n"+
		"printf 'run\\n' >> "+shellQuote(calls)+"\n"+
		"cat <<'CATALOG'\n"+agyPickerRawModels+"CATALOG\n")
	if err := os.Chmod(exe, 0700); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(exe, path.Join(proc, "exe")); err != nil {
		t.Fatal(err)
	}
	env.LookPath = func(name string) (string, error) {
		if name == "agy" {
			return exe, nil
		}
		return "", exec.ErrNotFound
	}
	writeTestFile(t, f.capture, agyPickerTestScreen("", "auto · Gemini 4 Argon · high"))
	return agyPickerTestTarget{chatActionFixture: f, home: home, exe: exe, catalogCalls: calls}
}

func (f agyPickerTestTarget) readCatalog(t *testing.T) proto.ChatModelsResult {
	t.Helper()
	start, err := f.s.chatModels(context.Background(), proto.ChatModelsParams{Session: "ph-app-1", Agent: proto.AgentAgy, AgentPID: 200, CurrentOnly: true})
	if err != nil || start.Reason != proto.ChatReasonUnknown || start.Current != nil || len(start.Models) != 0 {
		t.Fatalf("first read = %+v, err=%v", start, err)
	}
	f.s.workers.Wait()
	got, err := f.s.chatModels(context.Background(), proto.ChatModelsParams{Session: "ph-app-1", Agent: proto.AgentAgy, AgentPID: 200})
	spec, _ := proto.LookupAgent(proto.AgentAgy)
	if err != nil || got.Reason != "" || !got.ValidLiveFor(spec) {
		t.Fatalf("cached read = %+v, err=%v", got, err)
	}
	return got
}

func TestAgyPickerCatalogCacheAndTargets(t *testing.T) {
	f := newAgyPickerTestTarget(t)
	ctx := context.Background()
	p := proto.ChatModelsParams{Session: "ph-app-1", Agent: proto.AgentAgy, AgentPID: 200}
	wrongExe := path.Join(f.home, "other-agy")
	writeTestFile(t, wrongExe, "#!/bin/sh\nprintf 'WRONG\n' >> "+shellQuote(f.catalogCalls)+"\n")
	if err := os.Chmod(wrongExe, 0700); err != nil {
		t.Fatal(err)
	}
	lookPath := f.s.cli.env.LookPath
	f.s.cli.env.LookPath = func(string) (string, error) { return wrongExe, nil }
	if got, err := f.s.chatModels(ctx, p); err != nil || got.Reason != proto.ChatReasonUnknown || got.Models == nil {
		t.Fatalf("unmatched executable: %+v, %v", got, err)
	}
	f.s.workers.Wait()
	if _, err := os.Stat(f.catalogCalls); !os.IsNotExist(err) {
		t.Fatal("unmatched executable ran")
	}
	f.s.cli.env.LookPath = lookPath
	got := f.readCatalog(t)
	wantBinding := fmt.Sprintf("%x", sha256.Sum256([]byte("agy\n%1\n200\n123456\n\ngemini-4-argon\nhigh")))
	if got.Binding != wantBinding {
		t.Fatal("first-turn binding included the wrong identity")
	}
	p.AgentPID = 123
	if got, err := f.s.chatModels(ctx, p); err != nil || got.Reason != proto.ChatReasonChanged {
		t.Fatalf("wrong PID: %+v, %v", got, err)
	}

	root := path.Join(f.home, ".gemini")
	p.AgentPID, p.TranscriptPath = 0, agyTranscript(root, agyTestID)
	if got, err := f.s.chatModels(ctx, p); err != nil || got.Reason != proto.ChatReasonChanged {
		t.Fatalf("unresolved record: %+v, %v", got, err)
	}
	agyFakePresence(t, f.s.cli.env.ProcRoot, path.Join(root, "antigravity-cli/presence", agyTestID+".lock"))
	if got, err := f.s.chatModels(ctx, p); err != nil || got.Reason != "" || got.Binding == wantBinding {
		t.Fatalf("bound record: %+v, %v", got, err)
	}
	if calls := setupTestRead(t, f.catalogCalls); calls != "run\n" {
		t.Fatal("directory cache did not share a single fetch")
	}

	f.now = f.now.Add(10 * time.Minute)
	if next := f.readCatalog(t); next.Current == nil {
		t.Fatal("expired catalog was not refreshed")
	}
	if calls := setupTestRead(t, f.catalogCalls); calls != "run\nrun\n" {
		t.Fatal("directory was not reread at expiration")
	}
	if calls := f.invoked(t); strings.Contains(calls, "\nsend-keys\n") || strings.Contains(calls, "\npaste-buffer\n") {
		t.Fatal("catalog read sent input to the pane")
	}
}

func agyTestSentKeys(calls string) []string {
	var keys []string
	for _, line := range strings.Split(calls, "\nsend-keys\n-t\n")[1:] {
		args := strings.SplitN(line, "\n", 4)
		key := args[0] + ":" + args[1]
		if args[1] == "-l" {
			key += " " + args[2]
		}
		keys = append(keys, key)
	}
	return keys
}

func TestAgyPickerOrdinarySwitch(t *testing.T) {
	for _, tc := range []struct {
		name, id, effort, footer, command, took string
	}{
		{"level", "gemini-4-neon", "medium", "auto · Gemini 4 Neon · medium", "/model gemini-4-neon-medium", "medium"},
		// No level: agy takes the series' own (protocol §6.23).
		{"series-default", "gemini-4-neon", "", "auto · Gemini 4 Neon · high", "/model gemini-4-neon", "high"},
		{"single", "single", "", "Single Model", "/model single", ""},
		{"one-level", "gpt-oss-120b", "medium", "GPT-OSS 120B (Medium)", "/model gpt-oss-120b-medium", "medium"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			f := newAgyPickerTestTarget(t)
			before := f.readCatalog(t)
			ctx := context.Background()
			params := proto.ChatModelParams{Session: "ph-app-1", Agent: proto.AgentAgy, AgentPID: 200, Binding: before.Binding,
				Model: "gemini-4-argon", Effort: "high"}
			if noop, err := f.s.chatModel(ctx, params); err != nil || !noop.Sent || !reflect.DeepEqual(noop.Current, before.Current) {
				t.Fatalf("no-op = %+v, %v", noop, err)
			}
			params.Effort = "xhigh"
			_, err := f.s.chatModel(ctx, params)
			if e, ok := proto.AsError(err); !ok || e.Code != proto.CodeInvalidParams {
				t.Fatalf("unavailable effort error = %v", err)
			}
			params.Model, params.Effort, params.Binding = tc.id, tc.effort, strings.Repeat("a", 64)
			if changed, err := f.s.chatModel(ctx, params); err != nil || changed.Reason != proto.ChatReasonChanged {
				t.Fatalf("stale binding = %+v, %v", changed, err)
			}
			if strings.Contains(f.invoked(t), "\nload-buffer\n") {
				t.Fatal("no-op or rejected request pasted into the pane")
			}
			params.Binding = before.Binding
			delay := f.s.chatDelay
			f.s.chatDelay = func(ctx context.Context, d time.Duration) error {
				if len(agyTestSentKeys(f.invoked(t))) == 0 {
					writeTestFile(t, f.capture, agyPickerTestScreen(tc.command, "auto · Gemini 4 Argon · high"))
				} else {
					writeTestFile(t, f.capture, agyPickerTestScreen("", tc.footer))
				}
				return delay(ctx, d)
			}
			got, err := f.s.chatModel(ctx, params)
			if err != nil || !got.Sent || got.Command != "" || got.Current == nil || got.Current.ID != tc.id || got.Current.Effort != tc.took {
				t.Fatalf("switch = %+v, %v", got, err)
			}
			if keys := agyTestSentKeys(f.invoked(t)); !slices.Equal(keys, []string{"%1:Enter"}) || setupTestRead(t, f.pasted) != tc.command {
				t.Fatalf("unexpected command sequence: %v", keys)
			}
		})
	}
}

// After the command, a frame it cannot read does not end the read-back (S35).
func TestAgyPickerReadsPastAnUnreadFrame(t *testing.T) {
	f := newAgyPickerTestTarget(t)
	before := f.readCatalog(t)
	ctx := context.Background()
	const command = "/model gemini-4-neon-medium"
	frames := 0
	delay := f.s.chatDelay
	f.s.chatDelay = func(ctx context.Context, d time.Duration) error {
		screen := agyPickerTestScreen(command, "auto · Gemini 4 Argon · high")
		if len(agyTestSentKeys(f.invoked(t))) > 0 {
			frames++
			screen = agyPickerTestScreen("", "auto · Gemini 4 Neon · medium")
			if frames == 1 {
				// The pane in copy mode for a moment: nothing to read in it.
				screen = strings.Replace(screen, "100 0 0 ", "100 1 0 ", 1)
			}
		}
		writeTestFile(t, f.capture, screen)
		return delay(ctx, d)
	}
	got, err := f.s.chatModel(ctx, proto.ChatModelParams{Session: "ph-app-1", Agent: proto.AgentAgy, AgentPID: 200,
		Binding: before.Binding, Model: "gemini-4-neon", Effort: "medium"})
	if err != nil || !got.Sent || got.Current == nil || got.Current.ID != "gemini-4-neon" || got.Current.Effort != "medium" || frames < 2 {
		t.Fatalf("switch = %+v, %v after %d frames", got, err, frames)
	}
}

// A new agy starts its conversation with the command: the read-back goes on (S35).
func TestAgyPickerBeforeAFirstMessage(t *testing.T) {
	f := newAgyPickerTestTarget(t)
	before := f.readCatalog(t)
	delay := f.s.chatDelay
	f.s.chatDelay = func(ctx context.Context, d time.Duration) error {
		if len(agyTestSentKeys(f.invoked(t))) == 0 {
			writeTestFile(t, f.capture, agyPickerTestScreen("/model gemini-4-neon-medium", "auto · Gemini 4 Argon · high"))
		} else {
			agyTestStartConversation(t, f)
			writeTestFile(t, f.capture, agyPickerTestScreen("", "auto · Gemini 4 Neon · medium"))
		}
		return delay(ctx, d)
	}
	got, err := f.s.chatModel(context.Background(), proto.ChatModelParams{Session: "ph-app-1", Agent: proto.AgentAgy, AgentPID: 200,
		Binding: before.Binding, Model: "gemini-4-neon", Effort: "medium"})
	if err != nil || !got.Sent || got.Current == nil || got.Current.ID != "gemini-4-neon" || got.Current.Effort != "medium" {
		t.Fatalf("switch = %+v, %v", got, err)
	}
}

// agyTestStartConversation gives the test agy the conversation it starts.
func agyTestStartConversation(t *testing.T, f agyPickerTestTarget) {
	t.Helper()
	fd := path.Join(f.s.cli.env.ProcRoot, "200", "fd")
	if err := os.MkdirAll(fd, 0700); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink("/home/u/.gemini/antigravity-cli/presence/"+agyTestID+".lock", path.Join(fd, "4")); err != nil && !os.IsExist(err) {
		t.Fatal(err)
	}
}

func TestAgyPickerRefusesUnsafeComposer(t *testing.T) {
	const footer = "auto · Gemini 4 Argon · high"
	f := newAgyPickerTestTarget(t)
	before := f.readCatalog(t)
	ctx := context.Background()
	params := proto.ChatModelParams{Session: "ph-app-1", Agent: proto.AgentAgy, AgentPID: 200, Binding: before.Binding,
		Model: "gemini-4-neon", Effort: "medium"}
	withAttachment := strings.Replace(agyPickerTestScreen("", footer), "\n\n\n", "\n\n  ▸ 📎 1 media attached\n", 1)
	spinner := strings.Replace(agyPickerTestScreen("", footer), "\n\n\n", "\n\n⠋  Thinking\n", 1)
	for _, tc := range []struct{ capture, reason string }{
		{agyPickerTestScreen("unsent", footer), proto.ChatReadyDraft},
		{withAttachment, proto.ChatReadyDraft},
		{spinner, proto.ChatReadyRunning},
	} {
		writeTestFile(t, f.capture, tc.capture)
		if got, err := f.s.chatModel(ctx, params); err != nil || got != (proto.ChatModelResult{Reason: tc.reason}) {
			t.Fatalf("readiness = %+v, %v, want %q", got, err, tc.reason)
		}
	}
	if strings.Contains(f.invoked(t), "\nload-buffer\n") {
		t.Fatal("pasted before resolving the draft or current state")
	}

	writeTestFile(t, f.capture, agyPickerTestScreen("", footer))
	delay := f.s.chatDelay
	f.s.chatDelay = func(ctx context.Context, d time.Duration) error {
		// A prompt comes up between paste and Enter.
		waiting := "100 0 0 120 4 0 0 0 %1 1\n" + strings.Repeat("─", 120) + "\nRequesting permission for: a test tool\n\n\n"
		writeTestFile(t, f.capture, waiting)
		return delay(ctx, d)
	}
	got, err := f.s.chatModel(ctx, params)
	if err != nil || got != (proto.ChatModelResult{Reason: proto.ChatReadyWaiting, Pasted: true}) || len(agyTestSentKeys(f.invoked(t))) != 0 {
		t.Fatalf("post-paste protection = %+v, %v", got, err)
	}
}

func TestAgyPickerWrappedComposer(t *testing.T) {
	const cols = 40
	rule := strings.Repeat("─", cols)
	cmd := "/model " + strings.Repeat("a", 128) + "-medium"
	rows := []string{"", rule, "> " + cmd[:cols-2]}
	for start := cols - 2; start < len(cmd); start += cols - 2 {
		rows = append(rows, "  "+cmd[start:min(len(cmd), start+cols-2)])
	}
	rows = append(rows, rule, "Gemini 4 Neon · high")
	pane := chatReadyPane{rows: rows, cols: cols, cursorX: 20, cursorY: len(rows) - 3, cursorVisible: true}
	if text, reason := agyModelInput(pane); text != cmd || reason != "" {
		t.Fatalf("wrapped command was not read, reason %q", reason)
	}
}

type agyPickerPanelFixture struct {
	focus        int
	index        [2]int
	level        [2]int
	plannerStuck bool
	bare         bool // 1.5.15 drew the focused level without brackets
}

var agyPickerPanelNames = [2][2]string{
	{"Gemini 4 Neon", "Gemini 4 Argon"},
	{"Gemini 4 Hydrogen", "Claude Sonnet 5.5"},
}

func (p *agyPickerPanelFixture) key(key string) {
	switch key {
	case "%1:Tab":
		p.focus++
	case "%1:Left", "%1:Right":
		move := -1
		if key == "%1:Right" {
			move = 1
		}
		role := p.focus / 2
		if p.focus%2 == 0 {
			p.index[role] = min(1, max(0, p.index[role]+move))
			p.level[role] = 2 - role
		} else if role != 0 || !p.plannerStuck {
			p.level[role] = min(3, max(0, p.level[role]+move))
		}
	}
}

func (p *agyPickerPanelFixture) capture() string {
	rows := []string{"", "Switch Model", "", "  Search: Orchestrator", "          ────────────────────", "", "> Orchestrator", ""}
	for i, label := range []string{"Planner", "Executor"} {
		name, level := agyPickerPanelNames[i][p.index[i]], agyModelEfforts[p.level[i]]
		marker, slider := " ", "●━━━●━━━●━━━◉"
		switch p.focus {
		case i * 2:
			marker, name = "▸", "◂ ["+name+"] ▸"
		case i*2 + 1:
			marker, slider = "▸", "◂ "+slider+" ▸"
			if !p.bare {
				level = "[" + level + "]"
			}
		}
		rows = append(rows, fmt.Sprintf("%s %s   %s   %d of 2   Effort   %s   %s", marker, label, name, p.index[i]+1, slider, level))
	}
	rows = append(rows, "", "Keyboard: ↑/↓ Navigate  ←/→ Effort  enter Select  esc Clear search")
	return "100 0 0 120 12 0 0 0 %1 1\n" + strings.Join(rows, "\n") + "\n"
}

func TestAgyPickerOrchestratorSwitch(t *testing.T) {
	const (
		beforeFooter = "auto · Gemini 4 Argon · high"
		afterFooter  = "auto · Orchestrator · Gemini 4 Neon · medium"
	)
	for _, tc := range []struct {
		name                   string
		absent                 bool
		stuck                  bool
		starts                 bool
		planner, nameOfPlanner string
		wantKeys               []string
		wantSent               bool
	}{
		{"success", false, false, false, "gemini-4-neon", "Gemini 4 Neon",
			[]string{"Enter", "-l Orchestrator", "Left", "Tab", "Left", "Tab", "Right", "Tab", "Right", "Enter"}, true},
		// A new agy starts its conversation with the /model that opens the panel.
		{"before a first message", false, false, true, "gemini-4-neon", "Gemini 4 Neon",
			[]string{"Enter", "-l Orchestrator", "Left", "Tab", "Left", "Tab", "Right", "Tab", "Right", "Enter"}, true},
		{"name missing", false, false, false, "claude-opus-5-5", "Claude Opus 5.5",
			[]string{"Enter", "-l Orchestrator", "Left", "Right", "Escape", "Escape"}, false},
		{"effort unavailable", false, true, false, "gemini-4-neon", "Gemini 4 Neon",
			[]string{"Enter", "-l Orchestrator", "Left", "Tab", "Left", "Left", "Left", "Left", "Left", "Left", "Left", "Left", "Escape", "Escape"}, false},
		{"panel did not open", true, false, false, "gemini-4-neon", "Gemini 4 Neon",
			[]string{"Enter", "Escape", "Escape"}, false},
	} {
		for _, bare := range []bool{false, true} {
			name := tc.name
			if bare {
				name += " on 1.5.15"
			}
			t.Run(name, func(t *testing.T) {
				f := newAgyPickerTestTarget(t)
				before := f.readCatalog(t)
				p := proto.ChatModelParams{Session: "ph-app-1", Agent: proto.AgentAgy, AgentPID: 200, Binding: before.Binding, Model: "orchestrator",
					Planner: &proto.ChatModelRole{ID: tc.planner, Effort: "medium"}, Executor: &proto.ChatModelRole{ID: "claude-sonnet-5-5", Effort: "high"}}
				panel := agyPickerPanelFixture{index: [2]int{1, 0}, level: [2]int{2, 3}, plannerStuck: tc.stuck, bare: bare}
				var handled int
				delay := f.s.chatDelay
				f.s.chatDelay = func(ctx context.Context, d time.Duration) error {
					keys := agyTestSentKeys(f.invoked(t))
					if len(keys) == 0 {
						writeTestFile(t, f.capture, agyPickerTestScreen("/model", beforeFooter))
					}
					for i := handled; i < len(keys); i++ {
						switch keys[i] {
						case "%1:Enter":
							if i == 0 {
								if tc.starts {
									agyTestStartConversation(t, f)
								}
								capture := agyPickerFixtureCapture(t, "m1_04_panel_open")
								if tc.absent {
									capture = agyPickerTestScreen("", beforeFooter)
								}
								writeTestFile(t, f.capture, capture)
							} else {
								writeTestFile(t, path.Join(f.home, ".gemini/antigravity-cli/settings.json"), `{"orchestrator":{"planner":"Gemini 4 Neon (Medium)","executor":"Claude Sonnet 5.5 (High)"}}`)
								writeTestFile(t, f.capture, agyPickerTestScreen("", afterFooter))
							}
						case "%1:Escape":
							if i > 0 && keys[i-1] == "%1:Escape" {
								writeTestFile(t, f.capture, agyPickerTestScreen("", beforeFooter))
							}
						default:
							panel.key(keys[i])
							writeTestFile(t, f.capture, panel.capture())
						}
					}
					handled = len(keys)
					return delay(ctx, d)
				}
				ctx := context.Background()
				got, err := f.s.chatModel(ctx, p)
				keys := agyTestSentKeys(f.invoked(t))
				wantKeys := make([]string, len(tc.wantKeys))
				for i, key := range tc.wantKeys {
					wantKeys[i] = "%1:" + key
				}
				if !slices.Equal(keys, wantKeys) || setupTestRead(t, f.pasted) != "/model" {
					t.Fatalf("keys = %v, want %v", keys, wantKeys)
				}
				if err != nil || got.Sent != tc.wantSent || got.Pasted {
					t.Fatalf("switch = %+v, %v", got, err)
				}
				if tc.wantSent {
					spec, _ := proto.LookupAgent(proto.AgentAgy)
					if !got.Current.ValidFor(spec) || got.Current.Planner.Name != tc.nameOfPlanner || got.Current.Executor.ID != p.Executor.ID || got.Current.Executor.Effort != p.Executor.Effort {
						t.Fatalf("commit current = %+v", got.Current)
					}
				} else if got.Reason != proto.ChatReasonUnknown || got.Current != nil {
					t.Fatalf("abort result = %+v", got)
				}
				if !tc.absent {
					read, err := f.s.chatModels(ctx, proto.ChatModelsParams{Session: p.Session, Agent: p.Agent, AgentPID: p.AgentPID})
					if err != nil || read.Orchestrator == nil || !slices.Equal(agyTestModelIDs(read.Orchestrator.Planners), []string{"gemini-4-neon", "gemini-4-argon"}) {
						t.Fatalf("observed candidates = %+v, %v", read.Orchestrator, err)
					}
				}
			})
		}
	}
}

// TestAgyPanelRealScreens reads agy 1.5.17's own panel: the focused level is
// bracketed like the focused model.
func TestAgyPanelRealScreens(t *testing.T) {
	carbon := agyPanelRole{name: "Gemini 4 Carbon", effort: "medium", index: 2, total: 4, focused: true, model: true}
	sonnet := agyPanelRole{name: "Claude Sonnet 5.5", effort: "high", index: 2, total: 2}
	for fixture, want := range map[string]agyPanelRoles{
		"orch_02_panel_planner": {planner: carbon, executor: sonnet},
		"orch_03_panel_effort":  {planner: agyPanelRole{name: carbon.name, effort: carbon.effort, index: 2, total: 4, focused: true}, executor: sonnet},
	} {
		pane, err := parseChatPaneCapture([]byte(agyPickerFixtureCapture(t, fixture)), true, true)
		if err != nil || pane.plainScreen() == nil {
			t.Fatalf("%s: %v", fixture, err)
		}
		if got := agyPanelRolesOf(pane.plainScreen()); got != want {
			t.Errorf("%s: roles = %+v, want %+v", fixture, got, want)
		}
	}
	for row, effort := range map[string]string{
		"▸ Planner      Gemini 4 Carbon       2 of 4    Effort  ◂ ●━━━◉───○ ▸ [medium]": "medium",
		"▸ Planner      Gemini 4 Carbon       2 of 4    Effort  ◂ ●━━━◉───○ ▸ medium":   "medium",
		"▸ Planner      Gemini 4 Carbon       2 of 4    Effort  ◂ ●━━━◉───○ ▸ [medium":  "",
	} {
		if _, role := parseAgyPanelRole(row); role.effort != effort {
			t.Errorf("parseAgyPanelRole(%q) effort = %q, want %q", row, role.effort, effort)
		}
	}
}

func TestAgyPanelUnderAPrompt(t *testing.T) {
	panel := agyPickerPanelFixture{index: [2]int{1, 0}, level: [2]int{2, 3}}
	read := func(rows []string) agyPanelRoles {
		capture := fmt.Sprintf("100 0 0 120 %d 0 0 0 %%1 1\n", len(rows)) + strings.Join(rows, "\n") + "\n"
		pane, err := parseChatPaneCapture([]byte(capture), true, true)
		if err != nil || pane.plainScreen() == nil {
			t.Fatalf("capture: %v", err)
		}
		return agyPanelRolesOf(pane.plainScreen())
	}
	rows := strings.Split(strings.TrimSuffix(panel.capture(), "\n"), "\n")[1:]
	if roles := read(rows); roles.planner.index == 0 || roles.executor.index == 0 {
		t.Fatal("the panel alone was not read")
	}
	// The panel's text still in view above a prompt: the next key would answer it (§6.23).
	prompt := append(slices.Clone(rows), strings.Repeat("─", 120), "Requesting permission for: run_command", "> 1. Yes")
	if roles := read(prompt); roles.planner.index != 0 || roles.executor.index != 0 {
		t.Fatal("a panel was read over a prompt")
	}
}

func TestAgyPickerByNameOfAnIDOnlyModel(t *testing.T) {
	// "solo<TAB>solo" leaves no separate name (§6.27); the footer shows the id.
	catalog := agyPickerCatalog{models: []proto.ChatModelOption{{ID: "solo"}, {ID: "gemini-4-neon", Name: "Gemini 4 Neon"}}}
	for name, want := range map[string]string{"solo": "solo", "Gemini 4 Neon": "gemini-4-neon", "gemini-4-neon": "", "": ""} {
		if got := catalog.byName(name).ID; got != want {
			t.Errorf("byName(%q) = %q, want %q", name, got, want)
		}
	}
}
