package localsettings

import (
	"fmt"
	"path/filepath"
	"testing"
)

func TestAgentTunnelCloseSeconds(t *testing.T) {
	for _, tc := range []struct {
		raw  string
		want Value[int]
	}{
		{"60", Of(60)}, {"600", Of(600)}, {"3600", Of(3600)}, {"0", Of(0)}, {"123", Of(123)},
		{"-1", Value[int]{}}, {"null", Value[int]{}}, {`"never"`, Value[int]{}},
		{"1.5", Value[int]{}}, {"true", Value[int]{}}, {"9223372036854775807", Value[int]{}},
	} {
		t.Run(tc.raw, func(t *testing.T) {
			name := filepath.Join(t.TempDir(), "settings.json")
			file(t, name, fmt.Sprintf(`{"ports":{"agentTunnelCloseSeconds":%s,"future":true}}`, tc.raw))
			s := openStore(t, name)
			got := s.Snapshot()
			if got.Ports.AgentTunnelCloseSeconds != tc.want {
				t.Fatalf("decode = %+v, want %+v", got.Ports.AgentTunnelCloseSeconds, tc.want)
			}
			s.Set(got)
			closeStore(t, s)
			if next := openStore(t, name).Snapshot(); !next.Equal(got) {
				t.Fatalf("roundtrip: %+v", next)
			}
			fields := disk(t, name)
			if string(obj(fields["ports"])["future"]) != "true" {
				t.Fatal("unknown port setting lost")
			}
		})
	}
	var absent Snapshot
	explicitNever := Snapshot{Ports: Ports{AgentTunnelCloseSeconds: Of(0)}}
	if absent.Equal(explicitNever) || explicitNever.Equal(absent) {
		t.Fatal("never equals absent")
	}
}
