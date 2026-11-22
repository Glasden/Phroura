package view

import (
	"strconv"

	"github.com/egoist/mygo/ui"

	"phroura/internal/textsafe"
	"phroura/internal/ui/icons"
	"phroura/internal/ui/locales"
	"phroura/internal/ui/theme"
)

// portRows is how many of the tunnel panel's port rows show before they
// scroll: a row cut in half says there are more.
const portRows = 8.5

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

// untunneled are the ports the tunnel panel lists under its tunnels: those
// without a tunnel to the server's loopback, which the tunnels list.
func untunneled(ports []Port) []Port {
	var out []Port
	for _, p := range ports {
		if p.TunnelID == "" {
			out = append(out, p)
		}
	}
	return out
}

// panelPorts is the tunnel panel's second section (§9.11.6, ADR-0094): the
// ports listening on the server without a tunnel, by number, each a row
// whose click forwards it and previews it in the shown session, putting
// the panel away. Nothing while there are none.
func panelPorts(c *ui.Context, t *theme.Tokens, m *Model) {
	tx := locales.In(c.Locale())
	ports := untunneled(m.Ports)
	if len(ports) == 0 {
		return
	}
	ui.Box(c).Height(1).Shrink(0).Margin(theme.Space(1.5), 0).Background(t.Color.Hairline)
	ui.Row(c).Padding(theme.Space(2), theme.Space(2.5)).Gap(theme.Space(2)).AlignItems(ui.Center).Shrink(0).Children(func() {
		text(c, tx.PortsTitle(), t.Type.BodyStrong, t.Color.Text)
		mono(c, t, strconv.Itoa(len(ports)), t.Type.Caption, t.Color.TextMuted)
	})
	ui.Scroll(c.Key("ports")).MaxHeight(portRows * t.Height.MenuRow).Shrink(1).MinHeight(0).Children(func() {
		ui.Column(c).Children(func() {
			for _, p := range ports {
				if portRow(c.Key(p.Remote), t, p).Clicked() {
					m.tunnels.open = false
					m.do(Action{Kind: DoPortPreview, Port: p.Remote})
				}
			}
		})
	})
}

// portRow is a port of the tunnel panel, as a menu's row (§9.16): the
// globe, the port and what listens on it, which its tooltip has whole.
func portRow(c *ui.Context, t *theme.Tokens, p Port) ui.Element {
	tx := locales.In(c.Locale())
	b := ui.ButtonBase(c).Height(t.Height.MenuRow).Shrink(0).Padding(0, theme.Space(2.5)).Gap(theme.Space(2)).
		AlignItems(ui.Center).Justify(ui.Start).Radius(t.Radius.Md).Label(tx.PortPreviewNamed(portName(p)))
	what := portWhat(p)
	if what != "" {
		b.Tooltip(what)
	}
	if b.Hovered() {
		b.Background(t.Color.StateHover)
	}
	b.Children(func() {
		icon(c, icons.Globe, t.Icon.Small, t.Color.TextSecondary)
		mono(c, t, portName(p), t.Type.Label, t.Color.Text).Shrink(0)
		if what != "" {
			text(c, what, t.Type.Caption, t.Color.TextMuted).SingleLine().Shrink(1).MinWidth(0)
		}
	})
	return b
}
