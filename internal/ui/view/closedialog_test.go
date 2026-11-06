package view

import (
	"slices"
	"testing"
	"time"

	"github.com/egoist/mygo/ui"

	"phroura/internal/ui/locales"
)

// TestCloseDialog checks what each way out of the close dialog does (§9.19):
// its two buttons send their action, and only with "don't ask again" do they
// change the setting.
func TestCloseDialog(t *testing.T) {
	tx := locales.In("en")
	for _, tc := range []struct {
		name     string
		button   string
		remember bool
		want     ActionKind
		setting  int
	}{
		{"close", tx.CloseWindowQuit(), false, DoCloseWindow, CloseAsk},
		{"tray", tx.CloseWindowTray(), false, DoHideToTray, CloseAsk},
		{"close from now on", tx.CloseWindowQuit(), true, DoCloseWindow, CloseQuit},
		{"tray from now on", tx.CloseWindowTray(), true, DoHideToTray, CloseToTray},
	} {
		t.Run(tc.name, func(t *testing.T) {
			var got []Action
			tt, m := formsModel(t, &got)
			m.Closing = true
			tt.Frame()
			tt.Frame()
			if !tt.Focused(tx.CloseWindowTray()) {
				t.Error("the dialog opened with the focus off its main action")
			}
			if tc.remember {
				if err := tt.Click(tx.CloseWindowRemember()); err != nil {
					t.Fatal(err)
				}
				tt.Frame()
				if len(got) != 0 || m.Settings.CloseAction != CloseAsk {
					t.Fatalf("ticking the box alone: actions %v, setting %d", got, m.Settings.CloseAction)
				}
			}
			if err := tt.Click(tc.button); err != nil {
				t.Fatal(err)
			}
			tt.Frame()
			if !slices.Equal(got, []Action{{Kind: tc.want}}) || m.Closing || m.Settings.CloseAction != tc.setting {
				t.Errorf("actions %v, closing %v, setting %d", got, m.Closing, m.Settings.CloseAction)
			}
		})
	}
}

// Leaving the dialog without choosing changes nothing, and the box does not
// stay ticked for the next time it asks.
func TestCloseDialogCancel(t *testing.T) {
	tx := locales.In("en")
	for _, tc := range []struct {
		name  string
		leave func(*ui.Tester) error
	}{
		{"Cancel", func(tt *ui.Tester) error { return tt.Click(tx.DialogCancel()) }},
		{"Escape", func(tt *ui.Tester) error { tt.Key(0, ui.KeyEscape); return nil }},
	} {
		t.Run(tc.name, func(t *testing.T) {
			var got []Action
			tt, m := formsModel(t, &got)
			m.Closing = true
			tt.Frame()
			tt.Frame()
			if err := tt.Click(tx.CloseWindowRemember()); err != nil {
				t.Fatal(err)
			}
			tt.Frame()
			if err := tc.leave(tt); err != nil {
				t.Fatal(err)
			}
			tt.Frame()
			if len(got) != 0 || m.Closing || m.Settings.CloseAction != CloseAsk {
				t.Fatalf("actions %v, closing %v, setting %d", got, m.Closing, m.Settings.CloseAction)
			}
			m.Closing = true
			tt.Frame()
			tt.Frame()
			if err := tt.Click(tx.CloseWindowTray()); err != nil {
				t.Fatal(err)
			}
			tt.Frame()
			if m.Settings.CloseAction != CloseAsk {
				t.Errorf("the box stayed ticked: setting %d", m.Settings.CloseAction)
			}
		})
	}
}

// The setting has the same three choices the dialog leads to.
func TestCloseActionSetting(t *testing.T) {
	tx := locales.In("en")
	tt, m, _ := run(t, func(now time.Time) *Model { return settingsGroupModel(t, "en", now, setGeneral) })
	tt.Frame()
	for _, tc := range []struct {
		label string
		want  int
	}{
		{tx.CloseWindowTray(), CloseToTray},
		{tx.CloseWindowQuit(), CloseQuit},
		{tx.SettingsCloseAsk(), CloseAsk},
	} {
		if err := tt.Click(tc.label); err != nil {
			t.Fatal(err)
		}
		tt.Frame()
		if m.Settings.CloseAction != tc.want {
			t.Errorf("%s: setting %d, want %d", tc.label, m.Settings.CloseAction, tc.want)
		}
	}
}
