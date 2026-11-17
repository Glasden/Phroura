package localsettings

import (
	"encoding/json"
	"path/filepath"
	"slices"
	"strings"
	"testing"
)

func TestSpawnPlacesRoundTripOwnershipAndFutureEntries(t *testing.T) {
	name := filepath.Join(t.TempDir(), "settings.json")
	future := `{"host":"devbox","repo":"/srv/repo/.git","only":"subdir"}`
	file(t, name, `{"subagents":{"allowedPlaces":[`+future+`,{"host":"devbox","repo":"/srv/repo/.git"},{"host":"devbox","dir":"/srv/scratch"},{"host":"devbox","repo":"/srv/repo/.git"}]}}`)
	s := openStore(t, name)
	want := []SpawnPlace{{Host: "devbox", Repo: "/srv/repo/.git"}, {Host: "devbox", Dir: "/srv/scratch"}}
	v := s.Snapshot()
	if !slices.Equal(v.Subagents.Places, want) {
		t.Fatalf("decoded: %+v", v.Subagents.Places)
	}
	s.Set(v)
	v.Subagents.Places[0].Host = "mutated"
	if !slices.Equal(s.Snapshot().Subagents.Places, want) {
		t.Fatal("Set retained caller-owned places")
	}
	v = s.Snapshot()
	v.Subagents.Places[0].Repo = "/mutated"
	if !slices.Equal(s.Snapshot().Subagents.Places, want) {
		t.Fatal("Snapshot exposed owned places")
	}
	closeStore(t, s)
	if !slices.Equal(openStore(t, name).Snapshot().Subagents.Places, want) {
		t.Fatal("round trip changed places")
	}
	var entries []json.RawMessage
	_ = json.Unmarshal(obj(disk(t, name)["subagents"])["allowedPlaces"], &entries)
	if len(entries) != 3 || !sameJSON(entries[0], json.RawMessage(future)) {
		t.Fatalf("future entry lost: %s", raw(entries))
	}
	// Removing every recognized grant must leave the unknown entry intact.
	s = openStore(t, name)
	s.Set(Snapshot{})
	closeStore(t, s)
	_ = json.Unmarshal(obj(disk(t, name)["subagents"])["allowedPlaces"], &entries)
	if len(entries) != 1 || !sameJSON(entries[0], json.RawMessage(future)) || openStore(t, name).Snapshot().Subagents.Places != nil {
		t.Fatal("future entry became effective or was discarded")
	}
}

func TestSpawnPlacesStrictValidation(t *testing.T) {
	for _, entry := range []string{
		`null`, `42`, `[]`, `{}`, `{"repo":"/a"}`, `{"host":"h"}`,
		`{"host":"h","repo":"/a","dir":"/b"}`, `{"host":"h","repo":"/a","dir":""}`,
		`{"host":"h","repo":"/a","future":true}`, `{"host":"h","repo":null}`,
		`{"host":"h","repo":"/srv/r/.git","repo":null}`, `{"host":"h","host":null,"repo":"/a"}`,
		`{"host":"h","dir":"/a","dir":null}`, `{"host":"h","repo":null,"repo":"/a","dir":"/b"}`,
		`{"host":42,"repo":"/a"}`, `{"host":"h","dir":true}`,
		`{"host":"","repo":"/a"}`, `{"host":"h x","repo":"/a"}`,
		`{"host":"h\t","repo":"/a"}`, `{"host":"h\u007f","repo":"/a"}`,
		`{"host":"h\u2003","repo":"/a"}`, `{"host":"h\u0000","repo":"/a"}`,
		`{"host":"h","dir":"relative"}`, `{"host":"h","dir":"/a/../b"}`,
		`{"host":"h","dir":"//a"}`, `{"host":"h","dir":"/a/"}`, `{"host":"h","dir":"/a\u0000b"}`,
		`{"host":"` + strings.Repeat("h", 256) + `","repo":"/a"}`,
		`{"host":"h","dir":"/` + strings.Repeat("a", 4096) + `"}`,
		"{\"host\":\"h\xff\",\"dir\":\"/a\"}", "{\"host\":\"h\",\"dir\":\"/a\xff\"}",
	} {
		if _, ok := decodeSpawnPlace(json.RawMessage(entry)); ok {
			t.Errorf("invalid entry accepted: %.100s", entry)
		}
	}
	for _, p := range []SpawnPlace{{Host: strings.Repeat("h", 255), Repo: "/"}, {Host: "开发机", Dir: "/" + strings.Repeat("a", 4095)}} {
		if _, ok := decodeSpawnPlace(raw(p)); !ok {
			t.Fatal("valid boundary rejected")
		}
	}
	for _, invalid := range []string{`null`, `{}`, `42`, `[{"host":"h","dir":"/a","future":true}]`} {
		if decodeSpawnPlaces(json.RawMessage(invalid)) != nil {
			t.Fatal("invalid list granted a place")
		}
	}
}

func TestSpawnPlacesEqualAndRemoval(t *testing.T) {
	if (Subagents{}).Equal(Subagents{Places: []SpawnPlace{}}) ||
		(Subagents{Places: []SpawnPlace{{Host: "h", Dir: "/a"}}}).Equal(Subagents{Places: []SpawnPlace{{Host: "other", Dir: "/a"}}}) {
		t.Fatal("Equal missed places or their presence")
	}
	fields := object{"subagents": raw(map[string]any{"allowedPlaces": []SpawnPlace{{Host: "h", Dir: "/a"}}})}
	putSubagents(fields, Subagents{})
	if fields["subagents"] != nil {
		t.Fatalf("removed places survived: %s", raw(fields))
	}
}
