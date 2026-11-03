package view

import (
	"slices"
	"strconv"
	"time"

	"github.com/egoist/mygo/ui"

	"phroura/internal/textsafe"
	"phroura/internal/ui/icons"
	"phroura/internal/ui/locales"
	"phroura/internal/ui/theme"
	"phroura/internal/ui/widget"
)

// portChipsMax is how many port chips the status bar shows; the rest fold
// into a "+n" chip with a menu of them.
const portChipsMax = 4

// portPromptFor is how long the new port prompt stays up (§9.11.6).
const portPromptFor = 8 * time.Second

// statusPorts builds the status bar's ports (§9.11.6): the button opening
// the tunnel panel, then a chip for each port the server listens on, new
// ones on AccentSoft, the new port prompt above the chip of the port it is
// for. A chip's menu previews the port, copies its local address or closes
// its tunnel. Chips the bar has no room for fold into "+n": the prompt's
// port, new ports and previewed ones go first.
func statusPorts(c *ui.Context, t *theme.Tokens, m *Model) {
	shown, rest := splitPorts(m.Ports, m.PortPrompt)
	ui.Row(c.Key("ports")).Gap(theme.Space(1.5)).AlignItems(ui.Center).Shrink(0).Children(func() {
		tunnelsButton(c, t, m)
		for _, p := range shown {
			portChip(c.Key(p.Remote), t, m, p)
		}
		if len(rest) > 0 {
			morePorts(c.Key("more-ports"), t, m, rest)
		}
	})
}

// splitPorts returns the ports to show as chips, in order of their number,
// and the rest. The prompt's port comes first, then new ports, then those
// a preview shows, then the lowest numbers.
func splitPorts(ports []Port, prompt int) (shown, rest []Port) {
	if len(ports) <= portChipsMax {
		return ports, nil
	}
	rank := func(p Port) int {
		switch {
		case p.Remote == prompt:
			return 0
		case p.New:
			return 1
		case p.Previewing:
			return 2
		}
		return 3
	}
	all := slices.Clone(ports)
	slices.SortStableFunc(all, func(a, b Port) int {
		if ra, rb := rank(a), rank(b); ra != rb {
			return ra - rb
		}
		return a.Remote - b.Remote
	})
	shown, rest = all[:portChipsMax], all[portChipsMax:]
	byNumber := func(a, b Port) int { return a.Remote - b.Remote }
	slices.SortFunc(shown, byNumber)
	slices.SortFunc(rest, byNumber)
	return shown, rest
}

// portName is ":5173", with " → 15173" when the local port differs.
func portName(p Port) string {
	s := ":" + strconv.Itoa(p.Remote)
	if p.Local != 0 && p.Local != p.Remote {
		s += " → " + strconv.Itoa(p.Local)
	}
	return s
}

// portWhat is what listens on p, from the server: the process and its
// directory, made safe for display (§3.2 rule 7); "" when unknown.
func portWhat(p Port) string {
	s := textsafe.Line(p.Process, 32)
	if d := textsafe.MiddlePath(textsafe.Line(p.Dir, 256), 40); d != "" {
		if s != "" {
			s += " · "
		}
		s += d
	}
	return s
}

// portChip is a port's chip: a button opening its menu, and the anchor of
// the new port prompt while the prompt is for it.
func portChip(c *ui.Context, t *theme.Tokens, m *Model, p Port) {
	tx := locales.In(c.Locale())
	st := t.Chip.Port
	label := ""
	switch {
	case p.New:
		st, label = t.Chip.NewPort, tx.PortNew()
	case p.Previewing:
		label = tx.PortPreviewing()
	}
	ch := t.Chip
	b := ui.ButtonBase(c).Height(ch.Height).Shrink(0).Padding(0, theme.Space(2)).Gap(theme.Space(1)).
		AlignItems(ui.Center).Radius(ch.Radius).Background(st.Background).TextColor(st.Text).
		Label(tx.PortMenu(itoa(p.Remote)))
	if what := portWhat(p); what != "" {
		b.Tooltip(what)
	}
	if b.Hovered() {
		b.Background(colorOver(t, st.Background))
	}
	open := ui.Local(b, portMenuKey{}, func() bool { return false })
	if b.Clicked() {
		*open = !*open
	}
	b.Children(func() {
		mono(c, t, portName(p), t.Type.Caption, st.Text)
		if label != "" {
			text(c, label, t.Type.Caption, st.Text)
		}
	})
	switch widget.Menu(c, b, open, portMenu(tx, p)) {
	case 0:
		m.do(Action{Kind: DoPortPreview, Port: p.Remote})
	case 1:
		c.WriteClipboard(p.LocalURL)
	case 2:
		m.do(Action{Kind: DoTunnelClose, ID: p.TunnelID})
	}
	switch {
	case m.PortPrompt != p.Remote:
		// A later prompt for the port starts its 8 seconds anew.
		*ui.Local(b, portPromptKey{}, func() portPromptClock { return portPromptClock{} }) = portPromptClock{}
	case !*open:
		portPrompt(c, t, m, b, p)
	}
}

type portMenuKey struct{}

// portMenu is a port's menu (§9.16): preview it, copy its local address
// and close its tunnel, which it has once forwarded.
func portMenu(tx locales.Messages, p Port) []widget.MenuItem {
	return []widget.MenuItem{
		{Icon: icons.Globe, Label: tx.PortPreview()},
		{Icon: icons.Copy, Label: tx.PortCopyAddress(), Disabled: p.LocalURL == ""},
		{Icon: icons.Unplug, Label: tx.TunnelClose(), Disabled: p.TunnelID == ""},
	}
}

// colorOver is the background of a chip of background bg while hovered:
// StateHover over it.
func colorOver(t *theme.Tokens, bg ui.Color) ui.Color {
	if bg == t.Color.StateHover {
		return t.Color.StateActive
	}
	return bg
}

// morePorts is the "+n" chip holding the ports the bar has no room for:
// its menu previews one.
func morePorts(c *ui.Context, t *theme.Tokens, m *Model, rest []Port) {
	tx := locales.In(c.Locale())
	st, ch := t.Chip.Port, t.Chip
	b := ui.ButtonBase(c).Height(ch.Height).Shrink(0).Padding(0, theme.Space(2)).
		AlignItems(ui.Center).Radius(ch.Radius).Background(st.Background).TextColor(st.Text).
		Label(tx.PortMore(len(rest))).Tooltip(tx.PortMore(len(rest)))
	if b.Hovered() {
		b.Background(colorOver(t, st.Background))
	}
	open := ui.Local(b, portMenuKey{}, func() bool { return false })
	if b.Clicked() {
		*open = !*open
	}
	b.Children(func() {
		mono(c, t, "+"+strconv.Itoa(len(rest)), t.Type.Caption, st.Text)
	})
	items := make([]widget.MenuItem, len(rest))
	for i, p := range rest {
		label := tx.PortPreviewNamed(portName(p))
		if what := textsafe.Line(p.Process, 32); what != "" {
			label += " · " + what
		}
		items[i] = widget.MenuItem{Icon: icons.Globe, Label: label}
	}
	if i := widget.Menu(c, b, open, items); i >= 0 {
		m.do(Action{Kind: DoPortPreview, Port: rest[i].Remote})
	}
}

// portPromptClock is when the prompt for port came up.
type portPromptClock struct {
	port  int
	since time.Time
}

type portPromptKey struct{}

// portPrompt is the new port prompt (§9.11.6) above the chip of its port:
// what listens, and Preview, Ignore and "Don't notify". It takes no focus
// (§8): a press elsewhere puts it away, as do 8 seconds, which leave the
// chip new; Escape stays the terminal's.
func portPrompt(c *ui.Context, t *theme.Tokens, m *Model, anchor ui.Element, p Port) {
	clock := ui.Local(anchor, portPromptKey{}, func() portPromptClock { return portPromptClock{} })
	if clock.port != p.Remote {
		clock.port, clock.since = p.Remote, c.Now()
	}
	if left := portPromptFor - c.Now().Sub(clock.since); left > 0 {
		c.After(left)
	} else {
		m.do(Action{Kind: DoPortDismissPrompt, Port: p.Remote})
		return
	}
	// Stable from frame to frame: the popover keys its overlay by it.
	open := ui.Local(anchor, portPromptOpenKey{}, func() bool { return true })
	*open = true
	widget.Popover(c, anchor, open, func(panel ui.Element) {
		panel.MinWidth(t.Layout.PortPrompt).Padding(theme.Space(3))
		ui.Column(c).Gap(theme.Space(2.5)).Children(func() { portPromptBody(c, t, m, p) })
	})
	if !*open {
		// Pressed outside: put away, the chip stays new.
		m.do(Action{Kind: DoPortDismissPrompt, Port: p.Remote})
	}
}

type portPromptOpenKey struct{}

// portPromptBody is the prompt's content.
func portPromptBody(c *ui.Context, t *theme.Tokens, m *Model, p Port) {
	tx := locales.In(c.Locale())
	ui.Row(c).Gap(theme.Space(2)).AlignItems(ui.Center).Children(func() {
		icon(c, icons.Cable, t.Icon.Small, t.Color.AccentInk)
		text(c, tx.PortNew(), t.Type.BodyStrong, t.Color.Text).Shrink(0)
		mono(c, t, ":"+strconv.Itoa(p.Remote), t.Type.BodyStrong, t.Color.Text).Shrink(0)
	})
	if what := portWhat(p); what != "" {
		mono(c, t, what, t.Type.Caption, t.Color.TextMuted)
	}
	ui.Row(c).Gap(theme.Space(1.5)).AlignItems(ui.Center).Children(func() {
		if widget.Button(c, widget.Secondary, tx.PortPreview(), widget.Compact()).Clicked() {
			m.do(Action{Kind: DoPortPreview, Port: p.Remote})
		}
		if widget.Button(c, widget.Ghost, tx.PortIgnore(), widget.Compact()).Clicked() {
			m.do(Action{Kind: DoPortIgnore, Port: p.Remote})
		}
		grow(c)
		if widget.Button(c, widget.Ghost, tx.PortMute(), widget.Compact()).Clicked() {
			m.do(Action{Kind: DoPortMute, Port: p.Remote})
		}
	})
}
