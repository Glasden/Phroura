package app

import (
	"cmp"
	"slices"
	"strings"
	"sync"

	"github.com/egoist/mygo/i18n"
	"github.com/egoist/mygo/plugins/terminal"
	"github.com/egoist/mygo/ui"

	"phroura/internal/ui/locales"
	"phroura/internal/ui/theme"
	"phroura/internal/ui/view"
	"phroura/internal/ui/widget"
)

// ThemeSettings is the cheap, current projection used by the root Frame.
func (s *Shell) ThemeSettings() theme.Settings {
	t := themeSettings(s.Model().Settings)
	t.Paused = s.minimized
	return t
}

// WindowMinimized records that the window was minimized or hidden in the
// tray, or came back. Windows keeps painting a minimized window, so the
// spinners and rings drawn in Draw callbacks stop asking for frames until it
// is restored (DESIGN §7.3). Call it in a Window.Update, whose frame builds
// them anew. UI thread.
func (s *Shell) WindowMinimized(minimized bool) { s.minimized = minimized }

func themeSettings(s view.Settings) theme.Settings {
	return theme.Settings{
		UIFont: s.UIFont, MonoFont: s.MonoFont, UIFontSize: float32(s.UIFontSize),
		SystemAccent: s.SystemAccent, Motion: theme.MotionMode(s.Motion),
	}
}

func (s *Shell) applyAppearance() {
	v := &s.Model().Settings
	if v.ColorMode != s.appliedColorMode {
		s.o.App.Platform.SetColorMode(v.ColorMode)
		s.appliedColorMode = v.ColorMode
	}
	if v.Language != s.appliedLanguage {
		s.o.App.Platform.SetLocale([]string{"", "zh-Hans", "en"}[v.Language])
		s.appliedLanguage = v.Language
	}
}

// Comparable so unchanged frames need neither font allocations nor SetFont.
type terminalFontSettings struct {
	family string
	// size is the font size set times the terminals' zoom over the window's
	// (ADR-0029), in the window's zoomed DIPs.
	size       float32
	lineHeight int
	ligatures  bool
}

// terminalSettings are the terminals' font as m sets it, at their own zoom: call it
// after the frame's Window, which works out the window's.
func terminalSettings(m *view.Model) terminalFontSettings {
	s := m.Settings
	return terminalFontSettings{s.MonoFont, float32(s.MonoFontSize) * m.TerminalScale(), s.LineHeight, s.Ligatures}
}

func (f terminalFontSettings) font() terminal.Font {
	t := theme.Resolve(false, ui.Preferences{TextScale: 1}, theme.Settings{MonoFont: f.family})
	font := terminal.Font{Family: t.Font.Mono, Size: f.size,
		LineHeight: float32(settingsLineHeights[max(0, min(f.lineHeight, 2))])}
	if !f.ligatures {
		font.Features = []string{"liga=0", "calt=0", "dlig=0"}
	}
	return font
}

func (a *App) syncTerminalFonts() {
	f := terminalSettings(&a.m)
	for _, tab := range a.terminals {
		if tab.term != nil && tab.font != f {
			// SetFont takes the plugin's mutex and requests a redraw; it
			// performs no I/O. Both this and OnZoom run on the UI thread.
			a.setTerminalFont(tab.term, f.font())
			tab.font = f
		}
	}
}

// zoomTerminal takes the terminal's zoom gestures, Ctrl and the wheel, a pinch and its
// own font size keys, for the terminals' zoom, as the zoom keys in a terminal are
// (ADR-0029): their font size is a setting.
func (a *App) zoomTerminal(z terminal.Zoom) bool {
	if !a.shutdown && (z.Steps != 0 || z.Reset) {
		a.m.Zoom(view.ZoomTerminal, z.Steps, z.Reset)
	}
	return true
}

// Enumeration is worker-only and shared by every window in this process.
var installedFonts = sync.OnceValue(ui.FontFamilies)

func (s *Shell) loadFonts() {
	if s.fontFamilies != nil {
		locale := i18n.Locale()
		if s.fontsLocale != locale || s.Model().Settings.UIFonts == nil {
			v := &s.Model().Settings
			v.UIFonts, v.MonoFonts = fontChoices(s.fontFamilies, locales.In(locale))
			s.fontsLocale = locale
		}
		return
	}
	if s.fontsLoading || !s.Model().AppearanceSettingsOpen() {
		return
	}
	s.fontsLoading = true
	go func() {
		families := s.o.fontFamilies()
		s.o.App.Platform.Post(func() {
			if !s.shutdown {
				// Non-nil even on a platform with no system families.
				s.fontFamilies = append([]ui.FontFamily{}, families...)
				s.loadFonts()
			}
		})
	}()
}

var symbolFonts = map[string]bool{
	"marlett": true, "wingdings": true, "wingdings 1": true, "wingdings 2": true, "wingdings 3": true,
	"webdings": true, "symbol": true, "segoe mdl2 assets": true, "segoe fluent icons": true,
}

func fontChoices(families []ui.FontFamily, tx locales.Messages) (all, mono []widget.FontChoice) {
	all = []widget.FontChoice{
		{Family: theme.SansFamily, Label: tx.FontBuiltIn("Inter")},
		{Family: theme.MonoFamily, Label: tx.FontBuiltIn("JetBrains Mono")},
	}
	mono = []widget.FontChoice{all[1]}
	families = slices.Clone(families)
	slices.SortStableFunc(families, func(a, b ui.FontFamily) int {
		return cmp.Compare(strings.ToLower(a.Name), strings.ToLower(b.Name))
	})
	seen := map[string]bool{strings.ToLower(theme.SansFamily): true, strings.ToLower(theme.MonoFamily): true}
	for _, f := range families {
		key := strings.ToLower(f.Name)
		if seen[key] || symbolFonts[key] {
			continue
		}
		seen[key] = true
		choice := widget.FontChoice{Family: f.Name, Label: f.Name}
		all = append(all, choice)
		if f.Monospaced {
			mono = append(mono, choice)
		}
	}
	return all, mono
}
