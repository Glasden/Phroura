package chana

import (
	"reflect"
	"slices"
	"testing"
)

func (p *Policy) allowed(session, method, key string) bool {
	p.mu.Lock()
	defer p.mu.Unlock()
	return p.grants[grant{session, method, key}]
}

func TestConfigurablePolicies(t *testing.T) {
	want := []MethodSetting{
		{"preview.open", Auto, false, false, true},
		{"preview.screenshot", Auto, false, false, true},
		{"file.open", Auto, false, false, false},
		{"diff.open", Auto, false, false, false},
		{"tunnel.open", Auto, false, false, true},
		{"tunnel.list", Auto, false, false, false},
		{"tunnel.close", Auto, false, false, false},
		{"secret.request", Input, true, false, false},
		{"file.pick", Input, true, false, false},
		{"file.download", Confirm, false, true, false},
		{"clipboard.write", Input, true, false, false},
		{"notify", Auto, false, false, false},
		{"session.status", Auto, false, false, false},
		{"agent.model", Auto, false, false, false},
		{"agent.context", Auto, false, false, false},
		{"agent.spawn", Confirm, false, false, true},
		{"agent.presets", Auto, false, false, false},
		{"browser.attach", Confirm, false, true, false},
		{"browser.handoff", Input, true, false, false},
	}
	settings := Configurable()
	if !slices.Equal(settings, want) {
		t.Fatalf("settings differ from protocol order or floors: %+v", settings)
	}
	// browser.navigate is a request agents never call, always confirmed (§5.7).
	exempt := map[string]bool{"hello": true, "ping": true, "request.wait": true, "request.cancel": true, "browser.navigate": true}
	seen := map[string]bool{}
	for _, setting := range settings {
		policy, ok := methodPolicies[setting.Method]
		if !ok || exempt[setting.Method] || seen[setting.Method] || setting.Default != policy.level {
			t.Fatalf("invalid configurable method: %+v", setting)
		}
		seen[setting.Method] = true
		for _, situation := range []Situation{
			{}, {Host: "localhost"}, {Host: "::1", Owned: true}, {Host: "example.com"}, {Host: "example.com", Owned: true},
		} {
			if setting.AlwaysConfirm && EffectiveLevel(setting.Method, situation, Auto) != Confirm {
				t.Fatalf("auto bypassed mandatory confirmation: %s", setting.Method)
			}
			for _, level := range []Level{Auto, Confirm} {
				if setting.Input && EffectiveLevel(setting.Method, situation, level) != Input {
					t.Fatalf("input floor lost: %s", setting.Method)
				}
			}
			if setting.ConfirmCase && EffectiveLevel(setting.Method, Situation{Host: "example.com"}, Auto) != Confirm {
				t.Fatalf("conditional confirmation lost: %s", setting.Method)
			}
		}
	}
	for method := range methodPolicies {
		if !exempt[method] && !seen[method] {
			t.Errorf("missing configurable method: %s", method)
		}
	}
	settings[0].Method = "mutated"
	if !slices.Equal(Configurable(), want) {
		t.Fatal("caller changed the shared configurable table")
	}
}

func TestPolicyGrantsAndVersions(t *testing.T) {
	var absent *Policy
	if absent.Grants() != nil || absent.GrantsVersion() != 0 || absent.Revoke(Grant{}) {
		t.Fatal("nil policy has grants")
	}
	p := &Policy{}
	version := func(want uint64) {
		t.Helper()
		if got := p.GrantsVersion(); got != want {
			t.Fatalf("version=%d want=%d", got, want)
		}
	}
	version(0)
	p.remember("", "notify", "key")
	p.remember("a", "notify", "")
	version(0)
	want := []Grant{{"a", "file.download", "a"}, {"a", "preview.open", "a"}, {"a", "preview.open", "z"}, {"z", "preview.open", "a"}}
	for i := len(want) - 1; i >= 0; i-- {
		g := want[i]
		p.remember(g.Session, g.Method, g.Key)
	}
	version(4)
	got := p.Grants()
	if !slices.Equal(got, want) {
		t.Fatalf("grants not sorted: %+v", got)
	}
	got[0].Session = "mutated"
	if !slices.Equal(p.Grants(), want) {
		t.Fatal("Grants exposed mutable state")
	}
	p.remember("a", "preview.open", "a")
	p.Revoke(Grant{"missing", "preview.open", "a"})
	p.InvalidateRoutes()
	p.SetLevel("notify", Disabled)
	p.SetLevels(nil)
	version(4)
	if !p.Revoke(want[0]) || p.allowed(want[0].Session, want[0].Method, want[0].Key) {
		t.Fatal("revoked grant still allowed")
	}
	version(5)
	if p.Revoke(want[0]) {
		t.Fatal("revoked nonexistent grant")
	}
	version(5)
	p.ReconcileSessions(nil)
	p.ReconcileSessions(map[string]string{"a": "a", "missing": "new"})
	version(5)
	p.ReconcileSessions(map[string]string{"a": "b"})
	version(6)
	want = []Grant{{"b", "preview.open", "a"}, {"b", "preview.open", "z"}, {"z", "preview.open", "a"}}
	if !slices.Equal(p.Grants(), want) || p.allowed("a", "preview.open", "a") || !p.allowed("b", "preview.open", "a") {
		t.Fatal("renamed grants did not migrate")
	}
	p.ForgetSession("missing")
	version(6)
	p.ForgetSession("b")
	version(7)
	p.ForgetSession("z")
	version(8)
	if len(p.Grants()) != 0 {
		t.Fatal("removed sessions retained grants")
	}
	p.ForgetSession("z")
	version(8)
}

func TestGrantVersionTracksTheResultingSet(t *testing.T) {
	p := &Policy{}
	p.remember("a", "preview.open", "host")
	p.remember("b", "preview.open", "host")
	p.ReconcileSessions(map[string]string{"a": "b", "b": "a"})
	if p.GrantsVersion() != 2 {
		t.Fatal("unchanged set after a simultaneous swap advanced version")
	}
	p.ReconcileSessions(map[string]string{"a": "b"})
	if p.GrantsVersion() != 3 || !reflect.DeepEqual(p.Grants(), []Grant{{"b", "preview.open", "host"}}) {
		t.Fatal("merge did not count as one set change")
	}
}

func TestPolicySetLevelsReplacesAndCopies(t *testing.T) {
	p := &Policy{}
	p.SetLevel("file.open", Disabled)
	levels := map[string]Level{"notify": Confirm, "preview.open": Auto, "file.download": Auto, "file.pick": Confirm}
	p.SetLevels(levels)
	levels["notify"] = Disabled
	delete(levels, "preview.open")
	if p.Level("file.open", Situation{}) != Auto || p.Level("notify", Situation{}) != Confirm {
		t.Fatal("SetLevels retained omitted overrides or shared caller map")
	}
	if p.Level("preview.open", Situation{Host: "example.com"}) != Confirm || p.Level("file.download", Situation{}) != Confirm || p.Level("file.pick", Situation{}) != Input {
		t.Fatal("SetLevels bypassed mandatory floors")
	}
	p.SetLevels(nil)
	if p.Level("notify", Situation{}) != Auto || p.Level("tunnel.close", Situation{}) != Confirm {
		t.Fatal("clearing levels did not restore contextual defaults")
	}
}
