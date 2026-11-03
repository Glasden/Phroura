package widget_test

import (
	"fmt"
	"testing"

	"github.com/egoist/mygo/ui"

	"phroura/internal/ui/theme"
	"phroura/internal/ui/uitest"
	"phroura/internal/ui/widget"
)

// testFonts is a fixed font list, as Linux lacks the fonts of Windows
// (docs/DESIGN.md §12): Phroura's own, a few named ones and enough more
// to scroll.
func testFonts() []widget.FontChoice {
	fonts := []widget.FontChoice{
		{Family: theme.SansFamily, Label: "Inter (built-in)"},
		{Family: "Arial", Label: "Arial"},
		{Family: "Cascadia Code", Label: "Cascadia Code"},
		{Family: "Fira Code", Label: "Fira Code"},
		{Family: "Fira Sans", Label: "Fira Sans"},
	}
	for i := range 30 {
		name := fmt.Sprintf("Font %02d", i)
		fonts = append(fonts, widget.FontChoice{Family: name, Label: name})
	}
	return fonts
}

type picker struct {
	font    string
	fonts   []widget.FontChoice
	catalog []widget.FontChoice
	changed int
}

func (p *picker) view(c *ui.Context, tok *theme.Tokens) {
	ui.Column(c).Fill().Background(tok.Color.Base).Padding(16).Gap(12).Children(func() {
		f := widget.FontPicker(c, &p.font, p.fonts, widget.InstalledFonts(p.catalog)).Label("UI font").Width(240)
		if f.Changed() {
			p.changed++
		}
	})
}

// §9: the field has the focus as the picker opens; typing filters, Enter
// chooses the first match, and the focus goes back to the trigger.
func TestFontPickerFilter(t *testing.T) {
	p := &picker{font: theme.SansFamily, fonts: testFonts()}
	tt := uitest.New(t, uitest.Env{Dark: true, Locale: "en"}, 640, 480, p.view)
	tt.Click("UI font")
	if !tt.Focused("Search fonts") {
		t.Fatal("the field does not have the focus")
	}
	tt.Type("fira")
	if tt.HasText("Arial") || !tt.HasText("Fira Sans") {
		t.Fatalf("filter: Arial shown %v, Fira Sans shown %v", tt.HasText("Arial"), tt.HasText("Fira Sans"))
	}
	tt.Key(0, ui.KeyDown)
	tt.Key(0, ui.KeyEnter)
	if p.font != "Fira Sans" || p.changed != 1 {
		t.Fatalf("font %q, changed %d; want Fira Sans, 1", p.font, p.changed)
	}
	if tt.HasText("Search fonts") {
		t.Error("popover still shown after choosing")
	}
	if !tt.Focused("UI font") {
		t.Error("focus not back on the trigger")
	}

	tt.Click("UI font")
	tt.Type("zzz")
	if !tt.HasText("No matching fonts") {
		t.Error("no message when nothing matches")
	}
	tt.Key(0, ui.KeyEnter)
	if p.font != "Fira Sans" {
		t.Errorf("Enter with nothing shown chose %q", p.font)
	}
	tt.Key(0, ui.KeyEscape)
	if tt.HasText("Search fonts") || p.changed != 1 {
		t.Errorf("Escape: shown %v, changed %d", tt.HasText("Search fonts"), p.changed)
	}
}

// The list builds the rows in view alone, keeps the highlight in view as
// the keys move it, and a pointer resting on the list does not take the
// highlight as rows scroll under it.
func TestFontPickerScroll(t *testing.T) {
	p := &picker{font: theme.SansFamily, fonts: testFonts()}
	tt := uitest.New(t, uitest.Env{Dark: false, Locale: "en"}, 640, 480, p.view)
	tt.Click("UI font")
	if tt.HasText("Font 29") {
		t.Error("a row far below the view was built")
	}
	r, ok := tt.Find("Arial")
	if !ok {
		t.Fatal("no Arial row")
	}
	tt.Move(r.X+r.W/2, r.Y+r.H/2)
	tt.Move(r.X+r.W/2+2, r.Y+r.H/2) // the highlight to Arial, under the pointer
	for range 12 {
		tt.Key(0, ui.KeyDown)
	}
	// Arial (1) + 12 = Font 08 (13).
	f8, ok := tt.Find("Font 08")
	if !ok {
		t.Fatal("the highlighted row is not built")
	}
	if f8.Y+f8.H > 480 {
		t.Errorf("the highlighted row is out of view: %v", f8)
	}
	tt.Key(0, ui.KeyEnter)
	if p.font != "Font 08" {
		t.Fatalf("chose %q, want Font 08: the rows scrolling under the pointer moved the highlight", p.font)
	}
}

// An overlay before the picker's going does not build its popover anew:
// the field keeps the focus, and typing goes on into it.
func TestFontPickerKeepsItsOverlay(t *testing.T) {
	p := &picker{font: theme.SansFamily, fonts: testFonts()}
	before := true
	tt := uitest.New(t, uitest.Env{Dark: true, Locale: "en"}, 640, 480, func(c *ui.Context, tok *theme.Tokens) {
		if before {
			ui.Overlay(c, func() { ui.Box(c).Size(8, 8) })
		}
		p.view(c, tok)
	})
	tt.Click("UI font")
	tt.Type("c") // Cascadia Code, Fira Code
	before = false
	tt.Frame()
	if !tt.Focused("Search fonts") {
		t.Error("the field lost the focus")
	}
	tt.Type("a") // Cascadia Code alone
	if !tt.HasText("Cascadia Code") || tt.HasText("Fira Code") {
		t.Errorf("after typing on: Cascadia Code shown %v, Fira Code shown %v", tt.HasText("Cascadia Code"), tt.HasText("Fira Code"))
	}
}

// A click chooses a font.
func TestFontPickerClick(t *testing.T) {
	p := &picker{font: theme.SansFamily, fonts: testFonts()}
	tt := uitest.New(t, uitest.Env{Dark: true, Locale: "en"}, 640, 480, p.view)
	tt.Click("UI font")
	if err := tt.Click("Cascadia Code"); err != nil {
		t.Fatal(err)
	}
	if p.font != "Cascadia Code" || p.changed != 1 {
		t.Fatalf("font %q, changed %d", p.font, p.changed)
	}
}

// §11.1: a saved font no longer installed is marked, not replaced; while
// the list loads it is not, and the popover says it is loading.
func TestFontPickerMissing(t *testing.T) {
	p := &picker{font: "Old Font"}
	tt := uitest.New(t, uitest.Env{Dark: true, Locale: "en"}, 640, 480, p.view)
	if tt.HasText("Not installed") {
		t.Error("marked not installed while the list loads")
	}
	tt.Click("UI font")
	if !tt.HasText("Loading fonts…") {
		t.Error("no loading message")
	}
	tt.Key(0, ui.KeyEscape)
	p.fonts = testFonts()
	tt.Frame()
	if !tt.HasText("Old Font") || !tt.HasText("Not installed") {
		t.Errorf("trigger: name shown %v, marked %v", tt.HasText("Old Font"), tt.HasText("Not installed"))
	}
	if p.font != "Old Font" {
		t.Errorf("the choice changed to %q", p.font)
	}
}

func TestFontPickerFilteredFontIsInstalled(t *testing.T) {
	p := &picker{font: "Arial", fonts: []widget.FontChoice{{Family: "Consolas", Label: "Consolas"}}, catalog: testFonts()}
	tt := uitest.New(t, uitest.Env{Dark: true, Locale: "en"}, 640, 480, p.view)
	if tt.HasText("Not installed") || p.font != "Arial" {
		t.Fatal("a filtered installed font was marked missing or replaced")
	}
	tt.Click("UI font")
	if !tt.HasText("Consolas") {
		t.Fatal("picker did not keep its filtered choices")
	}
	p.font = "Uninstalled Font"
	tt.Key(0, ui.KeyEscape)
	tt.Frame()
	if !tt.HasText("Not installed") || p.font != "Uninstalled Font" {
		t.Fatal("uninstalled font was not marked and preserved")
	}
	uitest.Save(t, tt, "settings-uninstalled-font")
}

// The picker open, in every mode and locale. With PHROURA_SHOTS set it
// saves fontpicker-<env>.png.
func TestFontPickerShots(t *testing.T) {
	for _, env := range uitest.Envs {
		t.Run(env.String(), func(t *testing.T) {
			p := &picker{font: "Fira Code", fonts: testFonts()}
			tt := uitest.New(t, env, 520, 480, p.view)
			tt.Click("UI font")
			tt.Key(0, ui.KeyDown)
			uitest.Save(t, tt, "fontpicker-"+env.String())
		})
	}
}
