package view

import (
	"slices"
	"strconv"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/egoist/mygo/ui"

	"phroura/internal/textsafe"
	"phroura/internal/textsafe/urltext"
	"phroura/internal/ui/icons"
	"phroura/internal/ui/locales"
	"phroura/internal/ui/theme"
	"phroura/internal/ui/widget"
)

// cardPlace is where a request card shows (§3.1).
type cardPlace int

const (
	cardStream   cardPlace = iota // in the activity stream
	cardPeek                      // the drawer peeking: with "Later" and a way to expand
	cardFloating                  // over the terminal, the right island hidden
)

// revealFor is how long the eye shows a private value before it is masked
// again (§9.4).
const revealFor = 10 * time.Second

// requestCard builds the card of request r (§9.3–§9.5). Cards take no
// focus as they come (§8 rule 1), and none of their controls take the
// pointer for Card.ArmDelay (§3.2 rule 8).
func requestCard(c *ui.Context, t *theme.Tokens, m *Model, r *Request, place cardPlace) {
	if r == nil {
		return
	}
	cd := t.Card
	card := ui.Column(c.Key(r.ID)).Padding(theme.Space(3)).Gap(theme.Space(2)).Radius(cd.Radius).Background(cd.Background)
	if r.Expired {
		card = card.Border(1, t.Color.Hairline)
	} else {
		card = card.Border(1, cd.Border)
	}
	if place == cardFloating {
		for _, s := range cd.Elevation.Shadows {
			card = card.Shadow(s.X, s.Y, s.Blur, s.Spread, s.Color)
		}
	}
	base := ui.Animation{Duration: t.Motion.Base.Duration, Ease: t.Motion.Base.Ease}
	// The card fades in as it comes, over Motion.Base: timed from its
	// arrival rather than from its element, so that a card built again,
	// as the drawer expands or the stream scrolls back to it, shows at
	// once.
	if fresh := ui.Local(card, cardFreshKey{}, func() bool { return true }); *fresh {
		*fresh = false
		if c.Now().Sub(r.Arrived) < base.Duration {
			card.Jump(cardEnterKey{}, 0)
		}
	}
	opacity := card.AnimateTo(cardEnterKey{}, 1, base)
	// An expired card dims (§9.3): over Motion.Base as the card the user
	// sees expires, its element kept by the stream; at once when it is
	// built expired.
	dim := float32(1)
	if r.Expired {
		dim = t.Opacity.Dim
	}
	opacity *= card.AnimateTo(cardDimKey{}, dim, base)
	if opacity < 1 {
		card = card.Opacity(opacity)
	}
	a := arm{on: c.Now().Sub(r.Arrived) >= cd.ArmDelay, fade: 1}
	if !a.on {
		c.After(cd.ArmDelay - c.Now().Sub(r.Arrived))
		card.Jump(cardArmKey{}, t.Opacity.Disabled)
	} else {
		a.fade = card.AnimateTo(cardArmKey{}, 1, base)
	}
	card.Children(func() {
		cardHead(c, t, m, r, place, a)
		if r.Expired {
			expiredBody(c, t, r)
			return
		}
		switch r.Kind {
		case ReqConfirm:
			confirmBody(c, t, m, r, a)
		case ReqSecret:
			secretBody(c, t, m, r, a)
		case ReqPick:
			pickBody(c, t, m, r, a)
		case ReqCopy:
			copyBody(c, t, m, r, a)
		case ReqHandoff:
			handoffBody(c, t, m, r, a)
		}
	})
}

// The keys of a card's own state: whether its element is new, the
// opacities it fades in with, the card's and its controls', and the one
// it dims to as it expires.
type (
	cardFreshKey struct{}
	cardEnterKey struct{}
	cardArmKey   struct{}
	cardDimKey   struct{}
)

// arm is a card's guard against misclicks (§3.2 rule 8): none of its
// controls takes the pointer until Card.ArmDelay after it arrives, mygo
// drawing them at half opacity meanwhile; then they fade into their
// enabled look over Motion.Base, fade going from Opacity.Disabled to 1
// (§9.1). The card fades its controls only, not itself: its text was
// never dimmed.
type arm struct {
	on   bool
	fade float32
}

// opt is the option of a card's widget: disabled until the card arms,
// fading in after.
func (a arm) opt() widget.Opt { return widget.Arming(a.on, a.fade) }

// optOff is opt for a widget that is also unavailable while off.
func (a arm) optOff(off bool) widget.Opt { return widget.Arming(a.on && !off, a.fade) }

// of disables a control built without a widget until the card arms, and
// fades it in after, as opt does a widget.
func (a arm) of(e ui.Element) ui.Element {
	e = e.Disabled(!a.on)
	if a.on && a.fade < 1 {
		e = e.Opacity(a.fade)
	}
	return e
}

// cardHead is a card's first lines: what it asks of the user, how long it
// waits, and in the drawer's peek the buttons that expand it and put it
// off; then where it comes from. The origin has a line of its own: on the
// 360-wide floating card it would not fit beside the rest, and its
// directory is what tells the user which agent asks (§3.2 rule 7).
func cardHead(c *ui.Context, t *theme.Tokens, m *Model, r *Request, place cardPlace, a arm) {
	tx := locales.In(c.Locale())
	small := t.Type.Caption
	ui.Column(c).Gap(theme.Space(.5)).Children(func() {
		ui.Row(c).Gap(theme.Space(2)).AlignItems(ui.Center).MinHeight(t.Height.Compact).Children(func() {
			title := func(s string, col ui.Color) {
				text(c, s, small, col).FontWeight(theme.Semibold).MinWidth(0)
			}
			switch {
			case r.Expired:
				ringDot(c, 7, t.Color.Idle)
				title(tx.CardExpired(), t.Color.Text)
			case r.Kind == ReqSecret:
				icon(c, icons.KeyRound, t.Icon.Small, t.Card.Title)
				title(tx.CardSecretHead(), t.Card.Title)
			case r.Kind == ReqPick:
				icon(c, icons.Upload, t.Icon.Small, t.Card.Title)
				title(tx.CardPickTitle(), t.Card.Title)
			case r.Kind == ReqCopy:
				icon(c, icons.ClipboardCopy, t.Icon.Small, t.Card.Title)
				title(tx.CardCopyTitle(), t.Card.Title)
			case r.Kind == ReqHandoff:
				icon(c, icons.MousePointerClick, t.Icon.Small, t.Card.Title)
				title(tx.CardHandoffTitle(), t.Card.Title)
			default:
				dot(c, 7, t.Color.AccentDot)
				title(tx.CardConfirmTitle(), t.Card.Title)
			}
			grow(c)
			switch {
			case r.Expired:
			case everyTime(r):
				text(c, tx.CardEveryTime(), small, t.Color.TextMuted).MinWidth(0)
			case !r.Expires.IsZero():
				left := max(0, r.Expires.Sub(c.Now()))
				text(c, tx.CardExpiresIn(countdown(left)), small, t.Color.TextMuted).FontFeatures(t.Type.Tabular...).MinWidth(0)
				if left > 0 {
					c.After(clockTick(left))
				}
			}
			if place != cardPeek {
				return
			}
			if widget.IconButton(c, icons.ChevronUp, tx.DrawerExpand(), widget.Compact(), a.opt()).Shrink(0).Clicked() {
				m.expandDrawer(c)
			}
			if widget.Button(c, widget.Ghost, tx.CardLater(), widget.Compact(), a.opt()).Shrink(0).Clicked() {
				if m.Drawer.Later == nil {
					m.Drawer.Later = map[string]bool{}
				}
				m.Drawer.Later[r.ID] = true
				m.refocus(c)
			}
		})
		text(c, m.origin(r), small, t.Color.TextMuted).MinWidth(0)
	})
}

// everyTime reports whether r is a confirmation no "Always allow" covers,
// whose head says so in place of its countdown (§9.3).
func everyTime(r *Request) bool {
	return r.Kind == ReqConfirm && r.Confirm != nil && r.Confirm.Grant == "" && len(r.Confirm.Places) == 0
}

// clockTick is how long until a countdown showing d changes.
func clockTick(d time.Duration) time.Duration {
	if r := d % time.Second; r > 0 {
		return r
	}
	return time.Second
}

// origin is where a request comes from: the session, the agent and the
// directory, made safe; the directory elided in its middle (§3.2 rule 7).
// With two or more servers in the window the server comes first (§9.3),
// lest the user tell one server's request for another's.
func (m *Model) origin(r *Request) string {
	server := ""
	if len(m.Servers) > 1 {
		server = m.Host.Alias
	}
	var parts []string
	for i, s := range []string{server, r.Session, r.Agent, r.Dir} {
		if i == 3 {
			s = textsafe.MiddlePath(s, 48)
		} else {
			s = textsafe.Line(s, 48)
		}
		if s != "" {
			parts = append(parts, s)
		}
	}
	return strings.Join(parts, " · ")
}

// confirmTitle is confirmAction for q: agent.spawn that only continues
// delegations (ADR-0027) says so, as what it starts is no new sub-agent.
func confirmTitle(tx locales.Messages, q *Confirm) string {
	if q.Method == ConfirmSpawn && len(q.Spawn) > 0 && !slices.ContainsFunc(q.Spawn, func(r SpawnRow) bool { return r.Round < 2 }) {
		return tx.ConfirmSpawnSend()
	}
	return confirmAction(tx, q.Method)
}

// confirmAction is the verb of a confirmation, which its target follows.
func confirmAction(tx locales.Messages, m ConfirmMethod) string {
	switch m {
	case ConfirmPreview:
		return tx.ConfirmPreview()
	case ConfirmCloseTunnel:
		return tx.ConfirmCloseTunnel()
	case ConfirmScreenshot:
		return tx.ConfirmScreenshot()
	case ConfirmDownload, ConfirmExecutable:
		return tx.ConfirmDownload()
	case ConfirmDownloadOpen:
		return tx.ConfirmDownloadOpen()
	case ConfirmFileOpen:
		return tx.ConfirmFileOpen()
	case ConfirmDiffOpen:
		return tx.ConfirmDiffOpen()
	case ConfirmNotify:
		return tx.ConfirmNotify()
	case ConfirmTunnelList:
		return tx.ConfirmTunnelList()
	case ConfirmSpawn:
		return tx.ConfirmSpawn()
	case ConfirmBrowserAttach:
		return tx.ConfirmBrowserAttach()
	case ConfirmBrowserHost:
		return tx.ConfirmBrowserHost()
	}
	return tx.ConfirmTunnel()
}

// isURL reports whether a method's target is a URL.
func isURL(m ConfirmMethod) bool { return m == ConfirmPreview || m == ConfirmScreenshot }

// isPath reports whether a method's target is a path on the server.
func isPath(m ConfirmMethod) bool { return m >= ConfirmDownload && m <= ConfirmDiffOpen }

// isQuote reports whether a method's target is an agent's words, which
// show quoted in the body's font (§3.2 rule 7).
func isQuote(m ConfirmMethod) bool { return m == ConfirmNotify }

// targetText is a confirmation's target on one line, made safe: a URL as
// its scheme, host and path, without what may carry tokens (§3.2 rule 6),
// a path elided in its middle.
func targetText(tx locales.Messages, q *Confirm) string {
	switch {
	case q.Method == ConfirmSpawn:
		return tx.CardSpawnCount(len(q.Spawn))
	case isURL(q.Method):
		u, err := urltext.Parse(q.Target)
		if err != nil {
			return tx.AddressInvalid()
		}
		return textsafe.Line(u.Activity(), 120)
	case isPath(q.Method):
		return textsafe.MiddlePath(q.Target, 56)
	case isQuote(q.Method):
		if s := textsafe.Line(q.Target, 80); s != "" {
			return tx.SessionQuote(s)
		}
		return ""
	}
	return textsafe.Line(q.Target, 80)
}

// target shows a confirmation's target: a URL with its host standing out
// (§3.2 rule 7), as the preview's address shows it.
func target(c *ui.Context, t *theme.Tokens, q *Confirm, style theme.TextStyle, col ui.Color) {
	if isURL(q.Method) {
		urlText(c, t, q.Target, style, col)
		return
	}
	if q.Method == ConfirmBrowserAttach {
		return // the session's whole browsing: no target
	}
	if isQuote(q.Method) || q.Method == ConfirmSpawn {
		text(c, targetText(locales.In(c.Locale()), q), style, col).Shrink(1).MinWidth(0)
		return
	}
	mono(c, t, targetText(locales.In(c.Locale()), q), style, col).Shrink(1).MinWidth(0)
}

// urlText shows a URL's punycode host in col and its path muted, without
// its userinfo, query and fragment; what does not parse shows as an error,
// never as it came (§3.2 rule 7).
func urlText(c *ui.Context, t *theme.Tokens, raw string, style theme.TextStyle, col ui.Color) {
	u, err := urltext.Parse(raw)
	if err != nil {
		text(c, locales.In(c.Locale()).AddressInvalid(), style, t.Color.Danger)
		return
	}
	ui.Row(c).MinWidth(0).Shrink(1).Children(func() {
		mono(c, t, u.Host, style, col).Shrink(0)
		if u.Path != "" && u.Path != "/" {
			mono(c, t, textsafe.Line(u.Path, 120), style, t.Color.TextMuted).Shrink(1).MinWidth(0)
		}
	})
}

// confirmBody is a confirmation card's content (§9.3).
func confirmBody(c *ui.Context, t *theme.Tokens, m *Model, r *Request, a arm) {
	tx := locales.In(c.Locale())
	q := r.Confirm
	if q == nil {
		return
	}
	ui.Row(c).Gap(theme.Space(2)).AlignItems(ui.Baseline).Wrap().Children(func() {
		text(c, confirmTitle(tx, q), t.Type.Title, t.Color.Text)
		if q.Method == ConfirmSpawn {
			// The list below says what starts; this is only how many.
			target(c, t, q, t.Type.Small, t.Color.TextMuted)
		} else {
			target(c, t, q, t.Type.BodyStrong, t.Color.Text)
		}
		switch q.Method {
		case ConfirmTunnel, ConfirmPreview:
			chipText(c, t, t.Chip.NonLoopback, tx.ChipNonLoopback())
		case ConfirmDownload, ConfirmDownloadOpen, ConfirmExecutable:
			text(c, size(c.Locale(), q.Size), t.Type.Small, t.Color.TextMuted)
		}
	})
	if q.Method == ConfirmSpawn {
		spawnBody(c, t, q, a)
	}
	var rows [][2]string
	if q.Local != "" {
		rows = append(rows, [2]string{tx.CardLocal(), textsafe.Line(q.Local, 80)})
	}
	if q.Method == ConfirmCloseTunnel {
		owner := tx.CardOwnerYou()
		if q.Owner != "" {
			owner = textsafe.Line(q.Owner, 48)
		}
		rows = append(rows, [2]string{tx.CardOwner(), owner}, [2]string{tx.CardConns(), strconv.Itoa(q.Conns)})
	}
	if len(rows) > 0 || q.Why != "" {
		ui.Column(c).Radius(t.Radius.Md).Background(t.Card.Params).Padding(theme.Space(1.75), theme.Space(2.5)).
			Gap(theme.Space(1)).Children(func() {
			for _, kv := range rows {
				param(c, t, kv[0], func() { mono(c, t, kv[1], t.Type.Small, t.Color.TextSecondary) })
			}
			if q.Why != "" {
				param(c, t, tx.CardWhy(), func() { why(c, t, r, q.Why, true, a) })
			}
		})
	}
	switch q.Method {
	case ConfirmPreview:
		para(c, tx.ConfirmPreviewNote(), t.Type.Small, t.Color.TextSecondary)
	case ConfirmScreenshot:
		para(c, tx.ConfirmScreenshotNote(), t.Type.Small, t.Color.TextSecondary)
	case ConfirmDownloadOpen:
		notice(c, t, icons.TriangleAlert, t.Color.Warning, tx.ConfirmDownloadOpenNote())
	case ConfirmExecutable:
		notice(c, t, icons.ShieldAlert, t.Color.Danger, tx.ConfirmExecutableNote())
	case ConfirmBrowserAttach:
		// What allowing gives away: the user's sign-ins (ADR-0035).
		notice(c, t, icons.ShieldAlert, t.Color.Warning, tx.ConfirmBrowserAttachNote())
	case ConfirmBrowserHost:
		para(c, tx.ConfirmBrowserHostNote(), t.Type.Small, t.Color.TextSecondary)
	}
	ui.Row(c).Gap(theme.Space(1.5)).AlignItems(ui.Start).Padding(theme.Space(.5), 0, 0, 0).Children(func() {
		if widget.Button(c, widget.Primary, tx.CardAllow(), a.opt()).Clicked() {
			m.decide(c, Action{Kind: DoAllow, Request: r.ID})
		}
		if q.Method == ConfirmSpawn && len(q.Places) > 0 {
			// As Always allow in this session, but for good and for the
			// server's every session: the scope under it says so (ADR-0066).
			ui.Column(c).Gap(theme.Space(1)).Shrink(1).MinWidth(0).AlignItems(ui.Start).Children(func() {
				if widget.Button(c, widget.Secondary, spawnAllowLabel(tx, q.Places), a.opt()).Clicked() {
					m.decide(c, Action{Kind: DoAllowAlways, Request: r.ID})
				}
				// Every place it keeps, each a line: a repository may be one
				// no row names, as a worktree's (ADR-0066).
				ui.Column(c).Gap(theme.Space(.5)).Padding(0, theme.Space(1)).MinWidth(0).Children(func() {
					for i, p := range q.Places {
						para(c.Key(i), spawnPlaceText(tx, p), t.Type.Caption, t.Color.TextMuted).MinWidth(0)
					}
					para(c, tx.CardSpawnGrantScope(), t.Type.Caption, t.Color.TextMuted).MinWidth(0)
				})
			})
		} else if q.Grant != "" && q.Method != ConfirmDownloadOpen && q.Method != ConfirmExecutable {
			// The two Always allow, the broader one under the other, then
			// what both cover and what All sessions keeps (ADR-0136).
			// Start-aligned: the buttons keep their widths, whatever the
			// scope under them; Allow and Deny stay where they were.
			ui.Column(c).Gap(theme.Space(1.5)).Shrink(1).MinWidth(0).AlignItems(ui.Start).Children(func() {
				if widget.Button(c, widget.Secondary, tx.CardAllowAlways(), a.opt()).Clicked() {
					m.decide(c, Action{Kind: DoAllowAlways, Request: r.ID})
				}
				if widget.Button(c, widget.Secondary, tx.CardAllowAlwaysAll(), a.opt()).Clicked() {
					m.decide(c, Action{Kind: DoAllowAlwaysAll, Request: r.ID})
				}
				server := textsafe.Line(m.Host.Alias, 32)
				if server == "" {
					server = tx.CardThisServer()
				}
				grant, all := tx.CardGrant(textsafe.Line(q.Grant, 48)), tx.CardGrantAll(server)
				switch q.Method {
				case ConfirmDownload:
					grant = tx.CardGrantDir(textsafe.MiddlePath(q.Grant, 40))
				case ConfirmBrowserAttach:
					grant, all = tx.CardGrantBrowser(), tx.CardGrantAllBrowser(server)
				}
				ui.Column(c).Gap(theme.Space(.5)).Padding(0, theme.Space(1)).MinWidth(0).Children(func() {
					para(c, grant, t.Type.Caption, t.Color.TextMuted).MinWidth(0)
					para(c, all, t.Type.Caption, t.Color.TextMuted).MinWidth(0)
				})
			})
		}
		grow(c)
		if widget.Button(c, widget.Ghost, tx.CardDeny(), a.opt()).Clicked() {
			m.decide(c, Action{Kind: DoDeny, Request: r.ID})
		}
	})
}

// whyLines is how many lines of an agent's reason show before "More"
// (§3.2 rule 7).
const whyLines = 6

// why shows an agent's reason, quoted when quote is set: at most whyLines
// lines, with a button showing the rest when it may be longer.
func why(c *ui.Context, t *theme.Tokens, r *Request, s string, quote bool, a arm) {
	tx := locales.In(c.Locale())
	s = textsafe.Block(s, 500)
	if quote {
		s = tx.SessionQuote(s)
	}
	ui.Column(c).Gap(theme.Space(.5)).AlignItems(ui.Start).Children(func() {
		p := para(c, s, t.Type.Small, t.Color.TextSecondary)
		if !r.WhyOpen {
			p.MaxLines(whyLines)
		}
		if !mayOverflow(s, whyLines) {
			return
		}
		label := tx.CardWhyMore()
		if r.WhyOpen {
			label = tx.CardWhyLess()
		}
		if widget.Button(c, widget.Ghost, label, widget.Compact(), a.opt()).Clicked() {
			r.WhyOpen = !r.WhyOpen
		}
	})
}

// mayOverflow reports whether s may take more than n lines of a card's
// parameter column: about 40 wide characters, or 80 narrow ones, a line.
func mayOverflow(s string, n int) bool {
	lines := 0
	for _, ln := range strings.Split(s, "\n") {
		w := 0
		for _, r := range ln {
			if r >= 0x1100 {
				w += 2
			} else {
				w++
			}
		}
		lines += 1 + w/80
	}
	return lines > n || utf8.RuneCountInString(s) > 40*n
}

// param is one row of a card's parameter table: its label and its value.
func param(c *ui.Context, t *theme.Tokens, label string, value func()) {
	ui.Row(c).Gap(theme.Space(2)).AlignItems(ui.Start).Children(func() {
		text(c, label, t.Type.Small, t.Color.TextMuted).MinWidth(theme.Space(10)).Shrink(0)
		ui.Box(c).Grow(1).Shrink(1).MinWidth(0).Children(value)
	})
}

// notice is a line on a level's tint with its icon: what the user must know
// before deciding.
func notice(c *ui.Context, t *theme.Tokens, n icons.Name, col ui.Color, s string) {
	ui.Row(c).Gap(theme.Space(2)).AlignItems(ui.Start).Radius(t.Radius.Md).Background(colorTint(t, col)).
		Padding(theme.Space(2), theme.Space(2.5)).Children(func() {
		ui.Box(c).Padding(1, 0, 0, 0).Children(func() { icon(c, n, t.Icon.Small, col) })
		para(c, s, t.Type.Small, t.Color.Text).Grow(1).Shrink(1).MinWidth(0)
	})
}

// colorTint is a status color's notification tint (§9.6).
func colorTint(t *theme.Tokens, col ui.Color) ui.Color {
	n := t.Notify
	switch col {
	case t.Color.Warning:
		return n.Warning.Background
	case t.Color.Danger:
		return n.Error.Background
	case t.Color.Success:
		return n.Success.Background
	}
	return n.Info.Background
}

// expiredBody is what an expired card keeps (§9.3): its subject, greyed,
// without buttons. The subject is what the stream's entry would have said:
// a confirmation's action and target, a private input's names, a file
// request's reason, a copy card's label; never a value (§3.2 rule 6).
func expiredBody(c *ui.Context, t *theme.Tokens, r *Request) {
	tx := locales.In(c.Locale())
	subject := func(action string, detail func()) {
		ui.Row(c).Gap(theme.Space(2)).AlignItems(ui.Baseline).Wrap().Children(func() {
			text(c, action, t.Type.Title, t.Color.TextSecondary)
			detail()
		})
	}
	quoted := func(s string, n int) func() {
		return func() {
			text(c, tx.SessionQuote(textsafe.Line(s, n)), t.Type.Body, t.Color.TextSecondary).Shrink(1).MinWidth(0)
		}
	}
	switch {
	case r.Confirm != nil:
		subject(confirmTitle(tx, r.Confirm), func() { target(c, t, r.Confirm, t.Type.Body, t.Color.TextSecondary) })
	case r.Secret != nil:
		names := make([]string, len(r.Secret.Names))
		for i, n := range r.Secret.Names {
			names[i] = n.Name
		}
		subject(tx.CardSecretTitle(), func() {
			mono(c, t, textsafe.Line(strings.Join(names, ", "), 80), t.Type.Body, t.Color.TextSecondary).Shrink(1).MinWidth(0)
		})
	case r.Pick != nil:
		subject(tx.ActivityPickAction(), quoted(r.Pick.Why, 80))
	case r.Copy != nil && r.Copy.Label != "":
		subject(tx.ActivityCopyAction(), quoted(r.Copy.Label, 64))
	case r.Copy != nil:
		subject(tx.ActivityCopyAction(), func() {})
	case r.Handoff != nil:
		subject(tx.ActivityHandoffAction(), quoted(r.Handoff.Why, 80))
	}
	para(c, tx.CardExpiredNote(), t.Type.Small, t.Color.TextMuted)
}

// handoffBody is a handoff card's content (protocol §5.5 browser.handoff):
// the agent's reason, as untrusted text, the tab's site, and Take over,
// which shows the tab and gives it to the user; then Hand back, which
// gives it to the agent and answers the agent. Handing back gives the
// agent the page as the user left it, signed in: the card says so.
func handoffBody(c *ui.Context, t *theme.Tokens, m *Model, r *Request, a arm) {
	tx := locales.In(c.Locale())
	h := r.Handoff
	if h == nil {
		return
	}
	why(c, t, r, h.Why, true, a)
	ui.Column(c).Radius(t.Radius.Md).Background(t.Card.Params).Padding(theme.Space(1.75), theme.Space(2.5)).Children(func() {
		param(c, t, tx.CardHandoffPage(), func() {
			if h.Host == "" {
				text(c, tx.CardHandoffBlank(), t.Type.Small, t.Color.TextSecondary)
				return
			}
			mono(c, t, textsafe.Line(h.Host, 80), t.Type.Small, t.Color.Text)
		})
	})
	if h.Taken {
		notice(c, t, icons.MousePointerClick, t.Color.Info, tx.CardHandoffTaken())
	}
	para(c, tx.CardHandoffNote(), t.Type.Small, t.Color.TextSecondary)
	ui.Row(c).Gap(theme.Space(1.5)).AlignItems(ui.Center).Padding(theme.Space(.5), 0, 0, 0).Children(func() {
		if h.Taken {
			if widget.Button(c, widget.Primary, tx.CardHandoffBack(), a.opt()).Clicked() {
				m.do(Action{Kind: DoBrowserHandBack, Request: r.ID})
			}
			return
		}
		if widget.Button(c, widget.Primary, tx.CardHandoffTake(), a.opt()).Clicked() {
			m.do(Action{Kind: DoBrowserTakeOver, Request: r.ID})
		}
		grow(c)
		if widget.Button(c, widget.Ghost, tx.CardIgnore(), a.opt()).Clicked() {
			m.decide(c, Action{Kind: DoDeny, Request: r.ID})
		}
	})
}

// secretBody is a private input card's content (§9.4).
func secretBody(c *ui.Context, t *theme.Tokens, m *Model, r *Request, a arm) {
	tx := locales.In(c.Locale())
	s := r.Secret
	if s == nil {
		return
	}
	ui.Column(c).Gap(theme.Space(1)).Children(func() {
		text(c, tx.CardSecretAsk(textsafe.Line(r.Agent, 32), textsafe.Line(r.Session, 48), len(s.Names)), t.Type.Title, t.Color.Text).MinWidth(0)
		text(c, tx.CardWhyAgent(), t.Type.Caption, t.Color.TextMuted).Padding(theme.Space(1), 0, 0, 0)
		why(c, t, r, s.Why, false, a)
	})
	if s.File != nil {
		secretFile(c, t, s.File)
	}
	for i := range s.Names {
		n := &s.Names[i]
		name := textsafe.Line(n.Name, 64)
		ui.Column(c.Key(i)).Gap(theme.Space(1.5)).Children(func() {
			mono(c, t, name, t.Type.Small, t.Color.Text).FontWeight(theme.Medium)
			if n.HasValue() {
				ui.Row(c).Gap(theme.Space(2)).AlignItems(ui.Center).Wrap().Children(func() {
					choice := 0
					if n.Update {
						choice = 1
					}
					widget.Segmented(c, &choice, []string{tx.SecretKeep(), tx.SecretUpdate()}, a.opt())
					n.Update = choice == 1
					where := tx.SecretInFile()
					if !n.InFile {
						where = tx.SecretSavedOn(day(c.Locale(), n.Saved))
					}
					text(c, where, t.Type.Caption, t.Color.TextMuted).Shrink(0)
				})
			}
			switch {
			case n.HasValue() && !n.Update:
			case s.Multiline:
				secretArea(c, t, n, name, a)
			default:
				secretField(c, t, n, name, a)
			}
		})
	}
	ui.Row(c).Gap(theme.Space(3)).AlignItems(ui.Center).Wrap().Children(func() {
		if s.File != nil {
			return // a file has neither scope nor expiry (ADR-0132)
		}
		ui.Row(c).Gap(theme.Space(2)).AlignItems(ui.Center).Children(func() {
			text(c, tx.SecretScope(), t.Type.Small, t.Color.TextSecondary).Shrink(0)
			scope := 0
			if s.Global {
				scope = 1
			}
			opts := []widget.Opt{a.opt()}
			if s.SessionUnavailable {
				// No verified session to save under: global, chosen, or
				// nothing (protocol §5.5).
				opts = append(opts, widget.Locked(0, tx.SecretSessionRequired()))
			}
			widget.Segmented(c, &scope, []string{tx.SecretScopeSession(), tx.SecretScopeGlobal()}, opts...)
			if global := scope == 1; global != s.Global {
				s.Global = global
				rescope(s, r.Session)
			}
		})
		ui.Row(c).Gap(theme.Space(2)).AlignItems(ui.Center).Children(func() {
			text(c, tx.SecretExpiry(), t.Type.Small, t.Color.TextSecondary).Shrink(0)
			exp := s.Expiry
			if exp == 0 {
				exp = SecretExpiryDefault
			}
			opts := []widget.Option[time.Duration]{
				{Value: time.Minute, Label: tx.SecretExpiryMinute()},
				{Value: time.Hour, Label: tx.SecretExpiryHour()},
				{Value: 24 * time.Hour, Label: tx.SecretExpiryDay()},
				{Value: 7 * 24 * time.Hour, Label: tx.SecretExpiryWeek()},
			}
			widget.Select(c, &exp, opts, a.opt())
			s.Expiry = exp
		})
	})
	if s.Error != "" {
		notice(c, t, icons.CircleX, t.Color.Danger, tx.SecretFailed(textsafe.Line(s.Error, 200)))
	}
	ui.Row(c).Gap(theme.Space(1.5)).AlignItems(ui.Center).Children(func() {
		save := tx.SecretSave()
		switch {
		case s.Saving:
			save = tx.SecretSaving()
		case s.Error != "":
			save = tx.SecretRetry()
		}
		blocked := s.File != nil && s.File.Problem != SecretFileFine
		if widget.Button(c, widget.Primary, save, a.optOff(s.Saving || blocked)).Clicked() {
			m.decide(c, Action{Kind: DoSaveSecret, Request: r.ID})
		}
		if widget.Button(c, widget.Ghost, tx.DialogCancel(), a.opt()).Clicked() {
			m.decide(c, Action{Kind: DoCancel, Request: r.ID})
		}
	})
	ui.Row(c).Gap(theme.Space(1.5)).AlignItems(ui.Start).Children(func() {
		ui.Box(c).Padding(1, 0, 0, 0).Children(func() { icon(c, icons.Lock, t.Icon.Small, t.Color.TextMuted) })
		note := tx.SecretNote()
		if s.File != nil {
			note = tx.SecretFileNote()
		}
		para(c, note, t.Type.Caption, t.Color.TextMuted).Grow(1).Shrink(1).MinWidth(0)
	})
}

// secretFile says where the values go when they go into a file on the
// server (ADR-0132): its whole path, wrapped rather than cut, as the
// user decides on it; that only the user may read it and it is kept; and
// what would stop the write or put the values in a commit.
func secretFile(c *ui.Context, t *theme.Tokens, f *SecretFile) {
	tx := locales.In(c.Locale())
	ui.Column(c).Radius(t.Radius.Md).Background(t.Card.Params).Padding(theme.Space(1.75), theme.Space(2.5)).Children(func() {
		param(c, t, tx.SecretFile(), func() {
			ui.Column(c).Gap(theme.Space(.5)).Children(func() {
				para(c, textsafe.Line(f.Path, 4096), t.Type.Small, t.Color.Text).Font(t.Font.Mono).FontFeatures(monoFeatures(t)...)
				state := tx.SecretFileMode()
				switch {
				case f.Read && f.Exists:
					state = tx.SecretFileMerge()
				case f.Read:
					state = tx.SecretFileNew()
				}
				text(c, state, t.Type.Caption, t.Color.TextMuted).MinWidth(0)
			})
		})
	})
	switch f.Problem {
	case SecretFileNotRegular:
		notice(c, t, icons.CircleX, t.Color.Danger, tx.SecretFileNotRegular())
	case SecretFileTooLarge:
		notice(c, t, icons.CircleX, t.Color.Danger, tx.SecretFileTooLarge())
	}
	switch f.Git {
	case SecretGitTracked:
		notice(c, t, icons.TriangleAlert, t.Color.Warning, tx.SecretFileTracked())
	case SecretGitUntracked:
		notice(c, t, icons.TriangleAlert, t.Color.Warning, tx.SecretFileUntracked())
	}
}

// rescope offers again to keep the values saved in the scope s now has,
// the session's or global, after the user switched it: a value saved in
// the other scope is no value to keep here (§9.4).
func rescope(s *Secret, session string) {
	scope := session
	if s.Global {
		scope = "global"
	}
	for i := range s.Names {
		n := &s.Names[i]
		n.Saved, n.SavedScope = time.Time{}, ""
		for _, saved := range s.Saved {
			if saved.Name == n.Name && saved.Scope == scope && scope != "" {
				n.Saved, n.SavedScope = saved.Created, scope
			}
		}
		n.Update = !n.Saved.IsZero() && n.Value != ""
	}
}

// secretArea is the field of a value of several lines, as a certificate or
// a key (§9.4). A text area cannot mask what it holds, so the value shows
// only while the eye shows it, for revealFor; masked, the field says how
// many lines it holds, and the clipboard button fills it in unseen.
func secretArea(c *ui.Context, t *theme.Tokens, n *SecretName, name string, a arm) {
	tx := locales.In(c.Locale())
	shown := c.Now().Before(n.RevealUntil)
	if shown {
		c.After(n.RevealUntil.Sub(c.Now()))
	}
	row := ui.Row(c).Radius(t.Radius.Md).Background(t.Color.Raised).Border(1, t.Color.Border).
		Padding(theme.Space(1), theme.Space(1), theme.Space(1), theme.Space(2.5)).Gap(theme.Space(1)).AlignItems(ui.Start)
	// focus: the user's eye opened the field to type in (§8 rule 6).
	focus := ui.Local(row, secretAreaKey{}, func() bool { return false })
	row.Children(func() {
		if shown {
			area := a.of(ui.TextAreaBase(c, &n.Value)).Grow(1).Shrink(1).MinWidth(0).Height(theme.Space(24)).
				Margin(theme.Space(1), 0).Font(t.Font.Mono).FontSize(t.Type.Small.Size).Label(name)
			if *focus {
				area.Focus()
				*focus = false
			}
			if area.Changed() {
				// Typing by hand keeps it open: it masks revealFor after the
				// last change.
				n.RevealUntil = c.Now().Add(revealFor)
			}
		} else {
			summary, col := tx.SecretLinesEmpty(), t.Color.TextMuted
			if n.Value != "" {
				summary, col = tx.SecretLines(strings.Count(strings.TrimRight(n.Value, "\n"), "\n")+1), t.Color.TextSecondary
			}
			ui.Row(c).Grow(1).Shrink(1).MinWidth(0).Height(t.Height.Field - theme.Space(2)).AlignItems(ui.Center).Children(func() {
				text(c, summary, t.Type.Small, col).Shrink(1).MinWidth(0)
			})
		}
		if widget.IconButton(c, icons.ClipboardPaste, tx.SecretPaste(), widget.Compact(), a.opt()).Clicked() {
			// Windows' clipboard has CRLF line breaks; typed and pasted
			// text in the field has LF, as the editor makes it.
			n.Value = strings.ReplaceAll(c.ReadClipboard(), "\r\n", "\n")
		}
		eye, label := icons.Eye, tx.SecretReveal()
		if shown {
			eye, label = icons.EyeOff, tx.SecretHide()
		}
		if widget.IconButton(c, eye, label, widget.Compact(), a.opt()).Clicked() {
			if shown {
				n.RevealUntil = time.Time{}
			} else {
				n.RevealUntil, *focus = c.Now().Add(revealFor), true
			}
		}
	})
}

type secretAreaKey struct{}

// secretField is a masked field for a value, with the eye that shows it
// for revealFor (§9 inputs). Agents cannot fill it in.
func secretField(c *ui.Context, t *theme.Tokens, n *SecretName, name string, a arm) {
	tx := locales.In(c.Locale())
	shown := c.Now().Before(n.RevealUntil)
	if shown {
		c.After(n.RevealUntil.Sub(c.Now()))
	}
	ui.Row(c).Height(t.Height.Field).Radius(t.Radius.Md).Background(t.Color.Raised).Border(1, t.Color.Border).
		Padding(0, theme.Space(1), 0, theme.Space(2.5)).Gap(theme.Space(1)).AlignItems(ui.Center).Children(func() {
		in := a.of(ui.TextInputBase(c, &n.Value)).Grow(1).Shrink(1).MinWidth(0).Font(t.Font.Mono).
			FontSize(t.Type.Small.Size).Label(name)
		if !shown {
			in.Password()
		}
		eye, label := icons.Eye, tx.SecretReveal()
		if shown {
			eye, label = icons.EyeOff, tx.SecretHide()
		}
		if widget.IconButton(c, eye, label, widget.Compact(), a.opt()).Clicked() {
			if shown {
				n.RevealUntil = time.Time{}
			} else {
				n.RevealUntil = c.Now().Add(revealFor)
			}
		}
	})
}

// pickAccept says what files a request takes.
func pickAccept(tx locales.Messages, p *Pick) string {
	exts := textsafe.Line(strings.Join(p.Accept, " "), 48)
	if exts == "" {
		exts = tx.CardPickAny()
	}
	if p.Multiple {
		return tx.CardPickMany(exts)
	}
	return exts
}

// pickBody is a file pick card's content (§9.5): the agent's reason, the
// files being sent with their progress, and the button that opens the
// system's file dialog, which nothing opens but the user (§8 rule 5).
func pickBody(c *ui.Context, t *theme.Tokens, m *Model, r *Request, a arm) {
	tx := locales.In(c.Locale())
	p := r.Pick
	if p == nil {
		return
	}
	why(c, t, r, p.Why, true, a)
	ui.Row(c).Gap(theme.Space(1.5)).AlignItems(ui.Center).Children(func() {
		icon(c, icons.Paperclip, t.Icon.Small-2, t.Color.TextMuted)
		text(c, pickAccept(tx, p), t.Type.Caption, t.Color.TextMuted).Shrink(1).MinWidth(0)
	})
	uploading := len(p.Files) > 0
	if uploading {
		ui.Column(c).Gap(theme.Space(1.5)).Children(func() {
			for i, f := range p.Files {
				ui.Row(c.Key(i)).Gap(theme.Space(2.5)).AlignItems(ui.Center).Children(func() {
					icon(c, icons.Image, t.Icon.Small, t.Color.TextMuted)
					mono(c, t, textsafe.MiddlePath(f.Name, 48), t.Type.Small, t.Color.Text).Grow(1).Shrink(1).MinWidth(0)
					if f.Done >= f.Size {
						text(c, size(c.Locale(), f.Size), t.Type.Small, t.Color.TextMuted)
						icon(c, icons.Check, t.Icon.Small, t.Color.Success)
					} else {
						text(c, strconv.Itoa(int(f.Done*100/max(f.Size, 1)))+"%", t.Type.Small, t.Color.TextMuted).
							FontFeatures(t.Type.Tabular...)
					}
				})
				if f.Done < f.Size {
					progress(c, t, float32(f.Done)/float32(max(f.Size, 1)))
				}
			}
		})
	}
	switch p.Error {
	case PickFailed:
		notice(c, t, icons.CircleX, t.Color.Danger, tx.PickErrorFailed())
	case PickRead:
		notice(c, t, icons.CircleX, t.Color.Danger, tx.PickErrorRead())
	}
	ui.Row(c).Gap(theme.Space(1.5)).AlignItems(ui.Center).Children(func() {
		// One choice at a time: the request is done once these files are
		// uploaded, and cancelling removes them.
		if !uploading && widget.Button(c, widget.Secondary, tx.CardPickChoose(), a.opt()).Clicked() {
			m.do(Action{Kind: DoPickFiles, Request: r.ID})
		}
		grow(c)
		if widget.Button(c, widget.Ghost, tx.DialogCancel(), a.opt()).Clicked() {
			m.decide(c, Action{Kind: DoCancel, Request: r.ID})
		}
	})
}

// copyLines and copyRunes are how much of an offered text its card shows
// unopened: its first lines, up to so many characters (§3.2 rule 7).
const (
	copyLines = 6
	copyRunes = 240
)

// copyBody is a copy card's content (§9.5): the agent's label, the text as
// untrusted text, its lines wrapped so that nothing hides past a line's
// end and its invisible characters shown, and Copy, which alone puts it on
// the clipboard (protocol §5.5 clipboard.write). The whole text is copied,
// as it came.
func copyBody(c *ui.Context, t *theme.Tokens, m *Model, r *Request, a arm) {
	tx := locales.In(c.Locale())
	p := r.Copy
	if p == nil {
		return
	}
	chars := tx.CardCopyChars(p.Count)
	if p.Breaks > 0 {
		// Not lines the card shows, yet what a command line runs on.
		chars += " · " + tx.CardCopyBreaks(p.Breaks)
	}
	if label := textsafe.Line(p.Label, 100); label != "" {
		ui.Row(c).Gap(theme.Space(2)).AlignItems(ui.Baseline).Wrap().Children(func() {
			text(c, tx.SessionQuote(label), t.Type.Title, t.Color.Text).Shrink(1).MinWidth(0)
			text(c, chars, t.Type.Small, t.Color.TextMuted).Shrink(0)
		})
	} else {
		text(c, chars, t.Type.Title, t.Color.Text)
	}
	shown := copyPreview(p.Text)
	collapsed, cut := copyCollapse(shown)
	if !p.Open {
		shown = collapsed
	} else if p.Rest > 0 {
		shown += "…" // the rest, said below
	}
	ui.Column(c).Gap(theme.Space(1)).AlignItems(ui.Start).Children(func() {
		ui.Box(c).AlignSelf(ui.Stretch).Radius(t.Radius.Md).Background(t.Card.Params).Padding(theme.Space(1.75), theme.Space(2.5)).
			Children(func() {
				para(c, shown, t.Type.Small, t.Color.Text).Font(t.Font.Mono).FontFeatures(monoFeatures(t)...)
			})
		if p.Open && p.Rest > 0 {
			text(c, tx.CardCopyRest(p.Rest), t.Type.Caption, t.Color.TextMuted).MinWidth(0)
		}
		if !cut && p.Rest == 0 {
			return
		}
		label := tx.CardWhyMore()
		if p.Open {
			label = tx.CardWhyLess()
		}
		if widget.Button(c, widget.Ghost, label, widget.Compact(), a.opt()).Clicked() {
			p.Open = !p.Open
		}
	})
	if p.Hidden > 0 {
		notice(c, t, icons.TriangleAlert, t.Color.Warning, tx.CardCopyHidden(p.Hidden))
	}
	if p.Failed {
		notice(c, t, icons.CircleX, t.Color.Danger, tx.CardCopyFailed())
	}
	ui.Row(c).Gap(theme.Space(1.5)).AlignItems(ui.Center).Padding(theme.Space(.5), 0, 0, 0).Children(func() {
		label := tx.CardCopy()
		if p.Copying {
			label = tx.CardCopying()
		}
		if widget.Button(c, widget.Primary, label, a.optOff(p.Copying)).Clicked() {
			m.do(Action{Kind: DoCopy, Request: r.ID})
		}
		grow(c)
		if widget.Button(c, widget.Ghost, tx.CardIgnore(), a.optOff(p.Copying)).Clicked() {
			m.decide(c, Action{Kind: DoDeny, Request: r.ID})
		}
	})
}

// copyPreview is an offered text as its card shows it: its lines and
// indentation kept, tabs as four spaces, and the characters that would
// not show, or would change how it looks, as their code points, a leading
// BOM too (textsafe.Pasted), so that what the card shows is what gets
// pasted. The line breaks it ends with the card says in words (Breaks).
func copyPreview(s string) string {
	shown, _ := textsafe.Pasted(strings.ReplaceAll(s, "\t", "    "))
	return strings.TrimRight(shown, "\n")
}

// copyCollapse is what a copy card shows of a preview unopened: its first
// copyLines lines, at most copyRunes characters, ending in "…" where it
// left something out, and whether it did. It cuts by content, not by
// layout: the toggle shows whenever something is left out, whatever the
// font size and however the lines wrap.
func copyCollapse(shown string) (string, bool) {
	lines, n := 1, 0
	for i, r := range shown {
		if r == '\n' {
			if lines++; lines > copyLines {
				return shown[:i] + "…", true
			}
		}
		if n++; n > copyRunes {
			return strings.TrimRight(shown[:i], " \n") + "…", true
		}
	}
	return shown, false
}

// progress is a progress bar at f, from 0 to 1.
func progress(c *ui.Context, t *theme.Tokens, f float32) {
	p := t.Progress
	ui.Box(c).Height(p.Height).Radius(p.Radius).Background(p.Track).Clip().Children(func() {
		ui.Box(c).Height(p.Height).WidthPercent(100 * max(0, min(f, 1))).Radius(p.Radius).Background(p.Fill)
	})
}
