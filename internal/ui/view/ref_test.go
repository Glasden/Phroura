package view

import (
	"testing"
	"time"

	"github.com/egoist/mygo/ui"

	"glaterm/internal/ui/locales"
	"glaterm/internal/ui/theme"
	"glaterm/internal/ui/uitest"
)

// The reference screens (docs/DESIGN.md §12 level 2, §13): the main window
// in each of the drawer's states, the settings page, the request cards and
// the empty window, in both modes and every language. With GLATERM_SHOTS
// set they are written there; docs/screens holds them as the baseline.

// screen is a reference screen: its model, built on the first frame, when
// the tester's clock is known.
type screen struct {
	name  string
	w, h  int
	model func(t testing.TB, l lang, now time.Time) *Model
	// draw replaces the window, for a sheet of components.
	draw func(c *ui.Context, tok *theme.Tokens, m *Model)
	// want is text the screen must show, in the screen's language.
	want func(tx locales.Messages) []string
}

var screens = []screen{
	{name: "main-peek", w: 1440, h: 900,
		model: func(t testing.TB, l lang, now time.Time) *Model { return mainModel(t, l, now, true) },
		want: func(tx locales.Messages) []string {
			return []string{tx.CardConfirmTitle(), tx.CardAllow(), tx.CardLater()}
		}},
	{name: "main-bar", w: 1440, h: 900,
		model: func(t testing.TB, l lang, now time.Time) *Model {
			m := mainModel(t, l, now, false)
			m.Right.Chosen = 1
			return m
		},
		want: func(tx locales.Messages) []string {
			return []string{tx.DiffBase("main"), tx.DiffStaged(), tx.ActivityAllowed(tx.ConfirmTunnel())}
		}},
	{name: "main-expanded", w: 1440, h: 900,
		model: func(t testing.TB, l lang, now time.Time) *Model {
			m := mainModel(t, l, now, true)
			m.Drawer.Expanded = true
			return m
		},
		want: func(tx locales.Messages) []string {
			return []string{tx.DrawerTitle(), tx.ActivityShow(), tx.CardAllow()}
		}},
	{name: "main-full", w: 1440, h: 900,
		model: func(t testing.TB, l lang, now time.Time) *Model {
			m := mainModel(t, l, now, true)
			m.Right.Chosen = -1
			return m
		},
		want: func(tx locales.Messages) []string {
			return []string{tx.DrawerTitle(), tx.ActivityShow(), tx.CardAllow()}
		}},
	{name: "main-docked", w: 1440, h: 900,
		model: func(t testing.TB, l lang, now time.Time) *Model {
			m := mainModel(t, l, now, true)
			m.Panes.RightHidden = true
			return m
		},
		want: func(tx locales.Messages) []string { return []string{tx.CardConfirmTitle(), tx.CardAllow()} }},
	{name: "main-empty", w: 1440, h: 900,
		model: func(t testing.TB, l lang, now time.Time) *Model {
			m := mainModel(t, l, now, false)
			m.Mounted, m.Shown, m.Branch, m.Right.Tabs, m.Activity, m.Ports = nil, "", "", nil, nil, nil
			for i := range m.Groups {
				for j := range m.Groups[i].Sessions {
					m.Groups[i].Sessions[j].Unread = 0
				}
			}
			return m
		},
		want: func(tx locales.Messages) []string {
			return []string{tx.EmptyNoTabTitle(), tx.EmptyNoTabDesc(), tx.EmptyRightTitle()}
		}},
	{name: "settings-appearance", w: 1440, h: 900,
		model: settingsModel,
		want: func(tx locales.Messages) []string {
			return []string{tx.SettingsAppearance(), tx.SettingsColorMode(), tx.SettingsMonoFont(),
				tx.SettingsReset(), tx.SettingsUISampleButton(), tx.SettingsAllFonts()}
		}},
	{name: "cards", w: 1176, h: 1280,
		model: func(t testing.TB, l lang, now time.Time) *Model {
			m := mainModel(t, l, now, false)
			m.Pending = cardRequests(l, now)
			return m
		},
		draw: cardSheet,
		want: func(tx locales.Messages) []string {
			return []string{tx.ConfirmTunnel(), tx.ConfirmDownloadOpen(), tx.CardSecretHead(), tx.CardPickTitle(), tx.CardExpired(),
				tx.CardOwner(), tx.SecretRetry(), tx.CardEveryTime()}
		}},
}

// cardSheet lays the model's requests out in three columns, on the
// drawer's background, as the stream shows them.
func cardSheet(c *ui.Context, t *theme.Tokens, m *Model) {
	ui.Row(c).Fill().Background(t.Drawer.Background).Padding(24).Gap(16).AlignItems(ui.Start).Children(func() {
		for col := range 3 {
			ui.Column(c.Key(col)).Width(t.Card.Width).Shrink(0).Gap(16).Children(func() {
				for i := col; i < len(m.Pending); i += 3 {
					requestCard(c, t, m, &m.Pending[i], cardStream)
				}
			})
		}
	})
}

func TestReferenceScreens(t *testing.T) {
	for _, sc := range screens {
		for _, env := range uitest.Envs {
			t.Run(sc.name+"/"+env.String(), func(t *testing.T) {
				var m *Model
				tt := uitest.New(t, env, sc.w, sc.h, func(c *ui.Context, tok *theme.Tokens) {
					if m == nil {
						m = sc.model(t, lang(env.Locale), c.Now())
					}
					if sc.draw != nil {
						sc.draw(c, tok, m)
						return
					}
					Window(c, m)
				})
				tt.Frame()
				for _, s := range sc.want(locales.In(env.Locale)) {
					if !tt.HasText(s) {
						t.Errorf("no %q in %q", s, tt.Texts())
					}
				}
				uitest.Save(t, tt, sc.name+"-"+env.String())
			})
		}
	}
}
