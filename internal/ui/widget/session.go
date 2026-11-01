package widget

import (
	"math"
	"strconv"
	"time"

	"github.com/egoist/mygo/ui"

	"glaterm/internal/textsafe"
	"glaterm/internal/ui/icons"
	"glaterm/internal/ui/locales"
	"glaterm/internal/ui/theme"
)

// SessionState is what a session row shows of its session's state
// (docs/DESIGN.md §9.2).
type SessionState int

const (
	// SessionIdle: the agent is idle. Subtitle: the agent's name and how
	// long it has been idle.
	SessionIdle SessionState = iota
	// SessionPending: a request of glaterm's own waits, confirm or input.
	// A pulsing AccentDot; the subtitle, glaterm's, says what waits.
	SessionPending
	// SessionWaiting: the agent reported it waits for the user. The
	// AccentDot without the ring, so that the ring comes from glaterm
	// alone; the subtitle is the agent's message, quoted.
	SessionWaiting
	// SessionRunning: a pulsing Success dot; the subtitle is the agent's
	// message, with a band of light crossing it.
	SessionRunning
	// SessionError: a Danger dot and subtitle.
	SessionError
	// SessionShell: no agent, or the agent ended; the subtitle is the
	// pane's command, in the monospace font.
	SessionShell
	// SessionResumable: the tmux session is gone, the agent's conversation
	// is not. No dot; the row is dimmed but for its Resume button.
	SessionResumable
)

// Session is what a session row shows.
type Session struct {
	Name     string
	Icon     icons.Name // the agent's, or SquareTerminal for a shell
	State    SessionState
	Subtitle string
	// Trailing is short text at the right, as how long ago.
	Trailing string
	// Unread counts the agent's content routed to the session while it is
	// not attached (protocol §5.6), shown on the icon block.
	Unread int
	// Offline marks a session of a connection being restored: a hollow dot,
	// the row dimmed.
	Offline bool
}

// SessionRowResult is what the user did with a session row in this frame.
type SessionRowResult struct {
	// Row is the row; its Clicked reports that the user chose the session.
	Row ui.Element
	// Resume reports a click on the Resume button.
	Resume bool
	// Menu is the item of the row's menu chosen, -1 for none.
	Menu int
}

type sessionKey struct{}

// sessionRowState is a row's state from frame to frame: its menu, open
// from its … button, and its session's state since when, which the ring
// and the band of light start from.
type sessionRowState struct {
	menu  bool
	seen  bool
	state SessionState
	since time.Time
}

// SessionRow builds a row of the session list (docs/DESIGN.md §9.2): 44
// high, the icon block with the status dot on its corner and the unread
// count on the other, the name over the subtitle, then Trailing, the
// Resume button, and a … button opening menu, as a secondary click and
// the menu key do. The selected row lies on StateActive, where the
// subtitle keeps to TextSecondary (§5.2); the … button shows on the
// selected and the hovered row and keeps its room otherwise. Build each
// row with c.Key of its session's name.
//
// The name, the subtitle and Trailing are made safe for display
// (internal/textsafe): they come from the server, the subtitle from the
// agent. The ring of a pending or running dot and the band of light of a
// running subtitle are drawn in Draw callbacks at Motion.AmbientFPS
// (§7.3 level 1), and are still where motion is reduced (§7.4).
func SessionRow(c *ui.Context, s Session, selected bool, menu []MenuItem) SessionRowResult {
	t := theme.Of(c)
	tr := t.SessionRow
	msgs := locales.In(c.Locale())
	res := SessionRowResult{Menu: -1}
	name := textsafe.Line(s.Name, 200)
	row := ui.ButtonBase(c).Label(name).Height(tr.Height).Padding(0, theme.Space(2)).Gap(theme.Space(2.5)).
		Radius(tr.Radius).AlignItems(ui.Center).Transition(t.Motion.Colors())
	res.Row = row
	st := ui.Local(row, sessionKey{}, func() sessionRowState { return sessionRowState{} })
	if !st.seen || st.state != s.State {
		st.seen, st.state, st.since = true, s.State, c.Now()
	}
	hovered := row.Hovered()
	surface := tr.Surface
	switch {
	case selected:
		row.Background(tr.Selected)
		surface = tr.SurfaceSelected
	case hovered:
		row.Background(tr.Hover)
		surface = tr.SurfaceHover
	}
	dim := s.Offline || s.State == SessionResumable
	content := float32(1)
	if dim {
		content = t.Opacity.Dim
	}
	row.Children(func() {
		sessionIcon(c, t, s, surface, st.since).Opacity(content)
		// The name keeps some room beside a long Resume button.
		ui.Column(c).Grow(1).Shrink(1).MinWidth(theme.Space(16)).Gap(theme.Space(.5)).Opacity(content).Children(func() {
			ui.Row(c).Gap(theme.Space(2)).AlignItems(ui.Baseline).Children(func() {
				ui.Text(c, name).SingleLine().Grow(1).MinWidth(0).
					FontSize(t.Type.BodyStrong.Size).FontWeight(t.Type.BodyStrong.Weight).TextColor(tr.Title)
				if s.Trailing != "" {
					ui.Text(c, textsafe.Line(s.Trailing, 40)).SingleLine().Shrink(0).
						FontSize(t.Type.Caption.Size).TextColor(t.Color.TextSecondary)
				}
			})
			if s.Subtitle != "" {
				sessionSubtitle(c, t, msgs, s, selected, st.since)
			}
		})
		if s.State == SessionResumable {
			res.Resume = Button(c, Secondary, msgs.SessionResume()).Shrink(0).Clicked()
		}
		if len(menu) > 0 {
			more := IconButton(c, icons.Ellipsis, msgs.SessionMore()).Shrink(0)
			if !selected && !hovered && !st.menu && !more.FocusVisible() {
				// Out of sight, keeping its room, so that the row does not
				// reflow as the pointer comes.
				more.Opacity(0).IgnoreInput(true)
			}
			if more.Clicked() {
				st.menu = !st.menu
			}
			if i := Menu(c, more, &st.menu, menu); i >= 0 {
				res.Menu = i
			}
		}
	})
	if len(menu) > 0 {
		if i := ContextMenu(c, row, menu); i >= 0 {
			res.Menu = i
		}
	}
	return res
}

// sessionIcon builds the icon block: the agent's icon, the status dot at
// the bottom right, cut out of the block by a ring of surface, and the
// unread count at the top right.
func sessionIcon(c *ui.Context, t *theme.Tokens, s Session, surface ui.Color, since time.Time) ui.Element {
	tr := t.SessionRow
	block := ui.Box(c).Size(tr.IconBlock, tr.IconBlock).Shrink(0).Radius(t.Radius.Sm).Background(tr.IconFill).
		Center().TextColor(tr.Icon)
	return block.Children(func() {
		icons.Icon(c, s.Icon, t.Icon.Small)
		if dot, ring, period := sessionDot(t, s.State); dot != ui.Transparent {
			sessionStatusDot(c, t, dot, surface, s.Offline, ring, period, since)
		}
		if s.Unread > 0 {
			n := strconv.Itoa(min(s.Unread, 99))
			if s.Unread > 99 {
				n = "99+"
			}
			h := tr.BadgeHeight
			ui.Box(c).Absolute().Top(-h/2+2).Right(-h/2+2).Height(h).MinWidth(h).Padding(0, theme.Space(1)).
				Radius(t.Radius.Pill).Background(tr.Badge).Border(tr.DotCut/2, surface).Center().Children(func() {
				ui.Text(c, n).SingleLine().FontSize(t.Type.Caption.Size).FontWeight(t.Type.Label.Weight).
					TextColor(tr.BadgeText)
			})
		}
	})
}

// sessionDot returns the color of a state's dot, Transparent for none,
// and whether it pulses, and how fast.
func sessionDot(t *theme.Tokens, state SessionState) (ui.Color, bool, time.Duration) {
	tr := t.SessionRow
	switch state {
	case SessionPending:
		return tr.PendingDot, true, t.Motion.PulseWaiting
	case SessionWaiting:
		return tr.PendingDot, false, 0
	case SessionRunning:
		return tr.RunningDot, true, t.Motion.PulseRunning
	case SessionError:
		return tr.ErrorDot, false, 0
	case SessionResumable:
		return ui.Transparent, false, 0
	}
	return tr.IdleDot, false, 0
}

// sessionStatusDot draws the status dot on the icon block's corner, hollow
// while offline, with a ring spreading from it every period from since
// when ring is set, unless motion is reduced or the session is offline.
func sessionStatusDot(c *ui.Context, t *theme.Tokens, color, surface ui.Color, offline, ring bool, period time.Duration, since time.Time) {
	tr := t.SessionRow
	d := tr.Dot + 2*tr.DotCut
	dot := ui.Box(c).Absolute().Right(-tr.DotCut-1).Bottom(-tr.DotCut-1).Size(d, d).Radius(d / 2).
		Background(surface).Center()
	dot.Children(func() {
		inner := ui.Box(c).Size(tr.Dot, tr.Dot).Radius(tr.Dot / 2)
		if offline {
			inner.Border(1.5, color)
		} else {
			inner.Background(color)
		}
	})
	if !ring || offline || t.Motion.Reduced {
		return
	}
	fps := float32(t.Motion.AmbientFPS)
	dot.DrawOver(func(p *ui.Painter, r ui.Rect) {
		phase := cycle(p.Now(), since, period)
		cx, cy := r.X+r.W/2, r.Y+r.H/2
		rad := tr.Dot/2 + phase*tr.Dot
		// Fades out as it spreads, easing out.
		alpha := float32(.55 * math.Pow(float64(1-phase), 1.6))
		p.Stroke(ui.Rect{X: cx - rad, Y: cy - rad, W: 2 * rad, H: 2 * rad}, color.Alpha(alpha), rad, 1.5)
		p.AnimationFrameRate(fps)
	})
}

// sessionSubtitle builds the subtitle of s in its state's color: a band of
// light crosses a running one.
func sessionSubtitle(c *ui.Context, t *theme.Tokens, msgs locales.Messages, s Session, selected bool, since time.Time) {
	tr := t.SessionRow
	text := textsafe.Line(s.Subtitle, 200)
	color, font := tr.Subtitle, t.Font.UI
	switch s.State {
	case SessionPending:
		color = tr.SubtitlePending
	case SessionWaiting:
		text, color = msgs.SessionQuote(text), t.Color.TextSecondary
	case SessionError:
		color = tr.SubtitleError
	case SessionShell:
		font = t.Font.Mono
	}
	band := t.Color.TextSecondary
	if selected {
		color, band = tr.SubtitleSelected, tr.Title
	}
	sub := ui.Text(c, text).SingleLine().Font(font).FontSize(t.Type.Small.Size).FontWeight(t.Type.Small.Weight).
		TextColor(color)
	if s.State != SessionRunning || s.Offline || t.Motion.Reduced {
		return
	}
	shimmer(c, t, sub, text, font, band, since)
}

// shimmerSlices are the slices of the band of light, from its middle out,
// with how much of band each paints.
var shimmerSlices = [...]float32{1, .7, .4, .15}

// shimmer draws a band of light crossing sub, a line of text, every
// Motion.Shimmer from since: over sub, its text again in band, clipped to
// slices of the band that fade out from its middle. Where sub is cut short
// with an ellipsis, the band stops before it.
func shimmer(c *ui.Context, t *theme.Tokens, sub ui.Element, text, font string, band ui.Color, since time.Time) {
	span := ui.Span{Text: text, Font: font, Size: t.Type.Small.Size, Weight: t.Type.Small.Weight}
	natural, high := c.MeasureText(0, span)
	ellipsis, _ := c.MeasureText(0, ui.Span{Text: "…", Font: font, Size: t.Type.Small.Size})
	period := t.Motion.Shimmer
	fps := float32(t.Motion.AmbientFPS)
	slice := t.Type.Small.Size * .75
	cutFor, cut := float32(-1), float32(0)
	sub.DrawOver(func(p *ui.Painter, r ui.Rect) {
		right := r.X + min(natural, r.W)
		if natural > r.W+.5 {
			// Cut short: up to the glyphs shown before the ellipsis.
			if cutFor != r.W {
				cutFor, cut = r.W, fitWidth(p, span, r.W-ellipsis)
			}
			right = r.X + cut
		}
		width := 2 * slice * float32(len(shimmerSlices))
		phase := cycle(p.Now(), since, period)
		// From before the text's start to past its end.
		mid := r.X - width/2 + phase*(right-r.X+width)
		for i, a := range shimmerSlices {
			s := span
			s.Color = band.Alpha(a)
			for _, x := range [...]float32{mid + float32(i)*slice, mid - float32(i+1)*slice} {
				clip := ui.Rect{X: max(x, r.X), Y: r.Y, W: min(x+slice, right) - max(x, r.X), H: r.H}
				if clip.W <= 0 {
					continue
				}
				// Its line in the middle of sub's, whose line is as high as
				// the element's line height makes it.
				p.Clip(clip, 0, func() { p.RichText(r.X, r.Y+(r.H-high)/2, 0, s) })
			}
		}
		p.AnimationFrameRate(fps)
	})
}

// fitWidth returns the width of the longest start of span's text, in
// runes, no wider than limit.
func fitWidth(p *ui.Painter, span ui.Span, limit float32) float32 {
	runes := []rune(span.Text)
	width := func(n int) float32 {
		s := span
		s.Text = string(runes[:n])
		w, _ := p.MeasureText(0, s)
		return w
	}
	lo, hi := 0, len(runes) // width(lo) <= limit
	for lo < hi {
		mid := (lo + hi + 1) / 2
		if width(mid) <= limit {
			lo = mid
		} else {
			hi = mid - 1
		}
	}
	return width(lo)
}

// cycle returns how far into its period, from 0 to 1, a cycle started at
// since is at now.
func cycle(now, since time.Time, period time.Duration) float32 {
	d := now.Sub(since) % period
	if d < 0 {
		d += period
	}
	return float32(d) / float32(period)
}
