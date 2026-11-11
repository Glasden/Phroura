package chana

import (
	"testing"

	"phroura/internal/proto"
)

func TestPermissionLevelsAndFloors(t *testing.T) {
	// Independent expectations for every method in protocol §5.5.
	for _, tc := range []struct {
		method                 string
		normal, foreign, floor Level
	}{
		{"hello", "", "", ""}, {"ping", "", "", ""}, {"request.wait", "", "", ""}, {"request.cancel", "", "", ""},
		{"preview.open", Auto, Confirm, Confirm}, {"preview.screenshot", Auto, Confirm, Confirm},
		{"file.open", Auto, Auto, Auto}, {"diff.open", Auto, Auto, Auto}, {"tunnel.open", Auto, Confirm, Confirm},
		{"tunnel.list", Auto, Auto, Auto}, {"tunnel.close", Auto, Confirm, Auto},
		{"secret.request", Input, Input, Input}, {"file.pick", Input, Input, Input}, {"file.download", Confirm, Confirm, Confirm},
		{"agent.spawn", Confirm, Confirm, Confirm}, {"agent.presets", Auto, Auto, Auto},
		{"clipboard.write", Input, Input, Input}, {"notify", Auto, Auto, Auto}, {"session.status", Auto, Auto, Auto},
		{"agent.model", Auto, Auto, Auto},
		{"agent.context", Auto, Auto, Auto},
		{"browser.attach", Confirm, Confirm, Confirm}, {"browser.handoff", Input, Input, Input}, {"browser.navigate", Confirm, Confirm, Confirm},
	} {
		t.Run(tc.method, func(t *testing.T) {
			if _, ok := methodPolicies[tc.method]; !ok {
				t.Fatal("missing declaration")
			}
			if got := EffectiveLevel(tc.method, Situation{Host: "localhost", Owned: true}, ""); got != tc.normal {
				t.Fatalf("normal %s", got)
			}
			foreign := Situation{Host: "example.com"}
			if got := EffectiveLevel(tc.method, foreign, ""); got != tc.foreign {
				t.Fatalf("foreign %s", got)
			}
			if tc.normal == "" {
				return
			}
			if got := EffectiveLevel(tc.method, foreign, Auto); got != tc.floor {
				t.Fatalf("auto floor %s, want %s", got, tc.floor)
			}
			if got := EffectiveLevel(tc.method, foreign, Disabled); got != Disabled {
				t.Fatalf("disabled %s", got)
			}
			want := Confirm
			if tc.normal == Input {
				want = Input
			}
			if got := EffectiveLevel(tc.method, foreign, Confirm); got != want {
				t.Fatalf("confirm %s", got)
			}
		})
	}
	if len(methodPolicies) != 24 {
		t.Fatal("update the independent method table")
	}
	if EffectiveLevel("new.undeclared", Situation{}, Auto) != Disabled {
		t.Fatal("unknown method allowed")
	}
}

func TestPermissionLoopbackLiterals(t *testing.T) {
	for host, loopback := range map[string]bool{
		"localhost": true, "LOCALHOST.": true, "127.0.0.1": true, "127.255.1.2": true, "::1": true, "0:0:0:0:0:0:0:1": true, "0.0.0.0": true, "::": true,
		"127.0.0.1.nip.io": false, "::ffff:127.0.0.1": false, "::ffff:7f00:1": false, "0x7f000001": false, "127.1": false, "127.0.0.1.": false,
		"localhost..": false, "localhost.evil.com": false, "2130706433": false, "0177.0.0.1": false, "LOCALHOST@evil.com": false, "::1%lo": false,
	} {
		if got := proto.IsLoopbackHost(host); got != loopback {
			t.Errorf("host %s: %v", host, got)
		}
		want := Confirm
		if loopback {
			want = Auto
		}
		for _, method := range []string{"preview.open", "tunnel.open", "preview.screenshot"} {
			if got := EffectiveLevel(method, Situation{Host: host}, Auto); got != want {
				t.Errorf("%s host %s: %s", method, host, got)
			}
		}
	}
}

func TestOriginKey(t *testing.T) {
	tab := "t_1"
	o := proto.Origin{PID: 5, CWD: "/origin", Agent: &proto.AgentOrigin{PID: 7, CWD: "/agent"}, Tab: &tab, Tmux: &proto.TmuxOrigin{Pane: "%1", Socket: "/sock"}}
	session := &proto.SessionInfo{Name: "ph-web-1"}
	keys := []string{OriginKey(o, session), OriginKey(o, nil)}
	o.Tmux = nil
	keys = append(keys, OriginKey(o, nil))
	o.Tab = nil
	keys = append(keys, OriginKey(o, nil))
	o.Agent = nil
	keys = append(keys, OriginKey(o, nil))
	seen := map[string]bool{}
	for _, k := range keys {
		if seen[k] {
			t.Fatal("key priority collision")
		}
		seen[k] = true
	}
	a := proto.Origin{Tmux: &proto.TmuxOrigin{Socket: "a#b", Pane: "c"}}
	b := proto.Origin{Tmux: &proto.TmuxOrigin{Socket: "a", Pane: "b#c"}}
	if OriginKey(a, nil) == OriginKey(b, nil) {
		t.Fatal("delimiter collision")
	}
}
