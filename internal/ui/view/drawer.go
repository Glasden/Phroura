package view

import (
	"strconv"
	"strings"

	"github.com/egoist/mygo/ui"

	"phroura/internal/textsafe"
	"phroura/internal/textsafe/urltext"
	"phroura/internal/ui/icons"
	"phroura/internal/ui/locales"
	"phroura/internal/ui/theme"
	"phroura/internal/ui/widget"
)

// drawerState is one of the drawer's five states (§3.1).
type drawerState int

const (
	drawerBar      drawerState = iota // the activity bar
	drawerPeek                        // peeking with the oldest pending card
	drawerExpanded                    // expanded over the content, by the user
	drawerFull                        // the activity is the island: no tab is chosen
	drawerDocked                      // in the status bar: the island is hidden
)

// drawerMode returns the drawer's state. Agents can make it peek, no more
// (§3.2 rule 1): only the user expands it.
func (m *Model) drawerMode() drawerState {
	switch {
	case m.Panes.RightHidden:
		return drawerDocked
	case m.Right.Chosen < 0 || m.Right.Chosen >= len(m.Right.Tabs):
		return drawerFull
	case m.Drawer.Expanded:
		return drawerExpanded
	case m.peeking() != nil:
		return drawerPeek
	}
	return drawerBar
}

// peeking returns the request the drawer peeks with: the shown session's
// oldest not put off with "Later", nil for none (§3.2 rules 2 and 3).
func (m *Model) peeking() *Request {
	for i := range m.Pending {
		r := &m.Pending[i]
		if r.Session == m.Shown && !r.Expired && !m.Drawer.Later[r.ID] {
			return r
		}
	}
	return nil
}

// drawer builds the drawer over the bottom of the right island in mode
// (bar, peek or expanded), its height changing over Motion.Drawer.
func drawer(c *ui.Context, t *theme.Tokens, m *Model, mode drawerState) {
	d := t.Drawer
	_, wh := c.Size()
	expanded := (wh - t.Layout.TitleBar - t.Layout.StatusBar) * d.ExpandedFraction
	box := ui.Column(c.Key("drawer")).Absolute().Left(0).Right(0).Bottom(0).
		Radius(d.Radius, d.Radius, 0, 0).Background(d.Background).Clip().
		Transition(ui.ElementTransition{Duration: t.Motion.Drawer.Duration, Ease: t.Motion.Drawer.Ease, Size: true})
	switch mode {
	case drawerPeek:
		// PeekHeight, or as high as a taller card, as a private input's
		// with its scope and its buttons, up to the expanded height, past
		// which the card scrolls (§3.1): its buttons must not be cut off.
		box = box.MinHeight(d.PeekHeight).MaxHeight(max(expanded, d.PeekHeight))
	case drawerExpanded:
		box = box.Height(expanded)
	default:
		box = box.Height(d.BarHeight)
	}
	// Esc collapses it (§9.9) unless the terminal has the focus: a shortcut
	// of the window's comes before the terminal's keys (mygo's terminal
	// plugin), and would take the Esc that interrupts the agent. So it is
	// the window's only while the focus is elsewhere: in the drawer, or on
	// nothing, where a click in the drawer off its controls leaves it.
	if mode == drawerExpanded && !m.terminalHasFocus(c) && c.Shortcut(0, ui.KeyEscape) {
		m.collapseDrawer(c)
	}
	d.Elevation.Apply(box).Children(func() {
		switch mode {
		case drawerPeek:
			ui.Scroll(c.Key("peek")).Shrink(1).MinHeight(0).Children(func() {
				ui.Box(c).Padding(theme.Space(2)).Children(func() {
					requestCard(c, t, m, m.peeking(), cardPeek)
				})
			})
		case drawerExpanded:
			activityPane(c, t, m, false)
		default:
			activityBar(c, t, m)
		}
	})
}

// activityBar is the drawer's one line (§3.1): what needs the user, or the
// newest activity, its time and the number of entries, and the button
// opening what an agent just put on the right (§3.2 rule 4).
func activityBar(c *ui.Context, t *theme.Tokens, m *Model) {
	tx := locales.In(c.Locale())
	offer := m.barOffer()
	row := ui.Row(c.Key("bar")).Height(t.Drawer.BarHeight).Shrink(0).AlignItems(ui.Center)
	row.Children(func() {
		b := ui.ButtonBase(c.Key("bar-expand")).Height(t.Drawer.BarHeight).Grow(1).Shrink(1).MinWidth(0).
			Padding(0, theme.Space(3), 0, theme.Space(3.5)).Gap(theme.Space(2.5)).AlignItems(ui.Center).Label(tx.DrawerExpand())
		// The bar lights up as the button it mostly is, not over its "Open".
		if b.Hovered() {
			row.Background(t.Color.StateHover)
		}
		if b.Clicked() {
			m.expandDrawer(c)
		}
		b.Children(func() {
			barLine(c, t, m)
			if a := m.newestActivity(); a != nil {
				mono(c, t, clock(c.Locale(), a.Time), t.Type.Caption, t.Color.TextMuted)
			}
			pendingChip(c, t, m)
			icon(c, icons.ChevronUp, t.Icon.Small, t.Color.TextMuted)
		})
		if offer >= 0 {
			row.Padding(0, theme.Space(3), 0, 0)
			if widget.Button(c, widget.Secondary, tx.DrawerOpenNew(), widget.Compact()).Shrink(0).Clicked() {
				m.showTab(c, offer)
			}
		}
	})
}

// newestActivity returns the shown session's newest entry, nil for none.
func (m *Model) newestActivity() *Activity {
	for i := len(m.Activity) - 1; i >= 0; i-- {
		if m.Activity[i].Session == m.Shown {
			return &m.Activity[i]
		}
	}
	return nil
}

// frontTab returns the ID of the tab the right island shows, "" for none:
// the island hidden, or showing the activity or what is unassigned.
func (m *Model) frontTab() string {
	rp := &m.Right
	if m.Page != PageMain || m.Panes.RightHidden || rp.Inbox || rp.Chosen < 0 || rp.Chosen >= len(rp.Tabs) {
		return ""
	}
	return rp.Tabs[rp.Chosen].ID
}

// noteViewed marks the newest entry as seen once its tab shows, however it
// came to the front: the tab bar, the app, or the bar's own "Open".
func (m *Model) noteViewed() {
	if a := m.newestActivity(); a != nil && a.TabID != "" && a.TabID == m.frontTab() {
		a.Viewed = true
	}
}

// barOffer returns the index of the tab the bar offers to open, -1 for
// none (§3.2 rule 4): the newest entry's, while the user has not looked at
// it and no request waits. The first setup comes after it: that can wait for
// long, and the offer ends with a look.
func (m *Model) barOffer() int {
	if m.floating() != nil || m.othersWaiting() > 0 {
		return -1
	}
	a := m.newestActivity()
	if a == nil || a.Viewed {
		return -1
	}
	return m.tabIndex(a.TabID)
}

// showTab shows the right island's tab i at the user's doing: with the
// island, were it hidden, and the drawer collapsed. What they clicked is
// gone in the next frame, so the focus goes back to where they work (§8
// rule 6).
func (m *Model) showTab(c *ui.Context, i int) {
	m.Right.ForgetOpeners()
	m.Right.Chosen, m.Right.Inbox, m.Panes.RightHidden = i, false, false
	m.PickedTab(m.Right.Tabs[i])
	m.collapseDrawer(c)
}

// barLine is the text of the activity bar and the compact bar: a request
// put off, other sessions waiting, the first setup, or the newest
// activity.
func barLine(c *ui.Context, t *theme.Tokens, m *Model) {
	tx := locales.In(c.Locale())
	row := ui.Row(c).Grow(1).Shrink(1).MinWidth(0).Gap(theme.Space(2)).AlignItems(ui.Center)
	row.Children(func() {
		if r := m.floating(); r != nil {
			head, summary := requestLine(tx, r)
			dot(c, 7, t.Color.AccentDot)
			text(c, head, t.Type.Small, t.Card.Title).FontWeight(theme.Semibold).Shrink(0)
			if summary != "" {
				text(c, summary, t.Type.Small, t.Color.TextSecondary).Shrink(1).MinWidth(0)
			}
			return
		}
		if n := m.othersWaiting(); n > 0 {
			dot(c, 7, t.Color.AccentDot)
			text(c, tx.DrawerOthersWaiting(n), t.Type.Small, t.Color.TextSecondary).Shrink(1).MinWidth(0)
			return
		}
		offer := m.barOffer()
		// The server's settings wait for the user, though no agent asks
		// (ADR-0086), and so does the first setup (§9.13).
		if offer < 0 && m.ServerCard != nil {
			icon(c, icons.Server, t.Icon.Small, t.Color.TextMuted)
			text(c, tx.ServerCardTitle(), t.Type.Small, t.Color.TextSecondary).Shrink(1).MinWidth(0)
			return
		}
		if n := m.Setup.setupLeft(); offer < 0 && m.Setup.Visible && n > 0 {
			icon(c, icons.Settings, t.Icon.Small, t.Color.TextMuted)
			text(c, tx.SetupBar(n), t.Type.Small, t.Color.TextSecondary).Shrink(1).MinWidth(0)
			return
		}
		a := m.newestActivity()
		if a == nil {
			text(c, tx.DrawerEmpty(), t.Type.Small, t.Color.TextMuted)
			return
		}
		glyph, col := activityIcon(t, *a)
		icon(c, glyph, t.Icon.Small, col)
		title := activityTitle(tx, *a)
		if offer >= 0 {
			title = offerTitle(tx, *a, m.Right.Tabs[offer])
		}
		text(c, title, t.Type.Small, t.Color.TextSecondary).Shrink(1).MinWidth(0)
	})
}

// offerTitle says what the entry a brings for its "Open" to show, by tb's
// title as it is now: a preview's follows its page (§9.11.1). A screenshot
// brings nothing new, and says what it did.
func offerTitle(tx locales.Messages, a Activity, tb RightTab) string {
	switch a.Kind {
	case ActPreview:
		return tx.DrawerNewPreview(tabTitle(tx, tb))
	case ActFile:
		return tx.DrawerNewFile(tabTitle(tx, tb))
	case ActDiff:
		return tx.DrawerNewChanges(a.Count)
	}
	return activityTitle(tx, a)
}

// compactBar is the drawer docked in the status bar while the right island
// is hidden (§3.1). A click shows the island with the drawer open, and its
// "Open" the island with the tab (§3.2 rule 5): the user's doing, so either
// may change the layout.
func compactBar(c *ui.Context, t *theme.Tokens, m *Model) {
	tx := locales.In(c.Locale())
	offer := m.barOffer()
	ui.Row(c.Key("compact-bar")).MaxWidth(520).Shrink(1).MinWidth(0).Gap(theme.Space(1)).AlignItems(ui.Center).Children(func() {
		b := ui.ButtonBase(c.Key("compact-expand")).Height(t.Drawer.CompactHeight).Shrink(1).MinWidth(0).
			Radius(t.Radius.Md).Padding(0, theme.Space(2)).Gap(theme.Space(2)).AlignItems(ui.Center).
			Label(tx.DrawerExpand())
		if b.Hovered() {
			b.Background(t.Color.StateHover)
		}
		if b.Clicked() {
			m.Panes.RightHidden = false
			// With a card waiting, it peeks in the drawer instead.
			m.Drawer.Expanded = m.floating() == nil
			m.refocus(c)
		}
		b.Children(func() {
			icon(c, icons.Activity, t.Icon.Small, t.Color.TextMuted)
			barLine(c, t, m)
			pendingChip(c, t, m)
		})
		if offer >= 0 && widget.Button(c, widget.Secondary, tx.DrawerOpenNew(), widget.Compact()).Shrink(0).Clicked() {
			m.showTab(c, offer)
		}
	})
}

// expandDrawer expands the drawer at the user's doing (§3.2 rule 1), and
// refocuses: the bar or button the user clicked had the focus, and is gone
// in the next frame.
func (m *Model) expandDrawer(c *ui.Context) {
	m.Drawer.Expanded = true
	m.refocus(c)
}

// collapseDrawer collapses it at the user's doing, and refocuses: what had
// the focus in the drawer is gone in the next frame.
func (m *Model) collapseDrawer(c *ui.Context) {
	m.Drawer.Expanded = false
	m.refocus(c)
}

// decide carries out the user's decision on a card, and refocuses.
func (m *Model) decide(c *ui.Context, a Action) {
	m.do(a)
	m.refocus(c)
}

// refocus gives the focus to where the user works, as what they clicked
// or decided on goes with the focus in it (§8 rule 6): the expanded
// drawer's collapse button, else the terminal, else nothing. Call it after
// changing the model: it asks for an element of the mode the model is now
// in, so that no request waits for an element to show, to be granted when
// something else, as an agent's tab, shows it.
//
// Only the user's doing moves the focus. A card the agent takes back,
// expired or cancelled, leaves it on nothing: in the terminal, the rest of
// a secret being typed would go to the agent (AGENTS.md invariants 3, 4).
func (m *Model) refocus(c *ui.Context) {
	for _, h := range m.win().focus.terms {
		h.CancelFocus(c)
	}
	m.win().focus.collapse.CancelFocus(c)
	switch {
	case m.Page != PageMain:
	case m.drawerMode() == drawerExpanded:
		m.win().focus.collapse.Focus(c)
	case m.Terminal != nil && m.Shown != "":
		m.termFocus().Focus(c)
	}
}

// pendingChip counts the shown session's requests waiting for the user,
// nothing while none waits: the bar says what needs the user, not how
// much happened.
func pendingChip(c *ui.Context, t *theme.Tokens, m *Model) {
	n := 0
	for _, r := range m.Pending {
		if r.Session == m.Shown && !r.Expired {
			n++
		}
	}
	if n == 0 {
		return
	}
	tx := locales.In(c.Locale())
	st := t.Chip.Pending
	chip(c, t, st, func() {
		text(c, tx.DrawerPending(n), t.Type.Caption, st.Text)
	}).Shrink(0)
}

// othersWaiting counts the sessions other than the shown one with a request
// pending.
func (m *Model) othersWaiting() int {
	seen := map[string]bool{}
	for _, r := range m.Pending {
		if r.Session != m.Shown && !r.Expired {
			seen[r.Session] = true
		}
	}
	return len(seen)
}

// sessionActivity returns the activity shown: the shown session's, or
// every session's.
func (m *Model) sessionActivity(all bool) []Activity {
	if all {
		return m.Activity
	}
	var out []Activity
	for _, a := range m.Activity {
		if a.Session == m.Shown {
			out = append(out, a)
		}
	}
	return out
}

// streamState is the activity stream's list, and the stream it showed:
// the shown session's, or "\x00all" for every session's.
type streamState struct {
	list  ui.ListState
	shown string
	seen  bool
}

type streamKey struct{}

// The identities of the stream's rows (ListState.Key): the setup card; an
// entry, by its time and its place among the entries of the same time; a
// pending card, and the card it leaves as it expires, by its request's ID.
// A row keeps its state as rows above it come and go, and the list keeps
// its place.
type (
	streamSetup  struct{}
	streamServer struct{}
	streamEntry  struct {
		at int64
		n  int
	}
	streamCard string
)

// activityPane is the activity stream: the drawer expanded, or the whole
// island when it has no tabs (full). Entries come oldest first, the
// pending cards after them.
func activityPane(c *ui.Context, t *theme.Tokens, m *Model, full bool) {
	tx := locales.In(c.Locale())
	ui.Row(c).Height(t.Height.Row).Shrink(0).Padding(0, theme.Space(2.5), 0, theme.Space(4)).Gap(theme.Space(2.5)).
		AlignItems(ui.Center).BorderWidth(0, 0, 1, 0).BorderColor(t.Color.Hairline).Children(func() {
		text(c, tx.DrawerTitle(), t.Type.Title, t.Color.Text).Shrink(0)
		scope := 0
		if m.Drawer.AllSessions {
			scope = 1
		}
		widget.Segmented(c, &scope, []string{tx.DrawerThisSession(), tx.DrawerAllSessions()})
		m.Drawer.AllSessions = scope == 1
		grow(c)
		if full {
			return
		}
		if widget.IconButton(c, icons.ChevronDown, tx.DrawerCollapse()).Bind(&m.win().focus.collapse).Clicked() {
			m.collapseDrawer(c)
		}
	})
	acts := m.sessionActivity(m.Drawer.AllSessions)
	var pending []*Request
	for i := range m.Pending {
		if r := &m.Pending[i]; m.Drawer.AllSessions || r.Session == m.Shown {
			pending = append(pending, r)
		}
	}
	if len(acts) == 0 && len(pending) == 0 && !m.Setup.Visible && m.ServerCard == nil {
		// The island with nothing in it says what will come (§9.15).
		title := tx.DrawerEmpty()
		if full && len(m.Right.Tabs) == 0 {
			title = tx.EmptyRightTitle()
		}
		ui.Column(c.Key("no-activity")).Grow(1).Shrink(1).MinHeight(0).Children(func() {
			empty(c, t, icons.Activity, title, "", "", nil)
		})
		return
	}
	// Oldest first, the pending cards last, standing at the top while they
	// fit. Past that the list follows its end, the newest in view as
	// entries come, until the user scrolls up; scrolling back down, or
	// showing another session's stream, follows it again.
	holder := ui.Column(c.Key("stream")).Grow(1).Shrink(1).MinHeight(0)
	st := ui.Local(holder, streamKey{}, func() streamState { return streamState{} })
	shown := m.Shown
	if m.Drawer.AllSessions {
		shown = "\x00all"
	}
	if st.seen && st.shown != shown {
		st.list.ScrollToEnd()
	}
	st.seen, st.shown = true, shown
	// The host's cards head every session's stream: its settings (ADR-0086),
	// then its first setup (§9.13).
	keys := make([]any, 0, len(acts)+len(pending)+2)
	if m.ServerCard != nil {
		keys = append(keys, streamServer{})
	}
	if m.Setup.Visible {
		keys = append(keys, streamSetup{})
	}
	first := len(keys)
	same := map[int64]int{}
	for _, a := range acts {
		if a.Card != nil {
			// The card an expiry left keeps its pending card's identity,
			// and so its element: it dims where it stood (§9.3).
			keys = append(keys, streamCard(a.Card.ID))
			continue
		}
		at := a.Time.UnixNano()
		keys = append(keys, streamEntry{at, same[at]})
		same[at]++
	}
	cards := len(keys)
	for _, r := range pending {
		keys = append(keys, streamCard(r.ID))
	}
	st.list.FollowEnd = true
	st.list.Key = func(i int) any { return keys[i] }
	holder.Children(func() {
		ui.List(c, &st.list, len(keys), func(i int) {
			switch {
			case i < first:
				ui.Box(c).Padding(0, 0, theme.Space(1.5), 0).Children(func() {
					if _, ok := keys[i].(streamServer); ok {
						serverCard(c, t, m)
					} else {
						setupCard(c, t, m)
					}
				})
			case i < cards && acts[i-first].Card != nil:
				// Built as the pending card is, for its element to carry over.
				ui.Box(c).Padding(theme.Space(1.5), 0, 0, 0).Children(func() {
					requestCard(c, t, m, acts[i-first].Card, cardStream)
				})
			case i < cards:
				activityRow(c, t, m, acts[i-first])
			default:
				r := pending[i-cards]
				ui.Box(c).Padding(theme.Space(1.5), 0, 0, 0).Children(func() {
					requestCard(c, t, m, r, cardStream)
				})
			}
		}).Grow(1).Shrink(1).MinHeight(0).Padding(theme.Space(2)).Gap(theme.Space(.5))
	})
}

// tabIndex returns the index of the right island's tab with id, -1 for
// none: closed, or "".
func (m *Model) tabIndex(id string) int {
	if id == "" {
		return -1
	}
	for i, tb := range m.Right.Tabs {
		if tb.ID == id {
			return i
		}
	}
	return -1
}

// activityRow is one entry of the stream: an icon, what happened, its
// time, and a "Show" button for what it opened.
func activityRow(c *ui.Context, t *theme.Tokens, m *Model, a Activity) {
	tx := locales.In(c.Locale())
	tab := m.tabIndex(a.TabID)
	row := ui.Row(c).Padding(theme.Space(2), theme.Space(2.5)).Gap(theme.Space(2.5)).AlignItems(ui.Start).Radius(t.Radius.Md)
	if tab >= 0 && row.Hovered() {
		row.Background(t.Color.StateHover)
	}
	row.Children(func() {
		glyph, col := activityIcon(t, a)
		ui.Box(c).Size(26, 26).Shrink(0).Radius(t.Radius.Md).Background(t.Color.Stage).Border(1, t.Color.Hairline).
			Center().Children(func() { icon(c, glyph, t.Icon.Small, col) })
		ui.Column(c).Grow(1).Shrink(1).MinWidth(0).Gap(1).Children(func() {
			text(c, activityTitle(tx, a), t.Type.BodyStrong, t.Color.Text)
			activityDetail(c, t, a)
		})
		ui.Column(c).Shrink(0).AlignItems(ui.End).Gap(theme.Space(1)).Children(func() {
			mono(c, t, clock(c.Locale(), a.Time), t.Type.Caption, t.Color.TextMuted)
			if tab >= 0 && widget.Button(c, widget.Secondary, tx.ActivityShow()).Clicked() {
				m.showTab(c, tab)
			}
		})
	})
}

// activityIcon is an entry's icon and its color.
func activityIcon(t *theme.Tokens, a Activity) (icons.Name, ui.Color) {
	if a.Kind == ActDecided || unansweredInput(a) {
		// Nothing about a closed request waits for the user or failed:
		// no Warning, whatever its outcome (§5.3).
		switch decidedOutcome(a) {
		case OutcomeAllowed, OutcomePhoneAllowed:
			return icons.ShieldCheck, t.Color.Success
		case OutcomeExpired:
			return icons.History, t.Color.TextMuted
		case OutcomeDisconnected:
			return icons.Unplug, t.Color.TextMuted
		}
		return icons.X, t.Color.TextMuted
	}
	if a.Error != "" {
		// A Warning, not the accent: nothing waits for the user (§5.3).
		return icons.TriangleAlert, t.Color.Warning
	}
	switch a.Kind {
	case ActDiff:
		return icons.GitCompare, t.Color.TextMuted
	case ActFile:
		return icons.FileText, t.Color.TextMuted
	case ActNotify:
		return icons.Bell, t.Color.TextMuted
	case ActSecret:
		return icons.KeyRound, t.Color.TextMuted
	case ActClipboard:
		return icons.ClipboardCopy, t.Color.TextMuted
	case ActHandoff:
		return icons.MousePointerClick, t.Color.TextMuted
	case ActPick:
		return icons.Upload, t.Color.TextMuted
	case ActShot:
		return icons.Camera, t.Color.TextMuted
	case ActTunnelOpen:
		return icons.Cable, t.Color.TextMuted
	case ActTunnelClose:
		return icons.Unplug, t.Color.TextMuted
	case ActSpawn:
		return icons.Bot, t.Color.TextMuted
	}
	return icons.Globe, t.Color.TextMuted
}

// decidedOutcome is how a closed request ended; entries without an
// outcome go by Allowed.
func decidedOutcome(a Activity) RequestOutcome {
	if a.Outcome != OutcomeUnspecified {
		return a.Outcome
	}
	if a.Allowed {
		return OutcomeAllowed
	}
	return OutcomeDenied
}

// userDecided reports whether the user closed the request, rather than
// the agent, the clock or the connection.
func userDecided(a Activity) bool {
	o := decidedOutcome(a)
	return o == OutcomeAllowed || o == OutcomeDenied || o == OutcomeUserCancelled
}

// unansweredInput reports whether an entry records a private input, a
// file request or a copy card that closed without the user's values, files
// or click: cancelled, withdrawn, expired, its session or connection gone.
// It reads as a confirmation's outcome does, not as values saved (§3.2
// rule 6), files uploaded or text copied.
func unansweredInput(a Activity) bool {
	return (a.Kind == ActSecret || a.Kind == ActPick || a.Kind == ActClipboard || a.Kind == ActHandoff) && a.Outcome != OutcomeUnspecified && a.Outcome != OutcomeAllowed
}

// outcomeTitle says how a request closed, for its action as words.
func outcomeTitle(tx locales.Messages, o RequestOutcome, action string) string {
	switch o {
	case OutcomeAllowed:
		return tx.ActivityAllowed(action)
	case OutcomeCancelled:
		return tx.ActivityWithdrawn(action)
	case OutcomeSessionClosed:
		return tx.ActivitySessionClosed(action)
	case OutcomeUserCancelled:
		return tx.ActivityCancelled(action)
	case OutcomeSettingsOff:
		return tx.ActivitySettingsOff(action)
	case OutcomeExpired:
		return tx.ActivityExpired(action)
	case OutcomeDisconnected:
		return tx.ActivityDisconnected(action)
	case OutcomePhoneAllowed:
		return tx.ActivityPhoneAllowed(action)
	case OutcomePhoneDenied:
		return tx.ActivityPhoneDenied(action)
	case OutcomePhoneHandled:
		return tx.ActivityPhoneHandled(action)
	case OutcomeSpawnClaimFailed:
		return tx.ActivitySpawnClaimFailed(action)
	}
	return tx.ActivityDenied(action)
}

// activityTitle says what an entry records, on one line.
func activityTitle(tx locales.Messages, a Activity) string {
	switch a.Kind {
	case ActDiff:
		return tx.ActivityDiff(a.Count)
	case ActFile:
		return tx.ActivityFile(textsafe.MiddlePath(a.Title, 48))
	case ActNotify:
		return tx.ActivityNotify()
	case ActSecret:
		if unansweredInput(a) {
			return outcomeTitle(tx, a.Outcome, tx.CardSecretTitle())
		}
		return tx.ActivitySecret(a.Count)
	case ActPick:
		switch {
		case unansweredInput(a):
			return outcomeTitle(tx, a.Outcome, tx.ActivityPickAction())
		case a.Error != "":
			// The one way the request fails once the user chose files.
			return tx.PickErrorDest()
		}
		return tx.ActivityPick(a.Count)
	case ActClipboard:
		switch {
		case a.Outcome == OutcomeDenied:
			return tx.ActivityCopyIgnored()
		case unansweredInput(a):
			return outcomeTitle(tx, a.Outcome, tx.ActivityCopyAction())
		}
		return tx.ActivityClipboard(a.Count)
	case ActHandoff:
		switch {
		case a.Outcome == OutcomeDenied:
			return tx.ActivityHandoffIgnored()
		case unansweredInput(a):
			return outcomeTitle(tx, a.Outcome, tx.ActivityHandoffAction())
		}
		return tx.ActivityHandoff()
	case ActShot:
		if a.Error != "" {
			return tx.ActivityShotFailed(errorText(tx, a.Error))
		}
		return tx.ActivityShot()
	case ActTunnelOpen:
		if a.Error != "" {
			return tx.ActivityTunnelOpenFailed(errorText(tx, a.Error))
		}
		return tx.ActivityTunnelOpened()
	case ActTunnelClose:
		if a.Error != "" {
			return tx.ActivityTunnelCloseFailed(errorText(tx, a.Error))
		}
		return tx.ActivityTunnelClosed()
	case ActSpawn:
		switch {
		case a.Error != "":
			return tx.ActivitySpawnFailed(errorText(tx, a.Error))
		case a.Failed > 0:
			return tx.ActivitySpawnPartial(a.Count, a.Count+a.Failed)
		}
		return tx.ActivitySpawned(a.Count)
	case ActDecided:
		action := ""
		if a.Request != nil {
			action = confirmTitle(tx, a.Request)
		}
		return outcomeTitle(tx, decidedOutcome(a), action)
	}
	if a.Error != "" {
		return tx.ActivityPreviewFailed(errorText(tx, a.Error))
	}
	return tx.ActivityPreview(textsafe.Line(a.Title, 24))
}

// errorText says why an agent's request failed, from the protocol's
// reason of its error (§4.4; docs/DESIGN.md §10 rule 4).
func errorText(tx locales.Messages, reason string) string {
	switch reason {
	case "port_not_listening":
		return tx.ErrorPortNotListening()
	case "tunnel_failed":
		return tx.ErrorTunnelFailed()
	case "load_failed":
		return tx.ErrorLoadFailed()
	case "invalid_params":
		return tx.ErrorInvalidParams()
	case "unsupported":
		return tx.ErrorUnsupported()
	case "not_ready":
		return tx.ErrorNotReady()
	case "limit_reached":
		return tx.ErrorLimitReached()
	case "policy_denied":
		return tx.ErrorPolicyDenied()
	case "not_found":
		return tx.ErrorNotFound()
	}
	return tx.ErrorOther()
}

// activityDetail is the second line of an entry. Secret values and the
// clipboard's text never show (§3.2 rule 6); URLs show without their
// query.
func activityDetail(c *ui.Context, t *theme.Tokens, a Activity) {
	tx := locales.In(c.Locale())
	muted := func(s string) { text(c, s, t.Type.Small, t.Color.TextMuted).Shrink(1).MinWidth(0) }
	switch a.Kind {
	case ActPreview, ActShot:
		u, err := urltext.Parse(a.Detail)
		if err == nil {
			mono(c, t, textsafe.Line(u.Activity(), 80), t.Type.Caption, t.Color.TextMuted).Shrink(1).MinWidth(0)
		}
	case ActTunnelOpen, ActTunnelClose:
		target := textsafe.Line(a.Detail, 64)
		if a.Count > 0 {
			target += " → localhost:" + strconv.Itoa(a.Count)
		}
		mono(c, t, target, t.Type.Caption, t.Color.TextMuted).Shrink(1).MinWidth(0)
	case ActDiff:
		ui.Row(c).Gap(theme.Space(1.5)).AlignItems(ui.Center).Children(func() {
			counts(c, t, a.Added, a.Removed)
			if a.Detail != "" {
				mono(c, t, "· "+textsafe.Line(a.Detail, 48), t.Type.Caption, t.Color.TextMuted)
			}
		})
	case ActFile:
		mono(c, t, textsafe.MiddlePath(a.Detail, 64), t.Type.Caption, t.Color.TextMuted)
	case ActSpawn:
		if a.Detail != "" {
			mono(c, t, textsafe.Line(a.Detail, 80), t.Type.Caption, t.Color.TextMuted).Shrink(1).MinWidth(0)
		}
	case ActNotify:
		text(c, tx.SessionQuote(textsafe.Line(a.Title, 200)), t.Type.Small, t.Color.TextSecondary).Shrink(1).MinWidth(0)
	case ActSecret:
		ui.Row(c).Gap(theme.Space(1.5)).AlignItems(ui.Center).MinWidth(0).Children(func() {
			mono(c, t, textsafe.Line(a.Detail, 80), t.Type.Caption, t.Color.TextMuted).Shrink(1).MinWidth(0)
			// Nothing was saved: no values to hide.
			if !unansweredInput(a) {
				muted(tx.ActivitySecretHidden())
			}
		})
	case ActClipboard:
		muted(tx.SessionQuote(textsafe.Line(a.Title, 64)))
	case ActHandoff:
		if a.Title != "" {
			mono(c, t, textsafe.Line(a.Title, 80), t.Type.Caption, t.Color.TextMuted).Shrink(1).MinWidth(0)
		}
	case ActPick:
		if a.Count == 0 {
			muted(tx.SessionQuote(textsafe.Line(a.Detail, 64)))
		} else {
			mono(c, t, textsafe.Line(a.Detail, 80), t.Type.Caption, t.Color.TextMuted).Shrink(1).MinWidth(0)
		}
	case ActDecided:
		target := ""
		if a.Request != nil {
			target = targetText(tx, a.Request)
		}
		at := clock(c.Locale(), a.Decided)
		if userDecided(a) {
			muted(tx.ActivityDecidedAt(target, at))
		} else {
			muted(tx.ActivityClosedAt(target, at))
		}
	}
}

// requestLine says what a request asks, on one line: its heading, as its
// card's, and its subject, made safe.
func requestLine(tx locales.Messages, r *Request) (head, summary string) {
	switch {
	case r.Kind == ReqSecret && r.Secret != nil:
		names := make([]string, len(r.Secret.Names))
		for i, n := range r.Secret.Names {
			names[i] = textsafe.Line(n.Name, 32)
		}
		return tx.CardSecretHead(), strings.Join(names, ", ")
	case r.Kind == ReqPick && r.Pick != nil:
		return tx.CardPickTitle(), pickAccept(tx, r.Pick)
	case r.Kind == ReqCopy && r.Copy != nil:
		if label := textsafe.Line(r.Copy.Label, 64); label != "" {
			return tx.CardCopyTitle(), tx.SessionQuote(label)
		}
		return tx.CardCopyTitle(), tx.CardCopyChars(r.Copy.Count)
	case r.Kind == ReqHandoff && r.Handoff != nil:
		return tx.CardHandoffTitle(), tx.SessionQuote(textsafe.Line(r.Handoff.Why, 64))
	case r.Confirm != nil:
		return tx.CardConfirmTitle(), confirmTitle(tx, r.Confirm) + " " + targetText(tx, r.Confirm)
	}
	return tx.CardConfirmTitle(), ""
}

// itoa is strconv.Itoa.
func itoa(n int) string { return strconv.Itoa(n) }
