package proto

import (
	"encoding/json"
	"reflect"
	"strings"
	"testing"
)

// JSON values are the concrete examples in protocol.md §6.4, §6.6 and
// §6.8–6.10; schematic [Port] lists are covered by the Port example.
func TestRemainingChannelBVectors(t *testing.T) {
	tests := []struct {
		raw   string
		value any
	}{
		{`{"intervalMs":1500}`, &PortsSubscribeParams{}},
		{`{"port":5173,"host":"127.0.0.1","family":"ipv4","pid":51234,"process":"node","cmdline":"node /home/u/proj/web/node_modules/.bin/vite --port 5173","cwd":"/home/u/proj/web","tmuxPane":"%3","since":"2026-10-31T12:00:00Z"}`, &Port{}},
		{`{"added":[],"removed":[{"port":5173,"host":"127.0.0.1"}]}`, &PortsChangedParams{}},
		{`{"text":"src/app.ts:42:7","pane":"%3","cwd":null}`, &PathResolveParams{}},
		{`{"path":"/home/u/proj/src/app.ts","line":42,"column":7,"kind":"file"}`, &PathResolveResult{}},
		{`{"path":null}`, &PathResolveResult{}},
		{`{"dir":"/home/u/proj/src","names":["dist","app.log","main.go"]}`, &GitIgnoredParams{}},
		{`{"ignored":["dist","app.log"]}`, &GitIgnoredResult{}},
		{`{"repo":"/home/u/proj","base":"HEAD"}`, &GitChangesParams{}},
		{`{"root":"/home/u/proj","branch":"main","head":"a1b2c3d…","files":[{"path":"src/app.ts","status":"M","oldPath":null,"staged":false,"additions":3,"deletions":1},{"path":"src/new.ts","status":"?","oldPath":null,"staged":false,"additions":20,"deletions":0}]}`, &GitChangesResult{}},
		{`{"repo":"/home/u/proj","path":"src/app.ts","base":"HEAD","staged":false}`, &GitFileVersionsParams{}},
		{`{"old":"…","new":"…","binary":false,"truncated":false}`, &GitFileVersionsResult{}},
		{`{"repo":"/home/u/proj/src"}`, &GitWorktreesParams{}},
		{`{"current":"/home/u/proj-feat","worktrees":[{"path":"/home/u/proj","branch":"main","head":"a1b2c3d…","main":true,"changes":0,"state":"9f86d081…"},{"path":"/home/u/proj-feat","branch":"feat","head":"c3d4e5f…","main":false,"changes":3,"state":"2c26b46b…","createdAt":"2026-10-30T08:00:00Z"},{"path":"/home/u/proj-old","branch":"","head":"e5f6a7b…","main":false,"changes":null,"state":null}]}`, &GitWorktreesResult{}},
		{`{"path":"/home/u/proj","debounceMs":300,"ignore":[".git","node_modules","dist"]}`, &FSWatchParams{}},
		{`{"path":"/home/u/proj/src","recursive":false}`, &FSWatchParams{}},
		{`{"watchId":"w_1","mode":"inotify"}`, &FSWatchResult{}},
		{`{"watchId":"w_1","paths":["src/app.ts"],"overflow":false}`, &FSChangedParams{}},
		{`{"watchId":"w_1"}`, &FSUnwatchParams{}},
		{`{"watchId":"w_1","paths":[],"overflow":true,"ended":true}`, &FSChangedParams{}},
		{`{"root":"/home/u/proj","branch":"main","head":null,"files":[],"truncated":true}`, &GitChangesResult{}},
		{`{"scope":"ph-web-1","name":"OPENAI_API_KEY","value":"sk-…","why":"…","ttl":86400}`, &SecretStoreParams{}},
		{`{"path":"/dev/shm/phroura-1000/secrets/ph-web-1/OPENAI_API_KEY","expiresAt":"2026-11-01T20:30:00Z"}`, &SecretStoreResult{}},
		{`{"scope":"ph-web-1","name":"OPENAI_API_KEY"}`, &SecretDeleteParams{}},
		{`{"deleted":1}`, &SecretDeleteResult{}},
		{`{}`, &SecretListParams{}},
		{`{"secrets":[{"scope":"ph-web-1","name":"OPENAI_API_KEY","why":"…","createdAt":"…","expiresAt":"…"}]}`, &SecretListResult{}},
	}
	for _, tc := range tests {
		if err := json.Unmarshal([]byte(tc.raw), tc.value); err != nil {
			t.Fatal(err)
		}
		if v, ok := tc.value.(interface{ Validate() *Error }); ok {
			if e := v.Validate(); e != nil {
				t.Fatalf("%T: %v", tc.value, e)
			}
		}
		out, err := json.Marshal(tc.value)
		if err != nil {
			t.Fatal(err)
		}
		var before, after any
		json.Unmarshal([]byte(tc.raw), &before)
		json.Unmarshal(out, &after)
		if !reflect.DeepEqual(before, after) {
			t.Errorf("%T roundtrip: %s != %s", tc.value, out, tc.raw)
		}
	}
}
func TestRemainingChannelBValidation(t *testing.T) {
	cwd, pane := "/tmp", "%3"
	invalid := []interface{ Validate() *Error }{
		&PortsSubscribeParams{IntervalMs: 499}, &PortsSubscribeParams{IntervalMs: 10001},
		&PathResolveParams{Text: "a"}, &PathResolveParams{Text: "a", Pane: ptr("%3;kill-server")}, &PathResolveParams{Text: strings.Repeat("x", 4097), CWD: &cwd},
		&GitChangesParams{Repo: "relative"}, &GitChangesParams{Repo: "/tmp", Base: "--all"}, &GitChangesParams{Repo: "/tmp", Base: "HEAD:x"},
		&GitFileVersionsParams{Repo: "/tmp", Path: "../x"}, &GitFileVersionsParams{Repo: "/tmp", Path: "/x"}, &GitFileVersionsParams{Repo: "/tmp", Path: "a/../../x"}, &GitFileVersionsParams{Repo: "/tmp", Path: "a/../b"},
		&FSWatchParams{Path: "/tmp", DebounceMs: -1}, &FSWatchParams{Path: "/tmp", Ignore: []string{"a/b"}}, &FSUnwatchParams{WatchID: "w_0"},
		&SecretStoreParams{Scope: "global", Name: "A", Value: "x\x00"}, &SecretStoreParams{Scope: "bad.name", Name: "A"}, &SecretStoreParams{Scope: "global", Name: "-A"}, &SecretStoreParams{Scope: "global", Name: "A", TTL: MaxSecretTTL + 1}, &SecretDeleteParams{},
	}
	for _, p := range invalid {
		if e := p.Validate(); e == nil || e.Code != CodeInvalidParams {
			t.Errorf("%T: %v", p, e)
		}
	}
	for _, p := range []interface{ Validate() *Error }{&PortsSubscribeParams{}, &PathResolveParams{Text: "a", Pane: &pane}, &FSWatchParams{Path: "/tmp"}, &SecretStoreParams{Scope: "global", Name: "A"}} {
		if e := p.Validate(); e != nil {
			t.Fatal(e)
		}
	}
}
func ptr(s string) *string { return &s }

func TestExplicitTTLAndUpstreamRevision(t *testing.T) {
	for _, raw := range []string{`{"scope":"global","name":"KEY","ttl":0}`, `{"scope":"global","name":"KEY","ttl":null}`} {
		var p SecretStoreParams
		if err := json.Unmarshal([]byte(raw), &p); err != nil {
			t.Fatal(err)
		}
		if e := p.Validate(); e == nil {
			t.Fatal("explicit zero/null TTL accepted")
		}
	}
	var p SecretStoreParams
	if err := json.Unmarshal([]byte(`{"scope":"global","name":"KEY"}`), &p); err != nil || p.Validate() != nil || p.Lifetime() != 86400 {
		t.Fatal("missing TTL did not default")
	}
	revision := GitChangesParams{Repo: "/tmp", Base: "@{u}"}
	if e := revision.Validate(); e != nil {
		t.Fatal(e)
	}
}

func TestWatchEmptyIgnoreAndExplicitDebounce(t *testing.T) {
	p := FSWatchParams{Path: "/tmp", Ignore: []string{}}
	encoded, err := json.Marshal(p)
	if err != nil || !strings.Contains(string(encoded), `"ignore":[]`) {
		t.Fatalf("empty ignore: %s %v", encoded, err)
	}
	var decoded FSWatchParams
	if err := json.Unmarshal(encoded, &decoded); err != nil || decoded.Ignore == nil || decoded.Validate() != nil {
		t.Fatal("explicit empty ignore was lost")
	}
	if err := json.Unmarshal([]byte(`{"path":"/tmp","debounceMs":0}`), &decoded); err != nil {
		t.Fatal(err)
	}
	if e := decoded.Validate(); e == nil {
		t.Fatal("explicit zero debounce accepted")
	}
}

func TestWatchRecursiveDefaultAndEncoding(t *testing.T) {
	for _, tc := range []struct {
		raw  string
		want bool
	}{
		{`{"path":"/tmp"}`, true},
		{`{"path":"/tmp","recursive":true}`, true},
		{`{"path":"/tmp","recursive":false}`, false},
	} {
		var p FSWatchParams
		if err := json.Unmarshal([]byte(tc.raw), &p); err != nil || p.IsRecursive() != tc.want {
			t.Fatalf("decode %s: %+v %v", tc.raw, p, err)
		}
		out, err := json.Marshal(p)
		if err != nil || string(out) != tc.raw {
			t.Fatalf("roundtrip %s: %s %v", tc.raw, out, err)
		}
	}
}

func TestWatchIgnoreNameByteLimit(t *testing.T) {
	for _, tc := range []struct {
		name  string
		valid bool
	}{
		{strings.Repeat("a", 255), true},
		{strings.Repeat("a", 256), false},
		{strings.Repeat("界", 85), true},
		{strings.Repeat("界", 86), false},
	} {
		p := FSWatchParams{Path: "/tmp", Ignore: []string{tc.name}}
		if err := p.Validate(); (err == nil) != tc.valid {
			t.Fatalf("ignore bytes=%d: %v", len(tc.name), err)
		}
	}
}
