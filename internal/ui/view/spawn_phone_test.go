package view

import (
	"image/png"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/egoist/mygo/ui"

	"phroura/internal/ui/locales"
	"phroura/internal/ui/theme"
	"phroura/internal/ui/uitest"
)

func TestSpawnPhoneOutcomeScreens(t *testing.T) {
	for _, locale := range []string{"en", "zh-Hans"} {
		t.Run(locale, func(t *testing.T) {
			tx := locales.In(locale)
			subject := &Confirm{Method: ConfirmSpawn, Spawn: []SpawnRow{{Name: "auth", Kind: "codex", Preset: "impl"}}}
			action := confirmTitle(tx, subject)
			cases := []struct {
				outcome RequestOutcome
				title   string
			}{
				{OutcomePhoneAllowed, tx.ActivityPhoneAllowed(action)},
				{OutcomePhoneDenied, tx.ActivityPhoneDenied(action)},
				{OutcomePhoneHandled, tx.ActivityPhoneHandled(action)},
				{OutcomeSpawnClaimFailed, tx.ActivitySpawnClaimFailed(action)},
			}
			var m *Model
			tt := uitest.New(t, uitest.Env{Locale: locale, Dark: true}, 1440, 900, func(c *ui.Context, _ *theme.Tokens) {
				if m == nil {
					now := c.Now()
					m = mainModel(t, lang(locale), now, false)
					m.Drawer.Expanded = true
					m.Activity = nil
					for i, row := range cases {
						at := now.Add(-time.Duration(i) * time.Minute)
						m.Activity = append(m.Activity, Activity{Time: at, Decided: at, Session: m.Shown, Kind: ActDecided,
							Request: subject, Outcome: row.outcome, Allowed: row.outcome == OutcomePhoneAllowed})
					}
				}
				Window(c, m)
			})
			tt.Frame()
			for _, row := range cases {
				if !tt.HasText(row.title) {
					t.Errorf("missing %q in %v", row.title, tt.Texts())
				}
			}
			if dir := os.Getenv("PHROURA_SPAWN_PHONE_SHOTS"); dir != "" {
				f, err := os.Create(filepath.Join(dir, "spawn-phone-"+locale+".png"))
				if err != nil {
					t.Fatal(err)
				}
				defer f.Close()
				if err := png.Encode(f, tt.Image()); err != nil {
					t.Fatal(err)
				}
			}
		})
	}
}
