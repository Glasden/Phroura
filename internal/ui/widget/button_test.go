package widget_test

import (
	"image/color"
	"testing"

	"github.com/egoist/mygo/ui"

	"phroura/internal/ui/icons"
	"phroura/internal/ui/locales"
	"phroura/internal/ui/theme"
	"phroura/internal/ui/theme/colorx"
	"phroura/internal/ui/uitest"
	"phroura/internal/ui/widget"
)

// closeSession is a danger button's text, which the catalog has none of
// yet.
var closeSession = map[string]string{
	"zh-Hans": "关闭会话",
	"en":      "Close session",
	"en-XA":   "[Çļöšé šéššîöñ one two]",
}

// buttonSheet draws every kind of button on the surfaces buttons sit on:
// Stage (settings), Overlay (cards, dialogs) and Base (the left column).
func buttonSheet(c *ui.Context, tok *theme.Tokens) {
	tx := locales.In(c.Locale())
	surfaces := []ui.Color{tok.Color.Stage, tok.Color.Overlay, tok.Color.Base}
	ui.Column(c).Fill().Background(tok.Color.Base).Padding(16).Gap(12).Children(func() {
		for _, bg := range surfaces {
			ui.Column(c).Background(bg).Radius(tok.Radius.Lg).Padding(14).Gap(10).Children(func() {
				ui.Row(c).Gap(8).AlignItems(ui.Center).Children(func() {
					widget.Button(c, widget.Primary, tx.ConnReconnect())
					widget.Button(c, widget.Secondary, tx.ConnRetryNow(), widget.Icon(icons.RotateCw))
					widget.Button(c, widget.Ghost, tx.ConnDetails())
					widget.Button(c, widget.Danger, closeSession[c.Locale()], widget.Icon(icons.Trash2))
				})
				ui.Row(c).Gap(8).AlignItems(ui.Center).Children(func() {
					widget.Button(c, widget.Primary, tx.ConnReconnect(), widget.Disabled(true))
					widget.Button(c, widget.Secondary, tx.ConnRetryNow(), widget.Disabled(true))
					widget.IconButton(c, icons.Copy, tx.ConnDetails())
					widget.IconButton(c, icons.Settings, tx.ConnDetails())
					widget.IconButton(c, icons.X, tx.ConnDetails(), widget.Disabled(true))
					widget.Button(c, widget.Ghost, tx.ConnRetryNow(), widget.Compact())
					widget.IconButton(c, icons.PanelLeft, tx.ConnDetails(), widget.Compact())
				})
			})
		}
	})
}

// The sheet in every mode and locale. With PHROURA_SHOTS set it saves
// buttons-<env>.png.
func TestButtonSheet(t *testing.T) {
	for _, env := range uitest.Envs {
		t.Run(env.String(), func(t *testing.T) {
			tt := uitest.New(t, env, 640, 380, buttonSheet)
			if want := locales.In(env.Locale).ConnReconnect(); !tt.HasText(want) {
				t.Errorf("no %q in %v", want, tt.Texts())
			}
			uitest.Save(t, tt, "buttons-"+env.String())
		})
	}
}

// probe is one button of a kind on Stage, labeled so that a test finds
// its box, clicked counted.
type probe struct {
	kind     widget.ButtonKind
	disabled bool // the button's own option
	inert    bool // its parent disabled instead, as a card arming
	clicks   int
}

func (p *probe) view(c *ui.Context, tok *theme.Tokens) {
	ui.Column(c).Fill().Background(tok.Color.Stage).Padding(24).Children(func() {
		ui.Row(c).Disabled(p.inert).Children(func() {
			b := widget.Button(c, p.kind, "Button", widget.Disabled(p.disabled)).Label("probe")
			if b.Clicked() {
				p.clicks++
			}
		})
	})
}

// pixel is the color inside the probe's left padding, clear of its text,
// corners and outline.
func pixel(t *testing.T, tt *ui.Tester) color.RGBA {
	t.Helper()
	r, ok := tt.Find("probe")
	if !ok {
		t.Fatal("probe not shown")
	}
	return tt.Image().RGBAAt(int(r.X+5), int(r.Y+r.H/2))
}

// near reports whether a is b to within the renderer's rounding.
func near(a color.RGBA, b ui.Color) bool {
	d := func(x, y uint8) int {
		if x > y {
			return int(x - y)
		}
		return int(y - x)
	}
	return d(a.R, b.R)+d(a.G, b.G)+d(a.B, b.B) <= 6
}

// §9.1: each kind's fill at rest, hovered and pressed, and disabled at
// Opacity.Disabled, as mygo draws it, whether by its option or by a
// disabled parent: not dimmed twice.
func TestButtonStates(t *testing.T) {
	for _, dark := range []bool{true, false} {
		tok := theme.Resolve(dark, ui.Preferences{TextScale: 1}, theme.Settings{Motion: theme.MotionReduced})
		env := uitest.Env{Dark: dark, Locale: "en"}
		stage := tok.Color.Stage
		for _, tc := range []struct {
			name string
			kind widget.ButtonKind
			st   theme.ButtonStyle
		}{
			{"primary", widget.Primary, tok.Button.Primary},
			{"secondary", widget.Secondary, tok.Button.Secondary},
			{"ghost", widget.Ghost, tok.Button.Ghost},
			{"danger", widget.Danger, tok.Button.Danger},
			{"danger solid", widget.DangerSolid, tok.Button.DangerSolid},
		} {
			t.Run(env.String()+"/"+tc.name, func(t *testing.T) {
				p := &probe{kind: tc.kind}
				tt := uitest.New(t, env, 320, 120, p.view)
				if got, want := pixel(t, tt), colorx.Over(tc.st.Background, stage); !near(got, want) {
					t.Errorf("at rest: %v, want %v", got, want)
				}
				r, _ := tt.Find("probe")
				x, y := r.X+r.W/2, r.Y+r.H/2
				tt.Move(x, y)
				if got, want := pixel(t, tt), colorx.Over(tc.st.Hover, stage); !near(got, want) {
					t.Errorf("hovered: %v, want %v", got, want)
				}
				tt.Press(x, y)
				if got, want := pixel(t, tt), colorx.Over(tc.st.Pressed, stage); !near(got, want) {
					t.Errorf("pressed: %v, want %v", got, want)
				}
				tt.Release(x, y)
				if p.clicks != 1 {
					t.Errorf("clicks = %d, want 1", p.clicks)
				}

				for _, way := range []string{"option", "parent"} {
					p.disabled, p.inert = way == "option", way == "parent"
					tt.Move(0, 0)
					tt.Frame()
					rest := colorx.Over(tc.st.Background, stage)
					want := colorx.Over(colorx.WithAlpha(rest, float64(tok.Opacity.Disabled)), stage)
					if tc.st.Background == ui.Transparent {
						want = stage
					}
					if got := pixel(t, tt); !near(got, want) {
						t.Errorf("disabled by %s: %v, want %v", way, got, want)
					}
					tt.ClickAt(x, y)
					if p.clicks != 1 {
						t.Errorf("disabled by %s: clicked", way)
					}
				}
			})
		}
	}
}

// An icon button is named by its label, which is its tooltip too.
func TestIconButtonLabel(t *testing.T) {
	clicks := 0
	tt := uitest.New(t, uitest.Env{Dark: true, Locale: "en"}, 200, 100, func(c *ui.Context, tok *theme.Tokens) {
		ui.Column(c).Fill().Background(tok.Color.Base).Padding(24).Children(func() {
			if widget.IconButton(c, icons.X, "Close").Clicked() {
				clicks++
			}
		})
	})
	r, ok := tt.Find("Close")
	if !ok {
		t.Fatal("icon button not found by its label")
	}
	tok := theme.Resolve(true, ui.Preferences{TextScale: 1}, theme.Settings{})
	if r.W != tok.Button.Height || r.H != tok.Button.Height {
		t.Errorf("size %v×%v, want %v square", r.W, r.H, tok.Button.Height)
	}
	tt.Click("Close")
	if clicks != 1 {
		t.Errorf("clicks = %d, want 1", clicks)
	}
}
