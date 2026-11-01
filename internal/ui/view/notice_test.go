package view

import (
	"strings"
	"testing"

	"github.com/egoist/mygo/ui"
	"glaterm/internal/ui/locales"
	"glaterm/internal/ui/theme"
	"glaterm/internal/ui/uitest"
)

// The app's notices show as toasts in the window's language, once each,
// and the view clears the queue (§9.6).
func TestNotices(t *testing.T) {
	for _, env := range uitest.Envs {
		t.Run(env.String(), func(t *testing.T) {
			tx := locales.In(env.Locale)
			m := Model{Host: Host{State: ConnIdle}, Start: true, Notices: []Notice{
				{Level: NoticeError, Text: NoticeNewFailed},
				{Level: NoticeError, Text: NoticeNewFailed},
				{Level: NoticeError, Text: NoticeRenameName},
			}}
			tt := uitest.New(t, env, 1100, 700, func(c *ui.Context, _ *theme.Tokens) { Window(c, &m) })
			if len(m.Notices) != 0 {
				t.Fatal("notices were not consumed")
			}
			count := 0
			for _, text := range tt.Texts() {
				if text == tx.NoticeNewFailed() {
					count++
				}
			}
			if count != 1 || !tt.HasText(tx.NoticeRenameName()) {
				t.Fatalf("toasts: %v", tt.Texts())
			}
			if env.Locale == "en-XA" && !strings.HasPrefix(tx.NoticeNewFailed(), "[") {
				t.Fatalf("not pseudo-localized: %q", tx.NoticeNewFailed())
			}
			tt.Frame()
			if !tt.HasText(tx.NoticeNewFailed()) {
				t.Fatal("the toast went with the queue")
			}
			uitest.Save(t, tt, "notices-"+env.String())
		})
	}
}

// Every notice has its text in every language.
func TestNoticeTexts(t *testing.T) {
	for _, env := range uitest.Envs {
		tx := locales.In(env.Locale)
		for n := NoticeNewCommand; n <= NoticeRenameFailed; n++ {
			if noticeText(tx, n) == "" {
				t.Errorf("%s: notice %d has no text", env, n)
			}
		}
	}
}
