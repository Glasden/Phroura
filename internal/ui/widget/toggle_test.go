package widget_test

import (
	"image/color"
	"testing"
	"time"

	"github.com/egoist/mygo/ui"

	"glaterm/internal/ui/locales"
	"glaterm/internal/ui/theme"
	"glaterm/internal/ui/theme/colorx"
	"glaterm/internal/ui/uitest"
	"glaterm/internal/ui/widget"
)

// controls holds a segmented control and two switches.
type controls struct {
	segment       int
	on, off       bool
	segChanged    int
	switchChanged int
}

var segmentLabels = map[string][]string{
	"zh-Hans": {"适应窗口", "100%", "并排"},
	"en":      {"Fit", "100%", "Side by side"},
	"en-XA":   {"[Ƒîţ one]", "[100% one]", "[Šîðé ƀý šîðé one two]"},
}

func (k *controls) view(c *ui.Context, tok *theme.Tokens) {
	tx := locales.In(c.Locale())
	ui.Column(c).Fill().Background(tok.Color.Base).Padding(16).Gap(12).Children(func() {
		for _, bg := range []ui.Color{tok.Color.Stage, tok.Color.Overlay} {
			ui.Column(c).Background(bg).Radius(tok.Radius.Lg).Padding(14).Gap(12).Width(360).Children(func() {
				if widget.Segmented(c, &k.segment, segmentLabels[c.Locale()]).Label("segmented").Changed() {
					k.segChanged++
				}
				if widget.Switch(c, &k.on, tx.SettingsLanguage()).Label("switch").Changed() {
					k.switchChanged++
				}
				widget.Switch(c, &k.off, tx.SettingsLanguageSystem())
				widget.Switch(c, &k.on, tx.SettingsLanguageWebNote(), widget.Disabled(true))
			})
		}
	})
}

// The controls in every mode and locale, the second segment and the first
// switch on. With GLATERM_SHOTS set it saves toggles-<env>.png.
func TestToggleShots(t *testing.T) {
	for _, env := range uitest.Envs {
		t.Run(env.String(), func(t *testing.T) {
			k := &controls{segment: 1, on: true}
			tt := uitest.New(t, env, 420, 340, k.view)
			uitest.Save(t, tt, "toggles-"+env.String())
		})
	}
}

// A click chooses a segment, whose indicator then lies under it.
func TestSegmented(t *testing.T) {
	k := &controls{}
	tt := uitest.New(t, uitest.Env{Dark: true, Locale: "en"}, 420, 340, k.view)
	tok := theme.Resolve(true, ui.Preferences{TextScale: 1}, theme.Settings{})
	r, ok := tt.Find("Side by side")
	if !ok {
		t.Fatal("no segment")
	}
	under := func() color.RGBA { return tt.Image().RGBAAt(int(r.X-4), int(r.Y+r.H/2)) }
	if near(under(), tok.Segmented.Selected) {
		t.Fatalf("segment 2 shows the indicator before it is chosen")
	}
	tt.Click("Side by side")
	if k.segment != 2 || k.segChanged == 0 {
		t.Fatalf("segment %d, changed %d; want 2 and a change", k.segment, k.segChanged)
	}
	if got, want := under(), tok.Segmented.Selected; !near(got, want) {
		t.Errorf("under the chosen segment %v, want the indicator %v", got, want)
	}
}

// A click on the label toggles the switch, whose knob moves across and
// whose track turns Inverse.
func TestSwitch(t *testing.T) {
	k := &controls{}
	tt := uitest.New(t, uitest.Env{Dark: false, Locale: "en"}, 420, 340, k.view, uitest.Animated())
	tok := theme.Resolve(false, ui.Preferences{TextScale: 1}, theme.Settings{})
	r, ok := tt.Find("switch")
	if !ok {
		t.Fatal("no switch")
	}
	// The track's right end, where the knob comes to rest when on.
	knobX, knobY := int(r.X+r.W-tok.Switch.Width/2+tok.Switch.Knob/2-2), int(r.Y+r.H/2)
	tt.Click(locales.In("en").SettingsLanguage())
	if !k.on || k.switchChanged == 0 {
		t.Fatalf("on %v, changed %d; want on and a change", k.on, k.switchChanged)
	}
	tt.Advance(time.Second)
	px := tt.Image().RGBAAt(knobX, knobY)
	if !near(px, tok.Switch.KnobOn) {
		t.Errorf("knob end %v, want the knob %v there", px, tok.Switch.KnobOn)
	}
	trackX := int(r.X + r.W - tok.Switch.Width + 3)
	if px := tt.Image().RGBAAt(trackX, knobY); !near(px, colorx.Over(tok.Switch.On, tok.Color.Stage)) {
		t.Errorf("track %v, want %v", px, tok.Switch.On)
	}
}
