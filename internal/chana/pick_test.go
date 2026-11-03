package chana

import (
	"slices"
	"strings"
	"testing"

	"phroura/internal/proto"
)

func TestFilePickWaitsForTheUpload(t *testing.T) {
	h, cards, _ := permissionHarness(t, func(a *Channel) { a.opts.Picks = true })
	c := h.dial(t)
	res, err := hello(t, c, testToken, proto.Version)
	if err != nil {
		t.Fatal(err)
	}
	if !slices.Contains(res.Methods, proto.MethodFilePick) {
		t.Fatalf("methods %v", res.Methods)
	}
	params := proto.FilePickParams{Why: "the mockup " + testToken, Multiple: true, Accept: []string{".png"}, Dest: "/home/u/proj/assets"}
	var pending proto.PendingResult
	if err := call(t, c, proto.MethodFilePick, params, &pending); err != nil {
		t.Fatal(err)
	}
	r := receiveCard(t, cards)
	if !pending.Pending || r.Kind != proto.RequestInput || r.Method != proto.MethodFilePick || strings.Contains(r.Target, testToken) ||
		!strings.HasPrefix(r.Target, "the mockup ") || r.GrantKey != "" {
		t.Fatalf("card %+v", r)
	}
	if r.Decide(Allow) {
		t.Fatal("an input card is never allowed without its input")
	}
	files := []proto.PickedFile{{Name: "a.png", Path: "/home/u/proj/assets/a.png", Size: 3}, {Name: "a-1.png", Path: "/home/u/proj/assets/a-1.png", Size: 5}}
	if !r.Submit(proto.FilePickResult{RequestID: r.ID, Files: files}) {
		t.Fatal("submit")
	}
	var done proto.FilePickResult
	if err := call(t, c, proto.MethodRequestWait, proto.RequestWaitParams{RequestID: pending.RequestID}, &done); err != nil {
		t.Fatal(err)
	}
	if done.RequestID != pending.RequestID || !slices.Equal(done.Files, files) {
		t.Fatalf("result %+v", done)
	}
	events, _ := h.rec.snapshot()
	for _, e := range events {
		if strings.Contains(e.Summary, "mockup") {
			t.Fatalf("the agent's reason in an event: %+v", e)
		}
	}
}

func TestFilePickEndsWithTheHostsError(t *testing.T) {
	h, cards, _ := permissionHarness(t, func(a *Channel) { a.opts.Picks = true })
	c := h.helloed(t)
	var pending proto.PendingResult
	if err := call(t, c, proto.MethodFilePick, proto.FilePickParams{Why: "x", Dest: "/gone"}, &pending); err != nil {
		t.Fatal(err)
	}
	r := receiveCard(t, cards)
	if !r.Submit(proto.Errorf(proto.CodeNotFound, "dest is not a directory on the server")) {
		t.Fatal("submit")
	}
	wantCode(t, call(t, c, proto.MethodRequestWait, proto.RequestWaitParams{RequestID: pending.RequestID}, nil), proto.CodeNotFound)

	// Cancelled while uploading: the card closes, the agent hears so.
	if err := call(t, c, proto.MethodFilePick, proto.FilePickParams{Why: "y"}, &pending); err != nil {
		t.Fatal(err)
	}
	r = receiveCard(t, cards)
	if !r.Decide(Cancel) {
		t.Fatal("cancel")
	}
	<-r.Closed
	wantCode(t, call(t, c, proto.MethodRequestWait, proto.RequestWaitParams{RequestID: pending.RequestID}, nil), proto.CodeCancelled)
	if r.Submit(proto.FilePickResult{RequestID: r.ID}) {
		t.Fatal("a cancelled request took the upload")
	}

	wantCode(t, call(t, c, proto.MethodFilePick, proto.FilePickParams{Why: "z", Dest: "relative/dir"}, nil), proto.CodeInvalidParams)
	wantCode(t, call(t, c, proto.MethodFilePick, proto.FilePickParams{Why: "z", Dest: "/tmp/" + testToken}, nil), proto.CodeInvalidParams)
	wantCode(t, call(t, c, proto.MethodFilePick, proto.FilePickParams{Why: "z", Accept: []string{"png"}}, nil), proto.CodeInvalidParams)
}

func TestFilePickAbsentWithoutHost(t *testing.T) {
	h, _, _ := permissionHarness(t, nil)
	c := h.dial(t)
	res, err := hello(t, c, testToken, proto.Version)
	if err != nil {
		t.Fatal(err)
	}
	if slices.Contains(res.Methods, proto.MethodFilePick) {
		t.Fatalf("methods %v", res.Methods)
	}
	wantCode(t, call(t, c, proto.MethodFilePick, proto.FilePickParams{Why: "x"}, nil), proto.CodeMethodNotFound)
}
