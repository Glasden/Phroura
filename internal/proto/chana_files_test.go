package proto

import (
	"encoding/json"
	"reflect"
	"testing"
)

// Concrete JSON examples from protocol.md §5.5.
func TestChannelAFilesVectors(t *testing.T) {
	for _, tc := range []struct {
		raw   string
		value any
	}{
		{`{"path":"/home/u/proj/src/app.ts","line":42,"column":7}`, &FileOpenParams{}},
		{`{}`, &FileOpenResult{}},
		{`{"repo":"/home/u/proj","path":"src/app.ts","base":"HEAD","staged":false}`, &DiffOpenParams{}},
		{`{"files":5}`, &DiffOpenResult{}},
		{`{"path":"/home/u/proj/dist/report.pdf","open":false,"wait":0}`, &FileDownloadParams{}},
		{`{"localPath":"C:\\Users\\me\\Downloads\\report.pdf","size":12345}`, &FileDownloadResult{}},
	} {
		if err := json.Unmarshal([]byte(tc.raw), tc.value); err != nil {
			t.Fatal(err)
		}
		if v, ok := tc.value.(interface{ Validate() *Error }); ok {
			if err := v.Validate(); err != nil {
				t.Fatal(err)
			}
		}
		b, err := json.Marshal(tc.value)
		if err != nil {
			t.Fatal(err)
		}
		var before, after any
		json.Unmarshal([]byte(tc.raw), &before)
		json.Unmarshal(b, &after)
		if !reflect.DeepEqual(before, after) {
			t.Fatalf("%s != %s", tc.raw, b)
		}
	}
}

func TestChannelAFilesValidation(t *testing.T) {
	zero, negative, one := 0, -1, 1
	for _, p := range []interface{ Validate() *Error }{
		FileOpenParams{Path: "relative"}, FileOpenParams{Path: "/a\x00"}, FileOpenParams{Path: "/a", Line: &zero}, FileOpenParams{Path: "/a", Column: &negative},
		DiffOpenParams{}, DiffOpenParams{Repo: "/r", Path: "/a"}, DiffOpenParams{Repo: "/r", Path: "a/../b"}, DiffOpenParams{Repo: "/r", Path: "a\x00"},
		DiffOpenParams{Repo: "/r", Base: "-x"}, DiffOpenParams{Repo: "/r", Base: "HEAD:a"}, DiffOpenParams{Repo: "/r", Base: "HEAD\t"},
		DiffOpenParams{Repo: "/r", Commit: "-x"}, DiffOpenParams{Repo: "/r", Commit: "a:b"}, DiffOpenParams{Repo: "/r", Commit: "HEAD", Base: "main"},
		DiffOpenParams{Repo: "/r", Commit: "HEAD", Head: "feat"}, DiffOpenParams{Repo: "/r", Commit: "HEAD", Staged: true},
		DiffOpenParams{Repo: "/r", Head: "feat"}, DiffOpenParams{Repo: "/r", Base: "main", Head: "feat", Staged: true}, DiffOpenParams{Repo: "/r", Base: "main", Head: "a b"},
		FileDownloadParams{Path: "a"}, FileDownloadParams{Path: "/a\x00"}, FileDownloadParams{Path: "/a", Wait: -1}, FileDownloadParams{Path: "/a", Wait: 601},
	} {
		if err := p.Validate(); err == nil || err.Code != CodeInvalidParams {
			t.Fatalf("%#v: %v", p, err)
		}
	}
	for _, p := range []interface{ Validate() *Error }{FileOpenParams{Path: "/a:b", Line: &one}, DiffOpenParams{Repo: "/r", Path: ".", Base: "@{u}"}, DiffOpenParams{Repo: "/r", Commit: "HEAD~1", Path: "src"}, DiffOpenParams{Repo: "/r", Base: "main", Head: "feat"}, FileDownloadParams{Path: "/a", Wait: 600}} {
		if err := p.Validate(); err != nil {
			t.Fatal(err)
		}
	}
	for _, p := range []string{"/a.XeX.exe", "/a.PS1", "/a.msix", "/a.exe. "} {
		if !ExecutablePath(p) {
			t.Fatal(p)
		}
	}
	if ExecutablePath("/a.pdf") || ExecutablePath("/a") {
		t.Fatal("ordinary file classified executable")
	}
}

// A commit is listed as its head with no base, a comparison with both
// ends (§5.5, §6.8).
func TestDiffOpenChanges(t *testing.T) {
	for _, tc := range []struct {
		p    DiffOpenParams
		want GitChangesParams
	}{
		{DiffOpenParams{Repo: "/r", Base: "main"}, GitChangesParams{Repo: "/r", Base: "main"}},
		{DiffOpenParams{Repo: "/r", Commit: "a1b2c3d"}, GitChangesParams{Repo: "/r", Head: "a1b2c3d"}},
		{DiffOpenParams{Repo: "/r", Base: "main", Head: "feat"}, GitChangesParams{Repo: "/r", Base: "main", Head: "feat"}},
	} {
		if got := tc.p.Changes(); got != tc.want {
			t.Errorf("%+v lists %+v, want %+v", tc.p, got, tc.want)
		}
	}
}
