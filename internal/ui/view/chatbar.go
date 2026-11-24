package view

import (
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/egoist/mygo/i18n"
	"github.com/egoist/mygo/ui"

	"phroura/internal/proto"
	"phroura/internal/ui/locales"
	"phroura/internal/ui/theme"
	"phroura/internal/ui/widget"
)

// The Chat's info bar (ADR-0104, DESIGN §9.20): a line at the foot of the box, in
// two halves, which items the settings choose (§11.8).

// The bar's items, as settings.json names them.
const (
	ChatBarTurn        = "turn"
	ChatBarState       = "state"
	ChatBarRing        = "ring"
	ChatBarCost        = "cost"
	ChatBarCache       = "cache"
	ChatBarRequests    = "requests"
	ChatBarCompactions = "compactions"
	ChatBarTTFT        = "ttft"
	ChatBarSpeed       = "speed"
)

// ChatBarItems are all the items, in the order the settings' pool lists them.
var ChatBarItems = []string{ChatBarTurn, ChatBarState, ChatBarRing, ChatBarCost, ChatBarCache,
	ChatBarRequests, ChatBarCompactions, ChatBarTTFT, ChatBarSpeed}

// ChatBar is which items the bar shows: Left from the left edge, Right ending at
// the right edge, each in the order shown. The outer end of each half is the one
// that matters most: the left's first, the right's last. Both nil is the default
// (Settings.Bar); a bar the user emptied has empty, non-nil halves.
type ChatBar struct {
	Left, Right []string
}

// IsDefault says that the settings never chose a bar of their own.
func (b ChatBar) IsDefault() bool { return b.Left == nil && b.Right == nil }

// Bar is the bar the Chat shows: the settings' own, else DefaultChatBar.
func (s *Settings) Bar() ChatBar {
	if s.ChatBar.IsDefault() {
		return DefaultChatBar()
	}
	return s.ChatBar
}

// DefaultChatBar is the bar of settings that never changed it.
func DefaultChatBar() ChatBar {
	return ChatBar{Left: []string{ChatBarTurn, ChatBarState}, Right: []string{ChatBarRing}}
}

// ChatBarOf cleans a bar read from the settings: items it does not know go, and an
// item twice stays only where it first is, the left half before the right. Its
// halves are never nil, so it is never the default.
func ChatBarOf(left, right []string) ChatBar {
	seen := map[string]bool{}
	keep := func(items []string) []string {
		out := []string{}
		for _, it := range items {
			if slices.Contains(ChatBarItems, it) && !seen[it] {
				seen[it] = true
				out = append(out, it)
			}
		}
		return out
	}
	l := keep(left)
	return ChatBar{Left: l, Right: keep(right)}
}

// Equal says that two bars show the same items in the same places.
func (b ChatBar) Equal(o ChatBar) bool {
	return slices.Equal(b.Left, o.Left) && slices.Equal(b.Right, o.Right)
}

// Has says that the bar shows item, in either half.
func (b ChatBar) Has(item string) bool {
	return slices.Contains(b.Left, item) || slices.Contains(b.Right, item)
}

// NeedsStats says that the bar shows an item of a conversation's stats summary,
// for which the app subscribes (protocol §6.36's summary).
func (b ChatBar) NeedsStats() bool {
	for _, it := range []string{ChatBarTurn, ChatBarCost, ChatBarCache, ChatBarRequests, ChatBarCompactions, ChatBarTTFT, ChatBarSpeed} {
		if b.Has(it) {
			return true
		}
	}
	return false
}

// NeedsTurns says that the bar shows the latest turn, for which the app subscribes
// to the turns' summaries (protocol §6.22, with steps).
func (b ChatBar) NeedsTurns() bool { return b.Has(ChatBarState) }

// ChatBarStats is a conversation's stats summary as a summary subscription last told
// it (protocol §6.36, ADR-0104).
type ChatBarStats struct {
	OTel    string
	Totals  proto.StatsTotals
	Summary proto.StatsSummary
}

// The data tab's pages an item of the bar opens, as Action.Name of DoStatsShow
// carries them; "" leaves the tab on the page it was.
const (
	StatsPageOverview = "overview"
	StatsPageBill     = "bill"
	StatsPageTTFT     = "ttft"
	StatsPageSpeed    = "speed"
	StatsPageContext  = "context"
	StatsPageRequests = "requests"
)

// Open shows page of the tab (one of StatsPage*), as an item of a Chat's bar opens
// it. A page it does not know is the overview.
func (t *StatsTab) Open(page string) {
	t.page = map[string]statsPage{StatsPageBill: statsBillPage, StatsPageTTFT: statsTTFTPage,
		StatsPageSpeed: statsSpeedPage, StatsPageContext: statsContextPage, StatsPageRequests: statsRequestsPage}[page]
}

// chatBarCell is an item of the bar as it shows now.
type chatBarCell struct {
	item string
	// words are what it says; label names it for the screen reader, words when "".
	words, label, tip string
	// opens says that a click opens the data tab, at page.
	opens bool
	page  string
	lead  chatBarLead
	color ui.Color
	// ring says that it is the context ring, r; with no window known, the ring is
	// its count, in words.
	ring bool
	r    chatRing
}

// chatBarLead is what stands before an item's words.
type chatBarLead int

const (
	chatBarLeadNone chatBarLead = iota
	chatBarLeadSpin
	chatBarLeadDot
)

// chatBarPages are the data tab's pages the items of the stats summary open.
var chatBarPages = map[string]string{ChatBarRing: StatsPageOverview, ChatBarCost: StatsPageBill, ChatBarCache: StatsPageBill,
	ChatBarRequests: StatsPageRequests, ChatBarCompactions: StatsPageContext, ChatBarTTFT: StatsPageTTFT, ChatBarSpeed: StatsPageSpeed}

// chatBarCellOf is item as p shows it now, false while it has nothing to say: the
// agent has no such thing, or it has not come yet (ADR-0104). waiting says that the
// session waits for the user; now is the time the latest turn runs to, tick that it
// does so on the clock, as a sample's does not.
func chatBarCellOf(c *ui.Context, t *theme.Tokens, m *Model, p *ChatPane, item string, waiting bool, now time.Time, tick bool) (chatBarCell, bool) {
	tx := locales.In(c.Locale())
	loc := c.Locale()
	cell := chatBarCell{item: item, color: t.Color.TextMuted, page: chatBarPages[item]}
	st := p.BarStats
	cell.opens = cell.page != "" && proto.SupportsStats(p.Agent)
	switch item {
	case ChatBarTurn:
		if st == nil || st.Summary.Turns <= 0 {
			return cell, false
		}
		n := strconv.FormatInt(st.Summary.Turns, 10)
		cell.words, cell.tip = tx.ChatBarTurn(n), tx.ChatBarTurnTip(n)
	case ChatBarState:
		return chatBarState(c, t, p, waiting, now, tick)
	case ChatBarRing:
		r := chatRingOf(p, m.Settings.ChatRing)
		if !r.shown() {
			return cell, false
		}
		lines := chatRingWords(tx, loc, r, p.Agent)
		cell.opens = proto.SupportsStats(p.Agent)
		if cell.opens {
			lines = append(lines, tx.ChatContextOpenStats())
		}
		cell.ring, cell.r, cell.label, cell.tip = true, r, lines[0], strings.Join(lines, "\n")
		if r.whole <= 0 {
			cell.words = chatTokens(tx, loc, r.used)
		}
	case ChatBarCost:
		if st == nil || st.Totals.Cost == nil {
			return cell, false
		}
		cell.words, cell.tip = statsCost(loc, *st.Totals.Cost), tx.ChatBarCostTip()
	case ChatBarCache:
		in := statsInput(st.totalsOrZero())
		if st == nil || in <= 0 {
			return cell, false
		}
		f := float64(st.Totals.CacheRead) / float64(in)
		cell.words, cell.tip = tx.ChatBarCache(chatBarPercent(loc, f)), tx.ChatBarCacheTip()
	case ChatBarRequests:
		if st == nil || st.Totals.Requests+st.Totals.Failed <= 0 {
			return cell, false
		}
		// int is 64 bits on every build's target, as the counts are.
		cell.words, cell.tip = tx.ChatBarRequests(int(st.Totals.Requests+st.Totals.Failed)), tx.ChatBarRequestsTip()
	case ChatBarCompactions:
		if st == nil {
			return cell, false
		}
		cell.words, cell.tip = tx.ChatBarCompactionsNone(), tx.ChatBarCompactionsTip()
		if n := st.Summary.Compactions; n > 0 {
			cell.words = tx.ChatBarCompactions(int(n))
		}
	case ChatBarTTFT:
		if st == nil || st.Summary.TTFT <= 0 {
			return cell, false
		}
		cell.words, cell.tip = tx.ChatBarTTFT(statsSeconds(loc, st.Summary.TTFT)), tx.ChatBarTTFTTip()
	case ChatBarSpeed:
		if st == nil || st.Summary.Speed <= 0 {
			return cell, false
		}
		cell.words, cell.tip = tx.ChatBarSpeed(statsRate(loc, st.Summary.Speed)), tx.ChatBarSpeedTip()
	default:
		return cell, false
	}
	return cell, true
}

// totalsOrZero is the totals of a summary that may not have come.
func (s *ChatBarStats) totalsOrZero() proto.StatsTokenCounts {
	if s == nil {
		return proto.StatsTokenCounts{}
	}
	return s.Totals.StatsTokenCounts
}

// chatBarPercent writes a fraction as a whole percentage: the bar has no room for
// the data tab's decimal.
func chatBarPercent(locale string, f float64) string {
	return i18n.FormatNumber(locale, f, i18n.NumberOptions{Percent: true, MaxFractionDigits: 0})
}

// chatBarLongest bounds a turn's duration as the server tells it, in milliseconds:
// past a year it is no turn's, and would not fit a time.Duration much further on.
const chatBarLongest = 365 * 24 * 3600 * 1000

// chatBarState is the latest turn (protocol §6.22): how it stands, its steps and how
// long it took or has been at it.
func chatBarState(c *ui.Context, t *theme.Tokens, p *ChatPane, waiting bool, now time.Time, tick bool) (chatBarCell, bool) {
	tr := p.BarTurn
	if tr == nil {
		return chatBarCell{}, false
	}
	tx := locales.In(c.Locale())
	cell := chatBarCell{item: ChatBarState, color: t.Color.TextMuted}
	started := statsTime(tr.StartedAt)
	var parts []string
	var took string
	switch tr.End {
	case "":
		if waiting {
			cell.lead = chatBarLeadDot
			parts = append(parts, tx.ChatBarWaiting())
			break
		}
		cell.lead = chatBarLeadSpin
		parts = append(parts, tx.ChatTurnWorking())
		if !started.IsZero() && !tr.Partial {
			d := max(now.Sub(started), 0)
			if tick {
				c.After(time.Second - d%time.Second)
			}
			took = tx.ChatBarRunningFor(chatSpan(tx, d))
		}
	default:
		switch tr.End {
		case "interrupted":
			parts = append(parts, tx.ChatBarInterrupted())
		case "error":
			parts = append(parts, tx.ChatBarFailed())
			cell.color = t.Color.Danger
		default:
			parts = append(parts, tx.ChatBarDone())
		}
		var d time.Duration
		if tr.DurationMs != nil && *tr.DurationMs > 0 && *tr.DurationMs < chatBarLongest {
			d = time.Duration(*tr.DurationMs * float64(time.Millisecond))
		} else if ended := statsTime(tr.EndedAt); !started.IsZero() && !ended.IsZero() {
			d = ended.Sub(started)
		}
		if d > 0 && !tr.Partial {
			took = tx.ChatBarTook(chatSpan(tx, d))
		}
	}
	if tr.Steps > 0 {
		if tr.Partial {
			parts = append(parts, tx.ChatBarStepsAtLeast(strconv.Itoa(tr.Steps)))
		} else {
			parts = append(parts, tx.ChatBarSteps(tr.Steps))
		}
	}
	if took != "" {
		parts = append(parts, took)
	}
	cell.words = strings.Join(parts, " · ")
	if !started.IsZero() {
		cell.tip = tx.ChatBarStateTip(statsClock(c.Locale(), started))
	}
	return cell, true
}

// chatBarCells are the bar's items that have something to say, in its two halves.
func chatBarCells(c *ui.Context, t *theme.Tokens, m *Model, p *ChatPane, bar ChatBar, waiting bool, now time.Time, tick bool) (left, right []chatBarCell) {
	for _, it := range bar.Left {
		if cell, ok := chatBarCellOf(c, t, m, p, it, waiting, now, tick); ok {
			left = append(left, cell)
		}
	}
	for _, it := range bar.Right {
		if cell, ok := chatBarCellOf(c, t, m, p, it, waiting, now, tick); ok {
			right = append(right, cell)
		}
	}
	return left, right
}

// chatBarWidth is how wide cell is as chatBarCellView builds it.
func chatBarWidth(c *ui.Context, t *theme.Tokens, cell chatBarCell) float32 {
	w := 2 * t.Space(1.5)
	if cell.lead != chatBarLeadNone {
		w += t.Icon.Small + t.Space(1.5)
	}
	if cell.ring && cell.words == "" {
		return w + t.Chat.Ring
	}
	tw, _ := c.MeasureText(0, ui.Span{Text: cell.words, Font: t.Font.UI, Size: t.Type.Small.Size})
	return w + tw
}

// chatBarGap is the least room between the halves.
func chatBarGap(t *theme.Tokens) float32 { return t.Space(4) }

// chatBarFit is how many items of each half the bar has room for, counted from
// its outer end, the halves' widths being left and right in the order shown
// (ADR-0104): it hides from the middle out, the innermost item of the half that
// reaches further in going first, the left's on a tie.
func chatBarFit(left, right []float32, sep, gap, avail float32) (nl, nr int) {
	nl, nr = len(left), len(right)
	width := func() float32 {
		var w float32
		for _, x := range left[:nl] {
			w += x
		}
		for _, x := range right[len(right)-nr:] {
			w += x
		}
		w += sep * float32(max(nl-1, 0)+max(nr-1, 0))
		if nl > 0 && nr > 0 {
			w += gap
		}
		return w
	}
	for nl+nr > 0 && width() > avail {
		if nl > 0 && nl >= nr {
			nl--
		} else {
			nr--
		}
	}
	return nl, nr
}

// chatInfoBar is the bar at the foot of the Chat's box (ADR-0104, DESIGN §9.20):
// a rule across the box short of its border, then the halves the settings choose, nothing at all while
// none of them has anything to say. open takes a click's action; nil makes it a
// drawing, as the settings' preview is.
func chatInfoBar(c *ui.Context, t *theme.Tokens, m *Model, p *ChatPane, bar ChatBar, waiting bool, now time.Time, tick bool, open func(Action)) {
	left, right := chatBarCells(c, t, m, p, bar, waiting, now, tick)
	if len(left)+len(right) == 0 {
		return
	}
	// The rule keeps off the box's border, its ends where the words above begin and
	// the send button ends.
	ui.Row(c.Key("chat-bar-rule")).Shrink(0).Padding(0, t.Space(2), 0, t.Space(3.5)).Children(func() {
		ui.Box(c).Height(1).Grow(1).Background(t.Color.Hairline)
	})
	// The cells' own padding stands where the line's would: the words keep to the
	// box's, and the ring's right edge to the send button's.
	padL, padR := t.Space(2), t.Space(.5)
	row := ui.Row(c.Key("chat-bar")).Height(t.Height.Compact).Shrink(0).AlignItems(ui.Center).
		Padding(0, padR, t.Space(.5), padL)
	nl, nr := len(left), len(right)
	if avail := row.Bounds().W - padL - padR; avail > 0 {
		sep, _ := c.MeasureText(0, ui.Span{Text: chatBarSep, Font: t.Font.UI, Size: t.Type.Small.Size})
		lw := make([]float32, len(left))
		for i := range left {
			lw[i] = chatBarWidth(c, t, left[i])
		}
		rw := make([]float32, len(right))
		for i := range right {
			rw[i] = chatBarWidth(c, t, right[i])
		}
		nl, nr = chatBarFit(lw, rw, sep, chatBarGap(t), avail)
	}
	row.Children(func() {
		for i, cell := range left[:nl] {
			if i > 0 {
				chatBarSepView(c, t)
			}
			chatBarCellView(c, t, cell, open)
		}
		grow(c)
		for i, cell := range right[len(right)-nr:] {
			if i > 0 {
				chatBarSepView(c, t)
			}
			chatBarCellView(c, t, cell, open)
		}
	})
}

// chatBarSep stands between two items of a half.
const chatBarSep = "·"

func chatBarSepView(c *ui.Context, t *theme.Tokens) {
	text(c, chatBarSep, t.Type.Small, t.Color.TextMuted).Shrink(0)
}

// chatBarCellView builds a cell: words, quiet as the line under the box is, or a
// button as quiet till the pointer comes, for the items that open the data tab.
func chatBarCellView(c *ui.Context, t *theme.Tokens, cell chatBarCell, open func(Action)) {
	var b ui.Element
	if cell.opens && open != nil {
		b = ui.ButtonBase(c.Key("chat-bar-" + cell.item))
	} else {
		b = ui.Row(c.Key("chat-bar-" + cell.item))
	}
	b.Height(t.Chip.Height).Shrink(0).Padding(0, t.Space(1.5)).Gap(t.Space(1.5)).AlignItems(ui.Center).Radius(t.Chip.Radius)
	label := cell.label
	if label == "" {
		label = cell.words
	}
	b.Label(label)
	if cell.tip != "" && open != nil {
		b.Tooltip(cell.tip)
	}
	fg := cell.color
	if cell.opens && open != nil && b.Hovered() {
		b.Background(t.Color.StateHover)
		if fg == t.Color.TextMuted {
			fg = t.Color.TextSecondary
		}
	}
	b.Children(func() {
		switch cell.lead {
		case chatBarLeadSpin:
			widget.Spinner(c, t.Icon.Small, fg, time.Time{}, false)
		case chatBarLeadDot:
			ui.Box(c).Size(t.Icon.Small, t.Icon.Small).Shrink(0).Center().Children(func() {
				dot(c, 6, t.Color.AccentDot)
			})
		}
		if cell.ring && cell.words == "" {
			chatRingGlyph(c, t, cell.r)
			return
		}
		text(c, cell.words, t.Type.Small, fg).SingleLine().Shrink(0).FontFeatures(t.Type.Tabular...)
	})
	if cell.opens && open != nil && b.Clicked() {
		open(Action{Kind: DoStatsShow, Name: cell.page})
	}
}
