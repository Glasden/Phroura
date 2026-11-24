package e2e

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"phroura/internal/drive"
)

const turnedOff = "sub-agents are turned off"

// subagentSettings adds the page's own section to what spawnPresets wrote.
func (r *rig) subagentSettings(section map[string]any) {
	r.t.Helper()
	file := filepath.Join(r.data, "settings.json")
	raw, err := os.ReadFile(file)
	if err != nil {
		r.t.Fatal(err)
	}
	var settings map[string]any
	if err := json.Unmarshal(raw, &settings); err != nil {
		r.t.Fatal(err)
	}
	settings["subagents"] = section
	raw, err = json.Marshal(settings)
	if err != nil {
		r.t.Fatal(err)
	}
	if err := os.WriteFile(file, raw, 0o644); err != nil {
		r.t.Fatal(err)
	}
}

// TestSubagentSwitch flips ADR-0018's main switch in a real window with a card
// waiting: the card ends and its parent reads why, which is not a denial; the
// helper's two commands say the same, no other card comes, and the switch back on
// is all it takes. The setting stays on disk.
func TestSubagentSwitch(t *testing.T) {
	r := newRig(t)
	r.spawnPresets()
	w := r.connect(session)
	w.FocusOn("the terminal", isTerm(session))

	if out := r.srv.inPane(session, helper+" presets").expect(0); !strings.Contains(out, "reply") {
		t.Errorf("presets printed %q", out)
	}
	waiting := r.srv.inPane(session, spawnCmd("reply", "waiting", "", "--join"))
	w.Shown("the card", drive.ByLabel(tx.CardSpawnCount(1)))

	toggle := drive.ByLabel(tx.SettingsSubMasterLabel())
	w.Click(drive.ByLabel(tx.SidebarSettings()).Role("button"))
	w.Click(drive.ByLabel(tx.SettingsSubagents()).Role("button"))
	w.Click(toggle)

	if out := waiting.expect(4); !strings.Contains(out, turnedOff) {
		t.Errorf("the parent of the card that ended read %q", out)
	}
	if out := r.srv.inPane(session, helper+" presets").expect(4); !strings.Contains(out, turnedOff) {
		t.Errorf("presets, turned off, printed %q", out)
	}
	if out := r.srv.inPane(session, spawnCmd("reply", "refused", "", "--join")).expect(4); !strings.Contains(out, turnedOff) {
		t.Errorf("spawn, turned off, printed %q", out)
	}
	w.Gone("the refused child's row", sessionRow("refused"))

	file := filepath.Join(r.data, "settings.json")
	r.srv.until("the setting on disk", func() bool {
		raw, err := os.ReadFile(file)
		return err == nil && strings.Contains(strings.ReplaceAll(string(raw), " ", ""), `"enabled":false`)
	})

	// Back on, the same request gets its card, which shows with the sessions.
	w.Click(toggle)
	w.Click(drive.ByLabel(tx.SettingsBack()).Role("button"))
	again := r.srv.inPane(session, spawnCmd("reply", "again", "", "--join 2>/dev/null"))
	w.answerSpawn(1, tx.CardAllow())
	if out := again.expect(0); out != theReply {
		t.Errorf("spawn --join printed %q", out)
	}
}

// TestPresetPage opens a preset's editor by its row and by its chevron, a
// built-in one and one written by hand, and goes back to the list by the title
// (ADR-0105): the row goes in the middle of its own frame, and the window has to
// outlive it. Row and chevron share a label, in that order.
func TestPresetPage(t *testing.T) {
	r := newRig(t)
	r.spawnPresets()
	w := r.connect(session)
	w.Click(drive.ByLabel(tx.SidebarSettings()).Role("button"))
	w.Click(drive.ByLabel(tx.SettingsPresets()).Role("button"))

	save := drive.ByLabel(tx.SettingsSubSave())
	back := drive.ByLabel(tx.SettingsBackTo(tx.SettingsPresets())).Role("button")
	for _, name := range []string{"default", "tui"} {
		edit := drive.ByLabel(tx.SettingsSubEditFor("Claude Code", name)).Role("button")
		for which := range 2 {
			tree, err := w.C.Tree()
			if err != nil {
				t.Fatal(err)
			}
			found := tree.Find(edit)
			if len(found) != 2 {
				t.Fatalf("%s found %d elements", edit, len(found))
			}
			x, y, ok := found[which].Center()
			if !ok || found[which].Has("offscreen") {
				t.Fatalf("%s %d is not on the screen: %+v", edit, which, found[which])
			}
			w.ClickAt(x, y)
			w.Shown("the editor of "+name, save)
			w.Click(back)
			w.Gone("the editor of "+name, save)
		}
	}
}

// TestPresetVisibility runs ADR-0018's rule for one kind of caller against the
// real snapshot: a shell sees everything; the same pane with a process of an agent's
// name in it sees what the rule lists, and asking for anything else reads exactly as
// a preset that does not exist, with no card.
func TestPresetVisibility(t *testing.T) {
	r := newRig(t)
	r.spawnPresets()
	r.subagentSettings(map[string]any{"visibility": map[string]any{"claude": []string{"codex/reply"}}})
	w := r.connect(session)
	w.FocusOn("the terminal", isTerm(session))
	srv := r.srv

	if out := srv.inPane(session, helper+" presets").expect(0); !strings.Contains(out, "later") {
		t.Errorf("a shell should see every preset: %q", out)
	}
	missing := srv.inPane(session, spawnCmd("nosuch", "x", "", "")).expect(6)

	// A shell under an agent's name: what the helper tells the agent from.
	srv.must(`mkdir -p "$HOME/e2e" && cp "$(command -v sh)" "$HOME/e2e/claude"`)
	srv.must("tmux send-keys -t " + paneTarget(session) + " -l " + shellQuote(`"$HOME/e2e/claude"`))
	srv.must("tmux send-keys -t " + paneTarget(session) + " Enter")
	srv.until("the agent in the snapshot", func() bool {
		return !strings.Contains(srv.inPane(session, helper+" presets").expect(0), "later")
	})
	if out := srv.inPane(session, helper+" presets").expect(0); !strings.Contains(out, "reply") {
		t.Errorf("the preset the rule lists is missing: %q", out)
	}

	hidden := srv.inPane(session, spawnCmd("later", "x", "", "")).expect(6)
	same := strings.ReplaceAll(strings.TrimSpace(missing), "nosuch", "later")
	if strings.TrimSpace(hidden) != same {
		t.Errorf("a hidden preset read %q, one that does not exist %q", hidden, same)
	}
	w.Gone("a card", drive.ByLabel(tx.CardSpawnCount(1)))

	allowed := srv.inPane(session, spawnCmd("reply", "listed", "", "--join 2>/dev/null"))
	w.answerSpawn(1, tx.CardAllow())
	if out := allowed.expect(0); out != theReply {
		t.Errorf("spawn --join printed %q", out)
	}
}

// TestSpawnAutoClose waits out the shortest of the settings: a child that ended,
// which nobody opened, goes from the server and from the left column, and its reply
// stays readable. Five minutes of real time, so -test.short leaves it out.
func TestSpawnAutoClose(t *testing.T) {
	if testing.Short() {
		t.Skip("takes five minutes")
	}
	r := newRig(t)
	r.spawnPresets()
	r.subagentSettings(map[string]any{"autoClose": "5m"})
	w := r.connect(session)
	w.FocusOn("the terminal", isTerm(session))
	srv := r.srv

	started := srv.inPane(session, spawnCmd("reply", "brief", "", ""))
	w.answerSpawn(1, tx.CardAllow())
	child := spawnedIn(t, started.expect(0), 1)[0]
	if out := srv.inPane(session, helper+" join "+child.id+" 2>/dev/null").expect(0); out != theReply {
		t.Errorf("join printed %q", out)
	}
	w.Shown("the child's row", sessionRow(child.name))
	ended := time.Now()

	time.Sleep(4*time.Minute + 30*time.Second)
	if !srv.hasSession(child.session) {
		t.Fatalf("the child closed after %s, before its time", time.Since(ended))
	}
	deadline := ended.Add(6 * time.Minute)
	for srv.hasSession(child.session) {
		if time.Now().After(deadline) {
			t.Fatal("the child is still there after six minutes")
		}
		time.Sleep(2 * time.Second)
	}
	w.Gone("the child's row", sessionRow(child.name))
	if out := srv.inPane(session, helper+" join "+child.id+" 2>/dev/null").expect(0); out != theReply {
		t.Errorf("join after closing printed %q", out)
	}
}
