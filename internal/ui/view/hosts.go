package view

import (
	"net/netip"
	"strings"
	"time"
	"unicode"

	"github.com/egoist/mygo/ui"

	"phroura/internal/textsafe"
	"phroura/internal/ui/icons"
	"phroura/internal/ui/locales"
	"phroura/internal/ui/theme"
	"phroura/internal/ui/widget"
)

// hostsState is a host list's state from frame to frame (§9.14): the
// start page and the title bar's switcher each have one. hi is the row
// highlighted among those that can be chosen, -1 for none; ptr, over and
// seen tell a pointer moving from rows scrolling under it, as in the font
// picker.
type hostsState struct {
	query      string
	hi         int
	list       ui.ListState
	ptr        [2]float32
	over, seen bool
}

// switcherState is the title bar's host list popover.
type switcherState struct {
	open, wasOpen bool
	picker        hostsState
}

// hostItem is a row of a host list: a section's caption, a host of
// Hosts.Entries, or the row connecting to what was typed.
type hostItem struct {
	caption string // a caption row's text; the rest unused
	entry   int    // index into Hosts.Entries; -1 for the typed row
	typed   string // what was typed, for the typed row
}

// hostItems returns the rows showing for query, and the indices of those
// that can be chosen. With captions, and nothing typed, the recent hosts
// and the others of ~/.ssh/config each get a caption.
func hostItems(tx locales.Messages, hosts HostList, query string, captions bool) (items []hostItem, choice []int) {
	q := strings.TrimSpace(query)
	lq := strings.ToLower(q)
	add := func(it hostItem) {
		if it.caption == "" {
			choice = append(choice, len(items))
		}
		items = append(items, it)
	}
	recent, other, exact := false, false, false
	for i, e := range hosts.Entries {
		if lq != "" && !strings.Contains(strings.ToLower(e.Target), lq) && !strings.Contains(strings.ToLower(e.Address), lq) {
			continue
		}
		exact = exact || strings.EqualFold(e.Target, q)
		if captions && lq == "" {
			switch {
			case !e.Used.IsZero() && !recent:
				recent = true
				add(hostItem{caption: tx.HostsRecent()})
			case e.Used.IsZero() && !other:
				other = true
				add(hostItem{caption: tx.HostsFromConfig()})
			}
		}
		add(hostItem{entry: i})
	}
	if q != "" && !exact && typedTarget(q) {
		add(hostItem{entry: -1, typed: q})
	}
	return items, choice
}

// typedTarget reports whether s may be connected to as typed: one host,
// as an alias or [user@]host[:port], which the app checks in full.
func typedTarget(s string) bool {
	if len(s) > 255 || strings.HasPrefix(s, "-") || strings.Contains(s, ",") || strings.HasSuffix(s, ":") {
		return false
	}
	host := s[strings.LastIndexByte(s, '@')+1:]
	if host == "" || strings.HasPrefix(host, "-") {
		return false
	}
	// More than one colon outside brackets is only an IPv6 address.
	if !strings.HasPrefix(host, "[") && strings.Count(host, ":") > 1 {
		if ip, err := netip.ParseAddr(host); err != nil || !ip.Is6() {
			return false
		}
	}
	return !strings.ContainsFunc(s, func(r rune) bool { return unicode.IsSpace(r) || unicode.IsControl(r) })
}

// hostField builds a host list's field, filtering the hosts and taking
// their keys. big is the start page's, Height.Row high with the Enter
// hint; the switcher's is Height.Field high.
func hostField(c *ui.Context, t *theme.Tokens, st *hostsState, big bool) ui.Element {
	tx := locales.In(c.Locale())
	h, size, gap := t.Height.Field, t.Type.Body.Size, theme.Space(2)
	if big {
		h, size, gap = t.Height.Row, t.Type.Body.Size+1, theme.Space(2.5)
	}
	var in ui.Element
	ui.Row(c).Height(h).Shrink(0).Radius(t.Radius.Md).Background(t.Color.Raised).Border(1, t.Color.Border).
		Padding(0, theme.Space(2.5), 0, theme.Space(3)).Gap(gap).AlignItems(ui.Center).Children(func() {
		icon(c, icons.Server, t.Icon.Medium, t.Color.TextMuted)
		in = ui.TextInputBase(c, &st.query).Grow(1).Shrink(1).MinWidth(0).FontSize(size).
			Font(t.Font.Mono).FontFeatures(monoFeatures(t)...).TextColor(t.Color.Text).
			Label(tx.HostsField()).Placeholder(tx.HostsField())
		if big {
			kbd(c, t, "Enter")
		}
	})
	return in
}

// hostKeys gives the field the list's keys, and returns the row Enter
// chose among n that can be chosen, or -1.
func hostKeys(field ui.Element, st *hostsState, choice []int) int {
	n := len(choice)
	move := func(to int) {
		if n == 0 {
			return
		}
		st.hi = max(0, min(to, n-1))
		st.list.ScrollIntoView(choice[st.hi])
	}
	switch {
	case field.Shortcut(0, ui.KeyDown):
		move(st.hi + 1)
	case field.Shortcut(0, ui.KeyUp):
		move(st.hi - 1)
	}
	if field.Submitted() && st.hi >= 0 && st.hi < n {
		return st.hi
	}
	return -1
}

// hostRowState is how a host row shows the window's connection to it.
type hostRowState int

const (
	hostIdle hostRowState = iota
	hostConnecting
	hostConnected
	hostFailed
)

// rowState tells how the connection to e stands: only the hosts in the
// window have one, the current one's Host.Alias and the others' in Servers
// (ADR-0088).
func (m *Model) rowState(e HostEntry) hostRowState {
	host, in := m.Host, strings.EqualFold(e.Target, m.Host.Alias)
	for _, s := range m.Servers {
		if s.Model != nil && !in && strings.EqualFold(e.Target, s.Model.Host.Alias) {
			host, in = s.Model.Host, true
		}
	}
	if !in {
		return hostIdle
	}
	switch host.State {
	case ConnConnecting, ConnReconnecting:
		return hostConnecting
	case ConnConnected:
		return hostConnected
	case ConnDisconnected:
		if host.Problem != ProblemNone {
			return hostFailed
		}
	}
	return hostIdle
}

// hostList builds the rows of items, indices into entries, in a list as
// high as max (0 to fill its parent). It returns the target chosen by a
// click and the host whose remove button was clicked, "" for none: the
// caller sends them once the rows are built, since the app may change
// Model.Hosts at once.
func hostList(c *ui.Context, t *theme.Tokens, m *Model, st *hostsState, entries []HostEntry, items []hostItem, choice []int, maxH float32) (list ui.Element, chosen, forget string) {
	tx := locales.In(c.Locale())
	hover := -1
	rowH := t.Height.MenuRow + theme.Space(1)
	st.list.Key = func(i int) any {
		it := items[i]
		switch {
		case it.caption != "":
			return "caption:" + it.caption
		case it.entry < 0:
			return "typed"
		}
		return "host:" + entries[it.entry].Target
	}
	list = ui.List(c, &st.list, len(items), func(i int) {
		it := items[i]
		if it.caption != "" {
			top := theme.Space(3)
			if i == 0 {
				top = theme.Space(1)
			}
			ui.Row(c).Padding(top, theme.Space(3), theme.Space(1), theme.Space(3)).Children(func() {
				text(c, it.caption, t.Type.Caption, t.Color.TextMuted).FontWeight(theme.Medium).SingleLine()
			})
			return
		}
		k := indexOf(choice, i)
		var e HostEntry
		label := tx.HostsConnectTyped(it.typed)
		if it.entry >= 0 {
			e = entries[it.entry]
			label = e.Target
		}
		row := ui.Row(c).Label(label).Height(rowH).Padding(0, theme.Space(2), 0, theme.Space(3)).
			Gap(theme.Space(2.5)).Radius(t.Radius.Md).AlignItems(ui.Center)
		if row.Hovered() {
			hover = k
		}
		if k == st.hi {
			row.Background(t.Color.StateHover)
		}
		remove := false
		row.Children(func() {
			if it.entry < 0 {
				icon(c, icons.ArrowRight, t.Icon.Medium, t.Color.TextMuted)
				ui.Row(c).Gap(theme.Space(1.5)).AlignItems(ui.Center).Grow(1).Shrink(1).MinWidth(0).Children(func() {
					text(c, tx.HostsConnectTyped(textsafe.Line(it.typed, 96)), t.Type.Body, t.Color.Text).
						SingleLine().Shrink(1).MinWidth(0)
				})
				return
			}
			state := m.rowState(e)
			ic := t.Color.TextMuted
			if state == hostConnected {
				ic = t.Color.Text
			}
			icon(c, icons.Server, t.Icon.Medium, ic)
			ui.Row(c).Gap(theme.Space(2.5)).AlignItems(ui.Center).Grow(1).Shrink(1).MinWidth(0).Children(func() {
				text(c, textsafe.Line(e.Target, 96), t.Type.Body, t.Color.Text).FontWeight(theme.Medium).
					SingleLine().Shrink(0).MaxWidth(240)
				if e.Address != "" {
					mono(c, t, textsafe.Line(e.Address, 128), t.Type.Caption, t.Color.TextMuted).
						SingleLine().Shrink(1).MinWidth(0)
				}
			})
			remove = hostTail(c, t, m, e, state, row.Hovered() || k == st.hi)
		})
		switch {
		case remove:
			forget = e.Target
		case row.Clicked() && it.entry >= 0:
			chosen = e.Target
		case row.Clicked():
			chosen = it.typed
		}
	})
	if maxH > 0 {
		list.MaxHeight(maxH)
	} else {
		list.Grow(1).Shrink(1).MinHeight(0)
	}
	// The pointer moves the highlight as it moves over a row, not as rows
	// scroll under it, as the keys scroll them, nor as the list shows
	// under it.
	x, y, over := list.PointerPosition()
	ptr := [2]float32{x, y}
	moved := st.seen && (over != st.over || over && ptr != st.ptr)
	if moved && hover >= 0 && hover != st.hi {
		st.hi = hover
		c.Invalidate()
	}
	st.ptr, st.over, st.seen = ptr, over, true
	return list, chosen, forget
}

// hostTail builds the right end of a host's row: the connection's state,
// or when the host was last connected to; on a host typed once, when
// active, the button forgetting it, whose click it reports.
func hostTail(c *ui.Context, t *theme.Tokens, m *Model, e HostEntry, state hostRowState, active bool) bool {
	tx := locales.In(c.Locale())
	switch state {
	case hostConnecting:
		ui.Row(c).Gap(theme.Space(1.5)).AlignItems(ui.Center).Shrink(0).Children(func() {
			widget.Spinner(c, t.Icon.Small, t.Color.TextMuted, time.Time{}, false)
			text(c, tx.HostsConnecting(), t.Type.Caption, t.Color.TextMuted).SingleLine()
		})
		return false
	case hostConnected, hostFailed:
		col, s := t.Color.Success, tx.HostsConnected()
		if state == hostFailed {
			col, s = t.Color.Danger, tx.HostsFailed()
		}
		ui.Row(c).Gap(theme.Space(1.5)).AlignItems(ui.Center).Shrink(0).Children(func() {
			dot(c, 6, col)
			text(c, s, t.Type.Caption, t.Color.TextMuted).SingleLine()
		})
		return false
	}
	if active && !e.Config && !e.Used.IsZero() {
		return widget.IconButton(c.Key("forget-"+e.Target), icons.X, tx.HostsForget(), widget.Compact()).Shrink(0).Clicked()
	}
	if !e.Used.IsZero() {
		text(c, usedAt(c, e.Used), t.Type.Caption, t.Color.TextMuted).SingleLine().Shrink(0)
	}
	return false
}

// usedAt writes when a host was last connected to: the time of day for
// today, else the date.
func usedAt(c *ui.Context, tm time.Time) string {
	now := c.Now().Local()
	tm = tm.Local()
	if y, mo, d := now.Date(); tm.Year() == y && tm.Month() == mo && tm.Day() == d {
		return clock(c.Locale(), tm)
	}
	return day(c.Locale(), tm)
}

func indexOf(s []int, v int) int {
	for i, x := range s {
		if x == v {
			return i
		}
	}
	return -1
}

// pickHost runs a host list's field and rows: filtering, keys, and the
// highlight following what was typed. It returns the target chosen, ""
// for none. maxH bounds the list's height, 0 to fill.
func pickHost(c *ui.Context, t *theme.Tokens, m *Model, st *hostsState, field ui.Element, captions bool, maxH float32) (ui.Element, string) {
	tx := locales.In(c.Locale())
	hosts := m.Hosts
	items, choice := hostItems(tx, hosts, st.query, captions)
	if field.Changed() {
		// What was typed changed the rows: the first that matches.
		st.hi = min(0, len(choice)-1)
		st.list.ScrollTo(0, ui.Start)
	}
	// A row is always highlighted while there is one, also once the hosts
	// come after the list showed empty: Enter connects to it.
	st.hi = min(max(st.hi, 0), len(choice)-1)
	chosen := ""
	if k := hostKeys(field, st, choice); k >= 0 {
		it := items[choice[k]]
		chosen = it.typed
		if it.entry >= 0 {
			chosen = hosts.Entries[it.entry].Target
		}
	}
	list, clicked, forget := hostList(c, t, m, st, hosts.Entries, items, choice, maxH)
	if chosen == "" {
		chosen = clicked
	}
	if forget != "" {
		m.do(Action{Kind: DoForgetHost, Name: forget})
	}
	list.Children(func() {
		if len(items) > 0 {
			return
		}
		s := tx.HostsNoMatch()
		switch {
		case !hosts.Loaded:
			s = tx.HostsLoading()
		case len(hosts.Entries) == 0 && strings.TrimSpace(st.query) == "":
			s = tx.HostsEmpty()
		}
		para(c, s, t.Type.Small, t.Color.TextMuted).Padding(theme.Space(2), theme.Space(3))
	})
	return list, chosen
}

// startPage builds the start page in the terminal island (§9.14, §9.15):
// a heading, the field, and the hosts, the recent ones first. The field
// has the focus as the page shows: nothing else in the window takes keys
// then.
func startPage(c *ui.Context, t *theme.Tokens, m *Model) {
	tx := locales.In(c.Locale())
	st := &m.start
	ui.Row(c.Key("start")).Grow(1).Shrink(1).MinHeight(0).Justify(ui.Center).
		Padding(theme.Space(16), theme.Space(6), theme.Space(6), theme.Space(6)).Children(func() {
		ui.Column(c).Grow(1).Shrink(1).MinWidth(0).MaxWidth(t.Layout.StartPage).Gap(theme.Space(4)).Children(func() {
			ui.Row(c).Gap(theme.Space(3)).AlignItems(ui.Center).Padding(0, 0, theme.Space(1), 0).Children(func() {
				ui.Box(c).Size(40, 40).Shrink(0).Radius(t.Radius.Md).Background(t.Color.Raised).
					Border(1, t.Color.Hairline).Center().Children(func() {
					icon(c, icons.Server, t.Icon.Large, t.Color.Text)
				})
				ui.Column(c).Gap(theme.Space(1)).Shrink(1).MinWidth(0).Children(func() {
					text(c, tx.StartTitle(), t.Type.Heading, t.Color.Text)
					para(c, tx.StartDesc(), t.Type.Small, t.Color.TextMuted)
				})
			})
			field := hostField(c, t, st, true).AutoFocus()
			if m.Hosts.ConfigProblem {
				ui.Row(c).Gap(theme.Space(1.5)).AlignItems(ui.Center).Children(func() {
					dot(c, 6, t.Color.Warning)
					para(c, tx.HostsConfigProblem(), t.Type.Small, t.Color.TextMuted).Shrink(1).MinWidth(0)
				})
			}
			_, chosen := pickHost(c, t, m, st, field, true, 0)
			ui.Row(c).Gap(theme.Space(1.5)).AlignItems(ui.Center).Shrink(0).Children(func() {
				kbd(c, t, "↑")
				kbd(c, t, "↓")
				text(c, tx.HostsKeySelect(), t.Type.Caption, t.Color.TextMuted)
				ui.Box(c).Width(theme.Space(2))
				kbd(c, t, "Enter")
				text(c, tx.HostsKeyConnect(), t.Type.Caption, t.Color.TextMuted)
			})
			if chosen != "" {
				m.do(Action{Kind: DoConnect, Name: chosen})
			}
		})
	})
}

// hostSwitcher builds the title bar's host list popover below anchor
// while it shows (§9.14): the start page's list, smaller. Opening it
// rereads the hosts; choosing one connects and closes it.
func hostSwitcher(c *ui.Context, t *theme.Tokens, m *Model, anchor ui.Element) {
	sw := &m.switcher
	opening := sw.open && !sw.wasOpen
	if opening {
		sw.picker = hostsState{hi: -1}
		for i, e := range m.Hosts.Entries {
			if strings.EqualFold(e.Target, m.Host.Alias) {
				sw.picker.hi = i
			}
		}
		m.do(Action{Kind: DoSwitchHost})
	}
	var field ui.Element
	chosen := ""
	widget.Popover(c, anchor, &sw.open, func(panel ui.Element) {
		panel.Width(t.Layout.HostSwitcher).Padding(theme.Space(1)).Gap(theme.Space(1)).Children(func() {
			field = hostField(c, t, &sw.picker, false)
			_, chosen = pickHost(c, t, m, &sw.picker, field, false, 8*(t.Height.MenuRow+theme.Space(1)))
		})
	})
	if opening && sw.open && field.Valid() {
		// The user opened it (§8 rule 6): typing filters at once.
		field.Focus()
	}
	if chosen != "" {
		sw.open = false
		m.do(Action{Kind: DoConnect, Name: chosen})
	}
	sw.wasOpen = sw.open
}
