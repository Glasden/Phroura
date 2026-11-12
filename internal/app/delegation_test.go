package app

import (
	"slices"
	"testing"
	"time"

	"github.com/egoist/mygo/ui"

	"phroura/internal/localstate"
	"phroura/internal/panes"
	"phroura/internal/proto"
	"phroura/internal/ui/view"
	"phroura/internal/ui/widget"
)

// TestSendDoesNotTakeOverTheKeyboard: a delegation's next round closes the
// previous round's session and starts another (§7.8). The user typing in the
// parent's terminal keeps the keyboard, the tab shown stays, and the new
// session is not attached, even when the previous round was on screen
// (invariant 4).
func TestSendDoesNotTakeOverTheKeyboard(t *testing.T) {
	h := newHarness(t)
	before := appSpawnSnapshot()
	before.Sessions = append(before.Sessions, proto.TmuxSession{Name: "ph-work-1", ID: "$5", Created: "2026-11-08T10:00:00Z", Path: "/srv/work",
		Spawn: &proto.TmuxSpawn{ID: "sp_00112233445566aa", Parent: "$3", Name: "auth", State: proto.SpawnStateIdle, Round: 1}})
	h.a.applyTmux(before)
	h.a.m.Terminal = func(ctx *ui.Context, slot ui.Element, session string) ui.Element {
		var terminal ui.Element
		slot.Children(func() { terminal = ui.Box(ctx).Fill().Label("terminal " + session).Focusable() })
		return terminal
	}
	h.a.m.Shown = "ph-app-1"
	h.a.m.Mounted = []string{"ph-app-1", "ph-work-1"}
	layout := panes.New([]string{"ph-app-1"}, "ph-app-1")
	layout.Split("ph-app-1", "ph-work-1", panes.Right)
	layout.SetFocus("ph-app-1")
	h.a.m.RestoreTabs(layout, layout.Members(), "ph-app-1")
	h.frame()
	h.frame()
	if !h.tt.Focused("terminal ph-app-1") {
		t.Fatal("the parent's terminal did not start focused")
	}

	after := appSpawnSnapshot()
	after.Sessions = append(after.Sessions, proto.TmuxSession{Name: "ph-work-2", ID: "$7", Created: "2026-11-08T10:20:00Z", Path: "/srv/work",
		Spawn: &proto.TmuxSpawn{ID: "sp_00112233445566bb", Parent: "$3", Name: "auth", State: proto.SpawnStateRunning, Round: 2}})
	h.a.applyTmux(after)
	h.frame()
	h.frame()
	if h.a.m.Shown != "ph-app-1" || !h.tt.Focused("terminal ph-app-1") {
		t.Fatalf("the next round moved the keyboard: shown %q", h.a.m.Shown)
	}
	if h.a.terminals["ph-work-2"] != nil || slices.Contains(h.a.m.Mounted, "ph-work-2") {
		t.Fatal("the next round's session was attached without the user")
	}
	if row := h.a.row(t, "ph-work-2"); row.Parent != "ph-app-1" || row.Child != "auth" {
		t.Fatalf("next round's row %+v", row)
	}
}

// TestSendInputFloorTracking: what the user types or pastes into a session is
// what raises a delegation's next round to a card (§5.3); entries the floor no
// longer needs go.
func TestSendInputFloorTracking(t *testing.T) {
	h := newHarness(t)
	spawner := connectionSpawner{app: h.a}
	if !spawner.LastInput("ph-work-1").IsZero() {
		t.Fatal("input before any was typed")
	}
	h.a.noteInput("")
	h.a.noteInput("ph-work-1")
	if at := spawner.LastInput("ph-work-1"); time.Since(at) > time.Second {
		t.Fatalf("input at %v", at)
	}
	h.a.spawnMu.Lock()
	h.a.inputAt["ph-old-1"] = time.Now().Add(-11 * time.Minute)
	h.a.spawnMu.Unlock()
	h.a.noteInput("ph-work-1")
	if !spawner.LastInput("ph-old-1").IsZero() || len(h.a.inputAt) != 1 {
		t.Fatal("stale input entries were kept")
	}
}

// TestPresetFingerprintAndDelegateLines: the fingerprint changes with what a
// delegation would run and not with what it does not; the delegation lines and
// what the preset says reach the channel (§5.5).
func TestPresetFingerprintAndDelegateLines(t *testing.T) {
	base := view.ResolvedPreset{Kind: proto.AgentClaude, Mode: proto.SpawnModeTUI, Command: "claude", Resume: "claude --resume {id}",
		DelegateCommand: "claude --disallowedTools AskUserQuestion", DelegateResume: "claude --disallowedTools AskUserQuestion --resume {id}", SystemPayload: "rules"}
	fp := presetFingerprint(base)
	if !proto.ValidPresetFp(fp) || presetFingerprint(base) != fp {
		t.Fatalf("fingerprint %q", fp)
	}
	for name, change := range map[string]func(*view.ResolvedPreset){
		"kind":    func(p *view.ResolvedPreset) { p.Kind = proto.AgentCodex },
		"mode":    func(p *view.ResolvedPreset) { p.Mode = proto.SpawnModeExec },
		"command": func(p *view.ResolvedPreset) { p.DelegateCommand += " --model opus" },
		"resume":  func(p *view.ResolvedPreset) { p.DelegateResume += " --x" },
		"system":  func(p *view.ResolvedPreset) { p.SystemPayload = "other" },
	} {
		p := base
		change(&p)
		if presetFingerprint(p) == fp {
			t.Errorf("%s: fingerprint did not change", name)
		}
	}
	p := base
	p.Description, p.Level = "described", "auto"
	if presetFingerprint(p) != fp {
		t.Error("fingerprint changed with what the delegation does not run")
	}

	h := newHarness(t)
	h.a.m.Settings.Subagents.Presets = []view.Preset{
		{Name: "impl", Kind: proto.AgentClaude, Mode: proto.SpawnModeTUI, Model: "opus", Effort: "high"},
		{Name: "raw", Kind: proto.AgentClaude, Mode: proto.SpawnModeExec, Command: "wrapper", Model: "bad model"},
	}
	h.a.syncSettings()
	for _, sp := range (connectionSpawner{app: h.a}).Settings().Presets {
		switch sp.Name {
		case "impl":
			if sp.Model != "opus" || sp.Effort != "high" || !proto.ValidPresetFp(sp.Fp) ||
				sp.DelegateCommand != sp.Command+" --disallowedTools AskUserQuestion" || sp.DelegateResume == sp.Resume {
				t.Fatalf("impl %+v", sp)
			}
		case "raw":
			if sp.Model != "" || sp.DelegateCommand != "wrapper" {
				t.Fatalf("raw %+v", sp)
			}
		}
	}
}

// TestDelegationRows: a delegated child's row carries its round and verdict, and
// its parent's counts the results nobody picked up (ADR-0027). A child's own row
// never counts itself, a verdict this build does not know shows none, and a
// child that is no delegation has neither.
func TestDelegationRows(t *testing.T) {
	snap := appSpawnSnapshot()
	for i, tc := range []struct {
		name, verdict string
		round         int
		unread        bool
	}{
		{"auth", proto.VerdictClaimed, 3, true},
		{"docs", proto.VerdictNeedsUser, 1, false},
		{"lint", "a later verdict", 2, true},
		{"plain", "", 0, true},
	} {
		snap.Sessions = append(snap.Sessions, proto.TmuxSession{Name: "ph-app-child-" + tc.name, ID: "$1" + string(rune('0'+i)), Path: "/srv/parent",
			Spawn: &proto.TmuxSpawn{ID: "sp_0123456789abcde" + string(rune('0'+i)), Parent: "$3", Name: tc.name, State: proto.SpawnStateIdle, Round: tc.round, Verdict: tc.verdict, Unread: tc.unread}})
	}
	rows := map[string]widget.Session{}
	for _, g := range groupSessions(snap, "", nil, false, nil, localstate.Projects{}, nil) {
		for _, s := range g.Sessions {
			rows[s.Child+s.Name] = s
		}
	}
	if p := rows["ph-app-1"]; p.Unclaimed != 2 {
		t.Fatalf("parent counts %d unclaimed results, want 2 (a child that is no delegation does not count)", p.Unclaimed)
	}
	for key, want := range map[string]widget.Session{
		"auth" + "ph-app-child-auth":   {Round: 3, Verdict: widget.SessionVerdictClaimed},
		"docs" + "ph-app-child-docs":   {Round: 1, Verdict: widget.SessionVerdictNeedsUser},
		"lint" + "ph-app-child-lint":   {Round: 2, Verdict: widget.SessionVerdictNone},
		"plain" + "ph-app-child-plain": {},
	} {
		got := rows[key]
		if got.Round != want.Round || got.Verdict != want.Verdict || got.Unclaimed != 0 {
			t.Errorf("%s: round %d verdict %d unclaimed %d", key, got.Round, got.Verdict, got.Unclaimed)
		}
	}
	// Every verdict of protocol §7.8 has its words.
	for _, v := range []string{proto.VerdictWorking, proto.VerdictNeedsUser, proto.VerdictDone, proto.VerdictClaimed, proto.VerdictUnmet,
		proto.VerdictPartial, proto.VerdictQuestion, proto.VerdictFailed, proto.VerdictNoReport, proto.VerdictNoReply,
		proto.VerdictInterrupted, proto.VerdictCrashed, proto.VerdictClosed} {
		if view.SessionVerdictOf(v) == widget.SessionVerdictNone {
			t.Errorf("verdict %q shows none", v)
		}
	}
}

// TestTypedInputWithoutKey: what an input method commits reaches the PTY with no
// key event, so the PTY's writer notes it as typing (§5.3); what the terminal
// writes by itself does not count, and the PTY keeps its Resize for the view.
func TestTypedInputWithoutKey(t *testing.T) {
	for _, typed := range []string{"x", "中文", "\r", "\x03"} {
		if !typedInput([]byte(typed)) {
			t.Errorf("%q was not typing", typed)
		}
	}
	for _, own := range []string{"", "\x1b[I", "\x1b[O", "\x1b[?62;22c", "\x1b[12;1R", "\x1b]11;rgb:0000/0000/0000\x1b\\", "\x1b[<0;10;5M", "\x1b[200~text\x1b[201~"} {
		if typedInput([]byte(own)) {
			t.Errorf("%q counted as typing", own)
		}
	}
	var _ interface{ Resize(cols, rows int) error } = typedConn{}
}
