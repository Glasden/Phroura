package view

import (
	"slices"
	"testing"
	"time"

	"github.com/egoist/mygo/ui"

	"phroura/internal/ui/locales"
)

// startTester shows the start page, the actions it sends going to got.
func startTester(t *testing.T, got *[]Action, edit func(m *Model)) *ui.Tester {
	t.Helper()
	tt, _, _ := run(t, func(now time.Time) *Model {
		m := startModel(t, "en", now)
		m.Do = func(a Action) { *got = append(*got, a) }
		if edit != nil {
			edit(m)
		}
		return m
	})
	tt.Frame()
	return tt
}

// TestStartPage checks the start page (§9.14): the field has the focus,
// a click on a host connects to it, typing filters by alias and address,
// the keys move the highlight, and Enter connects to the highlighted row
// or to what was typed.
func TestStartPage(t *testing.T) {
	tx := locales.In("en")
	connect := func(name string) []Action { return []Action{{Kind: DoConnect, Name: name}} }
	t.Run("click", func(t *testing.T) {
		var got []Action
		tt := startTester(t, &got, nil)
		if !tt.Focused(tx.HostsField()) {
			t.Error("the start page showed with the focus off its field")
		}
		if err := tt.Click("dev-hk"); err != nil {
			t.Fatal(err)
		}
		tt.Frame()
		if want := connect("dev-hk"); !slices.Equal(got, want) {
			t.Errorf("actions %v, want %v", got, want)
		}
	})
	t.Run("keys", func(t *testing.T) {
		var got []Action
		tt := startTester(t, &got, nil)
		// The first host is highlighted; Up stays on it, Down moves on.
		tt.Key(0, ui.KeyUp)
		tt.Key(0, ui.KeyDown)
		tt.Frame()
		tt.Key(0, ui.KeyEnter)
		tt.Frame()
		if want := connect("alice@10.0.0.5:2222"); !slices.Equal(got, want) {
			t.Errorf("actions %v, want %v", got, want)
		}
	})
	t.Run("filter by address", func(t *testing.T) {
		var got []Action
		tt := startTester(t, &got, nil)
		tt.Type("203.0.113")
		tt.Frame()
		if !tt.HasText("dev-hk") || tt.HasText("ora1") || tt.HasText(tx.HostsRecent()) {
			t.Fatalf("rows for 203.0.113: %q", tt.Texts())
		}
		tt.Key(0, ui.KeyEnter)
		tt.Frame()
		if want := connect("dev-hk"); !slices.Equal(got, want) {
			t.Errorf("actions %v, want %v", got, want)
		}
	})
	t.Run("typed", func(t *testing.T) {
		var got []Action
		tt := startTester(t, &got, nil)
		tt.Type("bob@new-box:2200")
		tt.Frame()
		if !tt.HasText(tx.HostsConnectTyped("bob@new-box:2200")) {
			t.Fatalf("no row connecting to what was typed: %q", tt.Texts())
		}
		tt.Key(0, ui.KeyEnter)
		tt.Frame()
		if want := connect("bob@new-box:2200"); !slices.Equal(got, want) {
			t.Errorf("actions %v, want %v", got, want)
		}
	})
	t.Run("typed matches", func(t *testing.T) {
		// A host matching what was typed comes first; the typed row after.
		var got []Action
		tt := startTester(t, &got, nil)
		tt.Type("10.0.0")
		tt.Frame()
		if !tt.HasText("alice@10.0.0.5:2222") || !tt.HasText(tx.HostsConnectTyped("10.0.0")) || tt.HasText("build-arm") {
			t.Fatalf("rows for 10.0.0: %q", tt.Texts())
		}
		tt.Key(0, ui.KeyEnter)
		tt.Frame()
		if want := connect("alice@10.0.0.5:2222"); !slices.Equal(got, want) {
			t.Errorf("actions %v, want %v", got, want)
		}
	})
	t.Run("exact alias", func(t *testing.T) {
		// Typing an alias of the list offers no second row for it.
		var got []Action
		tt := startTester(t, &got, nil)
		tt.Type("ORA1")
		tt.Frame()
		if tt.HasText(tx.HostsConnectTyped("ORA1")) || !tt.HasText("ora1-direct") {
			t.Fatalf("rows for ORA1: %q", tt.Texts())
		}
		tt.Key(0, ui.KeyEnter)
		tt.Frame()
		if want := connect("ora1"); !slices.Equal(got, want) {
			t.Errorf("actions %v, want %v", got, want)
		}
	})
	t.Run("not a target", func(t *testing.T) {
		var got []Action
		tt := startTester(t, &got, nil)
		tt.Type("a b")
		tt.Frame()
		if !tt.HasText(tx.HostsNoMatch()) || tt.HasText(tx.HostsConnectTyped("a b")) {
			t.Fatalf("rows for %q: %q", "a b", tt.Texts())
		}
		tt.Key(0, ui.KeyEnter)
		tt.Frame()
		if len(got) != 0 {
			t.Errorf("Enter on nothing to connect to sent %v", got)
		}
	})
	t.Run("hosts come later", func(t *testing.T) {
		// The list shows empty while the hosts load; once they come, the
		// first row is highlighted and Enter connects to it.
		var got []Action
		var m *Model
		tt := startTester(t, &got, func(mm *Model) {
			m = mm
			m.Hosts = HostList{}
		})
		m.Hosts = fixtureHosts(time.Now())
		tt.Frame()
		tt.Key(0, ui.KeyEnter)
		tt.Frame()
		if want := connect("ora1"); !slices.Equal(got, want) {
			t.Errorf("actions %v, want %v", got, want)
		}
	})
	t.Run("forget", func(t *testing.T) {
		// Only a host typed once, not one of ~/.ssh/config, can be
		// forgotten, from its row while highlighted. The app takes it off
		// the list at once, as the rows are being built.
		var got []Action
		var m *Model
		tt := startTester(t, &got, func(mm *Model) {
			m = mm
			do := m.Do
			m.Do = func(a Action) {
				do(a)
				if a.Kind == DoForgetHost {
					m.Hosts.Entries = slices.DeleteFunc(slices.Clone(m.Hosts.Entries), func(e HostEntry) bool { return e.Target == a.Name })
				}
			}
		})
		if tt.HasText(tx.HostsForget()) {
			t.Fatal("a host of ~/.ssh/config offers to be forgotten")
		}
		if _, ok := tt.Find(tx.HostsForget()); ok {
			t.Fatal("a host of ~/.ssh/config offers to be forgotten")
		}
		tt.Key(0, ui.KeyDown)
		tt.Frame()
		if err := tt.Click(tx.HostsForget()); err != nil {
			t.Fatal(err)
		}
		tt.Frame()
		if want := []Action{{Kind: DoForgetHost, Name: "alice@10.0.0.5:2222"}}; !slices.Equal(got, want) {
			t.Errorf("actions %v, want %v", got, want)
		}
		if tt.HasText("alice@10.0.0.5:2222") || !tt.HasText("build-arm") {
			t.Errorf("rows after forgetting: %q", tt.Texts())
		}
	})
	t.Run("connecting", func(t *testing.T) {
		var got []Action
		tt := startTester(t, &got, func(m *Model) { m.Host = Host{Alias: "ora1", State: ConnConnecting} })
		if !tt.HasText(tx.HostsConnecting()) || tt.HasText(tx.HostsFailed()) {
			t.Fatalf("texts %q", tt.Texts())
		}
	})
	t.Run("loading", func(t *testing.T) {
		var got []Action
		tt := startTester(t, &got, func(m *Model) { m.Hosts = HostList{} })
		if !tt.HasText(tx.HostsLoading()) {
			t.Fatalf("texts %q", tt.Texts())
		}
	})
	t.Run("empty", func(t *testing.T) {
		var got []Action
		tt := startTester(t, &got, func(m *Model) { m.Hosts = HostList{Loaded: true, ConfigProblem: true} })
		if !tt.HasText(tx.HostsEmpty()) || !tt.HasText(tx.HostsConfigProblem()) {
			t.Fatalf("texts %q", tt.Texts())
		}
	})
}

// TestTypedTarget checks which inputs get a row connecting to them as
// typed; the app checks them in full (sshx.Config.Target).
func TestTypedTarget(t *testing.T) {
	for s, want := range map[string]bool{
		"host": true, "10.0.0.5": true, "user@host:2200": true, "::1": true, "[::1]:2200": true,
		"a@b@host": true, "2001:db8::1": true,
		"": false, "-oProxyCommand=x": false, "user@-host": false, "user@": false, "a,b": false,
		"a b": false, "host:": false, "host:22:23": false, "a:b:c": false, "tab\there": false,
	} {
		if got := typedTarget(s); got != want {
			t.Errorf("typedTarget(%q) = %v, want %v", s, got, want)
		}
	}
}

// TestHostSwitcher checks the title bar's host list (§9.14): opening it
// asks for the hosts again and focuses its field, choosing a host
// connects and closes it, and Escape closes it.
func TestHostSwitcher(t *testing.T) {
	tx := locales.In("en")
	var got []Action
	tt, m, _ := run(t, func(now time.Time) *Model {
		m := mainModel(t, "en", now, false)
		m.Hosts = fixtureHosts(now)
		m.Do = func(a Action) { got = append(got, a) }
		return m
	})
	tt.Frame()
	open := func() {
		t.Helper()
		got = nil
		if err := tt.Click(tx.TitleSwitchHost(m.Host.Alias + " · atlas-web")); err != nil {
			t.Fatal(err)
		}
		tt.Frame()
		if !tt.HasText("build-arm") || !tt.Focused(tx.HostsField()) {
			t.Fatalf("switcher shows %v, field focused %v", tt.HasText("build-arm"), tt.Focused(tx.HostsField()))
		}
		if want := []Action{{Kind: DoSwitchHost}}; !slices.Equal(got, want) {
			t.Fatalf("opening sent %v, want %v", got, want)
		}
		got = nil
	}
	open()
	if !tt.HasText(tx.HostsConnected()) {
		t.Errorf("the connected host's row does not say so: %q", tt.Texts())
	}
	tt.Key(0, ui.KeyEscape)
	tt.Frame()
	tt.Frame()
	if tt.HasText("build-arm") || len(got) != 0 {
		t.Fatalf("Escape: switcher shows %v, actions %v", tt.HasText("build-arm"), got)
	}
	open()
	if err := tt.Click("build-arm"); err != nil {
		t.Fatal(err)
	}
	tt.Frame()
	tt.Frame()
	if want := []Action{{Kind: DoConnect, Name: "build-arm"}}; !slices.Equal(got, want) || m.switcher.open {
		t.Errorf("actions %v, want %v; open %v", got, want, m.switcher.open)
	}
}
