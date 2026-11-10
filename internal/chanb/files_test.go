package chanb

import (
	"context"
	"encoding/json"
	"reflect"
	"testing"

	"phroura/internal/proto"
)

func TestFileCalls(t *testing.T) {
	pane, resolved, content := "%3", "/repo/file", "untrusted-content"
	remoteErr := proto.Errorf(proto.CodeNotFound, "remote-error").With("detail", "preserved")
	tests := []struct {
		method string
		params any
		result any
		invoke func(*Client, context.Context, bool) (any, error)
	}{
		{proto.MethodPathResolve, proto.PathResolveParams{Text: "file:2", Pane: &pane},
			proto.PathResolveResult{Path: &resolved, Line: 2, Kind: "file"},
			func(c *Client, ctx context.Context, invalid bool) (any, error) {
				p := proto.PathResolveParams{Text: "file:2", Pane: &pane}
				if invalid {
					p.Text = ""
				}
				return c.PathResolve(ctx, p)
			}},
		{proto.MethodGitIgnored, proto.GitIgnoredParams{Dir: "/repo", Names: []string{"dist"}},
			proto.GitIgnoredResult{Ignored: []string{"dist"}},
			func(c *Client, ctx context.Context, invalid bool) (any, error) {
				p := proto.GitIgnoredParams{Dir: "/repo", Names: []string{"dist"}}
				if invalid {
					p.Names = []string{"../dist"}
				}
				return c.GitIgnored(ctx, p)
			}},
		{proto.MethodGitChanges, proto.GitChangesParams{Repo: "/repo", Base: "HEAD"},
			proto.GitChangesResult{Root: "/repo", Files: []proto.GitChange{{Path: "file", Status: "M"}}},
			func(c *Client, ctx context.Context, invalid bool) (any, error) {
				p := proto.GitChangesParams{Repo: "/repo", Base: "HEAD"}
				if invalid {
					p.Base = "--all"
				}
				return c.GitChanges(ctx, p)
			}},
		{proto.MethodGitFileVersions, proto.GitFileVersionsParams{Repo: "/repo", Path: "file"},
			proto.GitFileVersionsResult{New: &content},
			func(c *Client, ctx context.Context, invalid bool) (any, error) {
				p := proto.GitFileVersionsParams{Repo: "/repo", Path: "file"}
				if invalid {
					p.Path = "../file"
				}
				return c.GitFileVersions(ctx, p)
			}},
		{proto.MethodGitLog, proto.GitLogParams{Repo: "/repo", All: true, Skip: 100},
			proto.GitLogResult{Commits: []proto.GitCommit{{Hash: "c3d4", Parents: []string{"a1b2"}, Subject: "untrusted", Refs: []proto.GitRef{{Name: "main", Kind: proto.GitRefBranch, Head: true}}}}, More: true, State: "s"},
			func(c *Client, ctx context.Context, invalid bool) (any, error) {
				p := proto.GitLogParams{Repo: "/repo", All: true, Skip: 100}
				if invalid {
					p.Rev = "main"
				}
				return c.GitLog(ctx, p)
			}},
		{proto.MethodGitRefs, proto.GitRefsParams{Repo: "/repo"},
			proto.GitRefsResult{Default: "origin/main", Branches: []proto.GitBranch{{Name: "main", Hash: "a1b2", Head: true}}, Remotes: []proto.GitBranch{}},
			func(c *Client, ctx context.Context, invalid bool) (any, error) {
				p := proto.GitRefsParams{Repo: "/repo"}
				if invalid {
					p.Repo = "repo"
				}
				return c.GitRefs(ctx, p)
			}},
	}
	for _, tc := range tests {
		t.Run(tc.method, func(t *testing.T) {
			requests := make(chan json.RawMessage, 4)
			fail := make(chan bool, 2)
			fail <- false
			fail <- true
			f := newFake(func(_ context.Context, req *proto.Request) (any, error) {
				if req.Method == proto.MethodHello {
					return helloResult(false), nil
				}
				if req.Method != tc.method {
					t.Errorf("unexpected method %s", req.Method)
				}
				requests <- req.Params
				if <-fail {
					return nil, remoteErr
				}
				return tc.result, nil
			})
			r := newRecorder()
			o := r.options()
			o.Dial = f.dial
			ctx := testContext(t)
			c := Start(ctx, nil, o)
			defer func() { c.Close(); f.stopped(t) }()
			r.state(t, Ready)
			got, err := tc.invoke(c, ctx, false)
			if err != nil || !reflect.DeepEqual(got, tc.result) {
				t.Fatalf("result=%+v err=%v", got, err)
			}
			var actual, expected any
			json.Unmarshal(receive(t, requests), &actual)
			raw, _ := json.Marshal(tc.params)
			json.Unmarshal(raw, &expected)
			if !reflect.DeepEqual(actual, expected) {
				t.Fatalf("params=%v want=%v", actual, expected)
			}
			_, err = tc.invoke(c, ctx, false)
			if !reflect.DeepEqual(err, remoteErr) {
				t.Fatalf("remote error changed: %v", err)
			}
			receive(t, requests)
			_, err = tc.invoke(c, ctx, true)
			assertCode(t, err, proto.CodeInvalidParams)
			select {
			case <-requests:
				t.Fatal("sent invalid params")
			default:
			}
			c.Close()
			_, err = tc.invoke(c, ctx, false)
			assertCode(t, err, proto.CodeNotReady)
		})
	}
}
