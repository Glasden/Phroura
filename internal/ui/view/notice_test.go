package view

import (
	"strings"
	"testing"

	"github.com/egoist/mygo/ui"
	"phroura/internal/ui/locales"
	"phroura/internal/ui/theme"
	"phroura/internal/ui/uitest"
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
		for n := NoticeNewCommand; n <= NoticeTunnelFailed; n++ {
			if noticeText(tx, Notice{Text: n, Arg: "report.pdf"}) == "" {
				t.Errorf("%s: notice %d has no text", env, n)
			}
		}
		for n := NoticeWorktreeCreated; n <= NoticeWorktreeRemovedBranchKept; n++ {
			if noticeText(tx, Notice{Text: n, Arg: "feat-auth"}) == "" {
				t.Errorf("%s: notice %d has no text", env, n)
			}
		}
	}
}

// A download's notices share one toast: "saved" takes the place of
// "downloading" and its button asks to show the copy in its folder. The
// file's name is shown on one line, its controls stripped (§3.2 rule 7).
func TestDownloadNotices(t *testing.T) {
	env := uitest.Envs[0]
	tx := locales.In(env.Locale)
	var got []Action
	m := Model{Host: Host{State: ConnIdle}, Start: true, Do: func(a Action) { got = append(got, a) }}
	m.Notices = []Notice{{Text: NoticeDownloading, Arg: "re\u202eport\n.pdf", Key: "d1"}}
	tt := uitest.New(t, env, 1100, 700, func(c *ui.Context, _ *theme.Tokens) { Window(c, &m) })
	if !tt.HasText(tx.NoticeDownloading("report .pdf")) {
		t.Fatalf("downloading: %q", tt.Texts())
	}
	local := `C:\Users\me\Downloads\report.pdf`
	m.Notices = []Notice{{Text: NoticeDownloaded, Arg: local, Key: "d1"}}
	tt.Frame()
	tt.Frame()
	if tt.HasText(tx.NoticeDownloading("report .pdf")) || !tt.HasText(tx.NoticeDownloaded(local)) {
		t.Fatalf("saved: %q", tt.Texts())
	}
	tt.Click(tx.NoticeShowInFolder())
	tt.Frame()
	if len(got) != 1 || got[0].Kind != DoRevealDownload || got[0].Path != local {
		t.Fatalf("actions: %+v", got)
	}
}
