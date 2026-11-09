package app

import (
	"reflect"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"testing"

	"github.com/egoist/mygo/plugins/terminal"
	"github.com/egoist/mygo/ui"

	"phroura/internal/localsettings"
	"phroura/internal/ui/locales"
	"phroura/internal/ui/theme"
	"phroura/internal/ui/uitest"
	"phroura/internal/ui/view"
	"phroura/internal/ui/widget"
)

func TestShellFrameThemeSettings(t *testing.T) {
	s, _ := testShell(t, shellOptions(t))
	s.Model().Page, s.Model().Settings.Group = view.PageSettings, 1
	s.Model().Settings.UIFonts, s.Model().Settings.MonoFonts = fontChoices(nil, locales.In("en"))
	var got *theme.Tokens
	tt := uitest.New(t, uitest.Env{Dark: true, Locale: "en"}, 1440, 900, func(c *ui.Context, _ *theme.Tokens) {
		widget.Frame(c, s.ThemeSettings(), func(tok *theme.Tokens) {
			got = tok
			view.Window(c, s.Model())
		})
	})
	before := got
	uitest.Save(t, tt, "settings-applied-default")
	v := &s.Model().Settings
	v.UIFont, v.MonoFont, v.UIFontSize = "Arial", "Consolas", 16
	v.SystemAccent, v.Motion = true, 2
	want := theme.Settings{UIFont: "Arial", MonoFont: "Consolas", UIFontSize: 16, SystemAccent: true, Motion: theme.MotionReduced}
	if s.ThemeSettings() != want {
		t.Fatalf("Frame projection = %+v, want %+v", s.ThemeSettings(), want)
	}
	prefs := ui.Preferences{TextScale: 1, Accent: before.Color.Info}
	tt.SetPreferences(prefs)
	tt.Frame()
	if got != theme.Resolve(true, prefs, want) || got == before || !got.Motion.Reduced {
		t.Fatal("Frame did not apply the current settings")
	}
	if !strings.HasPrefix(got.Font.UI, "Arial") || !strings.HasPrefix(got.Font.Mono, "Consolas") || got.UI.FontSize != 16 {
		t.Fatal("font tokens did not follow the settings")
	}
	uitest.Save(t, tt, "settings-applied-custom")

	// Minimized, the ambient animations pause (DESIGN §7.3); restored,
	// they go on.
	s.WindowMinimized(true)
	tt.Frame()
	if !s.ThemeSettings().Paused || !got.Motion.Paused {
		t.Fatal("minimizing did not pause the ambient animations")
	}
	s.WindowMinimized(false)
	tt.Frame()
	if s.ThemeSettings() != want || got.Motion.Paused {
		t.Fatal("restoring did not resume the ambient animations")
	}
}

func TestShellAppearancePlatformChangesOnly(t *testing.T) {
	for _, saved := range []bool{false, true} {
		t.Run(map[bool]string{false: "defaults", true: "saved"}[saved], func(t *testing.T) {
			o := shellOptions(t)
			mode, language := 0, ""
			if saved {
				o.Settings = &settingsRecorder{value: localsettings.Snapshot{Appearance: localsettings.Appearance{
					ColorMode: localsettings.Of("light"), Language: localsettings.Of("en"),
				}}}
				mode, language = 1, "en"
			}
			s, p := testShell(t, o)
			// NewShell runs before App.Run, before Start or any first frame.
			if !slices.Equal(p.colorModes, []int{mode}) || !slices.Equal(p.locales, []string{language}) {
				t.Fatalf("startup calls: modes %v, languages %v", p.colorModes, p.locales)
			}
			s.Start()
			s.AfterFrame()
			s.AfterFrame()
			if len(p.colorModes) != 1 || len(p.locales) != 1 {
				t.Fatal("startup repeated preference setters")
			}
			s.Model().Settings.ColorMode, s.Model().Settings.Language = 2, 1
			s.AfterFrame()
			s.Connect("another")
			s.AfterFrame()
			if !slices.Equal(p.colorModes, []int{mode, 2}) || !slices.Equal(p.locales, []string{language, "zh-Hans"}) {
				t.Fatalf("changed calls: modes %v, languages %v", p.colorModes, p.locales)
			}
			s.Model().Settings.Language, s.Model().Settings.ColorMode = 0, 0
			s.AfterFrame()
			if p.locales[2] != "" || p.colorModes[2] != 0 {
				t.Fatal("following system did not clear overrides")
			}
		})
	}
}

func TestTerminalFontsAndGlobalZoom(t *testing.T) {
	server := newReconnectSSH(t)
	h := newReconnectApp(t, server.dial)
	s := &h.a.m.Settings
	s.MonoFont, s.MonoFontSize, s.LineHeight = "Chosen Mono", 18, 2
	h.a.Start()
	h.ready(t, nil, "one")
	one := <-h.terms
	if !strings.HasPrefix(one.Font.Family, "Chosen Mono,") || one.Font.Size != 18 || one.Font.LineHeight != 1.4 ||
		!slices.Equal(one.Font.Features, []string{"liga=0", "calt=0", "dlig=0"}) {
		t.Fatalf("new terminal font = %+v", one.Font)
	}
	h.a.openSession("two")
	h.ready(t, nil, "one", "two")
	two := <-h.terms
	if !reflect.DeepEqual(one.Font, two.Font) || one.OnZoom == nil || two.OnZoom == nil {
		t.Fatal("new terminals did not share the current font and zoom handler")
	}
	calls := map[*terminal.Terminal][]terminal.Font{}
	h.a.setTerminalFont = func(term *terminal.Terminal, f terminal.Font) {
		calls[term] = append(calls[term], f)
		term.SetFont(f)
	}
	s.UIFontSize++
	h.a.AfterFrame()
	if len(calls) != 0 {
		t.Fatal("UI font change updated terminal fonts")
	}
	// Each terminal setting alone must invalidate the applied font.
	for i, change := range []func(){
		func() { s.MonoFont = "Other Mono" },
		func() { s.MonoFontSize = 19 },
		func() { s.LineHeight = 1 },
		func() { s.Ligatures = true },
	} {
		change()
		h.a.AfterFrame()
		h.a.AfterFrame()
		for _, tab := range h.a.terminals {
			if len(calls[tab.term]) != i+1 {
				t.Fatalf("setting %d: SetFont called %d times", i, len(calls[tab.term]))
			}
		}
	}
	clear(calls)
	s.MonoFont, s.MonoFontSize, s.LineHeight, s.Ligatures = "Other Mono", 20, 0, true
	h.a.AfterFrame()
	h.a.AfterFrame()
	for _, tab := range h.a.terminals {
		got := calls[tab.term]
		if len(got) != 1 || got[0].Size != 20 || got[0].LineHeight != 1 || len(got[0].Features) != 0 || !strings.HasPrefix(got[0].Family, "Other Mono,") {
			t.Fatalf("existing terminal fonts = %+v", got)
		}
	}
	// A terminal's zoom gestures zoom the terminals (ADR-0029), from either terminal,
	// every one's font with them; the window stays, and the font size set too.
	for i, tc := range []struct {
		zoom terminal.Zoom
		want int
	}{
		{terminal.Zoom{Steps: 1}, 110},
		{terminal.Zoom{Steps: -1}, 100},
		{terminal.Zoom{Steps: -50}, 67},
		{terminal.Zoom{Steps: -1}, 67},
		{terminal.Zoom{Reset: true}, 100},
		{terminal.Zoom{Steps: 50}, 200},
	} {
		clear(calls)
		onZoom := one.OnZoom
		if i%2 != 0 {
			onZoom = two.OnZoom
		}
		if !onZoom(tc.zoom) || s.TerminalZoom != tc.want || s.Zoom != view.DefaultZoom || s.MonoFontSize != 20 {
			t.Fatalf("zoom %+v: terminal %d%%, window %d%%, font %d; want %d%%, 100%%, 20", tc.zoom, s.TerminalZoom, s.Zoom, s.MonoFontSize, tc.want)
		}
		h.a.AfterFrame()
		want := 20 * float32(tc.want) / 100
		for _, tab := range h.a.terminals {
			got := calls[tab.term]
			if i == 3 { // 67% already: nothing changed
				if len(got) != 0 {
					t.Fatalf("zoom %+v at the end of the steps set fonts %+v", tc.zoom, got)
				}
			} else if len(got) != 1 || got[0].Size < want-1e-3 || got[0].Size > want+1e-3 {
				t.Fatalf("zoom %+v: fonts set %+v, want one of %v", tc.zoom, got, want)
			}
		}
	}
	s.TerminalZoom = view.DefaultZoom
	h.a.AfterFrame()
	h.a.openSession("three")
	h.ready(t, nil, "one", "two", "three")
	three := <-h.terms
	if three.Font.Size != 20 || three.Font.LineHeight != 1 || len(three.Font.Features) != 0 {
		t.Fatalf("new terminal after edits = %+v", three.Font)
	}
}

func TestTerminalFontChangesWhileOpening(t *testing.T) {
	server := newReconnectSSH(t)
	h := newReconnectApp(t, server.dial)
	entered, release := make(chan struct{}), make(chan struct{})
	var once sync.Once
	defer once.Do(func() { close(release) })
	newTerminal := h.a.o.NewTerminal
	h.a.o.NewTerminal = func(o terminal.Options) (*terminal.Terminal, error) {
		close(entered)
		<-release
		return newTerminal(o)
	}
	var got []terminal.Font
	h.a.setTerminalFont = func(term *terminal.Terminal, f terminal.Font) {
		got = append(got, f)
		term.SetFont(f)
	}
	h.a.Start()
	until(t, h.p.drain, func() bool {
		select {
		case <-entered:
			return true
		default:
			return false
		}
	})
	h.a.m.Settings.MonoFontSize = 17
	h.a.AfterFrame()
	once.Do(func() { close(release) })
	h.ready(t, nil, "one")
	if len(got) != 1 || got[0].Size != 17 {
		t.Fatalf("font after delayed creation = %+v", got)
	}
}

// TestShellZoomSavedAndCarriedToNextHost: the terminal's zoom gestures zoom the
// terminals, on their own (ADR-0029), saved and kept across hosts.
func TestShellZoomSavedAndCarriedToNextHost(t *testing.T) {
	o := shellOptions(t)
	store := &settingsRecorder{}
	o.Settings = store
	s, _ := testShell(t, o)
	s.Connect("first")
	s.app.zoomTerminal(terminal.Zoom{Steps: 2})
	s.AfterFrame()
	if store.value.Appearance.TerminalZoom != localsettings.Of(125) || store.value.Appearance.Zoom.Present {
		t.Fatalf("the terminal's zoom was not saved on its own: %+v, %+v", store.value.Appearance.TerminalZoom, store.value.Appearance.Zoom)
	}
	s.Connect("second")
	if s.app.m.Settings.TerminalZoom != 125 || s.app.m.Settings.Zoom != view.DefaultZoom {
		t.Fatal("switching hosts lost the zoom")
	}
	// Back at its size it is no override.
	s.app.zoomTerminal(terminal.Zoom{Reset: true})
	s.AfterFrame()
	if store.value.Appearance.TerminalZoom.Present {
		t.Fatal("the terminal's size saved as a zoom")
	}
}

// TestTerminalFontTakesItsZoom: the terminals' font size is the one set times their
// zoom over the window's, which zooms them already: zoomed alone they grow, and the
// window zoomed alone leaves them as large on the screen (ADR-0029).
func TestTerminalFontTakesItsZoom(t *testing.T) {
	m := defaultModel()
	m.Settings.MonoFontSize = 16
	for _, tc := range []struct {
		ui, term int
		want     float32
	}{
		{100, 100, 16}, {100, 125, 20}, {125, 100, 12.8}, {125, 125, 16}, {80, 100, 20},
	} {
		m.Settings.Zoom, m.Settings.TerminalZoom = tc.ui, tc.term
		if got := terminalSettings(&m).font().Size; got < tc.want-1e-3 || got > tc.want+1e-3 {
			t.Errorf("interface %d%%, terminal %d%%: font %v, want %v", tc.ui, tc.term, got, tc.want)
		}
	}
}

func TestShellFontListWorkerPostAndProcessCache(t *testing.T) {
	previous := installedFonts
	t.Cleanup(func() { installedFonts = previous })
	var calls atomic.Int32
	workerDone := make(chan struct{})
	installedFonts = sync.OnceValue(func() []ui.FontFamily {
		calls.Add(1)
		close(workerDone)
		return []ui.FontFamily{{Name: "Arial"}, {Name: "Consolas", Monospaced: true}, {Name: "Wingdings"}}
	})
	o := shellOptions(t)
	s, p := testShell(t, o)
	s.AfterFrame()
	if s.fontsLoading || calls.Load() != 0 {
		t.Fatal("enumerated fonts before opening appearance")
	}
	s.Model().Page = view.PageSettings
	s.Model().Settings.Group = 3 // Agents
	s.AfterFrame()
	if s.fontsLoading {
		t.Fatal("enumerated fonts in another group")
	}
	s.Model().Settings.Group = 1
	s.AfterFrame()
	<-workerDone
	// Repeated frames cannot start another worker; only Post can publish.
	s.AfterFrame()
	if s.Model().Settings.UIFonts != nil {
		t.Fatal("worker mutated model without Post")
	}
	until(t, p.drain, func() bool { return s.Model().Settings.UIFonts != nil })
	if len(s.Model().Settings.UIFonts) != 4 || len(s.Model().Settings.MonoFonts) != 2 {
		t.Fatal("posted font list did not filter symbol fonts")
	}
	s.Model().Page = view.PageMain
	s.AfterFrame()
	s.Model().Page = view.PageSettings
	s.AfterFrame()
	s.Connect("another")
	s.AfterFrame()
	if s.Model().Settings.UIFonts == nil {
		t.Fatal("host switch lost font list")
	}
	other, otherPlatform := testShell(t, shellOptions(t))
	other.Model().Page, other.Model().Settings.Group = view.PageSettings, 1
	other.AfterFrame()
	until(t, otherPlatform.drain, func() bool { return other.Model().Settings.UIFonts != nil })
	if calls.Load() != 1 {
		t.Fatalf("font enumeration called %d times in the process", calls.Load())
	}
}

func TestFontChoices(t *testing.T) {
	families := []ui.FontFamily{{Name: "z Sans"}, {Name: "b Mono", Monospaced: true}, {Name: "a Mono", Monospaced: true},
		{Name: theme.SansFamily}, {Name: theme.MonoFamily, Monospaced: true}, {Name: "A MONO", Monospaced: true}}
	for name := range symbolFonts {
		families = append(families, ui.FontFamily{Name: strings.ToUpper(name), Monospaced: true})
	}
	all, mono := fontChoices(families, locales.In("zh-Hans"))
	if len(all) != 5 || len(mono) != 3 || all[0].Family != theme.SansFamily || all[0].Label != "Inter（内置）" ||
		mono[0].Family != theme.MonoFamily || mono[0].Label != "JetBrains Mono（内置）" || mono[1].Family != "a Mono" || mono[2].Family != "b Mono" {
		t.Fatalf("font lists: all %+v, mono %+v", all, mono)
	}
}
