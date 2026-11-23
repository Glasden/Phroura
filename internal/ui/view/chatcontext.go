package view

import (
	"math"
	"slices"

	"github.com/egoist/mygo/i18n"
	"github.com/egoist/mygo/ui"

	"phroura/internal/proto"
	"phroura/internal/ui/locales"
	"phroura/internal/ui/theme"
)

// ChatRingScale is what the context ring's full circle stands for (ADR-0038):
// the model's window, as the status line's percentage, or the window
// auto-compaction measures against, which Claude's Phroura plugin reports.
const (
	ChatRingModel = iota
	ChatRingCompact
)

// chatRingNear is how close to the threshold, as a fraction of it, the pie
// turns to Warning: the last tenth before auto-compaction.
const chatRingNear = .9

// chatRing is what the context ring shows of a Chat (ADR-0038), worked out
// apart from drawing it.
type chatRing struct {
	// whole is what the full circle stands for, 0 unknown: no ring then, only the
	// count. window is the model's.
	whole, window int
	used          int
	usedKnown     bool
	// threshold is where Claude auto-compacts, 0 unknown or off; off says which.
	threshold int
	off       bool
	// compact says the circle is the compaction window; fellBack that it was
	// asked for and is the model's, none being known.
	compact, fellBack bool
}

func chatRingOf(p *ChatPane, scale int) chatRing {
	r := chatRing{window: p.AgentModel.Window, used: p.Context.Used, usedKnown: p.Context.UsedKnown}
	k := p.Compaction
	if k.Known {
		if k.Window > 0 {
			r.window = k.Window
		}
		if k.AutoCompact {
			r.threshold = k.Threshold
		} else {
			r.off = true
		}
	}
	r.whole = r.window
	if scale == ChatRingCompact {
		if k.Known && k.CompactWindow > 0 {
			r.whole, r.compact = k.CompactWindow, true
		} else {
			r.fellBack = true
		}
	}
	return r
}

// shown says that there is something to show: a window or a count.
func (r chatRing) shown() bool { return r.whole > 0 || r.usedKnown }

// fill is how much of the circle the pie takes, 0 to 1.
func (r chatRing) fill() float32 {
	if !r.usedKnown || r.whole <= 0 {
		return 0
	}
	return float32(min(1, float64(r.used)/float64(r.whole)))
}

// tick is where on the circle the threshold stands, 0 to 1; 0 is none. The
// outline changing there is the ADR's tick.
func (r chatRing) tick() float32 {
	if r.threshold <= 0 || r.whole <= 0 {
		return 0
	}
	return float32(min(1, float64(r.threshold)/float64(r.whole)))
}

// near says that the usage is within the last tenth before the threshold, or past it.
func (r chatRing) near() bool {
	return r.usedKnown && r.threshold > 0 && float64(r.used) >= float64(r.threshold)*chatRingNear
}

// chatContextRing draws the ring at the right end of the line under the box: the
// pie is the last request's context of the whole, the outline changes where
// Claude auto-compacts. Nothing is written beside it; hovering or focusing it says the
// numbers. With no window known it is the count alone. For an agent the data tab
// reads, it is a button that opens that tab (ADR-0101): it reports the click.
func chatContextRing(c *ui.Context, t *theme.Tokens, m *Model, p *ChatPane) bool {
	r := chatRingOf(p, m.Settings.ChatRing)
	if !r.shown() {
		return false
	}
	opens := proto.SupportsStats(p.Agent)
	tx := locales.In(c.Locale())
	lines := chatRingWords(tx, c.Locale(), r, p.Agent)
	if opens {
		lines = append(lines, tx.ChatContextOpenStats())
	}
	tip := lines[0]
	for _, l := range lines[1:] {
		tip += "\n" + l
	}
	var box ui.Element
	if opens {
		box = ui.ButtonBase(c.Key("chat-ring-open"))
	} else {
		box = ui.Box(c.Key("chat-ring")).Focusable()
	}
	box.Shrink(0).Label(lines[0]).Tooltip(tip).
		Padding(0, t.Space(1.5)).Height(t.Chip.Height).AlignItems(ui.Center).Radius(t.Chip.Radius)
	if box.Hovered() {
		box.Background(t.Color.StateHover)
	}
	box.Children(func() {
		if r.whole <= 0 {
			text(c, chatTokens(tx, c.Locale(), r.used), t.Type.Small, t.Color.TextMuted).FontFeatures(t.Type.Tabular...)
			return
		}
		chatRingGlyph(c, t, r)
	})
	return opens && box.Clicked()
}

// chatRingGlyph is the ring itself, Chat.Ring across.
func chatRingGlyph(c *ui.Context, t *theme.Tokens, r chatRing) ui.Element {
	k := t.Chat
	return ui.Box(c).Size(k.Ring, k.Ring).Shrink(0).Draw(func(p *ui.Painter, b ui.Rect) {
		drawChatRing(p, b, k, r)
	})
}

// drawChatRing paints r in b: a pie of the context used, clockwise from twelve
// o'clock, in an outline that changes where the threshold stands. An arc on a
// track, at this size, read as the spinner of a working Chat, and a tick across
// it as the tail of a Q.
func drawChatRing(p *ui.Painter, b ui.Rect, k theme.Chat, r chatRing) {
	cx, cy := b.X+b.W/2, b.Y+b.H/2
	radius := (min(b.W, b.H) - k.RingLine) / 2
	outline := func(from, to float32, color ui.Color) {
		if to <= from {
			return
		}
		var o ui.Path
		chatRingCircle(&o, cx, cy, radius)
		if from > 0 || to < 1 {
			o.Cap(ui.ButtCap).Trim(from, to)
		}
		p.StrokePath(&o, k.RingLine, color)
	}
	// Before the first reply the outline is all faint: one changing color with
	// nothing inside it was the spinner again.
	switch t := r.tick(); {
	case !r.usedKnown:
		outline(0, 1, k.RingBeyond)
	case t > 0:
		outline(0, t, k.RingBudget)
		outline(t, 1, k.RingBeyond)
	default:
		outline(0, 1, k.RingBudget)
	}
	f := r.fill()
	if f <= 0 {
		return
	}
	color := k.RingUsed
	if r.near() {
		color = k.RingNear
	}
	in := radius - k.RingInset
	var w ui.Path
	if f >= 1 {
		chatRingCircle(&w, cx, cy, in)
	} else {
		w.MoveTo(cx, cy)
		n := max(2, int(math.Ceil(float64(64*f))))
		for i := 0; i <= n; i++ {
			a := 2 * math.Pi * float64(f) * float64(i) / float64(n)
			w.LineTo(cx+in*float32(math.Sin(a)), cy-in*float32(math.Cos(a)))
		}
		w.Close()
	}
	p.FillPath(&w, color)
}

// chatRingCircle adds a circle that starts at twelve o'clock and goes clockwise,
// as Trim draws a ring filling: Path.Circle starts at three.
func chatRingCircle(p *ui.Path, cx, cy, r float32) {
	const k = 0.5522847498
	p.MoveTo(cx, cy-r)
	p.CubeTo(cx+r*k, cy-r, cx+r, cy-r*k, cx+r, cy)
	p.CubeTo(cx+r, cy+r*k, cx+r*k, cy+r, cx, cy+r)
	p.CubeTo(cx-r*k, cy+r, cx-r, cy+r*k, cx-r, cy)
	p.CubeTo(cx-r, cy-r*k, cx-r*k, cy-r, cx, cy-r)
}

// chatRingWords is what hovering the ring says, a line each: the usage of the
// whole, then auto-compaction, then why something is missing.
func chatRingWords(tx locales.Messages, locale string, r chatRing, agent string) []string {
	n := func(v int) string { return chatTokens(tx, locale, v) }
	var lines []string
	switch {
	case r.whole > 0 && r.usedKnown:
		pct := i18n.FormatNumber(locale, float64(r.used)/float64(r.whole), i18n.NumberOptions{Percent: true})
		if r.compact {
			lines = append(lines, tx.ChatContextOfCompact(n(r.used), n(r.whole), pct))
		} else {
			lines = append(lines, tx.ChatContextOf(n(r.used), n(r.whole), pct))
		}
	case r.whole > 0:
		if r.compact {
			lines = append(lines, tx.ChatContextCompactWindow(n(r.whole)))
		} else {
			lines = append(lines, tx.ChatContextWindow(n(r.window)))
		}
		lines = append(lines, tx.ChatContextUsageLater())
	default:
		lines = append(lines, tx.ChatContextUsed(n(r.used)))
	}
	switch {
	case r.off:
		lines = append(lines, tx.ChatContextCompactOff())
	case r.threshold > 0 && !r.usedKnown:
		lines = append(lines, tx.ChatContextCompactAt(n(r.threshold)))
	case r.threshold > 0 && r.used >= r.threshold:
		lines = append(lines, tx.ChatContextCompactNext())
	case r.threshold > 0:
		lines = append(lines, tx.ChatContextToCompact(n(r.threshold-r.used)))
	}
	switch {
	case r.window <= 0 && agentReportsWindow(agent):
		lines = append(lines, tx.ChatContextNoWindow())
	case r.fellBack:
		lines = append(lines, tx.ChatContextFellBack())
	}
	return lines
}

// agentReportsWindow says that kind tells the window only through an
// optional setup target, its status line or Phroura's plugin: Claude Code.
func agentReportsWindow(kind string) bool {
	spec, ok := proto.LookupAgent(kind)
	return ok && spec.StatuslineWindow
}

// chatPluginAgent is the agent whose Phroura plugin reports where it
// auto-compacts (ADR-0038): Claude Code.
func chatPluginAgent() string {
	for _, spec := range proto.Agents {
		if slices.ContainsFunc(spec.SetupFiles, func(f proto.SetupFile) bool { return f.Kind == proto.SetupPlugin }) {
			return spec.Kind
		}
	}
	return ""
}

// chatTokens writes a count of tokens short, the way the locale groups large
// numbers: by thousands in English ("18.4K", "1M"), by ten thousands in Chinese
// ("18.4 万", "100 万"). One decimal under a hundred units, none from there.
func chatTokens(tx locales.Messages, locale string, n int) string {
	step := 1000.0
	if tx.ChatTokensDigits() == "4" {
		step = 10000
	}
	units := []func(string) string{tx.ChatTokensUnit1, tx.ChatTokensUnit2}
	v, u := float64(n), -1
	for u+1 < len(units) && v >= step {
		v /= step
		u++
	}
	if u < 0 {
		return i18n.FormatNumber(locale, n, i18n.NumberOptions{})
	}
	o := i18n.NumberOptions{MaxFractionDigits: 1}
	if v >= 100 {
		o = i18n.NumberOptions{Integer: true}
		// Rounded up to a whole next unit, it is written in that one.
		if math.Round(v) >= step && u+1 < len(units) {
			v, u = v/step, u+1
			o = i18n.NumberOptions{MaxFractionDigits: 1}
		}
	}
	return units[u](i18n.FormatNumber(locale, v, o))
}
