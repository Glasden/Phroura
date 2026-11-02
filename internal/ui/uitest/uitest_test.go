package uitest_test

import (
	"strings"
	"testing"

	"github.com/egoist/mygo/ui"

	"phroura/internal/ui/locales"
	"phroura/internal/ui/theme"
	"phroura/internal/ui/uitest"
	"phroura/internal/ui/widget"
)

// The harness draws in every mode and locale with the embedded fonts: a
// catalog message in the locale, mixed scripts, and a toast through the
// Frame's toast layer. With PHROURA_SHOTS set it saves uitest-<env>.png.
func TestEnvs(t *testing.T) {
	for _, env := range uitest.Envs {
		t.Run(env.String(), func(t *testing.T) {
			toasted := false
			tt := uitest.New(t, env, 520, 240, func(c *ui.Context, tok *theme.Tokens) {
				tx := locales.In(c.Locale())
				if !toasted {
					toasted = true
					c.AddToast(ui.Toast{ID: "t", Title: tx.ConnConnecting("dev-hk"), Type: widget.ToastSuccess, Timeout: -1})
				}
				ui.Column(c).Fill().Background(tok.Color.Base).Padding(16).Gap(8).Children(func() {
					ui.Text(c, tx.ConnConnecting("dev-hk")).FontSize(tok.Type.Title.Size).
						FontWeight(tok.Type.Title.Weight).TextColor(tok.Color.Text)
					ui.Text(c, "atlas · 终端 · 0123456789").FontSize(tok.Type.Body.Size).TextColor(tok.Color.TextSecondary)
				})
			})
			want := locales.In(env.Locale).ConnConnecting("dev-hk")
			if !tt.HasText(want) {
				t.Errorf("no %q in %v", want, tt.Texts())
			}
			if env.Locale == "en-XA" && !strings.Contains(want, "[") {
				t.Errorf("en-XA message %q is not pseudo-localized", want)
			}
			uitest.Save(t, tt, "uitest-"+env.String())
		})
	}
}
