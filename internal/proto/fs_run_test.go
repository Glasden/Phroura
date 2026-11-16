package proto

import (
	"encoding/json"
	"os"
	"reflect"
	"slices"
	"strings"
	"testing"
)

// Every concrete JSON example in protocol.md §6.24, including envelopes.
func TestFSRunVectors(t *testing.T) {
	vectors := []struct {
		raw   string
		value any
	}{
		{`{"op":"remove","items":[{"path":"/home/u/proj/tmp","kind":"dir"},{"path":"/home/u/proj/out.log","kind":"file"},{"path":"/home/u/proj/latest","kind":"link"}]}`, &FSRunParams{}},
		{`{"op":"copy","to":"/home/u/proj/backup","items":[{"path":"/home/u/proj/src","kind":"dir"},{"path":"/home/u/proj/notes.md","kind":"file"}]}`, &FSRunParams{}},
		{`{"op":"copy","to":"/home/u/proj","suffix":true,"items":[{"path":"/home/u/proj/notes.md","kind":"file"}]}`, &FSRunParams{}},
		{`{"jsonrpc":"2.0","method":"fs.job","params":{"job":"fj_3","op":"copy","state":"running","entries":310,"bytes":52428800}}`, &fsJobVector{}},
		{`{"jsonrpc":"2.0","method":"fs.job","params":{"job":"fj_3","op":"copy","state":"done","entries":1842,"bytes":73400320,"elapsedMs":950,"skipped":1,"made":["/home/u/proj/backup/src","/home/u/proj/backup/notes.md"]}}`, &fsJobVector{}},
		{`{"jsonrpc":"2.0","method":"fs.job","params":{"job":"fj_4","op":"copy","state":"failed","entries":1840,"bytes":73400308,"elapsedMs":940,"failed":1,"failures":[{"path":"/home/u/proj/notes.md","reason":"exists"}],"made":["/home/u/proj/backup/src"]}}`, &fsJobVector{}},
		{`{"job":"fj_1"}`, &FSRunResult{}},
		{`{"job":"fj_1"}`, &FSCancelParams{}},
		{`{}`, &FSCancelResult{}},
		{`{"jsonrpc":"2.0","method":"fs.job","params":{"job":"fj_1","op":"remove","state":"running","entries":1200}}`, &fsJobVector{}},
		{`{"jsonrpc":"2.0","method":"fs.job","params":{"job":"fj_1","op":"remove","state":"done","entries":48211,"elapsedMs":2140}}`, &fsJobVector{}},
		{`{"jsonrpc":"2.0","method":"fs.job","params":{"job":"fj_2","op":"remove","state":"failed","entries":3,"elapsedMs":12,"failed":2,"failures":[{"path":"/home/u/proj/out.log","reason":"changed"},{"path":"/home/u/proj/tmp/cache/x","reason":"permission"}]}}`, &fsJobVector{}},
	}
	doc, err := os.ReadFile("../../docs/protocol.md")
	if err != nil {
		t.Fatal(err)
	}
	section := strings.Split(strings.Split(string(doc), "### 6.24 ")[1], "## 7.")[0]
	for _, tc := range vectors {
		if err := json.Unmarshal([]byte(tc.raw), tc.value); err != nil {
			t.Fatal(err)
		}
		if p, ok := tc.value.(interface{ Validate() *Error }); ok {
			if e := p.Validate(); e != nil {
				t.Fatal(e)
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
			t.Fatalf("roundtrip: %s != %s", out, tc.raw)
		}
		// Whitespace-independent check ties the vectors to the actual specification.
		compact := func(s string) string { return strings.Join(strings.Fields(s), "") }
		if !strings.Contains(compact(section), compact(tc.raw)) {
			t.Fatalf("example no longer in §6.24: %s", tc.raw)
		}
	}
}

type fsJobVector struct {
	JSONRPC string `json:"jsonrpc"`
	Method  string `json:"method"`
	Params  FSJob  `json:"params"`
}

func TestFSRunValidation(t *testing.T) {
	good := FSRunParams{Op: FSRunRemove, Items: []FSItem{{Path: "/a", Kind: FSKindFile}}}
	if e := good.Validate(); e != nil {
		t.Fatal(e)
	}
	for _, name := range []string{"", "relative", "/", "/a/", "/a//b", "/a/./b", "/a/../b", "/a\x00b", "/\xff", "/" + strings.Repeat("x", 16384)} {
		p := good
		p.Items = []FSItem{{Path: name, Kind: FSKindFile}}
		if e := p.Validate(); e == nil || e.Code != CodeInvalidParams {
			t.Errorf("path %q: %v", name, e)
		}
	}
	for _, kind := range []string{"", "directory", "socket"} {
		p := good
		p.Items = []FSItem{{Path: "/a", Kind: kind}}
		if e := p.Validate(); e == nil || e.Code != CodeInvalidParams {
			t.Errorf("kind %q: %v", kind, e)
		}
	}
	for _, n := range []int{0, MaxFSRunItems, MaxFSRunItems + 1} {
		p := good
		p.Items = make([]FSItem, n)
		for i := range p.Items {
			p.Items[i] = good.Items[0]
		}
		if e := p.Validate(); (e == nil) != (n == MaxFSRunItems) {
			t.Errorf("items %d: %v", n, e)
		}
	}
	for op, code := range map[string]int{"": CodeInvalidParams, "unknown": CodeInvalidParams, "copy": CodeInvalidParams} {
		p := good
		p.Op = op
		if e := p.Validate(); e == nil || e.Code != code {
			t.Errorf("op %q: %v", op, e)
		}
	}
	for _, kind := range []string{FSKindFile, FSKindDir, FSKindLink} {
		p := good
		p.Items = []FSItem{{Path: "/" + strings.Repeat("字", 5461), Kind: kind}}
		if e := p.Validate(); e != nil {
			t.Errorf("valid boundary: %v", e)
		}
	}
	for _, id := range []string{"", "fj_", "gj_1", "fj_x", "fj_1\n", "fj_" + strings.Repeat("1", 30)} {
		p := FSCancelParams{Job: id}
		if p.Validate() == nil {
			t.Errorf("accepted %q", id)
		}
	}
	for _, id := range []string{"fj_0", "fj_123", "fj_" + strings.Repeat("1", 29)} {
		if !ValidFSJobID(id) {
			t.Errorf("refused %q", id)
		}
	}
	for _, method := range []string{MethodFSRun, MethodFSCancel} {
		if !slices.Contains(ChannelBMethods, method) {
			t.Error("missing method", method)
		}
	}
}

func TestFSCopyValidation(t *testing.T) {
	for _, op := range []string{FSRunCopy, FSRunRemove} {
		for _, name := range []string{"", "a", "/", "/a", "/a/", "/a/../b", "/a//b", "/a\x00b", "/\xff", "/" + strings.Repeat("x", 16384)} {
			p := FSRunParams{Op: op, To: name, Items: []FSItem{{Path: "/home", Kind: FSKindDir}}}
			want := op == FSRunCopy && (name == "/" || name == "/a") || op == FSRunRemove && name == ""
			if err := p.Validate(); (err == nil) != want {
				t.Errorf("%s to=%q: %v", op, name, err)
			}
		}
	}
	for _, raw := range []string{
		`{"op":"remove","items":[{"path":"/a","kind":"file"}],"to":""}`,
		`{"op":"remove","items":[{"path":"/a","kind":"file"}],"suffix":false}`,
		`{"op":"remove","items":[{"path":"/a","kind":"file"}],"suffix":true}`,
	} {
		var p FSRunParams
		if err := json.Unmarshal([]byte(raw), &p); err != nil {
			t.Fatal(err)
		}
		if err := p.Validate(); err == nil || err.Code != CodeInvalidParams {
			t.Fatalf("accepted %s: %v", raw, err)
		}
	}
	p := FSRunParams{Op: FSRunRemove, Suffix: true, Items: []FSItem{{Path: "/a", Kind: FSKindFile}}}
	if p.Validate() == nil {
		t.Fatal("accepted remove suffix")
	}
	p.Op, p.To = FSRunCopy, "/"
	if err := p.Validate(); err != nil {
		t.Fatal(err)
	}
}
