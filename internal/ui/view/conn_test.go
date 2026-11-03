package view

import (
	"slices"
	"testing"
	"time"

	"github.com/egoist/mygo/ui"

	"phroura/internal/ui/locales"
)

// TestConnDetailsDialog checks the details of a failed connection (§9.10,
// ADR-0012): they open from the status bar on Close and go with the
// failure; an unknown host key opens them by itself, once, focused on
// Cancel, so that Enter never trusts a key; a key the user may not trust
// has no button to.
func TestConnDetailsDialog(t *testing.T) {
	tx := locales.In("en")
	var got []Action
	tt, m, _ := run(t, func(now time.Time) *Model {
		m := startModel(t, "en", now)
		m.Host = Host{Alias: "ora1", State: ConnDisconnected, Problem: ProblemAuth, Detail: authDetail(now)}
		m.Do = func(a Action) { got = append(got, a) }
		return m
	})
	frames := func() { tt.Frame(); tt.Frame() }
	frames()
	if tt.HasText(tx.ConnDetailTechnical()) {
		t.Fatal("the details opened by themselves")
	}
	if err := tt.Click(tx.ConnDetails()); err != nil {
		t.Fatal(err)
	}
	frames()
	if !tt.HasText(tx.ConnDetailTechnical()) || !tt.Focused(tx.ConnDetailClose()) {
		t.Fatalf("details not open on Close: %q", tt.Texts())
	}
	tt.Key(0, ui.KeyEscape)
	frames()
	if m.conn.details {
		t.Fatal("Esc left the details open")
	}
	if err := tt.Click(tx.ConnDetails()); err != nil {
		t.Fatal(err)
	}
	frames()
	// Retrying ends the failure the details are about.
	m.Host.State, m.Host.Problem, m.Host.Detail = ConnConnecting, ProblemNone, nil
	frames()
	if m.conn.details {
		t.Fatal("the details outlived the failure")
	}

	key := &HostKeyDetail{Host: "[10.8.0.12]:2200", KeyType: "ssh-ed25519",
		Fingerprint: "SHA256:uNiVztksCsDhcc0u9e8BujQXVUpKZIDTMczCvj3tD2s", File: "/home/dev/.ssh/known_hosts", Ask: true}
	m.Host = Host{Alias: "build-arm", State: ConnDisconnected, Problem: ProblemHostKey,
		Detail: &ConnDetail{Target: "build-arm", Message: "ssh: host key unknown", Key: key}}
	frames()
	if !m.conn.details || key.Ask || !tt.Focused(tx.DialogCancel()) || !tt.HasText(key.Fingerprint) || tt.HasText(tx.ConnDetailTechnical()) {
		t.Fatalf("the trust dialog: open %v, ask %v, texts %q", m.conn.details, key.Ask, tt.Texts())
	}
	tt.Key(0, ui.KeyEnter)
	frames()
	if m.conn.details || slices.ContainsFunc(got, func(a Action) bool { return a.Kind == DoTrustHostKey }) {
		t.Fatalf("Enter did not cancel: open %v, actions %v", m.conn.details, got)
	}
	if err := tt.Click(tx.ConnDetails()); err != nil {
		t.Fatal(err)
	}
	frames()
	if err := tt.Click(tx.HostKeyTrust()); err != nil {
		t.Fatal(err)
	}
	frames()
	if !slices.ContainsFunc(got, func(a Action) bool { return a.Kind == DoTrustHostKey }) {
		t.Fatalf("trust not sent: %v", got)
	}
	got = nil
	key.Trusting = true
	frames()
	if !tt.HasText(tx.HostKeyTrusting()) {
		t.Fatalf("no progress while trusting: %q", tt.Texts())
	}
	_ = tt.Click(tx.HostKeyTrusting())
	frames()
	if len(got) != 0 {
		t.Fatalf("trusting twice: %v", got)
	}

	for _, k := range []*HostKeyDetail{
		{Host: "it", KeyType: "ssh-ed25519", Fingerprint: "SHA256:x", File: "/k", Strict: true},
		{Host: "it", KeyType: "ssh-ed25519", Fingerprint: "SHA256:x"},
		{Changed: true, Host: "it", KeyType: "ssh-ed25519", Fingerprint: "SHA256:x", File: "/k", Line: 3},
	} {
		m.conn.details = false
		frames()
		m.Host.Detail = &ConnDetail{Target: "build-arm", Message: "ssh: host key", Key: k}
		m.conn.details = true
		frames()
		if tt.HasText(tx.HostKeyTrust()) || !tt.Focused(tx.ConnDetailClose()) {
			t.Fatalf("%+v: texts %q", *k, tt.Texts())
		}
	}
}

// TestPassphraseDialog checks the passphrase dialog (§9.10): Unlock does
// nothing until something is typed, Enter unlocks, nothing unlocks while
// the last try is checked, and Esc says no.
func TestPassphraseDialog(t *testing.T) {
	tx := locales.In("en")
	var got []ActionKind
	tt, m, _ := run(t, func(now time.Time) *Model {
		m := startModel(t, "en", now)
		m.Host = Host{Alias: "ora1", State: ConnConnecting, Passphrase: &PassphrasePrompt{File: "/home/dev/.ssh/id_ed25519", Target: "ora1"}}
		m.Do = func(a Action) { got = append(got, a.Kind) }
		return m
	})
	frames := func() { tt.Frame(); tt.Frame() }
	frames()
	if !tt.Focused(tx.PassphraseLabel()) || tt.HasText(tx.PassphraseWrong()) {
		t.Fatalf("texts %q", tt.Texts())
	}
	_ = tt.Click(tx.PassphraseUnlock())
	tt.Key(0, ui.KeyEnter)
	frames()
	if len(got) != 0 {
		t.Fatalf("an empty passphrase went: %v", got)
	}
	tt.Type("x")
	tt.Key(0, ui.KeyEnter)
	frames()
	if !slices.Equal(got, []ActionKind{DoPassphrase}) {
		t.Fatalf("actions %v", got)
	}
	got = nil
	m.Host.Passphrase.Checking = true
	frames()
	tt.Key(0, ui.KeyEnter)
	_ = tt.Click(tx.PassphraseChecking())
	frames()
	if len(got) != 0 || !tt.HasText(tx.PassphraseChecking()) {
		t.Fatalf("unlocked while checking: %v", got)
	}
	tt.Key(0, ui.KeyEscape)
	frames()
	if !slices.Equal(got, []ActionKind{DoPassphraseCancel}) {
		t.Fatalf("Esc sent %v", got)
	}
}
