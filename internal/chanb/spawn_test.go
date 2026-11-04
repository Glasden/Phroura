package chanb

import (
	"context"
	"reflect"
	"strings"
	"testing"

	"phroura/internal/proto"
)

func TestSpawnRPCs(t *testing.T) {
	checks := make(chan proto.AgentCheckCwdParams, 4)
	launches := make(chan proto.AgentLaunchParams, 4)
	remoteErr := proto.Errorf(proto.CodeNotFound, "not found").With("detail", "unchanged")
	f := newFake(func(ctx context.Context, req *proto.Request) (any, error) {
		switch req.Method {
		case proto.MethodHello:
			return helloResult(false), nil
		case proto.MethodAgentCheckCwd:
			var p proto.AgentCheckCwdParams
			if err := req.Decode(&p); err != nil {
				return nil, err
			}
			checks <- p
			if p.CWD == "/missing" {
				return nil, remoteErr
			}
			return proto.AgentCheckCwdResult{CWD: p.CWD, SameRepo: true, Worktree: p.ParentCWD, Sessions: []string{"other"}}, nil
		case proto.MethodAgentLaunch:
			var p proto.AgentLaunchParams
			if err := req.Decode(&p); err != nil {
				return nil, err
			}
			launches <- p
			if p.CWD == "/missing" {
				return nil, remoteErr
			}
			return proto.AgentLaunchResult{ID: p.ID, Session: p.Session, TmuxID: "$7", Created: "2026-11-04T10:00:00Z"}, nil
		}
		return nil, proto.Errorf(proto.CodeUnsupported, "unsupported")
	})
	r := newRecorder()
	o := r.options()
	o.Dial = f.dial
	ctx := testContext(t)
	c := Start(ctx, nil, o)
	defer func() { c.Close(); f.stopped(t) }()
	r.state(t, Ready)
	p := proto.AgentCheckCwdParams{CWD: "/srv/work", ParentCWD: "/srv/parent"}
	result, err := c.AgentCheckCwd(ctx, p)
	if err != nil || !result.SameRepo || result.Worktree != p.ParentCWD || !reflect.DeepEqual(receive(t, checks), p) {
		t.Fatal("checkCwd changed params or result")
	}
	launch := proto.AgentLaunchParams{ID: "sp_0123456789abcdef", Session: "ph-work-1", Prompt: "SPAWN_PROMPT_SENTINEL", Input: "LOCAL_COMMAND_SENTINEL", CWD: p.CWD, Parent: "$3", ParentCreated: "2026-11-04T09:00:00Z", ParentSocket: "/tmp/tmux/default"}
	launched, err := c.AgentLaunch(ctx, launch)
	if err != nil || launched.ID != launch.ID || launched.TmuxID != "$7" || !reflect.DeepEqual(receive(t, launches), launch) {
		t.Fatal("launch changed params or result")
	}
	p.CWD = "/missing"
	_, err = c.AgentCheckCwd(ctx, p)
	if !reflect.DeepEqual(err, remoteErr) {
		t.Fatal("checkCwd changed remote error")
	}
	launch.CWD = "/missing"
	_, err = c.AgentLaunch(ctx, launch)
	if !reflect.DeepEqual(err, remoteErr) {
		t.Fatal("launch changed remote error")
	}
	c.Close()
	for len(r.events) > 0 {
		if e := <-r.events; strings.Contains(e.log, "SENTINEL") {
			t.Fatal("spawn logged parameters")
		}
	}
	_, err = c.AgentCheckCwd(ctx, p)
	assertCode(t, err, proto.CodeNotReady)
	_, err = c.AgentLaunch(ctx, launch)
	assertCode(t, err, proto.CodeNotReady)
}
