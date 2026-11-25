package view

import (
	"github.com/egoist/mygo/ui"

	"phroura/internal/ui/icons"
	"phroura/internal/ui/theme"
)

// The settings' editors of an ordered choice share these: the project row's
// shortcuts (§11.4), the status bar's usage (§11.7) and the Chat's info bar
// (§11.8). Each is chips on a raised field, dragged between places that take
// them and a tray of the rest, clicked to move them across, with a menu for
// the keyboard.

// chipDrag is a chip dragged in an editor. Editor names the editor: a place
// takes only its own editor's chips.
type chipDrag struct{ Editor, ID string }

// chipOver is the ID of editor's chip dragged over e, if one is.
func chipOver(e ui.Element, editor string) (string, bool) {
	d, ok := ui.DragOver[chipDrag](e)
	return d.ID, ok && d.Editor == editor
}

// chipDropped is the ID of editor's chip dropped on e, if one was.
func chipDropped(e ui.Element, editor string) (string, bool) {
	d, ok := ui.Drop[chipDrag](e)
	return d.ID, ok && d.Editor == editor
}

// chipItem is a chip as an editor shows it.
type chipItem struct {
	ID   string
	Name string
	Icon icons.Name
	// Label names the chip to assistive technology where Name is short;
	// "" is Name.
	Label string
	// Tip is the chip's tooltip, "" for none.
	Tip string
	// Dim greys the name: chosen or not, the item shows nothing now.
	Dim bool
}

// dragChip is a chip of editor: its mark and name on a raised field,
// dragged to move it. The caller sizes it and handles its click and menu.
func dragChip(c *ui.Context, t *theme.Tokens, editor string, e chipItem) ui.Element {
	label := e.Label
	if label == "" {
		label = e.Name
	}
	b := ui.ButtonBase(c).Height(t.Height.Field).Shrink(0).Radius(t.Radius.Md).Border(1, t.Color.Border).
		Background(t.Color.Raised).Padding(0, theme.Space(2.5)).Gap(theme.Space(2)).AlignItems(ui.Center).
		Label(label).Drag(chipDrag{editor, e.ID})
	switch {
	case b.Dragging():
		b.Opacity(.4)
	case b.Pressed():
		b.Background(t.UI.SurfacePressed)
	case b.Hovered():
		b.Background(t.UI.SurfaceHover)
	}
	if e.Tip != "" {
		b.Tooltip(e.Tip)
	}
	col := t.Color.Text
	if e.Dim {
		col = t.Color.TextMuted
	}
	b.Children(func() {
		icon(c, e.Icon, t.Icon.Medium, col).Shrink(0)
		text(c, e.Name, t.Type.Small, col).SingleLine().Shrink(1).MinWidth(0)
	})
	return b
}

// chipZone is a place of editor taking chips in order: ids are those in
// it, chip builds the one at place i. A chip dropped on one of them goes to
// its place, dropped on the rest of the zone to its end; place moves it
// there. empty is what the zone says with nothing in it. The caller sizes the
// zone and lines its chips up.
func chipZone(c *ui.Context, t *theme.Tokens, editor string, ids []string, empty string,
	chip func(c *ui.Context, id string, i int) ui.Element, place func(id string, i int)) ui.Element {
	pad := theme.Space(1)
	zone := ui.Row(c).MinHeight(t.Height.Field+2*pad).Padding(pad).Gap(theme.Space(2)).Wrap().
		AlignItems(ui.Center).AlignContent(ui.Center).Radius(t.Radius.Lg).Border(1, t.Color.Hairline)
	if _, over := chipOver(zone, editor); over {
		zone.Border(1, t.Color.Text.Alpha(.4))
	}
	if id, ok := chipDropped(zone, editor); ok {
		place(id, len(ids))
	}
	zone.Children(func() {
		if len(ids) == 0 {
			text(c, empty, t.Type.Small, t.Color.TextMuted).Padding(0, theme.Space(1.5))
			return
		}
		for i, id := range ids {
			e := chip(c.Key("chip-"+id), id, i)
			if d, over := chipOver(e, editor); over && d != id {
				e.Border(1, t.Color.Text.Alpha(.4))
			}
			if d, ok := chipDropped(e, editor); ok {
				place(d, i)
			}
		}
	})
	return zone
}

// chipTray holds editor's chips not placed, and takes one dragged off a
// place: placed says that a chip is on one, take takes it off. n is how many
// chips chips builds; with none, the tray says empty.
func chipTray(c *ui.Context, t *theme.Tokens, editor string, placed func(id string) bool, take func(id string),
	n int, empty string, chips func()) ui.Element {
	pad := theme.Space(2)
	tray := ui.Row(c).MinHeight(t.Height.Field+2*pad).Padding(pad).Gap(theme.Space(2)).Wrap().AlignItems(ui.Center).
		AlignContent(ui.Center).Radius(t.Radius.Lg).Background(t.Card.Params).Border(1, t.Card.Params)
	if id, over := chipOver(tray, editor); over && placed(id) {
		tray.Border(1, t.Color.Text.Alpha(.4))
	}
	if id, ok := chipDropped(tray, editor); ok {
		take(id)
	}
	tray.Children(func() {
		if n == 0 {
			text(c, empty, t.Type.Small, t.Color.TextMuted).Padding(0, theme.Space(1))
			return
		}
		chips()
	})
	return tray
}
