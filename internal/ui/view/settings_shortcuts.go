package view

import (
	"github.com/egoist/mygo/ui"

	"phroura/internal/ui/icons"
	"phroura/internal/ui/locales"
	"phroura/internal/ui/theme"
	"phroura/internal/ui/widget"
)

// windowShortcuts does the window's shortcuts (§9.17): on the main page,
// and the palette's on the settings page too. The window takes them before
// the terminal. None works while one is being recorded, so that the key
// pressed records instead.
func windowShortcuts(c *ui.Context, m *Model) {
	if m.Settings.recording != "" {
		return
	}
	// Zoom works on every page, as a browser's does (ADR-0026), on what has the
	// keyboard: a terminal's, the Chat's, else the interface's (ADR-0029).
	for _, z := range zoomKeys {
		if c.Shortcut(z.key.Mods, z.key.Key) {
			m.Zoom(m.zoomFocus, z.steps, z.steps == 0)
		}
	}
	for _, action := range ShortcutActions {
		if m.Page != PageMain && action != ShortcutPalette {
			continue
		}
		// Not even asked with no panes to go to: a key no element asks for
		// goes on to the terminal.
		if !m.splitUp() && (action == ActionFocusNextPane || action == ActionFocusPrevPane) {
			continue
		}
		k := m.Settings.ShortcutFor(action)
		if k.Key == ui.KeyUnknown || !c.Shortcut(k.Mods, k.Key) {
			continue
		}
		switch action {
		case ShortcutPalette:
			togglePalette(m)
		case ShortcutToggleLeft:
			m.Panes.LeftHidden = !m.Panes.LeftHidden
		case ShortcutToggleRight:
			m.Panes.RightHidden = !m.Panes.RightHidden
		case ShortcutSearch:
			openSearch(c, m)
		case ShortcutNewSession:
			newSession(m)
		case ShortcutBrowse:
			browseShownProject(m)
		case ActionFocusNextPane:
			m.FocusNextStack(1)
		case ActionFocusPrevPane:
			m.FocusNextStack(-1)
		}
	}
}

// newSession opens the new-session popover where the window has its button,
// when a session can be made.
func newSession(m *Model) {
	if m.NoTmux || m.Host.State != ConnConnected {
		return
	}
	from := newFromTabBar
	if len(m.Mounted) == 0 {
		from = newFromEmpty
	}
	toggleNew(m, from)
}

// browseShownProject shows the file browser of the shown session's project.
func browseShownProject(m *Model) {
	if g, ok := m.groupOf(m.Shown); ok && g.Dir != "" {
		m.Panes.RightHidden = false
		m.do(Action{Kind: DoBrowseProject, Project: g.Project, Dir: g.Dir})
	}
}

// shortcutName is what an action of ShortcutActions does, as the
// Shortcuts group names it.
func shortcutName(tx locales.Messages, action string) string {
	switch action {
	case ShortcutToggleLeft:
		return tx.ShortcutToggleLeft()
	case ShortcutToggleRight:
		return tx.ShortcutToggleRight()
	case ShortcutNewSession:
		return tx.ShortcutNewSession()
	case ShortcutBrowse:
		return tx.ShortcutBrowse()
	case ShortcutPalette:
		return tx.ShortcutPalette()
	case ShortcutSearch:
		return tx.ShortcutSearch()
	case ActionFocusNextPane:
		return tx.ShortcutFocusNextPane()
	case ActionFocusPrevPane:
		return tx.ShortcutFocusPrevPane()
	}
	return action
}

// shortcutSettings is the Shortcuts group (§11.2, §9.17): the window's
// shortcuts, each of which the user can record anew, then the keys that
// stay as they are.
func shortcutSettings(c *ui.Context, t *theme.Tokens, s *Settings) {
	tx := locales.In(c.Locale())
	groupTitle(c, t, tx.SettingsShortcuts())
	ui.Column(c).MaxWidth(880).Gap(theme.Space(7)).Children(func() {
		ui.Column(c).Gap(theme.Space(3)).Children(func() {
			sectionTitle(c, t, tx.SettingsShortcutsWindow(), tx.SettingsEveryServer(), func() {
				changed := false
				for _, a := range ShortcutActions {
					if s.ShortcutFor(a) != DefaultShortcuts()[a] {
						changed = true
					}
				}
				if changed && widget.Button(c, widget.Ghost, tx.SettingsResetAll(), widget.Compact()).Shrink(0).Clicked() {
					s.Shortcuts, s.recording, s.recordNote = DefaultShortcuts(), "", shortcutNote{}
				}
			})
			para(c, tx.SettingsShortcutsNote(), t.Type.Small, t.Color.TextMuted)
			settingsList(c, t, func() {
				for i, a := range ShortcutActions {
					shortcutRow(c.Key(a), t, s, a, i == 0)
				}
			})
		})
		ui.Column(c).Gap(theme.Space(3)).Children(func() {
			sectionTitle(c, t, tx.SettingsShortcutsFixed(), "", nil)
			settingsList(c, t, func() {
				fixed := []struct{ name, keys string }{
					{tx.ShortcutZoom(), "Ctrl+=  Ctrl+-  Ctrl+0"},
					{tx.ShortcutEscape(), "Esc"},
					{tx.ShortcutListMove(), "↑  ↓"},
					{tx.ShortcutCopyPaste(), "Ctrl+Shift+C  Ctrl+Shift+V"},
				}
				for i, f := range fixed {
					settingsItem(c, t, i == 0, f.name, "", func() {
						ui.Row(c).Gap(theme.Space(3)).Children(func() {
							for _, combo := range splitKeys(f.keys) {
								ui.Row(c).Gap(theme.Space(1)).Children(func() {
									for _, part := range splitCombo(combo) {
										kbd(c, t, part)
									}
								})
							}
						})
					})
				}
			})
		})
	})
}

// splitKeys splits "Ctrl+=  Ctrl+-" at its double spaces.
func splitKeys(s string) []string {
	var out []string
	start := 0
	for i := 0; i+1 < len(s); i++ {
		if s[i] == ' ' && s[i+1] == ' ' {
			out = append(out, s[start:i])
			start = i + 2
			i++
		}
	}
	return append(out, s[start:])
}

// shortcutRow is an action with its shortcut and a button recording
// another. Recording, the row takes the next key pressed: Escape stops,
// a key the terminal needs or another action has is refused with why.
func shortcutRow(c *ui.Context, t *theme.Tokens, s *Settings, action string, first bool) {
	tx := locales.In(c.Locale())
	if !first {
		ui.Box(c).Height(1).Shrink(0).Background(t.Color.Hairline)
	}
	recording := s.recording == action
	k := s.ShortcutFor(action)
	ui.Column(c).Padding(theme.Space(3), theme.Space(4)).Gap(theme.Space(1.5)).Children(func() {
		ui.Row(c).Gap(theme.Space(4)).AlignItems(ui.Center).Children(func() {
			text(c, shortcutName(tx, action), t.Type.BodyStrong, t.Color.Text).Grow(1).Shrink(1).MinWidth(0)
			if recording {
				// A key of its own: in the place of the keys, it must be a new
				// element for AutoFocus to take the keys pressed.
				rec := ui.Row(c.Key("recording")).Height(t.Height.Field).Padding(0, theme.Space(3)).Gap(theme.Space(2)).AlignItems(ui.Center).
					Radius(t.Radius.Md).Border(1, t.Color.Text).Background(t.Color.Raised).Focusable().AutoFocus().
					Label(tx.SettingsShortcutRecording(shortcutName(tx, action)))
				rec.HandleInput(func(ev ui.InputEvent) bool {
					if ev.Kind != ui.InputKeyDown {
						return false
					}
					record(s, action, KeyCombo{Mods: ev.Mods, Key: ev.Key})
					return true
				}).Children(func() {
					dot(c, 6, t.Color.Text)
					text(c, tx.SettingsShortcutPress(), t.Type.Small, t.Color.TextSecondary)
				})
				if widget.Button(c, widget.Ghost, tx.DialogCancel(), widget.Compact()).Shrink(0).Clicked() {
					s.recording, s.recordNote = "", shortcutNote{}
				}
				return
			}
			ui.Row(c).Gap(theme.Space(1)).Shrink(0).Children(func() {
				for _, part := range splitCombo(k.String()) {
					kbd(c, t, part)
				}
			})
			if k != DefaultShortcuts()[action] {
				if widget.IconButton(c, icons.RotateCcw, tx.SettingsShortcutResetFor(shortcutName(tx, action)), widget.Compact()).Clicked() {
					if s.Shortcuts == nil {
						s.Shortcuts = DefaultShortcuts()
					}
					s.Shortcuts[action] = DefaultShortcuts()[action]
					s.recordNote = shortcutNote{}
				}
			}
			if widget.Button(c, widget.Secondary, tx.SettingsShortcutChange(), widget.Compact()).Shrink(0).
				Label(tx.SettingsShortcutChangeFor(shortcutName(tx, action))).Clicked() {
				s.recording, s.recordNote = action, shortcutNote{}
			}
		})
		switch {
		case recording && s.recordNote.reason != noteNone:
			shortcutNoteLine(c, t, s.recordNote)
		case recording:
			para(c, tx.SettingsShortcutHint(), t.Type.Caption, t.Color.TextMuted)
		}
	})
}

// splitCombo splits "Ctrl+Shift+B" into its keys, keeping a + key.
func splitCombo(s string) []string {
	var out []string
	start := 0
	for i := 0; i < len(s); i++ {
		if s[i] == '+' && i > start {
			out = append(out, s[start:i])
			start = i + 1
		}
	}
	if start < len(s) {
		out = append(out, s[start:])
	}
	return out
}

// record takes k as action's shortcut, or says why not. Escape stops
// recording; modifiers alone wait for the key.
func record(s *Settings, action string, k KeyCombo) {
	switch k.Key {
	case ui.KeyEscape:
		s.recording, s.recordNote = "", shortcutNote{}
		return
	case ui.KeyUnknown:
		return
	}
	if !k.usable() {
		s.recordNote = shortcutNote{reason: noteUnusable}
		return
	}
	if k.zooms() {
		s.recordNote = shortcutNote{reason: noteZoom}
		return
	}
	if r := k.reserved(); r != reservedNone {
		s.recordNote = shortcutNote{reason: noteReserved, use: r}
		return
	}
	for _, other := range ShortcutActions {
		if other != action && s.ShortcutFor(other) == k {
			s.recordNote = shortcutNote{reason: noteTaken, other: other}
			return
		}
	}
	if s.Shortcuts == nil {
		s.Shortcuts = DefaultShortcuts()
	}
	s.Shortcuts[action] = k
	s.recording, s.recordNote = "", shortcutNote{}
}

// shortcutNoteLine says why the key pressed was refused, in Warning.
func shortcutNoteLine(c *ui.Context, t *theme.Tokens, n shortcutNote) {
	tx := locales.In(c.Locale())
	var msg string
	switch n.reason {
	case noteUnusable:
		msg = tx.SettingsShortcutUnusable()
	case noteReserved:
		use := map[int]string{
			reservedCopy: tx.ShortcutUseCopy(), reservedPaste: tx.ShortcutUsePaste(), reservedSelectAll: tx.ShortcutUseSelectAll(),
		}[n.use]
		msg = tx.SettingsShortcutReserved(use)
	case noteTaken:
		msg = tx.SettingsShortcutTaken(shortcutName(tx, n.other))
	case noteZoom:
		msg = tx.SettingsShortcutZoom()
	}
	ui.Row(c).Gap(theme.Space(2)).AlignItems(ui.Center).Children(func() {
		dot(c, 6, t.Color.Warning)
		para(c, msg, t.Type.Caption, t.Color.TextSecondary)
	})
}
