package localsettings

import (
	"encoding/json"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"phroura/internal/proto"
)

func TestAlwaysAllowedStrictValidation(t *testing.T) {
	for _, entry := range []string{
		`null`, `[42]`, `{"host":"devbox","key":"a"}`,
		`{"host":"devbox","method":"preview.open","key":"a","future":"narrower"}`,
		`{"host":"devbox","method":"preview.open","key":"a","key":null}`,
		`{"host":"devbox","host":null,"method":"preview.open","key":"a"}`,
		`{"host":"devbox","method":"preview.open","method":null,"key":"a"}`,
		`{"host":false,"method":"preview.open","key":"a"}`,
		`{"host":"devbox","method":42,"key":"a"}`,
		`{"host":"devbox","method":"preview.open","key":{}}`,
		`{"host":"","method":"preview.open","key":"a"}`,
		`{"host":"dev\u2003box","method":"preview.open","key":"a"}`,
		`{"host":"dev\u007fbox","method":"preview.open","key":"a"}`,
		`{"host":"` + strings.Repeat("h", 256) + `","method":"preview.open","key":"a"}`,
		`{"host":"devbox","method":"agent.spawn","key":"a"}`,
		`{"host":"devbox","method":"preview.open","key":""}`,
		`{"host":"devbox","method":"preview.open","key":"a\u0085b"}`,
		`{"host":"devbox","method":"preview.open","key":"` + strings.Repeat("é", 2049) + `"}`,
		`{"host":"devbox","method":"file.download","key":"out"}`,
		`{"host":"devbox","method":"file.download","key":"/a/../out"}`,
		`{"host":"devbox","method":"file.download","key":"/out/"}`,
		"{\"host\":\"devbox\",\"method\":\"preview.open\",\"key\":\"a\xff\"}",
	} {
		if _, ok := decodeAlwaysAllowedEntry(json.RawMessage(entry)); ok {
			t.Errorf("invalid entry recognized: %.120q", entry)
		}
	}
	for _, g := range []AlwaysAllowed{
		{strings.Repeat("h", 255), proto.MethodPreviewOpen, strings.Repeat("é", 2048)},
		{"开发机", proto.MethodPreviewScreenshot, "[::1]:8080"},
		{"devbox", proto.MethodTunnelOpen, "db.example"},
		{"devbox", proto.MethodFileDownload, "/srv/project/out files"},
		{"devbox", proto.MethodBrowserAttach, "*"},
		{"devbox", proto.MethodBrowserNavigate, "nas.local"},
	} {
		if got, ok := decodeAlwaysAllowedEntry(raw(g)); !ok || got != g {
			t.Fatalf("valid entry decoded as %+v, %v", got, ok)
		}
	}
	duplicate := json.RawMessage(`{"host":"old","host":"devbox","method":false,"method":"preview.open","key":null,"key":"example.org"}`)
	if got, ok := decodeAlwaysAllowedEntry(duplicate); !ok || got != (AlwaysAllowed{"devbox", proto.MethodPreviewOpen, "example.org"}) {
		t.Fatalf("last values decoded as %+v, %v", got, ok)
	}
}

func TestAlwaysAllowedRoundTripAndFutureEntries(t *testing.T) {
	name := filepath.Join(t.TempDir(), "settings.json")
	known := `{"host":"devbox","method":"file.download","key":"/srv/out"}`
	future := `{"host": "devbox", "method": "file.download", "key": "/srv/out", "extension": ".pdf"}`
	invalid := `{"host":"devbox","method":"preview.open","key":"a","key":null}`
	file(t, name, `{"alwaysAllowed":[`+known+`,`+future+`,`+known+`,`+invalid+`]}`)
	s := openStore(t, name)
	v := s.Snapshot()
	want := AlwaysAllowed{"devbox", proto.MethodFileDownload, "/srv/out"}
	if !slices.Equal(v.AlwaysAllowed, []AlwaysAllowed{want}) {
		t.Fatalf("decoded %+v", v.AlwaysAllowed)
	}
	v.AlwaysAllowed = append(v.AlwaysAllowed, want)
	s.Set(v)
	v.AlwaysAllowed[0].Key = "/changed"
	snapshot := s.Snapshot()
	if !slices.Equal(snapshot.AlwaysAllowed, []AlwaysAllowed{want}) ||
		snapshot.Equal(Snapshot{}) || (Snapshot{}).Equal(Snapshot{AlwaysAllowed: []AlwaysAllowed{}}) {
		t.Fatal("store retained caller's grants, failed to deduplicate, or Equal ignored grants")
	}
	snapshot.AlwaysAllowed[0].Key = "/changed"
	if !slices.Equal(s.Snapshot().AlwaysAllowed, []AlwaysAllowed{want}) {
		t.Fatal("Snapshot exposed the store's grants")
	}
	closeStore(t, s)
	s = openStore(t, name)
	if !slices.Equal(s.Snapshot().AlwaysAllowed, []AlwaysAllowed{want}) {
		t.Fatal("round trip changed known grants")
	}
	var entries []json.RawMessage
	if err := json.Unmarshal(disk(t, name)["alwaysAllowed"], &entries); err != nil || len(entries) != 3 {
		t.Fatalf("saved entries %s, %v", raw(entries), err)
	}
	s.Set(Snapshot{})
	closeStore(t, s)
	if err := json.Unmarshal(disk(t, name)["alwaysAllowed"], &entries); err != nil || len(entries) != 2 ||
		string(entries[0]) != future || string(entries[1]) != invalid {
		t.Fatalf("removal changed unknown entries: %s, %v", raw(entries), err)
	}
	if got := openStore(t, name).Snapshot().AlwaysAllowed; got != nil {
		t.Fatalf("unrecognized entries became grants: %+v", got)
	}
}

func TestAlwaysAllowedUnpairedSurrogatesStayUnreadable(t *testing.T) {
	invalid := []string{
		`{"host":"devbox","method":"file.download","key":"/out/\uD800"}`,
		`{"host":"dev\uDE00box","method":"preview.open","key":"a"}`,
		`{"host":"devbox","method":"file.download","key":"/out/\uD800\uD801"}`,
		`{"host":"devbox","method":"file.download","key":"/out/\uD800","key":"/out/b"}`,
		`{"host":"devbox","method":"preview.open","key":"a","\uD800":"future"}`,
	}
	valid := []struct{ entry, key string }{
		{`{"host":"devbox","method":"file.download","key":"/out/\uD83D\uDE00"}`, "/out/😀"},
		{`{"host":"devbox","method":"file.download","key":"/out/\uFFFD"}`, "/out/�"},
		{`{"host":"devbox","method":"file.download","key":"/out/\\uD800"}`, `/out/\uD800`},
	}
	entries := slices.Clone(invalid)
	var want []AlwaysAllowed
	for _, tc := range valid {
		entries = append(entries, tc.entry)
		want = append(want, AlwaysAllowed{"devbox", proto.MethodFileDownload, tc.key})
	}
	name := filepath.Join(t.TempDir(), "settings.json")
	file(t, name, `{"alwaysAllowed":[`+strings.Join(entries, ",")+`]}`)
	s := openStore(t, name)
	if got := s.Snapshot().AlwaysAllowed; !slices.Equal(got, want) {
		t.Fatalf("decoded grants %+v, want %+v", got, want)
	}
	s.Set(Snapshot{})
	closeStore(t, s)
	var saved []json.RawMessage
	if err := json.Unmarshal(disk(t, name)["alwaysAllowed"], &saved); err != nil || len(saved) != len(invalid) {
		t.Fatalf("unknown entry count %d, decode error %v", len(saved), err)
	}
	for i, entry := range saved {
		if string(entry) != invalid[i] {
			t.Fatalf("unknown entry %d changed bytes", i)
		}
	}
}
