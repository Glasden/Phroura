package widget

import (
	"strings"
	"testing"

	"github.com/egoist/mygo/ui"

	"phroura/internal/ui/locales"
	"phroura/internal/ui/theme"
)

// ADR-0017: the words say only what the hooks tell apart, and the accent is for
// what needs the user alone (DESIGN §5).
func TestSessionCardWord(t *testing.T) {
	tok := theme.Resolve(true, ui.Preferences{}, theme.Settings{})
	tx := locales.In("en")
	accent := tok.Color.AccentInk
	for _, tc := range []struct {
		name   string
		s      Session
		o      SessionCardOptions
		word   string
		accent bool
	}{
		{"running", Session{State: SessionRunning}, SessionCardOptions{}, tx.SessionWordRunning(), false},
		{"pending", Session{State: SessionPending}, SessionCardOptions{}, tx.SessionWordNeedsYou(), true},
		{"waiting", Session{State: SessionWaiting}, SessionCardOptions{}, tx.SessionWordNeedsYou(), true},
		{"turn ended, unseen", Session{State: SessionIdle, Updated: true}, SessionCardOptions{}, tx.SessionWordReplied(), false},
		{"idle", Session{State: SessionIdle}, SessionCardOptions{}, tx.SessionWordIdle(), false},
		{"content unread is no reply", Session{State: SessionIdle, Unread: 2}, SessionCardOptions{}, tx.SessionWordIdle(), false},
		{"error", Session{State: SessionError}, SessionCardOptions{}, tx.SessionWordError(), false},
		{"ended", Session{State: SessionWaiting}, SessionCardOptions{Ended: true}, tx.SessionWordEnded(), false},
		{"no slot", Session{State: SessionWaiting}, SessionCardOptions{NoSlot: true}, tx.SessionWordNoSlot(), false},
		{"resumable", Session{State: SessionResumable}, SessionCardOptions{}, tx.SessionWordEnded(), false},
		{"shell", Session{State: SessionShell, Status: "npm run dev"}, SessionCardOptions{}, "npm run dev", false},
		{"shell, no command yet", Session{State: SessionShell}, SessionCardOptions{}, tx.SessionWordShell(), false},
		{"a command made safe", Session{State: SessionShell, Status: "a\u202eb\x00"}, SessionCardOptions{}, "ab", false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			word, tone := sessionCardWord(tok, tx, tc.s, tc.o)
			if word != tc.word {
				t.Errorf("word %q, want %q", word, tc.word)
			}
			if (tone == accent) != tc.accent {
				t.Errorf("tone %v, accent is %v", tone, accent)
			}
		})
	}
}

func TestSessionCardDetail(t *testing.T) {
	tx := locales.In("en")
	for _, tc := range []struct {
		name string
		s    Session
		o    SessionCardOptions
		want string
	}{
		{"the agent's words quoted", Session{State: SessionWaiting, Status: "Allow?"}, SessionCardOptions{}, tx.SessionQuote("Allow?")},
		{"Phroura's own are not", Session{State: SessionPending, Status: "Waiting for approval"}, SessionCardOptions{}, "Waiting for approval"},
		{"the agent", Session{State: SessionIdle, Status: "Codex"}, SessionCardOptions{}, "Codex"},
		{"a note first", Session{State: SessionWaiting, Status: "x", Note: SessionNoteNoSignal}, SessionCardOptions{}, tx.SessionNoSignal()},
		{"a shell's word said it", Session{State: SessionShell, Status: "vim"}, SessionCardOptions{}, ""},
		{"nothing when gone", Session{State: SessionWaiting, Status: "x"}, SessionCardOptions{Ended: true}, ""},
		{"nothing to say", Session{State: SessionRunning}, SessionCardOptions{}, ""},
		{"made safe", Session{State: SessionError, Status: "exit\u202e\n1"}, SessionCardOptions{}, "exit 1"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			if got := sessionCardDetail(tx, tc.s, tc.o); got != tc.want {
				t.Errorf("%q, want %q", got, tc.want)
			}
			if strings.ContainsRune(sessionCardDetail(tx, tc.s, tc.o), '\u202e') {
				t.Error("a control character on the card")
			}
		})
	}
}
