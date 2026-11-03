package chana

import (
	"context"
	"slices"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"phroura/internal/proto"
)

type filesHost struct {
	downloads, opens, diffs, stats atomic.Int32
	statErr                        error
	expected                       chan DownloadInfo
}

func (f *filesHost) StatDownload(context.Context, string) (DownloadInfo, error) {
	f.stats.Add(1)
	return DownloadInfo{Size: 12345, ModTime: time.Unix(123, 0)}, f.statErr
}
func (f *filesHost) DownloadFile(_ context.Context, _ proto.FileDownloadParams, expected DownloadInfo) (proto.FileDownloadResult, error) {
	f.downloads.Add(1)
	if f.expected != nil {
		f.expected <- expected
	}
	return proto.FileDownloadResult{LocalPath: `C:\Downloads\report.pdf`, Size: 12345}, nil
}
func (f *filesHost) ShowFile(context.Context, proto.FileOpenParams, proto.Origin, *proto.SessionInfo) error {
	f.opens.Add(1)
	return nil
}
func (f *filesHost) ShowDiff(context.Context, proto.DiffOpenParams, proto.Origin, *proto.SessionInfo) (proto.DiffOpenResult, error) {
	f.diffs.Add(1)
	return proto.DiffOpenResult{Files: 5}, nil
}

func TestFileDownloadFloorAndGrantScope(t *testing.T) {
	for _, tc := range []struct {
		name, path                         string
		open, unknown, covered, executable bool
	}{
		{name: "same directory", path: "/reports/next.pdf", covered: true},
		{name: "subdirectory", path: "/reports/child/next.pdf"},
		{name: "sibling directory", path: "/reports2/next.pdf"},
		{name: "executable", path: "/reports/a.EXE", executable: true},
		{name: "cleaned executable", path: "/reports/a.e<xe", executable: true},
		{name: "open", path: "/reports/next.pdf", open: true},
		{name: "unknown origin", path: "/reports/next.pdf", unknown: true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			host := &filesHost{}
			h, cards, _ := permissionHarness(t, func(a *Channel) {
				a.opts.Downloader = host
				a.opts.Policy.SetLevel(proto.MethodFileDownload, Auto)
				if tc.unknown {
					a.opts.Session = func(proto.Origin) *proto.SessionInfo { return nil }
				}
				a.opts.Policy.remember("ph-test-1", proto.MethodFileDownload, "/reports")
			})
			c := h.helloed(t)
			var pending proto.PendingResult
			err := call(t, c, proto.MethodFileDownload, proto.FileDownloadParams{Path: tc.path, Open: tc.open}, &pending)
			if err != nil {
				t.Fatal(err)
			}
			if tc.covered {
				if pending.Pending || host.downloads.Load() != 1 {
					t.Fatal("same-directory grant was not used")
				}
				return
			}
			if !pending.Pending || host.downloads.Load() != 0 {
				t.Fatal("confirmation floor or grant boundary bypassed")
			}
			r := receiveCard(t, cards)
			if r.Size != 12345 || r.Target != tc.path {
				t.Fatalf("missing stat/card data: %+v", r)
			}
			if tc.open || tc.executable {
				if r.GrantKey != "" {
					t.Fatal("unsafe authorization memory offered")
				}
			}
			if !r.Decide(AllowAlways) {
				t.Fatal("decision rejected")
			}
			var result proto.FileDownloadResult
			if err := call(t, c, proto.MethodRequestWait, waitParams(r.ID, 1), &result); err != nil {
				t.Fatal(err)
			}
			if tc.executable && !slices.Contains(result.Warnings, proto.ExecutableDownloadWarning) {
				t.Fatal("missing executable warning")
			}
			if tc.open || tc.executable || tc.unknown {
				if len(h.a.opts.Policy.Grants()) != 1 {
					t.Fatal("unsafe authorization was remembered")
				}
				// Even a completed AllowAlways never authorizes the next open/executable.
				pending = proto.PendingResult{}
				if err := call(t, c, proto.MethodFileDownload, proto.FileDownloadParams{Path: tc.path, Open: tc.open}, &pending); err != nil || !pending.Pending {
					t.Fatalf("subsequent request bypassed confirmation: %v", err)
				}
				receiveCard(t, cards).Decide(Deny)
			}
		})
	}
	// With no existing grant, setting auto still presents a card and a safe grant.
	h, cards, _ := permissionHarness(t, func(a *Channel) {
		a.opts.Downloader = &filesHost{}
		a.opts.Policy.SetLevel(proto.MethodFileDownload, Auto)
	})
	c := h.helloed(t)
	var pending proto.PendingResult
	if err := call(t, c, proto.MethodFileDownload, proto.FileDownloadParams{Path: "/reports/a.pdf"}, &pending); err != nil || !pending.Pending {
		t.Fatalf("floor bypassed: %v", err)
	}
	r := receiveCard(t, cards)
	if r.GrantKey != "/reports" {
		t.Fatal(r.GrantKey)
	}
	r.Decide(AllowAlways)
	var result proto.FileDownloadResult
	if err := call(t, c, proto.MethodRequestWait, waitParams(r.ID, 1), &result); err != nil {
		t.Fatal(err)
	}
	pending = proto.PendingResult{}
	if err := call(t, c, proto.MethodFileDownload, proto.FileDownloadParams{Path: "/reports/b.pdf"}, &pending); err != nil || pending.Pending {
		t.Fatalf("safe directory grant was not remembered: %v", err)
	}
}

func TestFileDownloadStatAndDisabled(t *testing.T) {
	for _, code := range []int{proto.CodeUnsupported, proto.CodeNotFound, proto.CodeTransferFailed} {
		host := &filesHost{statErr: proto.Errorf(code, "stat failed")}
		h, cards, _ := permissionHarness(t, func(a *Channel) { a.opts.Downloader = host })
		c := h.helloed(t)
		err := call(t, c, proto.MethodFileDownload, proto.FileDownloadParams{Path: "/dir"}, nil)
		pe, ok := proto.AsError(err)
		if !ok || pe.Code != code {
			t.Fatalf("stat mapping: %v", err)
		}
		select {
		case <-cards:
			t.Fatal("card before successful stat")
		default:
		}
		h.a.opts.Policy.SetLevel(proto.MethodFileDownload, Disabled)
		err = call(t, c, proto.MethodFileDownload, proto.FileDownloadParams{Path: "/dir"}, nil)
		pe, ok = proto.AsError(err)
		if !ok || pe.Code != proto.CodePolicyDenied || host.stats.Load() != 1 {
			t.Fatalf("disabled did I/O: %v", err)
		}
	}
}

func TestFileMethodsAvailabilityAndRate(t *testing.T) {
	for _, enabled := range []bool{false, true} {
		host := &filesHost{}
		h := newHarness(t, nil, func(a *Channel) {
			if enabled {
				a.opts.FileOpener = host
				a.opts.DiffOpener = host
				a.opts.Downloader = host
			}
		})
		c := h.dial(t)
		reply, err := hello(t, c, testToken, proto.Version)
		if err != nil {
			t.Fatal(err)
		}
		for _, method := range []string{proto.MethodFileOpen, proto.MethodDiffOpen, proto.MethodFileDownload} {
			if slices.Contains(reply.Methods, method) != enabled {
				t.Fatal(reply.Methods)
			}
		}
		if !enabled {
			for _, method := range []string{proto.MethodFileOpen, proto.MethodDiffOpen, proto.MethodFileDownload} {
				err := call(t, c, method, struct{}{}, nil)
				pe, ok := proto.AsError(err)
				if !ok || pe.Code != proto.CodeMethodNotFound {
					t.Fatal(err)
				}
			}
			continue
		}
		for i := 0; i < 30; i++ {
			method := proto.MethodFileOpen
			var p any = proto.FileOpenParams{Path: "/a"}
			if i%2 == 0 {
				method = proto.MethodDiffOpen
				p = proto.DiffOpenParams{Repo: "/repo"}
			}
			if err := call(t, c, method, p, nil); err != nil {
				t.Fatal(err)
			}
		}
		err = call(t, c, proto.MethodFileOpen, proto.FileOpenParams{Path: "/a"}, nil)
		pe, ok := proto.AsError(err)
		if !ok || pe.Code != proto.CodeRateLimited {
			t.Fatalf("display rate bypassed: %v", err)
		}
		if host.opens.Load()+host.diffs.Load() != 30 {
			t.Fatal("unapproved display side effects")
		}
	}
}

func TestFileMethodsProtectedToken(t *testing.T) {
	host := &filesHost{}
	h := newHarness(t, nil, func(a *Channel) { a.opts.FileOpener = host })
	err := call(t, h.helloed(t), proto.MethodFileOpen, proto.FileOpenParams{Path: "/" + testToken}, nil)
	pe, ok := proto.AsError(err)
	if !ok || pe.Code != proto.CodeInvalidParams || strings.Contains(err.Error(), testToken) {
		t.Fatal("protected path accepted or leaked")
	}
	if host.opens.Load() != 0 {
		t.Fatal("protected path opened")
	}
}

func TestDownloadRetainsConfirmationMetadata(t *testing.T) {
	host := &filesHost{expected: make(chan DownloadInfo, 1)}
	h, cards, _ := permissionHarness(t, func(a *Channel) { a.opts.Downloader = host })
	c := h.helloed(t)
	var pending proto.PendingResult
	if err := call(t, c, proto.MethodFileDownload, proto.FileDownloadParams{Path: "/reports/a.pdf"}, &pending); err != nil {
		t.Fatal(err)
	}
	r := receiveCard(t, cards)
	if !r.Decide(Allow) {
		t.Fatal("approval rejected")
	}
	var result proto.FileDownloadResult
	if err := call(t, c, proto.MethodRequestWait, waitParams(r.ID, 1), &result); err != nil {
		t.Fatal(err)
	}
	expected := <-host.expected
	if expected.Size != r.Size || expected.ModTime != time.Unix(123, 0) || host.stats.Load() != 1 {
		t.Fatal("download did not retain the card's metadata")
	}
}
