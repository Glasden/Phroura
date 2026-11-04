package view

import (
	"slices"
	"testing"
	"time"

	"phroura/internal/ui/locales"
)

func uploadFixture(session string) *UploadCard {
	return &UploadCard{Session: session, Queued: 1, Files: []PickedFile{
		{Name: "report.pdf", Size: 100, Done: 100},
		{Name: "scan\u202e.png", Size: 300, Done: 30},
	}}
}

func TestUploadCard(t *testing.T) {
	tx := locales.In("en")
	got := &[]Action{}
	tt, m, _ := run(t, func(now time.Time) *Model {
		m := mainModel(t, "en", now, false)
		m.Do = func(a Action) { *got = append(*got, a) }
		m.Upload = uploadFixture(m.Shown)
		return m
	})
	tt.Frame()
	for _, want := range []string{tx.UploadTitle(), "scan.png", tx.UploadFileOf(2, 2), tx.UploadQueued(1)} {
		if !tt.HasText(want) {
			t.Errorf("no %q in %v", want, tt.Texts())
		}
	}
	if err := tt.Click(tx.UploadCancel()); err != nil {
		t.Fatal(err)
	}
	tt.Frame()
	if !slices.Contains(*got, Action{Kind: DoUploadCancel}) {
		t.Fatalf("did %v", *got)
	}

	// One file, nothing behind it: no count to tell.
	m.Upload = &UploadCard{Session: m.Shown, Files: []PickedFile{{Name: "one.png", Size: 10}}}
	tt.Frame()
	tt.Frame()
	if !tt.HasText("one.png") || tt.HasText(tx.UploadFileOf(1, 1)) || tt.HasText(tx.UploadQueued(1)) {
		t.Fatalf("one file: %v", tt.Texts())
	}

	// Only for the session it goes to.
	m.Upload = &UploadCard{Session: "another", Files: []PickedFile{{Name: "one.png", Size: 10}}}
	tt.Frame()
	tt.Frame()
	if tt.HasText(tx.UploadTitle()) {
		t.Fatal("another session's upload shows")
	}
}

// It stacks over the floating card, which it does not rearm by coming: the
// click that was safe stays safe, and one as it comes does nothing new.
func TestUploadCardStacksOverTheFloatingCard(t *testing.T) {
	tx := locales.In("en")
	got := &[]Action{}
	tt, m, tok := run(t, func(now time.Time) *Model {
		m := mainModel(t, "en", now, true)
		m.Do = func(a Action) { *got = append(*got, a) }
		m.Panes.RightHidden = true
		return m
	})
	tt.Frame()
	tt.Advance(tok.Card.ArmDelay)
	tt.Frame()
	m.Upload = uploadFixture(m.Shown)
	tt.Frame()
	tt.Frame()
	card, ok := tt.Find(tx.CardAllow())
	up, upOK := tt.Find(tx.UploadTitle())
	if !ok || !upOK {
		t.Fatalf("no cards in %v", tt.Texts())
	}
	if up.Y >= card.Y {
		t.Fatalf("upload at %v, card's button at %v: want it above", up.Y, card.Y)
	}
	if err := tt.Click(tx.CardAllow()); err != nil {
		t.Fatal(err)
	}
	tt.Frame()
	if !slices.Contains(*got, Action{Kind: DoAllow, Request: m.Pending[0].ID}) {
		t.Fatalf("the armed button did %v: the upload rearmed it", *got)
	}
}

// Files dropped on the terminal go up to the server, and the layer goes.
func TestDropOnTheTerminal(t *testing.T) {
	tx := locales.In("en")
	got := &[]Action{}
	tt, m, _ := run(t, func(now time.Time) *Model {
		m := labelTerminal(mainModel(t, "en", now, false))
		m.Do = func(a Action) { *got = append(*got, a) }
		return m
	})
	tt.Frame()
	r, ok := tt.Find(termLabel)
	if !ok {
		t.Fatal("no terminal")
	}
	if !tt.DropFiles(r.X+r.W/2, r.Y+r.H/2, `C:\a b\one.png`, `C:\two.txt`) {
		t.Fatal("nothing took the files")
	}
	tt.Frame()
	tt.Frame()
	var dropped *Action
	for i := range *got {
		if (*got)[i].Kind == DoUploadFiles {
			dropped = &(*got)[i]
		}
	}
	if dropped == nil || dropped.Session != m.Shown || dropped.Files == nil ||
		!slices.Equal(*dropped.Files, []string{`C:\a b\one.png`, `C:\two.txt`}) {
		t.Fatalf("did %+v", *got)
	}
	if m.dropping || tt.HasText(tx.UploadDrop()) {
		t.Fatal("the layer stayed after the drop")
	}
}
