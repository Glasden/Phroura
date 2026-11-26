package localsettings

import (
	"encoding/json"
	"path/filepath"
	"reflect"
	"strings"
	"testing"

	"phroura/internal/proto"
)

// closeAction reads only its three values, and saving drops the confirmClose
// it replaced, keeping what this build does not know (ADR-0020).
func TestCloseAction(t *testing.T) {
	name := filepath.Join(t.TempDir(), "settings.json")
	file(t, name, `{"general":{"confirmClose":true,"closeAction":"minimize","future":1}}`)
	s := openStore(t, name)
	v := s.Snapshot()
	if v.General.CloseAction.Present {
		t.Fatalf("an unknown value decoded as %+v", v.General.CloseAction)
	}
	v.General.CloseAction = Of("tray")
	s.Set(v)
	closeStore(t, s)
	g := obj(disk(t, name)["general"])
	if _, old := g["confirmClose"]; old {
		t.Errorf("confirmClose survived a save: %s", raw(g))
	}
	if _, kept := g["future"]; !kept {
		t.Errorf("an unknown key was lost: %s", raw(g))
	}
	if got := openStore(t, name).Snapshot().General.CloseAction; got != Of("tray") {
		t.Errorf("read back %+v", got)
	}
}

func TestSubagentsRoundTripAndOwnership(t *testing.T) {
	name := filepath.Join(t.TempDir(), "settings.json")
	original := `{"subagents":{"future":{"keep":true},"enabled":false,"visibility":{"claude":[],"codex":["claude/default"],"Bad":[],"future":42},"visibilityKept":{"pi":["codex/impl"],"Bad":[],"future":7},"hideFooter":{"codex":true},"systemPrompt":"多行\ncommon","maxRunning":4,"autoClose":"15m"}}`
	file(t, name, original)
	s := openStore(t, name)
	want := Subagents{Enabled: Of(false), Visibility: map[string][]string{"claude": {}, "codex": {"claude/default"}}, VisibilityKept: map[string][]string{"pi": {"codex/impl"}}, HideFooter: map[string]bool{"codex": true}, SystemPrompt: Of("多行\ncommon"), MaxRunning: Of(4), AutoClose: Of("15m")}
	v := s.Snapshot()
	if !v.Subagents.Equal(want) {
		t.Fatalf("decoded %+v", v.Subagents)
	}
	s.Set(v)
	v.Subagents.Visibility["codex"][0] = "changed"
	v.Subagents.Visibility["claude"] = nil
	v.Subagents.HideFooter["codex"] = false
	v.Subagents.VisibilityKept["pi"][0] = "changed"
	if !s.Snapshot().Subagents.Equal(want) {
		t.Fatal("Set retained caller-owned data")
	}
	copy := s.Snapshot()
	copy.Subagents.Visibility["codex"][0] = "changed again"
	copy.Subagents.HideFooter["codex"] = false
	if !s.Snapshot().Subagents.Equal(want) {
		t.Fatal("Snapshot exposed owned data")
	}
	closeStore(t, s)
	if !openStore(t, name).Snapshot().Subagents.Equal(want) {
		t.Fatal("round trip failed")
	}
	m := obj(disk(t, name)["subagents"])
	if m["future"] == nil || obj(m["visibility"])["Bad"] == nil || string(obj(m["visibility"])["future"]) != "42" ||
		obj(m["visibilityKept"])["Bad"] == nil || string(obj(m["visibilityKept"])["future"]) != "7" {
		t.Fatal("unknown fields lost")
	}
	s = openStore(t, name)
	s.Set(Snapshot{})
	closeStore(t, s)
	wantRaw := `{"future":{"keep":true},"visibility":{"Bad":[],"future":42},"visibilityKept":{"Bad":[],"future":7}}`
	if !sameJSON(disk(t, name)["subagents"], json.RawMessage(wantRaw)) {
		t.Fatalf("reset: %s", disk(t, name)["subagents"])
	}
}

func TestSubagentsVisibilityPresenceAndValidation(t *testing.T) {
	for _, tc := range []struct {
		data string
		want map[string][]string
	}{
		{`{}`, nil}, {`{"claude":null}`, nil}, {`{"claude":[1]}`, nil}, {`{"claude":["a",null]}`, nil},
		{`{"claude":[]}`, map[string][]string{"claude": {}}},
		{`{"a_b-1":["codex/a"],"Upper":[],"1bad":[],"":[]}`, map[string][]string{"a_b-1": {"codex/a"}}},
	} {
		got := decodeSubagents(json.RawMessage(`{"visibility":` + tc.data + `}`))
		if !reflect.DeepEqual(got.Visibility, tc.want) {
			t.Errorf("%s: %#v", tc.data, got.Visibility)
		}
	}
	a := Subagents{Visibility: map[string][]string{"claude": nil}}
	b := Subagents{Visibility: map[string][]string{"claude": {}}}
	if a.Equal(b) || a.Equal(Subagents{}) || b.Equal(Subagents{}) {
		t.Fatal("visibility presence ignored")
	}
	for _, tc := range []string{
		`{"enabled":1,"systemPrompt":42,"maxRunning":0,"autoClose":"1m","hideFooter":{"claude":false,"codex":"true"}}`,
		`{"maxRunning":9,"systemPrompt":"a\u0000b","autoClose":null}`, `{"maxRunning":1.5}`, `{"systemPrompt":"` + strings.Repeat("a", proto.MaxSpawnSystemBytes+1) + `"}`,
	} {
		if !decodeSubagents(json.RawMessage(tc)).Equal(Subagents{}) {
			t.Fatalf("invalid values accepted: %.100s", tc)
		}
	}
	for _, auto := range []string{"off", "5m", "15m", "60m"} {
		if got := decodeSubagents(raw(map[string]any{"autoClose": auto, "maxRunning": 8})); got.AutoClose != Of(auto) || got.MaxRunning != Of(8) {
			t.Fatal("valid boundary rejected")
		}
	}
	if validSystem(string([]byte{0xff})) {
		t.Fatal("invalid UTF-8 accepted")
	}
}

func TestSubagentsDefaultsOmitted(t *testing.T) {
	for _, v := range []Subagents{{}, {Enabled: Of(true), SystemPrompt: Of(""), MaxRunning: Of(8), AutoClose: Of("off"), CloseEndedTabs: Of(true), Unattended: Of(true), QuietRemind: Of(true), HideFooter: map[string]bool{"codex": false}}} {
		fields := object{}
		putSubagents(fields, v)
		if len(fields) != 0 {
			t.Fatalf("defaults written: %s", raw(fields))
		}
	}
}

// Closing a child's tab as it ends is on when nothing says otherwise, so only off is
// written (ADR-0019), and anything but a boolean counts as nothing.
func TestSubagentsCloseEndedTabs(t *testing.T) {
	if got := decodeSubagents(raw(map[string]any{})).CloseEndedTabs; got.Present {
		t.Fatalf("absent decoded as %+v", got)
	}
	if got := decodeSubagents(raw(map[string]any{"closeEndedTabs": "no"})).CloseEndedTabs; got.Present {
		t.Fatalf("a string decoded as %+v", got)
	}
	got := decodeSubagents(raw(map[string]any{"closeEndedTabs": false})).CloseEndedTabs
	if !got.Present || got.V {
		t.Fatalf("off decoded as %+v", got)
	}
	fields := object{}
	putSubagents(fields, Subagents{CloseEndedTabs: Of(false)})
	if back := decodeSubagents(fields["subagents"]).CloseEndedTabs; !back.Present || back.V {
		t.Fatalf("off written as %s", raw(fields))
	}
	if (Subagents{CloseEndedTabs: Of(false)}).Equal(Subagents{}) {
		t.Fatal("Equal missed the field")
	}
}

// Starting auto presets with no device online is on when nothing says
// otherwise, so only off is written (ADR-0097).
func TestSubagentsUnattended(t *testing.T) {
	if got := decodeSubagents(raw(map[string]any{})).Unattended; got.Present {
		t.Fatalf("absent decoded as %+v", got)
	}
	if got := decodeSubagents(raw(map[string]any{"unattended": "no"})).Unattended; got.Present {
		t.Fatalf("a string decoded as %+v", got)
	}
	fields := object{}
	putSubagents(fields, Subagents{Unattended: Of(false)})
	if back := decodeSubagents(fields["subagents"]).Unattended; !back.Present || back.V {
		t.Fatalf("off written as %s", raw(fields))
	}
	if (Subagents{Unattended: Of(false)}).Equal(Subagents{}) {
		t.Fatal("Equal missed the field")
	}
}

// Waking the delegating agent after a quiet half hour is on when nothing says
// otherwise, so only off is written (ADR-0125).
func TestSubagentsQuietRemind(t *testing.T) {
	if got := decodeSubagents(raw(map[string]any{})).QuietRemind; got.Present {
		t.Fatalf("absent decoded as %+v", got)
	}
	if got := decodeSubagents(raw(map[string]any{"quietRemind": 0})).QuietRemind; got.Present {
		t.Fatalf("a number decoded as %+v", got)
	}
	fields := object{}
	putSubagents(fields, Subagents{QuietRemind: Of(false)})
	if back := decodeSubagents(fields["subagents"]).QuietRemind; !back.Present || back.V {
		t.Fatalf("off written as %s", raw(fields))
	}
	if (Subagents{QuietRemind: Of(false)}).Equal(Subagents{}) {
		t.Fatal("Equal missed the field")
	}
}

// What the page does not understand under hideFooter stays, as a value this version
// could not have written; the booleans are the page's to rewrite.
func TestHideFooterKeepsOtherValues(t *testing.T) {
	name := filepath.Join(t.TempDir(), "settings.json")
	file(t, name, `{"subagents":{"hideFooter":{"codex":"true","future":{"x":1},"claude":true,"pi":false}}}`)
	s := openStore(t, name)
	v := s.Snapshot()
	if !v.Subagents.Equal(Subagents{HideFooter: map[string]bool{"claude": true}}) {
		t.Fatalf("decoded %+v", v.Subagents)
	}
	v.Subagents.HideFooter = map[string]bool{"pi": true}
	s.Set(v)
	closeStore(t, s)
	var footer map[string]any
	var section object
	if err := json.Unmarshal(disk(t, name)["subagents"], &section); err != nil {
		t.Fatal(err)
	}
	if err := json.Unmarshal(section["hideFooter"], &footer); err != nil {
		t.Fatal(err)
	}
	want := map[string]any{"codex": "true", "future": map[string]any{"x": float64(1)}, "pi": true}
	if !reflect.DeepEqual(footer, want) {
		t.Fatalf("hideFooter on disk: %v", footer)
	}
}
