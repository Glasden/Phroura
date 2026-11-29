package view

import (
	"slices"
	"strings"
	"testing"
	"time"

	"phroura/internal/ui/locales"
	"phroura/internal/ui/theme"
)

// secretCardModel is the main window with a private input card of the
// shown session, peeking, armed.
func secretCardModel(t testing.TB, now time.Time, s *Secret) *Model {
	m := mainModel(t, "en", now, false)
	m.Right.Chosen = -1
	m.Pending = []Request{{ID: "s", Kind: ReqSecret, Session: "ph-atlas-1", Agent: "Claude Code",
		Arrived: now.Add(-time.Minute), Expires: now.Add(time.Minute), Secret: s}}
	return m
}

// TestSecretRescope offers to keep the value saved in the scope switched
// to, with its date, and no value saved only in the other scope.
func TestSecretRescope(t *testing.T) {
	tx := locales.In("en")
	tt, m, tok := run(t, func(now time.Time) *Model {
		return secretCardModel(t, now, &Secret{Why: "db",
			Names: []SecretName{{Name: "DB_URL", Saved: at(9, 0), SavedScope: "ph-atlas-1"}, {Name: "DB_USER"}},
			Saved: []SavedSecret{
				{Scope: "ph-atlas-1", Name: "DB_URL", Created: at(9, 0)},
				{Scope: "global", Name: "DB_USER", Created: at(8, 0)},
			}})
	})
	tt.Advance(tok.Card.ArmDelay)
	tt.Frame()
	s := m.Pending[0].Secret
	if err := tt.Click(tx.SecretScopeGlobal()); err != nil {
		t.Fatal(err)
	}
	tt.Frame()
	if !s.Global || !s.Names[0].Saved.IsZero() || s.Names[1].SavedScope != "global" || !s.Names[1].Saved.Equal(at(8, 0)) {
		t.Fatalf("global: %+v", s.Names)
	}
	if !tt.HasText(tx.SecretKeep()) {
		t.Errorf("the global value is not offered: %v", tt.Texts())
	}
	// "This session" also names the activity's filter: the card's segment
	// is the one left of Global.
	g, ok := tt.Find(tx.SecretScopeGlobal())
	if !ok {
		t.Fatal("no scope control")
	}
	tt.ClickAt(g.X-theme.Space(8), g.Y+g.H/2)
	tt.Frame()
	if s.Global || s.Names[0].SavedScope != "ph-atlas-1" || !s.Names[1].Saved.IsZero() {
		t.Fatalf("session: %+v", s.Names)
	}
}

// TestSecretMultiline fills a value of several lines from the clipboard
// without showing it, says how many lines it holds, and shows it only
// with the eye.
func TestSecretMultiline(t *testing.T) {
	tx := locales.In("en")
	const key = "-----BEGIN KEY-----\nc2VudGluZWw=\n-----END KEY-----\n"
	tt, m, tok := run(t, func(now time.Time) *Model {
		return secretCardModel(t, now, &Secret{Why: "deploy key", Multiline: true, Names: []SecretName{{Name: "DEPLOY_KEY"}}})
	})
	tt.Advance(tok.Card.ArmDelay)
	tt.Frame()
	if !tt.HasText(tx.SecretLinesEmpty()) {
		t.Fatalf("no empty masked field: %v", tt.Texts())
	}
	// Windows' clipboard has CRLF line breaks: the value keeps LF, as the
	// editor's.
	tt.SetClipboard(strings.ReplaceAll(key, "\n", "\r\n"))
	if err := tt.Click(tx.SecretPaste()); err != nil {
		t.Fatal(err)
	}
	tt.Frame()
	if got := m.Pending[0].Secret.Names[0].Value; got != key || !tt.HasText(tx.SecretLines(3)) {
		t.Fatalf("value %q, texts %v", got, tt.Texts())
	}
	for _, s := range tt.Texts() {
		if strings.Contains(s, "c2VudGluZWw") {
			t.Fatalf("the value shows in %q", s)
		}
	}
	if err := tt.Click(tx.SecretReveal()); err != nil {
		t.Fatal(err)
	}
	tt.Frame()
	if tt.HasText(tx.SecretLines(3)) || !tt.HasText(tx.SecretHide()) {
		t.Errorf("the eye did not show the field: %v", tt.Texts())
	}
	// Typing keeps it open; it masks revealFor after the last change.
	tt.Advance(revealFor - time.Second)
	tt.Frame()
	tt.Type("x")
	tt.Frame()
	tt.Advance(revealFor - time.Second)
	tt.Frame()
	if tt.HasText(tx.SecretLines(3)) {
		t.Errorf("masked while typing: %v", tt.Texts())
	}
	tt.Advance(2 * time.Second)
	tt.Frame()
	// The x went on a line of its own after the last line break.
	if !tt.HasText(tx.SecretLines(4)) {
		t.Errorf("the value was not masked again: %v", tt.Texts())
	}
}

// TestSecretSaving: while saving, the button says so and cannot be
// pressed again; with no verified session, the session scope is locked.
func TestSecretSaving(t *testing.T) {
	tx := locales.In("en")
	var got []Action
	tt, _, tok := run(t, func(now time.Time) *Model {
		m := secretCardModel(t, now, &Secret{Why: "token", Saving: true, SessionUnavailable: true, Global: true,
			Names: []SecretName{{Name: "NPM_TOKEN", Value: "x"}}})
		m.Do = func(a Action) { got = append(got, a) }
		return m
	})
	tt.Advance(tok.Card.ArmDelay)
	tt.Frame()
	if !tt.HasText(tx.SecretSaving()) {
		t.Fatalf("not saving: %v", tt.Texts())
	}
	_ = tt.Click(tx.SecretSaving())
	tt.Frame()
	if slices.ContainsFunc(got, func(a Action) bool { return a.Kind == DoSaveSecret }) {
		t.Errorf("saved again while saving: %v", got)
	}
}

// TestSecretCardPeeksWhole checks that the drawer peeking with a private
// input's card, taller than a confirmation's, grows to show it whole in a
// window 900 high: its main button above the status bar, not cut off
// (§3.1).
func TestSecretCardPeeksWhole(t *testing.T) {
	tx := locales.In("en")
	for _, tc := range []struct{ id, button string }{
		{"secret", tx.SecretSave()}, {"secret-failed", tx.SecretRetry()}, {"secret-key", tx.SecretSave()}, {"secret-file", tx.SecretSave()},
	} {
		t.Run(tc.id, func(t *testing.T) {
			tt, m, tok := run(t, func(now time.Time) *Model {
				m := mainModel(t, "en", now, false)
				for _, r := range cardRequests("en", now) {
					if r.ID == tc.id {
						m.Pending = []Request{r}
					}
				}
				return m
			})
			tt.Frame()
			tt.Advance(time.Second)
			tt.Frame()
			if m.peeking() == nil || !tt.HasText(tx.CardLater()) {
				t.Fatal("the drawer does not peek")
			}
			r, ok := tt.Find(tc.button)
			if !ok {
				t.Fatalf("no %q: %v", tc.button, tt.Texts())
			}
			if bottom := r.Y + r.H; bottom > 900-tok.Layout.StatusBar {
				t.Fatalf("%q ends at %v, under the status bar at %v", tc.button, bottom, 900-tok.Layout.StatusBar)
			}
		})
	}
}

// peekScreens are the drawer peeking with cards taller than a
// confirmation's, which it grows to show whole (§3.1).
var peekScreens = []screen{
	{name: "peek-secret", w: 1440, h: 900,
		model: func(t testing.TB, l lang, now time.Time) *Model {
			m := mainModel(t, l, now, false)
			m.Pending = []Request{cardRequests(l, now)[slices.IndexFunc(cardRequests(l, now), func(r Request) bool { return r.ID == "secret" })]}
			return m
		},
		want: func(tx locales.Messages) []string {
			return []string{"ATLAS_STAGING_DB_USER", tx.SecretSave(), tx.CardLater()}
		}},
}

func TestPeekScreens(t *testing.T) { runScreens(t, peekScreens) }

// TestSecretFileCard: values written into a file show its path and state
// in place of the scope and expiry, offer to keep what the file has, warn
// of a commit, and turn saving off for a file that cannot be written
// (ADR-0132).
func TestSecretFileCard(t *testing.T) {
	tx := locales.In("en")
	var got []Action
	file := &SecretFile{Path: "~/atlas-web/.deploy/s3.env", Read: true, Exists: true, Git: SecretGitTracked}
	tt, m, tok := run(t, func(now time.Time) *Model {
		m := secretCardModel(t, now, &Secret{Why: "upload test", File: file,
			Names: []SecretName{{Name: "S3_USER", InFile: true}, {Name: "S3_SECRET_KEY"}}})
		m.Do = func(a Action) { got = append(got, a) }
		return m
	})
	tt.Advance(tok.Card.ArmDelay)
	tt.Frame()
	for _, want := range []string{tx.SecretFile(), file.Path, tx.SecretFileMerge(), tx.SecretFileTracked(), tx.SecretInFile(), tx.SecretKeep(), tx.SecretFileNote()} {
		if !tt.HasText(want) {
			t.Errorf("missing %q: %v", want, tt.Texts())
		}
	}
	for _, unwanted := range []string{tx.SecretScope(), tx.SecretExpiry(), tx.SecretNote()} {
		if tt.HasText(unwanted) {
			t.Errorf("shows %q", unwanted)
		}
	}
	if err := tt.Click(tx.SecretUpdate()); err != nil {
		t.Fatal(err)
	}
	tt.Frame()
	if !m.Pending[0].Secret.Names[0].Update {
		t.Fatal("update not chosen")
	}
	if err := tt.Click(tx.SecretSave()); err != nil {
		t.Fatal(err)
	}
	tt.Frame()
	if !slices.ContainsFunc(got, func(a Action) bool { return a.Kind == DoSaveSecret }) {
		t.Fatalf("not saved: %v", got)
	}
	got = nil
	file.Problem, file.Git = SecretFileNotRegular, SecretGitNone
	tt.Frame()
	if !tt.HasText(tx.SecretFileNotRegular()) || tt.HasText(tx.SecretFileTracked()) {
		t.Fatalf("problem: %v", tt.Texts())
	}
	_ = tt.Click(tx.SecretSave())
	tt.Frame()
	if slices.ContainsFunc(got, func(a Action) bool { return a.Kind == DoSaveSecret }) {
		t.Errorf("saved into a file that cannot be written: %v", got)
	}
	file.Problem, file.Read, file.Exists = SecretFileFine, true, false
	tt.Frame()
	if !tt.HasText(tx.SecretFileNew()) {
		t.Errorf("new file: %v", tt.Texts())
	}
	file.Read = false
	tt.Frame()
	if !tt.HasText(tx.SecretFileMode()) {
		t.Errorf("unread file: %v", tt.Texts())
	}
}
