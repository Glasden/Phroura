package view

import (
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/egoist/mygo/ui"

	"phroura/internal/proto"
	"phroura/internal/ui/locales"
	"phroura/internal/ui/widget"
)

// chatBarSays reports whether a text on screen holds s.
func chatBarSays(tt *ui.Tester, s string) bool {
	return slices.ContainsFunc(tt.Texts(), func(x string) bool { return strings.Contains(x, s) })
}

// TestChatBarFit: the bar hides from the middle out, the innermost item of the
// half that reaches further in going first, the left's on a tie (ADR-0104).
func TestChatBarFit(t *testing.T) {
	for _, tc := range []struct {
		name        string
		left, right []float32
		avail       float32
		nl, nr      int
	}{
		{"all fit", []float32{40, 60}, []float32{30}, 200, 2, 1},
		// 40+5+60 + 10 + 30 = 145.
		{"exactly", []float32{40, 60}, []float32{30}, 145, 2, 1},
		{"the left reaches further in", []float32{40, 60}, []float32{30}, 144, 1, 1},
		// A tie: two each, the left's inner one goes first.
		{"a tie", []float32{20, 20}, []float32{20, 20}, 90, 1, 2},
		{"then the right's", []float32{20, 20}, []float32{20, 20}, 60, 1, 1},
		{"one left", []float32{20, 20}, []float32{20, 20}, 25, 0, 1},
		{"no room", []float32{20}, []float32{20}, 10, 0, 0},
		// With one half empty there is no gap.
		{"only the right", nil, []float32{30, 30}, 65, 0, 2},
		{"only the left", []float32{30, 30}, nil, 64, 1, 0},
		{"nothing", nil, nil, 100, 0, 0},
	} {
		nl, nr := chatBarFit(tc.left, tc.right, 5, 10, tc.avail)
		if nl != tc.nl || nr != tc.nr {
			t.Errorf("%s: %d, %d; want %d, %d", tc.name, nl, nr, tc.nl, tc.nr)
		}
	}
}

// TestChatBarSettings: the default is no bar of the settings', an emptied one is
// the user's; what comes from disk loses what this build doesn't know and repeats.
func TestChatBarSettings(t *testing.T) {
	var s Settings
	if b := s.Bar(); !b.Equal(DefaultChatBar()) || !slices.Equal(b.Left, []string{ChatBarTurn, ChatBarState}) || !slices.Equal(b.Right, []string{ChatBarRing}) {
		t.Fatalf("the default: %+v", b)
	}
	s.ChatBar = ChatBarOf(nil, nil)
	if b := s.Bar(); b.IsDefault() || len(b.Left)+len(b.Right) != 0 || b.NeedsStats() || b.NeedsTurns() {
		t.Fatalf("an emptied bar: %+v", b)
	}
	b := ChatBarOf([]string{"speed", "future", "turn", "speed"}, []string{"turn", "ring"})
	if !slices.Equal(b.Left, []string{ChatBarSpeed, ChatBarTurn}) || !slices.Equal(b.Right, []string{ChatBarRing}) {
		t.Fatalf("from disk: %+v", b)
	}
	if !b.NeedsStats() || b.NeedsTurns() || !ChatBarOf([]string{ChatBarState}, nil).NeedsTurns() || ChatBarOf(nil, []string{ChatBarRing}).NeedsStats() {
		t.Fatal("what the bar needs")
	}
}

// TestBarEditorOps: placing takes an item from wherever it was and makes the bar
// the settings' own; the tray is the rest, in the items' order.
func TestBarEditorOps(t *testing.T) {
	d := DefaultChatBar()
	b := barPlace(d, ChatBarCost, barRight, 0)
	if !slices.Equal(b.Left, d.Left) || !slices.Equal(b.Right, []string{ChatBarCost, ChatBarRing}) || b.IsDefault() {
		t.Fatalf("adding: %+v", b)
	}
	if !slices.Equal(d.Right, []string{ChatBarRing}) {
		t.Fatalf("the default changed: %+v", d)
	}
	b = barPlace(b, ChatBarRing, barLeft, 1)
	if !slices.Equal(b.Left, []string{ChatBarTurn, ChatBarRing, ChatBarState}) || !slices.Equal(b.Right, []string{ChatBarCost}) {
		t.Fatalf("moving across: %+v", b)
	}
	b = barPlace(b, ChatBarTurn, barLeft, 99)
	if !slices.Equal(b.Left, []string{ChatBarRing, ChatBarState, ChatBarTurn}) {
		t.Fatalf("to the end: %+v", b)
	}
	b = barRemove(barRemove(b, ChatBarCost), ChatBarState)
	if !slices.Equal(b.Left, []string{ChatBarRing, ChatBarTurn}) || b.Right == nil || len(b.Right) != 0 || b.IsDefault() {
		t.Fatalf("removing: %+v", b)
	}
	want := []string{ChatBarState, ChatBarCost, ChatBarCache, ChatBarRequests, ChatBarCompactions, ChatBarTTFT, ChatBarSpeed}
	if got := barPool(b); !slices.Equal(got, want) {
		t.Fatalf("the tray: %v", got)
	}
}

// TestChatInfoBar: the bar says what has come, a click on an item of the summary
// opens its page of the data tab, and it gives way to the user's waiting.
func TestChatInfoBar(t *testing.T) {
	tx := locales.In("en")
	tt, m, got := chatCardsRun(t, func(m *Model) {
		p := m.Chats[m.Shown]
		cost := int64(45_660_000)
		p.BarStats = &ChatBarStats{Totals: proto.StatsTotals{Requests: 466, Failed: 2, Cost: &cost,
			StatsTokenCounts: proto.StatsTokenCounts{Input: 10, CacheRead: 90}}, Summary: proto.StatsSummary{Turns: 19, TTFT: 2950, Speed: 61.8}}
		p.BarTurn = &proto.Turn{StartedAt: time.Now().Add(-10 * time.Second).UTC().Format(time.RFC3339Nano), Origin: "user", Steps: 18}
		m.Settings.ChatBar = ChatBar{Left: []string{ChatBarTurn, ChatBarState}, Right: []string{ChatBarRequests, ChatBarCache, ChatBarCost}}
	})
	p := m.Chats[m.Shown]
	for _, s := range []string{tx.ChatBarTurn("19"), tx.ChatBarRequests(468), tx.ChatBarCache("90%"), "$45.66"} {
		if !tt.HasText(s) {
			t.Fatalf("no %q in %q", s, tt.Texts())
		}
	}
	if !chatBarSays(tt, tx.ChatTurnWorking()+" · "+tx.ChatBarSteps(18)+" · ") {
		t.Fatalf("the turn: %q", tt.Texts())
	}
	*got = nil
	if err := tt.Click(tx.ChatBarRequests(468)); err != nil {
		t.Fatal(err)
	}
	chatSettle(tt)
	if i := slices.IndexFunc(*got, func(a Action) bool { return a.Kind == DoStatsShow }); i < 0 || (*got)[i].Name != StatsPageRequests || (*got)[i].Session != m.Shown {
		t.Fatalf("the requests did %+v", *got)
	}
	// The ring opens the overview, whatever page the tab was on.
	m.Settings.ChatBar = ChatBar{Right: []string{ChatBarRing}}
	chatSettle(tt)
	ring := ""
	for _, s := range tt.Texts() {
		if strings.HasPrefix(s, "Context ") {
			ring = s
		}
	}
	*got = nil
	if err := tt.Click(ring); err != nil {
		t.Fatalf("the ring %q: %v", ring, err)
	}
	chatSettle(tt)
	if i := slices.IndexFunc(*got, func(a Action) bool { return a.Kind == DoStatsShow }); i < 0 || (*got)[i].Name != StatsPageOverview {
		t.Fatalf("the ring did %+v", *got)
	}
	m.Settings.ChatBar = ChatBar{Left: []string{ChatBarTurn, ChatBarState}, Right: []string{ChatBarRequests, ChatBarCache, ChatBarCost}}
	chatSettle(tt)

	// The turn's count opens nothing.
	*got = nil
	if err := tt.Click(tx.ChatBarTurn("19")); err == nil {
		chatSettle(tt)
	}
	if slices.ContainsFunc(*got, func(a Action) bool { return a.Kind == DoStatsShow }) {
		t.Fatalf("the turn's count did %+v", *got)
	}

	// Waiting for the user, the turn says so.
	for i := range m.Groups {
		for j := range m.Groups[i].Sessions {
			if m.Groups[i].Sessions[j].Name == m.Shown {
				m.Groups[i].Sessions[j].State = widget.SessionWaiting
			}
		}
	}
	chatSettle(tt)
	if !chatBarSays(tt, tx.ChatBarWaiting()+" · "+tx.ChatBarSteps(18)) {
		t.Fatalf("waiting: %q", tt.Texts())
	}

	// Ended, it says how long it took.
	ms := 94000.0
	p.BarTurn = &proto.Turn{StartedAt: "2026-11-24T05:00:00Z", End: "error", DurationMs: &ms, Steps: 3}
	chatSettle(tt)
	if !tt.HasText(tx.ChatBarFailed() + " · " + tx.ChatBarSteps(3) + " · " + tx.ChatBarTook(chatSpan(tx, 94*time.Second))) {
		t.Fatalf("ended: %q", tt.Texts())
	}

	// Nothing come, nothing to say: no bar at all.
	p.BarStats, p.BarTurn = nil, nil
	chatSettle(tt)
	if _, ok := tt.Find(tx.ChatBarFailed() + " · " + tx.ChatBarSteps(3)); ok || tt.HasText("$45.66") {
		t.Fatalf("a bar with nothing to say: %q", tt.Texts())
	}
}

// TestChatInfoBarWaitsForTheConversation: a new Chat, its box in the middle under the
// agent's mark, has no bar though there is something to say; it comes as the
// conversation begins.
func TestChatInfoBarWaitsForTheConversation(t *testing.T) {
	tx := locales.In("en")
	tt, m, _ := chatRunWith(t, func(m *Model) {
		p := m.Chats[m.Shown]
		p.Send = ChatSendReady
		p.Reset(nil)
	})
	chatSettle(tt)
	if chatBarSays(tt, tx.ChatBarTurn("2")) || chatBarSays(tt, "Context ") {
		t.Fatalf("a bar before the conversation: %q", tt.Texts())
	}
	m.Chats[m.Shown].Reset(chatFixtureRows("en", time.Now())[:1])
	chatSettle(tt)
	if !chatBarSays(tt, tx.ChatBarTurn("2")) || !chatBarSays(tt, "Context ") {
		t.Fatalf("no bar once it began: %q", tt.Texts())
	}
}
