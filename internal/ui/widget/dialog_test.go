package widget_test

import (
	"testing"

	"github.com/egoist/mygo/ui"

	"phroura/internal/ui/icons"
	"phroura/internal/ui/theme"
	"phroura/internal/ui/uitest"
	"phroura/internal/ui/widget"
)

// dialogs opens a confirmation from a button and from a menu's item.
type dialogs struct {
	open, menu bool
	danger     bool
	confirmed  int
}

func (d *dialogs) view(c *ui.Context, tok *theme.Tokens) {
	ui.Column(c).Fill().Background(tok.Color.Base).Padding(16).Gap(12).Children(func() {
		ui.Row(c).Gap(8).Children(func() {
			if widget.Button(c, widget.Secondary, "Close atlas-1…").Clicked() {
				d.open = true
			}
			more := widget.IconButton(c, icons.Ellipsis, "More")
			if more.Clicked() {
				d.menu = !d.menu
			}
			if widget.Menu(c, more, &d.menu, []widget.MenuItem{{Icon: icons.Trash2, Label: "Close session", Danger: true}}) == 0 {
				d.open = true
			}
		})
		action := "Close session"
		if !d.danger {
			action = "Reconnect"
		}
		if widget.ConfirmDialog(c, &d.open, widget.Confirm{
			Title:  "Close atlas-1?",
			Body:   "This ends the programs running in it, the agent included.",
			Action: action,
			Danger: d.danger,
		}) {
			d.confirmed++
		}
	})
}

// §8 rule 6: a dialog the user opened takes the focus, on Cancel for an
// action that destroys, so that Enter cancels; it gives the focus back as
// it closes.
func TestConfirmDialogDanger(t *testing.T) {
	d := &dialogs{danger: true}
	tt := uitest.New(t, uitest.Env{Dark: true, Locale: "en"}, 640, 400, d.view)
	tt.Click("Close atlas-1…")
	if !tt.HasText("Close atlas-1?") {
		t.Fatal("dialog not shown")
	}
	if !tt.Focused("Cancel") {
		t.Error("Cancel does not have the focus")
	}
	tt.Key(0, ui.KeyEnter)
	if tt.HasText("Close atlas-1?") || d.confirmed != 0 {
		t.Fatalf("Enter: shown %v, confirmed %d; want Cancel pressed", tt.HasText("Close atlas-1?"), d.confirmed)
	}
	if !tt.Focused("Close atlas-1…") {
		t.Error("focus not back on the button that opened it")
	}

	tt.Click("Close atlas-1…")
	tt.Click("Close session")
	if tt.HasText("Close atlas-1?") || d.confirmed != 1 {
		t.Fatalf("action: shown %v, confirmed %d", tt.HasText("Close atlas-1?"), d.confirmed)
	}

	tt.Click("Close atlas-1…")
	tt.Key(0, ui.KeyEscape)
	if tt.HasText("Close atlas-1?") || d.confirmed != 1 {
		t.Errorf("Escape: shown %v, confirmed %d", tt.HasText("Close atlas-1?"), d.confirmed)
	}
}

// Not destroying, the action has the focus: Enter confirms.
func TestConfirmDialogAction(t *testing.T) {
	d := &dialogs{}
	tt := uitest.New(t, uitest.Env{Dark: true, Locale: "en"}, 640, 400, d.view)
	tt.Click("Close atlas-1…")
	if !tt.Focused("Reconnect") {
		t.Error("the action does not have the focus")
	}
	tt.Key(0, ui.KeyEnter)
	if d.confirmed != 1 {
		t.Errorf("Enter confirmed %d times, want 1", d.confirmed)
	}
}

// Opened from a menu's item, gone once the dialog shows, it takes the
// focus all the same, every time it opens.
func TestDialogFromMenu(t *testing.T) {
	d := &dialogs{} // the focus on the action, not where mygo puts it, the first button
	tt := uitest.New(t, uitest.Env{Dark: false, Locale: "en"}, 640, 400, d.view)
	for i := range 2 {
		tt.Click("More")
		tt.Click("Close session")
		if !tt.HasText("Close atlas-1?") {
			t.Fatalf("open %d: dialog not shown", i)
		}
		if !tt.Focused("Reconnect") {
			t.Errorf("open %d: the action does not have the focus", i)
		}
		tt.Key(0, ui.KeyEscape)
	}
}

// The dialog, in every mode and locale. With PHROURA_SHOTS set it saves
// dialog-<env>.png.
func TestDialogShots(t *testing.T) {
	for _, env := range uitest.Envs {
		t.Run(env.String(), func(t *testing.T) {
			d := &dialogs{danger: true}
			tt := uitest.New(t, env, 640, 400, d.view)
			tt.Click("Close atlas-1…")
			uitest.Save(t, tt, "dialog-"+env.String())
		})
	}
}

// toasts adds, in its first frame, a toast with an action and a security
// warning, which stays until closed.
type toasts struct {
	added          bool
	undone, closed int
	securityClosed int
}

func (s *toasts) view(c *ui.Context, tok *theme.Tokens) {
	ui.Column(c).Fill().Background(tok.Color.Base).Children(func() {
		if s.added {
			return
		}
		s.added = true
		c.AddToast(ui.Toast{ID: "security", Title: "Secret folder check failed",
			Description: "/dev/shm/phroura is writable by other users.", Type: widget.ToastSecurity, Timeout: -1,
			OnClose: func() { s.securityClosed++ }})
		c.AddToast(ui.Toast{ID: "closed", Title: "Session closed", Description: "atlas-1 ended.",
			Type: widget.ToastSuccess, Timeout: -1, Action: "Undo",
			OnAction: func() { s.undone++ }, OnClose: func() { s.closed++ }})
	})
}

// §9.6: a toast's action runs and closes it; its × closes it.
func TestToastButtons(t *testing.T) {
	s := &toasts{}
	tt := uitest.New(t, uitest.Env{Dark: true, Locale: "en"}, 640, 400, s.view)
	tt.Frame()
	if err := tt.Click("Undo"); err != nil {
		t.Fatal(err)
	}
	tt.Frame()
	if s.undone != 1 || s.closed != 1 || tt.HasText("Session closed") {
		t.Fatalf("action: undone %d, closed %d, shown %v", s.undone, s.closed, tt.HasText("Session closed"))
	}
	if err := tt.Click("Close notification"); err != nil {
		t.Fatal(err)
	}
	tt.Frame()
	if s.securityClosed != 1 || tt.HasText("Secret folder check failed") {
		t.Errorf("×: closed %d, shown %v", s.securityClosed, tt.HasText("Secret folder check failed"))
	}
}

// The toasts, in every mode and locale. With PHROURA_SHOTS set it saves
// toasts-<env>.png.
func TestToastShots(t *testing.T) {
	for _, env := range uitest.Envs {
		t.Run(env.String(), func(t *testing.T) {
			s := &toasts{}
			tt := uitest.New(t, env, 640, 400, s.view)
			tt.Frame()
			uitest.Save(t, tt, "toasts-"+env.String())
		})
	}
}
