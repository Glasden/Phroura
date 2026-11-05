package widget_test

import (
	"fmt"
	"reflect"
	"slices"
	"testing"
	"time"

	"github.com/egoist/mygo/ui"

	"phroura/internal/ui/icons"
	"phroura/internal/ui/locales"
	"phroura/internal/ui/theme"
	"phroura/internal/ui/uitest"
	"phroura/internal/ui/widget"
)

// tabBars holds a right island's tab bar and a terminal island's. The
// right one's tabs move but the last, as the Unassigned tab, and have IDs;
// the terminal's all move, and have none. Both apply the moves the user
// makes.
type tabBars struct {
	right, center int
	tabs, terms   []widget.Tab
	closed        []int
	changed       int
	moves         [][2]int // the right bar's, from and to
	termMoves     [][2]int
	termBar       ui.Rect // the terminal tabs' bar, as the last frame laid it out
}

func newTabBars() *tabBars {
	return &tabBars{tabs: []widget.Tab{
		{Icon: icons.Globe, Title: "localhost:5173", Closable: true, Agent: true, Movable: true, ID: "preview"},
		{Icon: icons.FileCode, Title: "main.go", Closable: true, Pinned: true, Movable: true, ID: "file"},
		{Icon: icons.GitCompare, Title: "变更 · atlas", Closable: true, Movable: true, ID: "diff"},
		{Icon: icons.Inbox, Title: "未归属"},
	}, terms: []widget.Tab{
		{Icon: icons.Bot, Title: "atlas-1", Closable: true, Pending: true, Movable: true},
		{Icon: icons.CodeXml, Title: "atlas-2", Closable: true, Movable: true},
		{Icon: icons.SquareTerminal, Title: "zsh", Closable: true, Movable: true},
	}}
}

func (b *tabBars) view(c *ui.Context, tok *theme.Tokens) {
	ui.Column(c).Fill().Background(tok.Color.Base).Padding(8).Gap(8).Children(func() {
		tok.Elevation.Island.Apply(ui.Column(c).Background(tok.Color.Raised).Radius(tok.Radius.Lg).Height(120)).Children(func() {
			r := widget.TabStrip(c, &b.right, b.tabs)
			if r.Bar.Changed() {
				b.changed++
			}
			if r.Closed >= 0 {
				b.closed = append(b.closed, r.Closed)
			}
			if r.MoveFrom >= 0 {
				b.moves = append(b.moves, [2]int{r.MoveFrom, r.MoveTo})
				b.tabs = widget.Moved(b.tabs, r.MoveFrom, r.MoveTo)
			}
		})
		tok.Elevation.IslandFocus.Apply(ui.Column(c).Background(tok.Color.Stage).Radius(tok.Radius.Lg).Height(120)).Children(func() {
			r := widget.TabStrip(c, &b.center, b.terms)
			b.termBar = r.Bar.Bounds()
			if r.MoveFrom >= 0 {
				b.termMoves = append(b.termMoves, [2]int{r.MoveFrom, r.MoveTo})
				b.terms = widget.Moved(b.terms, r.MoveFrom, r.MoveTo)
			}
		})
	})
}

// With no tab chosen, each is one to click, the first too, which mygo's tabs take
// for the one chosen.
func TestTabBarNoneChosen(t *testing.T) {
	for _, tc := range []struct {
		title string
		want  int
	}{{"one", 0}, {"two", 1}} {
		t.Run(tc.title, func(t *testing.T) {
			selected, changed := -1, 0
			tt := uitest.New(t, uitest.Env{Locale: "en"}, 640, 200, func(c *ui.Context, tok *theme.Tokens) {
				ui.Column(c).Fill().Children(func() {
					bar, _ := widget.TabBar(c, &selected, []widget.Tab{{Title: "one"}, {Title: "two"}})
					if bar.Changed() {
						changed++
					}
				})
			})
			tt.Frame()
			if selected != -1 {
				t.Fatalf("chosen by itself: %d", selected)
			}
			if err := tt.Click(tc.title); err != nil {
				t.Fatal(err)
			}
			tt.Frame()
			if selected != tc.want || changed == 0 {
				t.Errorf("selected %d, changed %d", selected, changed)
			}
		})
	}
}

// titles are the titles of tabs, in order.
func titles(tabs []widget.Tab) []string {
	out := make([]string, len(tabs))
	for i, tb := range tabs {
		out[i] = tb.Title
	}
	return out
}

// Both islands' tab bars, in every mode and locale, a tab hovered. With
// PHROURA_SHOTS set it saves tabs-<env>.png.
func TestTabShots(t *testing.T) {
	for _, env := range uitest.Envs {
		t.Run(env.String(), func(t *testing.T) {
			b := newTabBars()
			b.right = 1
			tt := uitest.New(t, env, 640, 280, b.view)
			if r, ok := tt.Find("变更 · atlas"); ok {
				tt.Move(r.X+r.W/2, r.Y+r.H/2)
			}
			uitest.Save(t, tt, "tabs-"+env.String())
		})
	}
}

// A click chooses a tab; its × closes it, and shows only while the tab is
// hovered or chosen; a tab not closable has none.
func TestTabBar(t *testing.T) {
	b := newTabBars()
	tt := uitest.New(t, uitest.Env{Dark: true, Locale: "en"}, 640, 280, b.view)
	if err := tt.Click("main.go"); err != nil {
		t.Fatal(err)
	}
	if b.right != 1 || b.changed != 1 {
		t.Fatalf("chose %d, changed %d; want 1 and one change", b.right, b.changed)
	}

	// The × of the tab chosen, the first close button, closes it.
	closeLabel := locales.In("en").TabClose()
	r, ok := tt.Find("main.go")
	if !ok {
		t.Fatal("no tab")
	}
	tok := theme.Resolve(true, ui.Preferences{TextScale: 1}, theme.Settings{})
	// The × sits right of the title, past the pin.
	x := r.X + r.W + theme.Space(1.5) + tok.Icon.Small + theme.Space(1.5) + 9
	tt.Move(x, r.Y+r.H/2)
	tt.ClickAt(x, r.Y+r.H/2)
	if len(b.closed) != 1 || b.closed[0] != 1 {
		t.Fatalf("closed %v, want [1]", b.closed)
	}
	if b.right != 1 {
		t.Errorf("closing changed the choice to %d", b.right)
	}

	// A hidden × takes no click: the press goes to its tab.
	r, _ = tt.Find("localhost:5173")
	tt.Move(0, 0)
	hidden := r.X + r.W + theme.Space(1.5) + 4 + theme.Space(1.5) + 9
	tt.ClickAt(hidden, r.Y+r.H/2)
	if b.right != 0 {
		t.Errorf("a click where the first tab's hidden × is chose %d, want the tab", b.right)
	}
	if len(b.closed) != 1 {
		t.Errorf("closed %v after a click on a hidden ×", b.closed)
	}
	if tt.HasText(closeLabel) {
		t.Logf("close label shows as text: %v", tt.Texts())
	}
}

// dragTab presses tab from's middle and moves the pointer in steps to (x, y),
// past the distance a drag starts at; let releases it there.
func dragTab(t *testing.T, tt *ui.Tester, from string, x, y float32, let bool) {
	t.Helper()
	r, ok := tt.Find(from)
	if !ok {
		t.Fatalf("no tab %q", from)
	}
	sx, sy := r.X+r.W/2, r.Y+r.H/2
	tt.Move(sx, sy)
	tt.Press(sx, sy)
	for i := 1; i <= 8; i++ {
		f := float32(i) / 8
		tt.Move(sx+(x-sx)*f, sy+(y-sy)*f)
	}
	tt.Frame()
	if let {
		tt.Release(x, y)
		tt.Frame()
	}
}

// title returns the box of tab s's title.
func title(t *testing.T, tt *ui.Tester, s string) ui.Rect {
	t.Helper()
	r, ok := tt.Find(s)
	if !ok {
		t.Fatalf("no tab %q", s)
	}
	return r
}

// middle returns the middle of tab s's title.
func middle(t *testing.T, tt *ui.Tester, s string) (float32, float32) {
	t.Helper()
	r := title(t, tt, s)
	return r.X + r.W/2, r.Y + r.H/2
}

// about reports whether a and b are within half a DIP.
func about(a, b float32) bool { return a-b < .5 && b-a < .5 }

// §9.12: a movable tab dragged along its bar passes another once it covers
// half of it, and goes where it passed to when let go: dragged past the
// movable tabs, after the last of them. A tab let go before it passed half
// of a neighbour, or after Escape gave the drag up, stays; so do the tabs of
// another bar. Tabs move with IDs and without.
func TestTabDragMoves(t *testing.T) {
	b := newTabBars()
	tt := uitest.New(t, uitest.Env{Dark: true, Locale: "en"}, 640, 280, b.view)
	right := func(want ...string) {
		t.Helper()
		if got := titles(b.tabs); !reflect.DeepEqual(got, want) {
			t.Fatalf("right tabs %v, want %v", got, want)
		}
	}

	// Its middle on another's middle: past that tab, and the ones between.
	x, y := middle(t, tt, "变更 · atlas")
	dragTab(t, tt, "localhost:5173", x, y, true)
	right("main.go", "变更 · atlas", "localhost:5173", "未归属")
	x, y = middle(t, tt, "main.go")
	dragTab(t, tt, "localhost:5173", x, y, true)
	right("localhost:5173", "main.go", "变更 · atlas", "未归属")

	// Past the tab that does not move: after the last movable one.
	_, y = middle(t, tt, "未归属")
	dragTab(t, tt, "main.go", 630, y, true)
	right("localhost:5173", "变更 · atlas", "main.go", "未归属")

	// Less than half of a neighbour, either way: no move.
	moves := len(b.moves)
	x, y = middle(t, tt, "变更 · atlas")
	dragTab(t, tt, "变更 · atlas", x+.4*title(t, tt, "main.go").W, y, true)
	x, y = middle(t, tt, "变更 · atlas")
	dragTab(t, tt, "变更 · atlas", x-.4*title(t, tt, "localhost:5173").W, y, true)
	if len(b.moves) != moves {
		t.Errorf("a tab let go short of half a neighbour moved: %v", b.moves[moves:])
	}

	// Escape gives it up.
	x, y = middle(t, tt, "main.go")
	dragTab(t, tt, "localhost:5173", x, y, false)
	tt.Key(0, ui.KeyEscape)
	tt.Release(x, y)
	tt.Frame()
	right("localhost:5173", "变更 · atlas", "main.go", "未归属")

	// Down into the other bar: that one's tabs stay.
	x, y = middle(t, tt, "atlas-2")
	dragTab(t, tt, "main.go", x, y, true)
	if len(b.termMoves) != 0 || !slices.Equal(titles(b.terms), []string{"atlas-1", "atlas-2", "zsh"}) {
		t.Fatalf("a right tab moved the terminal tabs: %v", titles(b.terms))
	}

	// The terminal bar's tabs, which have no IDs: the last one first.
	x, y = middle(t, tt, "atlas-1")
	dragTab(t, tt, "zsh", x, y, true)
	if got := titles(b.terms); !slices.Equal(got, []string{"zsh", "atlas-1", "atlas-2"}) {
		t.Fatalf("terminal tabs %v", got)
	}
	// A drag is no click: the choice did not change.
	if b.right != 0 || b.changed != 0 {
		t.Errorf("dragging chose tab %d (%d changes)", b.right, b.changed)
	}

	// A tab closed while dragged, as by the agent that opened it, ends the
	// drag: nothing moves when it is let go.
	moves = len(b.moves)
	x, y = middle(t, tt, "main.go")
	dragTab(t, tt, "localhost:5173", x, y, false)
	b.tabs = slices.Delete(b.tabs, 0, 1)
	tt.Frame()
	tt.Release(x, y)
	tt.Frame()
	if len(b.moves) != moves {
		t.Errorf("a tab closed while dragged moved %v", b.moves[moves:])
	}
}

// §9.12: while a tab is dragged, it follows the pointer, opaque over the
// tabs it passes, and the tab it passes glides aside to leave it room;
// Escape sends both back. Let go, it glides from the pointer to its place.
// With PHROURA_SHOTS set it saves tabs-drag.png.
func TestTabDragMakesRoom(t *testing.T) {
	b := newTabBars()
	tt := uitest.New(t, uitest.Env{Dark: true, Locale: "en"}, 640, 280, b.view, uitest.Animated())
	tt.Frame() // boxes are the last frame's
	local, main, change := title(t, tt, "localhost:5173"), title(t, tt, "main.go"), title(t, tt, "变更 · atlas")
	x, y := middle(t, tt, "main.go")
	sx, _ := middle(t, tt, "变更 · atlas")
	dragTab(t, tt, "变更 · atlas", x, y, false)
	if got := title(t, tt, "变更 · atlas").X; !about(got, change.X+x-sx) {
		t.Errorf("the tab dragged shows at %v, want %v under the pointer", got, change.X+x-sx)
	}
	tt.Advance(100 * time.Millisecond)
	mid := title(t, tt, "main.go").X
	tt.Advance(300 * time.Millisecond)
	aside := title(t, tt, "main.go").X
	// The room is as wide as the tab dragged, wider than its title.
	if aside < main.X+change.W {
		t.Fatalf("main.go went from %v to %v, want room for 变更 · atlas (%v wide)", main.X, aside, change.W)
	}
	if mid <= main.X || mid >= aside {
		t.Errorf("main.go at %v 100 ms in, want between %v and %v: it did not glide", mid, main.X, aside)
	}
	if got := title(t, tt, "localhost:5173").X; got != local.X {
		t.Errorf("localhost:5173 moved from %v to %v", local.X, got)
	}
	uitest.Save(t, tt, "tabs-drag")

	// Escape: both go back, and stay as the pointer moves on.
	tt.Key(0, ui.KeyEscape)
	tt.Advance(300 * time.Millisecond)
	tt.Move(x-20, y)
	tt.Frame()
	if got, was := title(t, tt, "main.go").X, title(t, tt, "变更 · atlas").X; !about(got, main.X) || !about(was, change.X) {
		t.Errorf("given up, main.go at %v and 变更 · atlas at %v, want %v and %v", got, was, main.X, change.X)
	}
	tt.Release(x-20, y)
	tt.Frame()
	if got := titles(b.tabs); !slices.Equal(got, []string{"localhost:5173", "main.go", "变更 · atlas", "未归属"}) {
		t.Fatalf("given up: tabs %v", got)
	}

	// Let go past main.go's middle, it glides from there to main.go's place.
	drop := x - .3*main.W
	dragTab(t, tt, "变更 · atlas", drop, y, false)
	tt.Advance(300 * time.Millisecond)
	tt.Release(drop, y)
	tt.Frame()
	if got := titles(b.tabs); !slices.Equal(got, []string{"localhost:5173", "变更 · atlas", "main.go", "未归属"}) {
		t.Fatalf("tabs %v", got)
	}
	from := change.X + drop - sx
	if got := title(t, tt, "变更 · atlas").X; !about(got, from) {
		t.Errorf("let go, 变更 · atlas at %v, want %v where the pointer left it", got, from)
	}
	tt.Advance(100 * time.Millisecond)
	if got := title(t, tt, "变更 · atlas").X; got <= min(from, main.X) || got >= max(from, main.X) {
		t.Errorf("100 ms after let go, 变更 · atlas at %v, want between %v and %v", got, from, main.X)
	}
	tt.Advance(300 * time.Millisecond)
	if got := title(t, tt, "变更 · atlas").X; !about(got, main.X) {
		t.Errorf("settled, 变更 · atlas at %v, want %v where main.go was", got, main.X)
	}
	if got := title(t, tt, "main.go").X; !about(got, aside) {
		t.Errorf("settled, main.go at %v, want %v where it went aside", got, aside)
	}
	// Landed, back in the list's flow, without the pointer moving to build
	// the view again: its glides go on in frames that only paint. Labels
	// come in the order the tabs paint, the lifted one last.
	if got, want := tabTexts(tt, b.tabs), titles(b.tabs); !slices.Equal(got, want) {
		t.Errorf("landed, the tabs paint as %v, want %v", got, want)
	}
	if tt.FramePending() {
		t.Error("landed, the bar still asks for frames")
	}
}

// tabTexts returns the titles of tabs, in the order the last frame showed
// them.
func tabTexts(tt *ui.Tester, tabs []widget.Tab) []string {
	var out []string
	for _, s := range tt.Texts() {
		if slices.ContainsFunc(tabs, func(tb widget.Tab) bool { return tb.Title == s }) {
			out = append(out, s)
		}
	}
	return out
}

// §9.12: a tab dragged and held near an end of a bar too narrow for its
// tabs scrolls the bar that way, until it shows its last or first tab,
// and not while held between the ends; let go at an end, it goes last or
// first. With PHROURA_SHOTS set it saves tabs-drag-end.png.
func TestTabDragScrollsAtEnds(t *testing.T) {
	b := newTabBars()
	b.terms = manyTerms()
	tt := uitest.New(t, uitest.Env{Dark: true, Locale: "en"}, 640, 280, b.view)
	tt.Frame() // Bounds are the last frame's
	bar := b.termBar
	at := func(s string) float32 { return title(t, tt, s).X }
	shows := func(s string) bool {
		r := title(t, tt, s)
		return r.X >= bar.X && r.X+r.W <= bar.X+bar.W
	}
	if shows("term-12") {
		t.Fatal("term-12 shows: the bar has nothing to scroll")
	}
	y := bar.Y + bar.H/2

	// Between the ends: the bar stays, the tabs past the one dragged too.
	from := at("term-12")
	dragTab(t, tt, "term-1", bar.X+bar.W/2, y, false)
	tt.Advance(time.Second)
	if got := at("term-12"); got != from {
		t.Fatalf("held mid-bar, term-12 moved from %v to %v", from, got)
	}

	// At the right end: it scrolls, and goes on until term-12 shows.
	end := bar.X + bar.W - 4
	tt.Move(end, y)
	tt.Advance(200 * time.Millisecond)
	if got := at("term-12"); got >= from {
		t.Fatalf("held at the end 200 ms, term-12 at %v from %v: the bar did not scroll", got, from)
	}
	tt.Advance(5 * time.Second)
	if !shows("term-12") {
		t.Fatalf("held at the end, the bar never showed term-12 (at %v, bar %v)", at("term-12"), bar)
	}
	uitest.Save(t, tt, "tabs-drag-end")
	tt.Release(end, y)
	tt.Frame()
	if got := titles(b.terms); got[len(got)-1] != "term-1" {
		t.Fatalf("let go at the end: %v, want term-1 last", got)
	}

	// Back at the start: the first tab shows again, and the tab goes first.
	tt.Advance(time.Second)
	start := bar.X + 4
	dragTab(t, tt, "term-1", start, y, false)
	tt.Advance(5 * time.Second)
	if !shows("term-2") {
		t.Fatalf("held at the start, the bar never showed term-2 again (at %v, bar %v)", at("term-2"), bar)
	}
	tt.Release(start, y)
	tt.Frame()
	if got := titles(b.terms); got[0] != "term-1" {
		t.Fatalf("let go at the start: %v, want term-1 first", got)
	}
}

// manyTerms are more terminal tabs than a bar 640 wide shows, with IDs.
func manyTerms() []widget.Tab {
	var tabs []widget.Tab
	for i := range 12 {
		s := fmt.Sprintf("term-%d", i+1)
		tabs = append(tabs, widget.Tab{Icon: icons.SquareTerminal, Title: s, Closable: true, Movable: true, ID: s})
	}
	return tabs
}

// §9.12: a mouse's wheel turning up and down over a bar too narrow for its
// tabs scrolls it sideways, toward its end as the wheel turns down, a
// notch gliding there; a touchpad's scroll moves it at once.
func TestTabBarWheel(t *testing.T) {
	b := newTabBars()
	b.terms = manyTerms()
	tt := uitest.New(t, uitest.Env{Dark: true, Locale: "en"}, 640, 280, b.view, uitest.Animated())
	tt.Frame()
	bar := b.termBar
	x, y := bar.X+bar.W/2, bar.Y+bar.H/2
	from := title(t, tt, "term-12").X

	tt.Wheel(x, y, 0, 100)
	tt.Frame()
	early := title(t, tt, "term-12").X
	tt.Advance(time.Second)
	if got := title(t, tt, "term-12").X; !about(got, from-100) {
		t.Fatalf("a notch down: term-12 at %v, want %v", got, from-100)
	}
	if early <= from-100 {
		t.Errorf("a notch scrolled the bar at once, to %v: it did not glide", early)
	}
	// Notches in a row add up, gliding or not.
	tt.Wheel(x, y, 0, 50)
	tt.Wheel(x, y, 0, 50)
	tt.Advance(time.Second)
	if got := title(t, tt, "term-12").X; !about(got, from-200) {
		t.Fatalf("two more notches: term-12 at %v, want %v", got, from-200)
	}

	tt.Scroll(x, y, 0, -150)
	if got := title(t, tt, "term-12").X; !about(got, from-50) {
		t.Fatalf("a touchpad up: term-12 at %v, want %v at once", got, from-50)
	}
	// Past the start, it stops there.
	tt.Wheel(x, y, 0, -1000)
	tt.Advance(time.Second)
	if got := title(t, tt, "term-12").X; !about(got, from) {
		t.Fatalf("far up: term-12 at %v, want %v", got, from)
	}
}

func TestMoved(t *testing.T) {
	for _, tc := range []struct {
		from, to int
		want     []int
	}{
		{0, 3, []int{1, 2, 0}},
		{2, 0, []int{2, 0, 1}},
		{1, 3, []int{0, 2, 1}},
		{0, 0, []int{0, 1, 2}},
		{0, 1, []int{0, 1, 2}},
		{3, 0, []int{0, 1, 2}},
		{0, 4, []int{0, 1, 2}},
		{-1, 0, []int{0, 1, 2}},
	} {
		if got := widget.Moved([]int{0, 1, 2}, tc.from, tc.to); !slices.Equal(got, tc.want) {
			t.Errorf("Moved(%d, %d) = %v, want %v", tc.from, tc.to, got, tc.want)
		}
	}
}
