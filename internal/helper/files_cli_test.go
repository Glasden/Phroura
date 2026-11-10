package helper

import (
	"context"
	"encoding/json"
	"errors"
	"os"
	"path"
	"reflect"
	"strings"
	"testing"

	"phroura/internal/proto"
)

func TestSplitFileLocation(t *testing.T) {
	for _, tc := range []struct {
		raw, want    string
		line, column int
	}{
		{"a:b.go", "a:b.go", 0, 0}, {"a:b.go:42", "a:b.go", 42, 0}, {"a:b.go:42:7", "a:b.go", 42, 7},
		{"a:1:b:42:7", "a:1:b", 42, 7}, {"a:1:2:3", "a:1", 2, 3}, {"a:12:x", "a:12:x", 0, 0},
	} {
		p, err := splitFileLocation(tc.raw)
		if err != nil {
			t.Fatal(err)
		}
		line, col := 0, 0
		if p.Line != nil {
			line = *p.Line
		}
		if p.Column != nil {
			col = *p.Column
		}
		if p.Path != tc.want || line != tc.line || col != tc.column {
			t.Fatalf("%s: %+v %d:%d", tc.raw, p, line, col)
		}
	}
	if _, err := splitFileLocation("a:99999999999999999999999"); err == nil {
		t.Fatal("overflow accepted")
	}
}

func TestFileCLIParametersAndResults(t *testing.T) {
	dir := t.TempDir()
	filename := path.Join(dir, "a:b.txt")
	if err := os.WriteFile(filename, []byte("text"), 0o600); err != nil {
		t.Fatal(err)
	}
	fakeGit := path.Join(dir, "git")
	if err := os.WriteFile(fakeGit, []byte("#!/bin/sh\nprintf '%s\\n' '"+dir+"'\n"), 0o700); err != nil {
		t.Fatal(err)
	}
	f := newFakeTerminal(t, fakeOpts{handle: func(_ context.Context, r *proto.Request, _ *proto.Conn) (any, error) {
		switch r.Method {
		case proto.MethodFileOpen:
			return proto.FileOpenResult{}, nil
		case proto.MethodDiffOpen:
			return proto.DiffOpenResult{Files: 5}, nil
		case proto.MethodFileDownload:
			return proto.FileDownloadResult{LocalPath: `C:\Downloads\a.txt`, Size: 4}, nil
		}
		return nil, proto.Errorf(proto.CodeMethodNotFound, "unexpected method")
	}})
	env := f.env()
	env.Getwd = func() (string, error) { return dir, nil }
	env.LookPath = func(s string) (string, error) {
		if s == "git" {
			return fakeGit, nil
		}
		return "", errors.New("missing")
	}
	for _, tc := range []struct {
		args   []string
		method string
		params any
		out    string
	}{
		{[]string{"open", "a:b.txt:42:7", "--json"}, proto.MethodFileOpen, proto.FileOpenParams{Path: filename, Line: intPointer(42), Column: intPointer(7)}, "{}\n"},
		{[]string{"diff", "a:b.txt", "--base", "HEAD~1", "--staged", "--json"}, proto.MethodDiffOpen, proto.DiffOpenParams{Repo: dir, Path: "a:b.txt", Base: "HEAD~1", Staged: true}, "{\"files\":5}\n"},
		{[]string{"diff", "--commit", "HEAD~1", "--json"}, proto.MethodDiffOpen, proto.DiffOpenParams{Repo: dir, Commit: "HEAD~1"}, "{\"files\":5}\n"},
		{[]string{"diff", "--base", "main", "--head", "feat", "--json"}, proto.MethodDiffOpen, proto.DiffOpenParams{Repo: dir, Base: "main", Head: "feat"}, "{\"files\":5}\n"},
		{[]string{"diff", "--json"}, proto.MethodDiffOpen, proto.DiffOpenParams{Repo: dir}, "{\"files\":5}\n"},
		{[]string{"download", "a:b.txt", "--open", "--wait", "0", "--json"}, proto.MethodFileDownload, proto.FileDownloadParams{Path: filename, Open: true}, "{\"localPath\":\"C:\\\\Downloads\\\\a.txt\",\"size\":4}\n"},
		{[]string{"download", "a:b.txt"}, proto.MethodFileDownload, proto.FileDownloadParams{Path: filename, Wait: 60}, "saved C:\\Downloads\\a.txt (4 bytes)\n"},
		{[]string{"open", "a:b.txt"}, proto.MethodFileOpen, proto.FileOpenParams{Path: filename}, "opened in phroura\n"},
		{[]string{"diff", "a:b.txt"}, proto.MethodDiffOpen, proto.DiffOpenParams{Repo: dir, Path: "a:b.txt"}, "opened changes in phroura (5 files)\n"},
	} {
		code, out, stderr := f.runIn(t, env, tc.args...)
		if code != 0 || out != tc.out || stderr != "" {
			t.Fatalf("%v: %d %q %q, want %q", tc.args, code, out, stderr, tc.out)
		}
		f.mu.Lock()
		got := f.calls[len(f.calls)-1]
		f.mu.Unlock()
		b, _ := json.Marshal(tc.params)
		var before, after any
		json.Unmarshal(b, &before)
		json.Unmarshal(got.params, &after)
		if got.method != tc.method || !reflect.DeepEqual(before, after) {
			t.Fatalf("%v: %s %s, want %s %s", tc.args, got.method, got.params, tc.method, b)
		}
	}
}
func intPointer(n int) *int { return &n }

func TestFileCLILocalValidationNeverConnects(t *testing.T) {
	f := newFakeTerminal(t, fakeOpts{})
	env := f.env()
	env.Getwd = func() (string, error) { return t.TempDir(), nil }
	env.LookPath = func(string) (string, error) { return "", errors.New("missing git") }
	for _, tc := range []struct {
		args   []string
		code   int
		reason string
	}{
		{[]string{"open", "missing:42"}, 6, "not_found"},
		{[]string{"open", "missing:0"}, 2, "invalid_params"},
		{[]string{"diff"}, 1, "unsupported"},
		{[]string{"diff", "--base=-bad"}, 2, "invalid_params"},
		{[]string{"diff", "--commit=-bad"}, 2, "invalid_params"},
		{[]string{"diff", "--head=-bad", "--base=main"}, 2, "invalid_params"},
		{[]string{"diff", "--commit=HEAD", "--base=main"}, 2, "invalid_params"},
		{[]string{"diff", "--commit=HEAD", "--staged"}, 2, "invalid_params"},
		{[]string{"diff", "--commit=HEAD", "--head=main"}, 2, "invalid_params"},
		{[]string{"diff", "--head=HEAD"}, 2, "invalid_params"},
		{[]string{"diff", "--head=HEAD", "--base=main", "--staged"}, 2, "invalid_params"},
		{[]string{"download", "file", "--wait=601"}, 2, "--wait"},
		{[]string{"open"}, 2, "expected one path"},
	} {
		code, _, stderr := f.runIn(t, env, tc.args...)
		if code != tc.code || !strings.Contains(stderr, tc.reason) {
			t.Fatalf("%v: %d %q", tc.args, code, stderr)
		}
	}
	if n := f.cliConns(t); n != 0 {
		t.Fatalf("invalid/local request opened %d sockets", n)
	}
}

func TestDownloadCLIPendingAndWarning(t *testing.T) {
	for _, pending := range []bool{false, true} {
		f := newFakeTerminal(t, fakeOpts{handle: func(_ context.Context, r *proto.Request, _ *proto.Conn) (any, error) {
			if pending {
				if err := r.Notify(proto.NotifyRequestPending, proto.RequestPendingParams{RequestID: "rq_files", Method: proto.MethodFileDownload, Kind: proto.RequestConfirm}); err != nil {
					return nil, err
				}
				return proto.PendingResult{Pending: true, RequestID: "rq_files"}, nil
			}
			return proto.FileDownloadResult{LocalPath: `C:\Downloads\a.exe`, Size: 2, Warnings: []string{proto.ExecutableDownloadWarning}}, nil
		}})
		code, out, stderr := f.run(t, "download", "a.exe", "--open", "--wait=0")
		if pending {
			if code != 5 || !strings.Contains(out, "pending rq_files") || !strings.Contains(stderr, "waiting for user (rq_files)") {
				t.Fatalf("pending: %d %q %q", code, out, stderr)
			}
		} else if code != 0 || !strings.Contains(stderr, proto.ExecutableDownloadWarning) {
			t.Fatalf("warning: %d %q %q", code, out, stderr)
		}
	}
}

func TestOpenPrefersExistingLiteralLocation(t *testing.T) {
	dir := t.TempDir()
	f := newFakeTerminal(t, fakeOpts{handle: func(_ context.Context, r *proto.Request, _ *proto.Conn) (any, error) {
		if r.Method != proto.MethodFileOpen {
			t.Error("unexpected method")
		}
		return proto.FileOpenResult{}, nil
	}})
	env := f.env()
	env.Getwd = func() (string, error) { return dir, nil }
	for _, name := range []string{"report:2026", "file.go", "both.go", "both.go:12:3", "overflow:999999999999999999999999"} {
		if err := os.WriteFile(path.Join(dir, name), nil, 0o600); err != nil {
			t.Fatal(err)
		}
	}
	for _, tc := range []struct {
		input, want  string
		line, column *int
	}{
		{path.Join(dir, "report:2026"), "report:2026", nil, nil},
		{"file.go:12:3", "file.go", intPointer(12), intPointer(3)},
		{"both.go:12:3", "both.go:12:3", nil, nil},
		{"overflow:999999999999999999999999", "overflow:999999999999999999999999", nil, nil},
	} {
		code, _, stderr := f.runIn(t, env, "open", tc.input, "--json")
		if code != 0 || stderr != "" {
			t.Fatalf("open failed: %d %q", code, stderr)
		}
		var got proto.FileOpenParams
		if err := json.Unmarshal(f.lastCall(t).params, &got); err != nil {
			t.Fatal(err)
		}
		want := proto.FileOpenParams{Path: path.Join(dir, tc.want), Line: tc.line, Column: tc.column}
		if !reflect.DeepEqual(got, want) {
			t.Fatalf("got %+v; want %+v", got, want)
		}
	}
}
