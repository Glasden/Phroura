package view

import (
	"reflect"
	"slices"
	"testing"
	"time"

	"github.com/egoist/mygo/ui"

	"phroura/internal/proto"
	"phroura/internal/ui/locales"
	"phroura/internal/ui/theme"
	"phroura/internal/ui/uitest"
)

func TestQuickButtonsShellOrderAndUnknown(t *testing.T) {
	tx := locales.In("en")
	var got []Action
	tt, m, _ := run(t, func(now time.Time) *Model {
		m := mainModel(t, "en", now, false)
		m.Settings.Quick = []string{AgentCodex, "future-agent", QuickShell, AgentClaude}
		m.Do = func(a Action) { got = append(got, a) }
		return m
	})
	labels := []string{tx.SidebarNewAgentSession("Codex"), tx.SidebarNewShellSession(), tx.SidebarNewAgentSession("Claude Code")}
	hoverText(t, tt, "atlas-web")
	last := float32(-1)
	for _, label := range labels {
		rect, ok := tt.Find(label)
		if !ok || rect.X <= last {
			t.Fatalf("quick button missing or out of order: %s", label)
		}
		last = rect.X
	}
	uitest.Save(t, tt, "settings-quick-buttons")
	if err := tt.Click(tx.SidebarNewShellSession()); err != nil {
		t.Fatal(err)
	}
	want := Action{Kind: DoNewSession, Project: "atlas-web", Dir: "/home/dev/atlas-web"}
	if len(got) != 1 || got[0] != want {
		t.Fatalf("shell actions %v", got)
	}
	m.NoTmux = true
	tt.Frame()
	// All shortcut buttons have the same disabled explanation without tmux.
	_ = tt.Click(tx.SidebarNoTmuxDisabled())
	if len(got) != 1 {
		t.Fatal("disabled quick button dispatched an action")
	}
}

// TestQuickOrdersNewCards checks the new-session popover's cards: the projects'
// rows in their order, then the rest, and the first on the rows offered first.
func TestQuickOrdersNewCards(t *testing.T) {
	tx := locales.In("en")
	for _, tc := range []struct {
		quick []string
		kinds []string
		first string
	}{
		{[]string{AgentCodex, AgentClaude}, []string{AgentCodex, AgentClaude, proto.AgentPi, proto.AgentAgy, proto.AgentOpenCode, QuickShell}, AgentCodex},
		{[]string{QuickShell, AgentClaude}, []string{QuickShell, AgentClaude, AgentCodex, proto.AgentPi, proto.AgentAgy, proto.AgentOpenCode}, QuickShell},
		{[]string{"future", AgentClaude}, []string{AgentClaude, AgentCodex, proto.AgentPi, proto.AgentAgy, proto.AgentOpenCode, QuickShell}, AgentClaude},
		{[]string{"future"}, []string{AgentClaude, AgentCodex, proto.AgentPi, proto.AgentAgy, proto.AgentOpenCode, QuickShell}, QuickShell},
		{[]string{}, []string{AgentClaude, AgentCodex, proto.AgentPi, proto.AgentAgy, proto.AgentOpenCode, QuickShell}, QuickShell},
	} {
		s := Settings{Agents: DefaultAgents(), Quick: tc.quick}
		var kinds []string
		for _, e := range quickAll(&s, tx) {
			kinds = append(kinds, e.Kind)
		}
		if !slices.Equal(kinds, tc.kinds) {
			t.Errorf("quick %v: cards %v, want %v", tc.quick, kinds, tc.kinds)
		}
		if first := quickFirst(&s); first != tc.first {
			t.Errorf("quick %v: first %q, want %q", tc.quick, first, tc.first)
		}
	}
}

func TestQuickPlace(t *testing.T) {
	for _, tc := range []struct {
		quick []string
		kind  string
		at    int
		want  []string
	}{
		// From the tray: before the slot, or at the end of a short row.
		{[]string{"a", "b"}, "x", 0, []string{"x", "a", "b"}},
		{[]string{"a"}, "x", 2, []string{"a", "x"}},
		{nil, "x", 1, []string{"x"}},
		// From the tray onto a full row: takes the slot's place.
		{[]string{"a", "b", "c"}, "x", 1, []string{"a", "x", "c"}},
		{[]string{"a", "b", "c"}, "x", 5, []string{"a", "b", "x"}},
		// Within the row: moves there.
		{[]string{"a", "b", "c"}, "a", 2, []string{"b", "c", "a"}},
		{[]string{"a", "b", "c"}, "c", 0, []string{"c", "a", "b"}},
		{[]string{"a", "b", "c"}, "b", 1, []string{"a", "b", "c"}},
		{[]string{"a", "b"}, "a", 2, []string{"b", "a"}},
	} {
		in := slices.Clone(tc.quick)
		if got := quickPlace(tc.quick, tc.kind, tc.at); !reflect.DeepEqual(got, tc.want) {
			t.Errorf("quickPlace(%v, %s, %d) = %v, want %v", tc.quick, tc.kind, tc.at, got, tc.want)
		}
		if !reflect.DeepEqual(tc.quick, in) {
			t.Errorf("quickPlace changed its input %v", in)
		}
	}
	if got := quickRemove([]string{"a", "b"}, "a"); !reflect.DeepEqual(got, []string{"b"}) {
		t.Errorf("quickRemove = %v", got)
	}
}

// palette renders the Agents group's palette alone, wide enough for the
// preview beside it.
func palette(t *testing.T, m *Model) *ui.Tester {
	return uitest.New(t, en, 1000, 300, func(c *ui.Context, tok *theme.Tokens) {
		ui.Column(c).Fill().Background(tok.Color.Stage).Padding(24).Children(func() { quickPalette(c, tok, m) })
	})
}

func TestQuickPaletteClick(t *testing.T) {
	tx := locales.In("en")
	m := &Model{Settings: Settings{Agents: DefaultAgents(), Quick: []string{AgentClaude, AgentCodex}}}
	tt := palette(t, m)
	if !tt.HasText(tx.SettingsQuickEmpty()) {
		t.Fatal("the free slot does not say it is empty")
	}
	// A chip in the tray goes to the row's end.
	if err := tt.Click("pi"); err != nil {
		t.Fatal(err)
	}
	if want := []string{AgentClaude, AgentCodex, "pi"}; !reflect.DeepEqual(m.Settings.Quick, want) {
		t.Fatalf("tray click: %v", m.Settings.Quick)
	}
	// The row is full: the shell stays in the tray.
	_ = tt.Click(tx.NewSessionShell())
	if len(m.Settings.Quick) != MaxQuick {
		t.Fatalf("a full row took another: %v", m.Settings.Quick)
	}
	uitest.Save(t, tt, "settings-quick-full")
	// A chip on the row goes back to the tray.
	if err := tt.Click("Codex"); err != nil {
		t.Fatal(err)
	}
	if want := []string{AgentClaude, "pi"}; !reflect.DeepEqual(m.Settings.Quick, want) {
		t.Fatalf("row click: %v", m.Settings.Quick)
	}
	m.Settings.Quick = nil
	tt.Frame()
	for _, name := range []string{"Claude Code", "Codex", "pi", tx.NewSessionShell()} {
		if !tt.HasText(name) {
			t.Fatalf("emptied row: %s is not in the tray", name)
		}
	}
	// A kind this terminal does not know keeps its slot, and can go.
	m.Settings.Quick = []string{"future", AgentClaude}
	tt.Frame()
	if err := tt.Click("Agent"); err != nil {
		t.Fatal(err)
	}
	if want := []string{AgentClaude}; !reflect.DeepEqual(m.Settings.Quick, want) {
		t.Fatalf("unknown kind: %v", m.Settings.Quick)
	}
	m.Settings.Agents = m.Settings.Agents[:2]
	m.Settings.Quick = []string{AgentClaude, AgentCodex, QuickShell}
	tt.Frame()
	if !tt.HasText(tx.SettingsQuickPoolEmpty()) {
		t.Fatal("the empty tray says nothing")
	}
}

// middle returns the middle of what shows s.
func middle(t *testing.T, tt *ui.Tester, s string) (float32, float32) {
	t.Helper()
	r, ok := tt.Find(s)
	if !ok {
		t.Fatalf("%q is not shown", s)
	}
	return r.X + r.W/2, r.Y + r.H/2
}

// drag drags what shows from onto (x, y) in steps, as a pointer does.
func drag(t *testing.T, tt *ui.Tester, from string, x, y float32) {
	t.Helper()
	fx, fy := middle(t, tt, from)
	tt.Press(fx, fy)
	for i := 1; i <= 4; i++ {
		f := float32(i) / 4
		tt.Move(fx+(x-fx)*f, fy+(y-fy)*f)
	}
	tt.Release(x, y)
	tt.Frame()
}

func TestQuickPaletteDrag(t *testing.T) {
	tx := locales.In("en")
	m := &Model{Settings: Settings{Agents: DefaultAgents(), Quick: []string{AgentClaude, AgentCodex}}}
	tt := palette(t, m)
	// From the tray onto the first slot: before it.
	x, y := middle(t, tt, "Claude Code")
	drag(t, tt, "pi", x, y)
	if want := []string{"pi", AgentClaude, AgentCodex}; !reflect.DeepEqual(m.Settings.Quick, want) {
		t.Fatalf("tray to slot: %v", m.Settings.Quick)
	}
	// From the tray onto a full row: swaps with the slot.
	x, y = middle(t, tt, "Codex")
	drag(t, tt, tx.NewSessionShell(), x, y)
	if want := []string{"pi", AgentClaude, QuickShell}; !reflect.DeepEqual(m.Settings.Quick, want) {
		t.Fatalf("tray to full row: %v", m.Settings.Quick)
	}
	// Within the row: to the last slot.
	x, y = middle(t, tt, tx.NewSessionShell())
	drag(t, tt, "pi", x, y)
	if want := []string{AgentClaude, QuickShell, "pi"}; !reflect.DeepEqual(m.Settings.Quick, want) {
		t.Fatalf("reorder: %v", m.Settings.Quick)
	}
	// Back to the tray: off the row.
	x, y = middle(t, tt, "Codex")
	drag(t, tt, "Claude Code", x+60, y)
	if want := []string{QuickShell, "pi"}; !reflect.DeepEqual(m.Settings.Quick, want) {
		t.Fatalf("to tray: %v", m.Settings.Quick)
	}
	// Into an empty slot: the row's end.
	x, y = middle(t, tt, tx.SettingsQuickEmpty())
	drag(t, tt, "Codex", x, y)
	if want := []string{QuickShell, "pi", AgentCodex}; !reflect.DeepEqual(m.Settings.Quick, want) {
		t.Fatalf("to empty slot: %v", m.Settings.Quick)
	}
	// Escape gives a drag up.
	fx, fy := middle(t, tt, "pi")
	tt.Press(fx, fy)
	tt.Move(fx+20, fy+30)
	tt.Move(fx+40, fy+60)
	tt.Key(0, ui.KeyEscape)
	tt.Release(fx+40, fy+60)
	tt.Frame()
	if want := []string{QuickShell, "pi", AgentCodex}; !reflect.DeepEqual(m.Settings.Quick, want) {
		t.Fatalf("escaped drag changed the row: %v", m.Settings.Quick)
	}
}

func TestQuickPaletteMenu(t *testing.T) {
	tx := locales.In("en")
	m := &Model{Settings: Settings{Agents: DefaultAgents(), Quick: []string{AgentClaude, AgentCodex}}}
	tt := palette(t, m)
	choose := func(chip, item string) {
		t.Helper()
		if err := tt.RightClick(chip); err != nil {
			t.Fatal(err)
		}
		if err := tt.Click(item); err != nil {
			t.Fatal(err)
		}
	}
	choose("Claude Code", tx.SettingsQuickRight())
	if want := []string{AgentCodex, AgentClaude}; !reflect.DeepEqual(m.Settings.Quick, want) {
		t.Fatalf("move right: %v", m.Settings.Quick)
	}
	choose("Claude Code", tx.SettingsQuickLeft())
	if want := []string{AgentClaude, AgentCodex}; !reflect.DeepEqual(m.Settings.Quick, want) {
		t.Fatalf("move left: %v", m.Settings.Quick)
	}
	choose("pi", tx.SettingsQuickAdd())
	choose("Codex", tx.SettingsQuickRemove())
	if want := []string{AgentClaude, "pi"}; !reflect.DeepEqual(m.Settings.Quick, want) {
		t.Fatalf("add and remove: %v", m.Settings.Quick)
	}
	// What cannot be done is off: the first chip does not move left.
	_ = tt.RightClick("Claude Code")
	_ = tt.Click(tx.SettingsQuickLeft())
	if want := []string{AgentClaude, "pi"}; !reflect.DeepEqual(m.Settings.Quick, want) {
		t.Fatalf("disabled item acted: %v", m.Settings.Quick)
	}
}

// TestQuickMoreOpensNewSession: a project header's … opens the new-session
// popover under it with that project chosen, not the shown session's, and
// the coordinator's card in it (ADR-0135); it shows with every agent on the row.
func TestQuickMoreOpensNewSession(t *testing.T) {
	tx := locales.In("en")
	var got []Action
	tt, m, _ := run(t, func(now time.Time) *Model {
		m := mainModel(t, "en", now, false)
		m.Settings.Quick = []string{AgentClaude}
		m.Host.State = ConnConnected
		m.CoordinatorSynced = true
		m.Do = func(a Action) { got = append(got, a) }
		return m
	})
	const api = "/home/dev/atlas-api"
	if g, ok := m.groupOf(m.Shown); !ok || g.Dir == api {
		t.Fatalf("the shown session is in %q", g.Dir)
	}
	// The first … found is the first project's: atlas-api's lies in the same
	// column, on its header's line.
	hoverText(t, tt, "atlas-web")
	dots, ok := tt.Find(tx.SidebarMoreShortcuts())
	if !ok {
		t.Fatal("no … on the header")
	}
	more := func() {
		t.Helper()
		hoverText(t, tt, "atlas-api")
		name, _ := tt.Find("atlas-api")
		tt.ClickAt(dots.X+dots.W/2, name.Y+name.H/2)
		tt.Frame()
		tt.Frame()
	}
	more()
	if !newShowsAt(m, projectNewAt{api}) || m.forms.form.dir != api {
		t.Fatalf("the … opened %v at %q", m.forms.newAt, m.forms.form.dir)
	}
	for _, s := range []string{tx.NewSessionProject(), tx.NewSessionRun(), api, "Codex", "pi", "Antigravity", "OpenCode", tx.NewSessionCoordinator()} {
		if !tt.HasText(s) {
			t.Fatalf("the popover lacks %q: %q", s, tt.Texts())
		}
	}
	uitest.Save(t, tt, "sidebar-more-popover")
	if err := tt.Click(tx.SidebarNewShellSession()); err != nil {
		t.Fatal(err)
	}
	tt.Frame()
	if len(got) != 1 || got[0].Kind != DoNewSession || got[0].Agent != "" || got[0].Project != "atlas-api" || got[0].Dir != api {
		t.Fatalf("shell from the …'s popover: %+v", got)
	}
	if newShowsAt(m, projectNewAt{api}) {
		t.Fatal("the popover stayed")
	}
	got = nil
	more()
	if err := tt.Click(tx.NewSessionCoordinatorLabel("Claude Code")); err != nil {
		t.Fatal(err)
	}
	tt.Frame()
	if len(got) != 1 || got[0].Kind != DoNewCoordinatorSession || got[0].Agent != proto.AgentClaude || got[0].Dir != api {
		t.Fatalf("coordinator from the …'s popover: %+v", got)
	}
	// With every agent and the shell on the row, the … stays: the popover
	// still has the coordinator's card and the worktrees.
	m.Settings.Agents = m.Settings.Agents[:2]
	m.Settings.Quick = []string{AgentClaude, AgentCodex, QuickShell}
	tt.Frame()
	hoverText(t, tt, "atlas-api")
	if !tt.HasText(tx.SidebarMoreShortcuts()) {
		t.Fatal("no … with every agent on the row")
	}
}
