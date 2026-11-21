package view

import (
	"image/color"
	"testing"
	"time"

	"github.com/egoist/mygo/ui"

	"phroura/internal/ui/locales"
	"phroura/internal/ui/theme"
	"phroura/internal/ui/uitest"
)

// ink sums how far the pixels of r lie from bg in the tester's last frame:
// what of r stands out of the stream's background, card and text alike.
func ink(tt *ui.Tester, r ui.Rect, bg color.RGBA) int {
	img := tt.Image()
	d := func(x, y uint8) int {
		if x > y {
			return int(x - y)
		}
		return int(y - x)
	}
	sum := 0
	for y := int(r.Y); y < int(r.Y+r.H); y++ {
		for x := int(r.X); x < int(r.X+r.W); x++ {
			p := img.RGBAAt(x, y)
			sum += d(p.R, bg.R) + d(p.G, bg.G) + d(p.B, bg.B)
		}
	}
	return sum
}

// expire is what the app makes of the model's pending request r as it
// expires: an entry carrying the card, dimmed, without buttons (§9.3).
func expire(m *Model, r Request, now time.Time) {
	m.Pending = nil
	card := r
	card.Expired = true
	m.Activity = append(m.Activity, Activity{Time: now, Session: r.Session, Kind: ActDecided, Request: r.Confirm,
		Outcome: OutcomeExpired, Error: "expired", Decided: now, Card: &card})
}

// An expired card stays in the stream (§9.3): titled Expired, its subject
// and origin kept, its buttons gone, and dimmed. The card the user sees
// expire dims over Motion.Base where it stood, its element kept; a card
// built expired, as when the stream opens later, is dim at once.
func TestExpiredCardStaysInTheStream(t *testing.T) {
	tx := locales.In("en")
	var m *Model
	var now time.Time
	tt := uitest.New(t, en, 1440, 900, func(c *ui.Context, _ *theme.Tokens) {
		if m == nil {
			now = c.Now()
			m = mainModel(t, "en", now, false)
			m.Activity = nil
			m.Drawer.Expanded = true
			m.Pending = []Request{tunnelRequest("en", now)}
		}
		Window(c, m)
	}, uitest.Animated())
	tt.Advance(time.Second)
	r := m.Pending[0]
	at, ok := tt.Find(m.origin(&r))
	if !ok || !tt.HasText(tx.CardAllow()) {
		t.Fatalf("no pending card in %v", tt.Texts())
	}
	// The stream's background, beside the card: the list's padding.
	bg := tt.Image().RGBAAt(int(at.X)-17, int(at.Y+at.H/2))
	full := ink(tt, at, bg)

	expire(m, r, now.Add(time.Second))
	tt.Frame()
	tok := theme.Resolve(false, ui.Preferences{TextScale: 1}, theme.Settings{})
	tt.Advance(tok.Motion.Base.Duration / 2)
	if moved, ok := tt.Find(m.origin(&r)); !ok || moved != at {
		t.Fatalf("the expiring card moved from %v to %v", at, moved)
	}
	half := ink(tt, at, bg)
	tt.Advance(time.Second)
	dim := ink(tt, at, bg)
	if !tt.HasText(tx.CardExpired()) || !tt.HasText(tx.CardExpiredNote()) || !tt.HasText(tx.ConfirmTunnel()) {
		t.Fatalf("expired card says %v", tt.Texts())
	}
	if tt.HasText(tx.CardAllow()) || tt.HasText(tx.CardDeny()) {
		t.Fatal("an expired card keeps its buttons")
	}
	// Opacity.Dim of the ink, with room for antialiasing and rounding.
	want := float64(full) * float64(tok.Opacity.Dim)
	if float64(dim) < want*.85 || float64(dim) > want*1.15 {
		t.Errorf("dimmed to %d of %d, want about %.0f", dim, full, want)
	}
	if !(half > dim+(full-dim)/8 && half < full-(full-dim)/8) {
		t.Errorf("at half time %d, want between %d and %d", half, dim, full)
	}

	// Built expired: dim from its first frame.
	var again *Model
	tt2 := uitest.New(t, en, 1440, 900, func(c *ui.Context, _ *theme.Tokens) {
		if again == nil {
			again = mainModel(t, "en", c.Now(), false)
			again.Activity = nil
			again.Drawer.Expanded = true
			expire(again, tunnelRequest("en", c.Now().Add(-11*time.Minute)), c.Now())
		}
		Window(c, again)
	}, uitest.Animated())
	tt2.Advance(tok.Motion.Base.Duration / 4)
	at2, ok := tt2.Find(again.origin(&r))
	if !ok {
		t.Fatalf("no expired card in %v", tt2.Texts())
	}
	if got := ink(tt2, at2, bg); float64(got) > want*1.15 {
		t.Errorf("a card built expired shows %d, want about %.0f at once", got, want)
	}
	uitest.Save(t, tt, "expired-card")
}
