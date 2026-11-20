package view

import (
	"slices"

	"github.com/egoist/mygo/ui"

	"phroura/internal/textsafe"
	"phroura/internal/ui/icons"
	"phroura/internal/ui/locales"
	"phroura/internal/ui/theme"
	"phroura/internal/ui/widget"
)

// quickEntry is one shortcut a project row can have (§9.13): an agent of
// the settings, or the shell.
type quickEntry struct {
	Kind string
	Name string
	Icon icons.Name
}

// quickEntryOf presents kind. A kind the settings do not know, as one a
// newer terminal saved, keeps its slot and shows as a generic agent, so
// that it can be taken off the row.
func quickEntryOf(s *Settings, tx locales.Messages, kind string) quickEntry {
	if kind == QuickShell {
		return quickEntry{Kind: QuickShell, Name: tx.NewSessionShell(), Icon: icons.SquareTerminal}
	}
	if i := slices.IndexFunc(s.Agents, func(a Agent) bool { return a.Kind == kind }); i >= 0 {
		return quickEntry{Kind: kind, Name: s.Agents[i].Name, Icon: s.Agents[i].Icon}
	}
	info := AgentInfoOf(kind)
	return quickEntry{Kind: kind, Name: info.Name, Icon: info.Icon}
}

// quickRest is what can start a session but is not on the project row:
// the settings' agents in their order, then the shell.
func quickRest(s *Settings, tx locales.Messages) []quickEntry {
	var rest []quickEntry
	for _, a := range s.Agents {
		if !slices.Contains(s.Quick, a.Kind) {
			rest = append(rest, quickEntry{Kind: a.Kind, Name: a.Name, Icon: a.Icon})
		}
	}
	if !slices.Contains(s.Quick, QuickShell) {
		rest = append(rest, quickEntryOf(s, tx, QuickShell))
	}
	return rest
}

// quickOnRow reports whether the projects' rows show kind: the shell, or an
// agent the settings know.
func quickOnRow(s *Settings, kind string) bool {
	return kind == QuickShell || slices.ContainsFunc(s.Agents, func(a Agent) bool { return a.Kind == kind })
}

// quickAll is everything that can start a session: the projects' rows in
// their order, then the rest.
func quickAll(s *Settings, tx locales.Messages) []quickEntry {
	var all []quickEntry
	for _, kind := range s.Quick {
		if quickOnRow(s, kind) {
			all = append(all, quickEntryOf(s, tx, kind))
		}
	}
	return append(all, quickRest(s, tx)...)
}

// quickFirst is the kind first on the projects' rows, the shell with nothing
// on them.
func quickFirst(s *Settings) string {
	for _, kind := range s.Quick {
		if quickOnRow(s, kind) {
			return kind
		}
	}
	return QuickShell
}

// agent is the agent a session of e runs, "" for the shell alone.
func (e quickEntry) agent() string {
	if e.Kind == QuickShell {
		return ""
	}
	return e.Kind
}

// newSessionLabel is the tooltip or menu item that makes a session of e.
func (e quickEntry) newSessionLabel(tx locales.Messages) string {
	if e.Kind == QuickShell {
		return tx.SidebarNewShellSession()
	}
	return tx.SidebarNewAgentSession(e.Name)
}

// quickPlace puts kind in slot i of quick (§11.4). From the row it moves
// there; from the tray it goes before slot i, or, the row being full, takes
// slot i's place, which sends that one back to the tray.
func quickPlace(quick []string, kind string, i int) []string {
	out := slices.Clone(quick)
	if from := slices.Index(out, kind); from >= 0 {
		out = slices.Delete(out, from, from+1)
	} else if len(out) >= MaxQuick {
		out[min(i, len(out)-1)] = kind
		return out
	}
	return slices.Insert(out, max(0, min(i, len(out))), kind)
}

// quickRemove takes kind off the row.
func quickRemove(quick []string, kind string) []string {
	return slices.DeleteFunc(slices.Clone(quick), func(k string) bool { return k == kind })
}

// quickDrag is a shortcut dragged in the palette.
type quickDrag struct{ Kind string }

// The items of a palette chip's menu (§11.4), in this order.
const (
	quickMenuAdd = iota
	quickMenuRemove
	_ // the separator
	quickMenuLeft
	quickMenuRight
)

// quickPalette is the top of the Agents group (§11.4): the project row's
// slots above a tray of the rest, a drawing of the row beside them.
// Dragging, clicking and a chip's menu all change Settings.Quick, only as
// the user lets go or chooses.
func quickPalette(c *ui.Context, t *theme.Tokens, m *Model) {
	tx := locales.In(c.Locale())
	s := &m.Settings
	rest := quickRest(s, tx)
	ui.Column(c).Gap(theme.Space(4)).Children(func() {
		ui.Column(c).Gap(theme.Space(1)).Children(func() {
			ui.Row(c).Gap(theme.Space(3)).AlignItems(ui.Baseline).Wrap().Children(func() {
				text(c, tx.SettingsQuickTitle(), t.Type.Heading, t.Color.Text)
				text(c, serverScope(tx, s), t.Type.Caption, t.Color.TextMuted)
			})
			para(c, tx.SettingsQuickNote(MaxQuick), t.Type.Small, t.Color.TextMuted)
		})
		ui.Row(c).GapX(theme.Space(8)).GapY(theme.Space(4)).AlignItems(ui.Start).Wrap().Children(func() {
			ui.Column(c).Gap(theme.Space(2.5)).Children(func() {
				quickSlots(c.Key("slots"), t, s)
				quickTray(c.Key("tray"), t, s, rest)
			})
			quickPreview(c.Key("preview"), t, m, len(rest) > 0)
		})
	})
}

// quickSlotWidth is a slot's width: three of them hold "Claude Code"
// beside its mark, and the row stays within the page's half.
const quickSlotWidth = 148

// quickSlots is the row's MaxQuick slots, each a chip or an empty place,
// all of them taking a dragged chip. The chips are keyed by kind under one
// parent, so that one moved left or right keeps the keyboard's focus.
func quickSlots(c *ui.Context, t *theme.Tokens, s *Settings) {
	tx := locales.In(c.Locale())
	// The row as the frame began: a drop or a click changes s.Quick
	// while the row is being built.
	quick := slices.Clone(s.Quick)
	ui.Row(c).Gap(theme.Space(2)).Children(func() {
		for i := range MaxQuick {
			var slot ui.Element
			if i < len(quick) {
				e := quickEntryOf(s, tx, quick[i])
				slot = quickChip(c.Key("chip-"+e.Kind), t, s, e, i)
			} else {
				slot = ui.Box(c.Key(emptySlot(i))).Width(quickSlotWidth).Height(t.Height.Field).Shrink(0).
					Radius(t.Radius.Md).Border(1, t.Color.Hairline).Center().Children(func() {
					text(c, tx.SettingsQuickEmpty(), t.Type.Small, t.Color.TextMuted)
				})
			}
			if d, over := ui.DragOver[quickDrag](slot); over && (i >= len(quick) || d.Kind != quick[i]) {
				slot.Border(1, t.Color.Text.Alpha(.4))
			}
			if d, ok := ui.Drop[quickDrag](slot); ok {
				s.Quick = quickPlace(s.Quick, d.Kind, i)
			}
		}
	})
}

// emptySlot keys an empty slot apart from the chips (AGENTS.md: elements
// taking turns in one place need their own keys).
type emptySlot int

// quickTray holds the shortcuts not on the row, and takes a chip dragged
// off it.
func quickTray(c *ui.Context, t *theme.Tokens, s *Settings, rest []quickEntry) {
	tx := locales.In(c.Locale())
	pad := theme.Space(2)
	tray := ui.Row(c).Width(MaxQuick*quickSlotWidth+(MaxQuick-1)*theme.Space(2)).MinHeight(t.Height.Field+2*pad).
		Padding(pad).Gap(theme.Space(2)).Wrap().AlignItems(ui.Center).Radius(t.Radius.Lg).
		Background(t.Card.Params).Border(1, t.Card.Params)
	if d, over := ui.DragOver[quickDrag](tray); over && slices.Contains(s.Quick, d.Kind) {
		tray.Border(1, t.Color.Text.Alpha(.4))
	}
	if d, ok := ui.Drop[quickDrag](tray); ok {
		s.Quick = quickRemove(s.Quick, d.Kind)
	}
	tray.Children(func() {
		if len(rest) == 0 {
			text(c, tx.SettingsQuickPoolEmpty(), t.Type.Small, t.Color.TextMuted).Padding(0, theme.Space(1))
			return
		}
		for _, e := range rest {
			quickChip(c.Key("chip-"+e.Kind), t, s, e, -1)
		}
	})
}

// quickChip is one shortcut: its mark and name on a raised field, dragged
// to move it, clicked to move it between the row and the tray, with a menu
// for the keyboard. slot is its place on the row, -1 in the tray.
func quickChip(c *ui.Context, t *theme.Tokens, s *Settings, e quickEntry, slot int) ui.Element {
	tx := locales.In(c.Locale())
	full := slot < 0 && len(s.Quick) >= MaxQuick
	b := ui.ButtonBase(c).Height(t.Height.Field).Shrink(0).Radius(t.Radius.Md).Border(1, t.Color.Border).
		Background(t.Color.Raised).Padding(0, theme.Space(2.5)).Gap(theme.Space(2)).AlignItems(ui.Center).
		Label(e.Name).Drag(quickDrag{e.Kind})
	if slot >= 0 {
		b.Width(quickSlotWidth)
	}
	switch {
	case b.Dragging():
		b.Opacity(.4)
	case b.Pressed():
		b.Background(t.UI.SurfacePressed)
	case b.Hovered():
		b.Background(t.UI.SurfaceHover)
	}
	if full {
		b.Tooltip(tx.SettingsAgentQuickFull(MaxQuick))
	}
	b.Children(func() {
		icon(c, e.Icon, t.Icon.Medium, t.Color.Text).Shrink(0)
		text(c, e.Name, t.Type.Small, t.Color.Text).SingleLine().Shrink(1).MinWidth(0)
	})
	if b.Clicked() {
		switch {
		case slot >= 0:
			s.Quick = quickRemove(s.Quick, e.Kind)
		case !full:
			s.Quick = quickPlace(s.Quick, e.Kind, len(s.Quick))
		}
	}
	switch widget.ContextMenu(c, b, []widget.MenuItem{
		{Icon: icons.Plus, Label: tx.SettingsQuickAdd(), Disabled: slot >= 0 || full},
		{Icon: icons.X, Label: tx.SettingsQuickRemove(), Disabled: slot < 0},
		{Separator: true},
		{Icon: icons.ChevronLeft, Label: tx.SettingsQuickLeft(), Disabled: slot <= 0},
		{Icon: icons.ChevronRight, Label: tx.SettingsQuickRight(), Disabled: slot < 0 || slot >= len(s.Quick)-1},
	}) {
	case quickMenuAdd:
		s.Quick = quickPlace(s.Quick, e.Kind, len(s.Quick))
	case quickMenuRemove:
		s.Quick = quickRemove(s.Quick, e.Kind)
	case quickMenuLeft:
		s.Quick = quickPlace(s.Quick, e.Kind, slot-1)
	case quickMenuRight:
		s.Quick = quickPlace(s.Quick, e.Kind, slot+1)
	}
	return b
}

// quickPreview draws a project's row with the shortcuts as the sidebar
// shows them (§9.13), the … last while something is left in the tray. It
// only shows; nothing in it takes the pointer.
func quickPreview(c *ui.Context, t *theme.Tokens, m *Model, more bool) {
	tx := locales.In(c.Locale())
	s := &m.Settings
	project := tx.SettingsQuickProject()
	if len(m.Groups) > 0 && m.Groups[0].Project != "" {
		project = textsafe.Line(m.Groups[0].Project, 64)
	}
	ui.Column(c).Width(260).Shrink(0).Gap(theme.Space(2)).Children(func() {
		text(c, tx.SettingsQuickPreview(), t.Type.Caption, t.Color.TextMuted).FontWeight(theme.Medium)
		ui.Column(c).Padding(theme.Space(2)).Radius(t.Radius.Lg).Background(t.Color.Base).
			Border(1, t.Color.Hairline).IgnoreInput(true).Children(func() {
			ui.Row(c).Padding(theme.Space(.5), theme.Space(2)).Gap(theme.Space(1)).AlignItems(ui.Center).
				Children(func() {
					text(c, project, t.Type.Caption, t.Color.TextMuted).FontWeight(theme.Medium).
						SingleLine().Grow(1).Shrink(1).MinWidth(0)
					for _, kind := range s.Quick {
						previewButton(c, t, quickEntryOf(s, tx, kind).Icon)
					}
					if more {
						previewButton(c, t, icons.Ellipsis)
					}
				})
		})
	})
}

// previewButton draws a compact icon button of the row, at rest.
func previewButton(c *ui.Context, t *theme.Tokens, n icons.Name) {
	ui.Box(c).Size(t.Height.Compact, t.Height.Compact).Shrink(0).Center().Children(func() {
		icon(c, n, t.Icon.Small, t.Color.TextMuted)
	})
}
