package localsettings

import (
	"path/filepath"
	"strings"
	"testing"

	"phroura/internal/proto"
)

func TestCoordinatorSettingsRoundTripAndReset(t *testing.T) {
	path := filepath.Join(t.TempDir(), "settings.json")
	const future = `{"values": [ "next",  2 ]}`
	file(t, path, `{"version":1,"coordinator":{"future":`+future+`},"servers":{"a":{"coordinator":{"future":`+future+`}}}}`)
	s := openStore(t, path)
	v := s.Snapshot()
	v.SetTopServer(Server{CoordinatorSystem: " top  \n\n 说明\n"})
	v.Servers["a"] = Server{CoordinatorSystem: "\tserver\r\n  second line  "}
	v.Servers["b"] = Server{CoordinatorSystem: proto.DefaultCoordinatorSystem}
	s.Set(v)
	closeStore(t, s)

	fields := disk(t, path)
	servers := obj(fields["servers"])
	if top, a := obj(fields["coordinator"]), obj(obj(servers["a"])["coordinator"]); top["system"] == nil || a["system"] == nil {
		t.Fatal("the explanation must be stored as coordinator.system on both layers")
	}
	if obj(servers["b"])["coordinator"] != nil {
		t.Fatal("the default explanation was written for a server")
	}
	s = openStore(t, path)
	got := s.Snapshot()
	if got.TopServer().CoordinatorSystem != v.TopServer().CoordinatorSystem ||
		got.Servers["a"].CoordinatorSystem != v.Servers["a"].CoordinatorSystem || got.Servers["b"].CoordinatorSystem != "" {
		t.Fatal("the top-level and server overrides did not round-trip")
	}
	got.SetTopServer(Server{CoordinatorSystem: proto.DefaultCoordinatorSystem})
	got.Servers["a"] = Server{}
	s.Set(got)
	closeStore(t, s)

	fields = disk(t, path)
	for _, layer := range []object{fields, obj(obj(fields["servers"])["a"])} {
		coordinator := obj(layer["coordinator"])
		if coordinator["system"] != nil || string(coordinator["future"]) != future {
			t.Fatal("reset must remove the explanation and preserve the unknown field bytes")
		}
	}
}

func TestCoordinatorSettingsInvalidReadsAsDefault(t *testing.T) {
	for _, tc := range []struct{ name, value string }{
		{"empty", `""`},
		{"null", `null`},
		{"non-string", `42`},
		{"nul", `"bad\u0000explanation"`},
		{"invalid-utf8", "\"" + string([]byte{0xff}) + "\""},
		{"too-long", "\"" + strings.Repeat("x", proto.MaxSpawnSystemBytes+1) + "\""},
		{"explicit-default", string(raw(proto.DefaultCoordinatorSystem))},
	} {
		t.Run(tc.name, func(t *testing.T) {
			path := filepath.Join(t.TempDir(), "settings.json")
			entry := `{"system":` + tc.value + `}`
			file(t, path, `{"version":1,"coordinator":`+entry+`,"servers":{"a":{"coordinator":`+entry+`}}}`)
			s := openStore(t, path)
			v := s.Snapshot()
			if v.TopServer().CoordinatorSystem != "" || v.Servers["a"].CoordinatorSystem != "" {
				t.Fatal("the explanation did not read as default")
			}
			s.Set(v)
			closeStore(t, s)
			fields := disk(t, path)
			if fields["coordinator"] != nil || obj(obj(fields["servers"])["a"])["coordinator"] != nil {
				t.Fatal("the default was written")
			}
		})
	}
}
