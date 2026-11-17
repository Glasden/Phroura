package helper

import (
	"context"
	"errors"
	"fmt"
	"testing"

	"phroura/internal/proto"
)

type launchCollisionRunner struct {
	taken      map[string]bool
	attempts   []proto.TmuxNewSessionParams
	collisions int
	lookupErr  error
	createErr  error
}

func (r *launchCollisionRunner) exists(_ context.Context, name string) (bool, error) {
	return r.taken[name], r.lookupErr
}
func (r *launchCollisionRunner) newSession(_ context.Context, p proto.TmuxNewSessionParams) (any, error) {
	r.attempts = append(r.attempts, p)
	if r.createErr != nil {
		return nil, r.createErr
	}
	if len(r.attempts) <= r.collisions {
		return nil, proto.Errorf(proto.CodeInvalidParams, "session already exists")
	}
	return proto.TmuxNewSessionResult{Name: p.Name}, nil
}

func TestLaunchStartNameTable(t *testing.T) {
	for _, tc := range []struct{ cwd, taken, want string }{
		{"/home/u/proj", "", "ph-proj-1"},
		{"/home/u/proj", "ph-proj-1", "ph-proj-2"},
		{"/home/u", "", "ph-home-1"},
		{"/", "", "ph-root-1"},
		{"/srv/my app.v2", "", "ph-my_app_v2-1"},
	} {
		r := &launchCollisionRunner{taken: map[string]bool{tc.taken: true}}
		got, err := startLaunchSession(context.Background(), r, proto.SessionFolder(tc.cwd, "/home/u"), proto.TmuxNewSessionParams{CWD: tc.cwd})
		if err != nil || got.(proto.LaunchStartResult).Name != tc.want {
			t.Fatalf("%s: %+v %v", tc.cwd, got, err)
		}
	}
}

func TestLaunchStartCollisionRetry(t *testing.T) {
	for _, count := range []int{1, 15, 16} {
		t.Run(fmt.Sprint(count), func(t *testing.T) {
			r := &launchCollisionRunner{collisions: count, taken: map[string]bool{"ph-proj-1": true}}
			got, err := startLaunchSession(context.Background(), r, "proj", proto.TmuxNewSessionParams{CWD: "/srv/proj", Input: "command", Options: map[string]string{"status": "off"}, Cols: 120, Rows: 36})
			if count == 16 {
				requireCode(t, err, proto.CodeInternalError)
			} else if err != nil || got.(proto.LaunchStartResult).Name != fmt.Sprintf("ph-proj-%d", count+2) {
				t.Fatalf("retry: %+v %v", got, err)
			}
			expected := min(count+1, 16)
			if len(r.attempts) != expected {
				t.Fatalf("attempts = %d, want %d", len(r.attempts), expected)
			}
			for i, p := range r.attempts {
				if p.Name != fmt.Sprintf("ph-proj-%d", i+2) || p.Input != "command" || p.Options["status"] != "off" || p.Cols != 120 || p.Rows != 36 {
					t.Fatalf("attempt %d lost params", i)
				}
			}
		})
	}
}

func TestLaunchStartRunnerErrors(t *testing.T) {
	lookupErr := proto.Errorf(proto.CodeInternalError, "tmux session lookup failed")
	r := &launchCollisionRunner{lookupErr: lookupErr}
	_, err := startLaunchSession(context.Background(), r, "proj", proto.TmuxNewSessionParams{})
	if !errors.Is(err, lookupErr) || len(r.attempts) != 0 {
		t.Fatal("lookup failure was ignored")
	}
	for _, code := range []int{proto.CodeInternalError, proto.CodeUnsupported, proto.CodeNotFound, proto.CodeInvalidParams} {
		createErr := proto.Errorf(code, "other failure")
		r = &launchCollisionRunner{createErr: createErr}
		_, err = startLaunchSession(context.Background(), r, "proj", proto.TmuxNewSessionParams{})
		if !errors.Is(err, createErr) || len(r.attempts) != 1 {
			t.Fatal("unrelated creation failure was retried")
		}
	}
}

// This reproduces the narrower race after newSession's own exists check.
type launchLateCollisionRunner struct{ launchCollisionRunner }

func (r *launchLateCollisionRunner) newSession(_ context.Context, p proto.TmuxNewSessionParams) (any, error) {
	r.attempts = append(r.attempts, p)
	if len(r.attempts) == 1 {
		r.taken[p.Name] = true
		return nil, proto.Errorf(proto.CodeInternalError, "tmux session creation failed")
	}
	return proto.TmuxNewSessionResult{Name: p.Name}, nil
}
func TestLaunchStartLateCollision(t *testing.T) {
	r := &launchLateCollisionRunner{launchCollisionRunner: launchCollisionRunner{taken: make(map[string]bool)}}
	got, err := startLaunchSession(context.Background(), r, "proj", proto.TmuxNewSessionParams{CWD: "/srv/proj"})
	if err != nil || got.(proto.LaunchStartResult).Name != "ph-proj-2" || len(r.attempts) != 2 {
		t.Fatalf("late collision: %+v %v", got, err)
	}
	// The same generic failure with an unoccupied name must stay a failure.
	base := &launchCollisionRunner{createErr: proto.Errorf(proto.CodeInternalError, "tmux session creation failed")}
	_, err = startLaunchSession(context.Background(), base, "proj", proto.TmuxNewSessionParams{CWD: "/srv/proj"})
	requireCode(t, err, proto.CodeInternalError)
	if len(base.attempts) != 1 {
		t.Fatal("unrelated generic failure retried")
	}
}
