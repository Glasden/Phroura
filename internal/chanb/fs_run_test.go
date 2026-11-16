package chanb

import (
	"context"
	"encoding/json"
	"fmt"
	"strings"
	"sync/atomic"
	"testing"

	"phroura/internal/proto"
)

func TestFSRunClientMethodsAndNotifications(t *testing.T) {
	requests := make(chan proto.FSRunParams, 2)
	cancels := make(chan proto.FSCancelParams, 2)
	jobs := make(chan proto.FSJob, 8)
	var invalidID atomic.Bool
	f := newFake(func(ctx context.Context, req *proto.Request) (any, error) {
		switch req.Method {
		case proto.MethodHello:
			return helloResult(false), nil
		case proto.MethodFSRun:
			var p proto.FSRunParams
			if err := req.Decode(&p); err != nil {
				return nil, err
			}
			requests <- p
			if invalidID.Load() {
				return proto.FSRunResult{Job: "bad"}, nil
			}
			req.AfterReply(func() {
				_ = req.Notify(proto.NotifyFSJob, proto.FSJob{Job: "fj_1", Op: p.Op, State: "running", Entries: 1, Bytes: 100})
				_ = req.Notify(proto.NotifyFSJob, proto.FSJob{Job: "fj_1", Op: p.Op, State: "done", Entries: 2, ElapsedMs: 1, Bytes: 200, Skipped: 1, Made: []string{"/tmp/backup/a"}})
			})
			return proto.FSRunResult{Job: "fj_1"}, nil
		case proto.MethodFSCancel:
			var p proto.FSCancelParams
			if err := req.Decode(&p); err != nil {
				return nil, err
			}
			cancels <- p
			return proto.FSCancelResult{}, nil
		}
		return nil, proto.Errorf(proto.CodeUnsupported, "unsupported")
	})
	r := newRecorder()
	opts := r.options()
	opts.Dial = f.dial
	opts.OnFSJob = func(e proto.FSJob) { jobs <- e }
	c := Start(testContext(t), nil, opts)
	t.Cleanup(func() { c.Close(); f.stopped(t) })
	r.state(t, Ready)
	ctx := testContext(t)
	p := proto.FSRunParams{Op: "copy", To: "/tmp/backup", Suffix: true, Items: []proto.FSItem{{Path: "/tmp/literal;$(false)", Kind: "file"}}}
	result, err := c.FSRun(ctx, p)
	if err != nil || result.Job != "fj_1" {
		t.Fatalf("run %+v %v", result, err)
	}
	if got := receive(t, requests); got.Op != p.Op || got.To != p.To || got.Suffix != p.Suffix || got.Items[0] != p.Items[0] {
		t.Fatalf("params %+v", got)
	}
	for _, state := range []string{"running", "done"} {
		if e := receive(t, jobs); e.State != state || e.Job != result.Job || e.Op != "copy" || (state == "running" && e.Bytes != 100) || (state == "done" && (e.Bytes != 200 || e.Skipped != 1 || len(e.Made) != 1 || e.Made[0] != "/tmp/backup/a")) {
			t.Fatalf("event %+v", e)
		}
	}
	if err := c.FSCancel(ctx, result.Job); err != nil {
		t.Fatal(err)
	}
	if got := receive(t, cancels); got.Job != result.Job {
		t.Fatalf("cancel %+v", got)
	}
	if _, err := c.FSRun(ctx, proto.FSRunParams{Op: "copy"}); !isCode(err, proto.CodeInvalidParams) {
		t.Fatalf("copy %v", err)
	}
	if _, err := c.FSRun(ctx, proto.FSRunParams{Op: "remove"}); !isCode(err, proto.CodeInvalidParams) {
		t.Fatalf("empty %v", err)
	}
	if err := c.FSCancel(ctx, "bad"); !isCode(err, proto.CodeInvalidParams) {
		t.Fatalf("bad cancel %v", err)
	}
	select {
	case got := <-requests:
		t.Fatalf("invalid request was sent %+v", got)
	default:
	}
	select {
	case got := <-cancels:
		t.Fatalf("invalid cancel was sent %+v", got)
	default:
	}
	invalidID.Store(true)
	if _, err := c.FSRun(ctx, p); !isCode(err, proto.CodeInternalError) {
		t.Fatalf("invalid result %v", err)
	}
}

func TestFSRunMalformedNotificationsNeverLogPaths(t *testing.T) {
	var events []proto.FSJob
	var logs []string
	c := &Client{opts: Options{OnFSJob: func(e proto.FSJob) { events = append(events, e) }, Logf: func(format string, args ...any) { logs = append(logs, fmt.Sprintf(format, args...)) }}}
	for _, raw := range []string{`{`, `{"job":"bad","failures":[{"path":"/private/sentinel"}]}`, `{"job":7,"path":"/private/sentinel"}`} {
		c.fsJob(json.RawMessage(raw))
	}
	if len(events) != 0 || len(logs) != 3 || strings.Contains(strings.Join(logs, " "), "sentinel") {
		t.Fatalf("events %+v logs %v", events, logs)
	}
	c.fsJob(json.RawMessage(`{"job":"fj_1","op":"remove","state":"failed","entries":0,"elapsedMs":1,"failed":1,"failures":[{"path":"/private/sentinel","reason":"permission"}],"future":true}`))
	if len(events) != 1 || events[0].Failures[0].Path != "/private/sentinel" || len(logs) != 3 {
		t.Fatalf("events %+v logs %v", events, logs)
	}
}

func TestFSRunClientNotReady(t *testing.T) {
	c := &Client{}
	p := proto.FSRunParams{Op: "remove", Items: []proto.FSItem{{Path: "/tmp/a", Kind: "file"}}}
	if _, err := c.FSRun(context.Background(), p); !isCode(err, proto.CodeNotReady) {
		t.Fatalf("run %v", err)
	}
	if err := c.FSCancel(context.Background(), "fj_1"); !isCode(err, proto.CodeNotReady) {
		t.Fatalf("cancel %v", err)
	}
}
