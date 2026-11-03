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
		FileDownloadParams{Path: "a"}, FileDownloadParams{Path: "/a\x00"}, FileDownloadParams{Path: "/a", Wait: -1}, FileDownloadParams{Path: "/a", Wait: 601},
	} {
		if err := p.Validate(); err == nil || err.Code != CodeInvalidParams {
			t.Fatalf("%#v: %v", p, err)
		}
	}
	for _, p := range []interface{ Validate() *Error }{FileOpenParams{Path: "/a:b", Line: &one}, DiffOpenParams{Repo: "/r", Path: ".", Base: "@{u}"}, FileDownloadParams{Path: "/a", Wait: 600}} {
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
