package chanb

import (
	"context"
	"io"
	"os"
	"os/exec"
	"path"
	"sync"
	"testing"
	"time"

	"glaterm/internal/helper"
	"glaterm/internal/proto"
)

// pipeStream joins the ends of two pipes into the stream Dial returns.
type pipeStream struct {
	io.Reader
	io.Writer
	close func()
}

func (p pipeStream) Close() error { p.close(); return nil }

// TestWithServe runs this client against the helper's serve in process,
// over pipes, with a real tmux on a private socket: both ends of channel B
// as they ship (protocol §6.2, §6.5).
func TestWithServe(t *testing.T) {
	tmux, err := exec.LookPath("tmux")
	if err != nil {
		t.Skip("no tmux")
	}
	home := t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("SHELL", "/bin/sh")
	t.Setenv("TMUX", "")
	t.Setenv("TMUX_PANE", "")
	t.Setenv("XDG_CONFIG_HOME", home)
	socket := path.Join(home, "tmux.sock")
	t.Cleanup(func() { exec.Command(tmux, "-S", socket, "kill-server").Run() })
	env := helper.Env{
		Getenv: os.Getenv, Getwd: os.Getwd, Getppid: os.Getppid, ProcRoot: "/proc", Now: time.Now,
		Getuid: os.Getuid, Hostname: os.Hostname, LookPath: exec.LookPath,
	}

	var serves sync.WaitGroup
	dial := func(ctx context.Context) (io.ReadWriteCloser, error) {
		inR, inW := io.Pipe()
		outR, outW := io.Pipe()
		e := env
		e.Stdin = inR
		serves.Add(1)
		go func() {
			defer serves.Done()
			helper.Run(e, []string{proto.ServeCommand, proto.ServeStdio, proto.ServeTmuxSocket, socket}, outW, io.Discard)
			outW.Close()
		}()
		return pipeStream{outR, inW, func() { inW.Close(); outR.Close() }}, nil
	}

	var mu sync.Mutex
	var hello *proto.ServeHelloResult
	var snaps []proto.TmuxSnapshot
	c := Start(context.Background(), nil, Options{
		TmuxIntervalMs: proto.MinTmuxIntervalMs, Dial: dial,
		OnHello: func(h proto.ServeHelloResult) { mu.Lock(); hello = &h; mu.Unlock() },
		OnTmux:  func(s proto.TmuxSnapshot) { mu.Lock(); snaps = append(snaps, s); mu.Unlock() },
		Logf:    t.Logf,
	})
	defer func() {
		c.Close()
		serves.Wait()
	}()
	last := func() (proto.TmuxSnapshot, bool) {
		mu.Lock()
		defer mu.Unlock()
		if len(snaps) == 0 {
			return proto.TmuxSnapshot{}, false
		}
		return snaps[len(snaps)-1], true
	}
	wait := func(what string, ok func() bool) {
		t.Helper()
		deadline := time.Now().Add(10 * time.Second)
		for !ok() {
			if time.Now().After(deadline) {
				t.Fatalf("timed out waiting for %s", what)
			}
			time.Sleep(20 * time.Millisecond)
		}
	}
	has := func(name string) func() bool {
		return func() bool {
			s, ok := last()
			if !ok {
				return false
			}
			for _, ts := range s.Sessions {
				if ts.Name == name {
					return true
				}
			}
			return false
		}
	}

	wait("the first snapshot", func() bool { _, ok := last(); return ok })
	mu.Lock()
	if hello == nil || !hello.Tmux.Available || hello.Home != home || hello.Protocol != proto.Version {
		t.Fatalf("hello %+v", hello)
	}
	mu.Unlock()
	if s, _ := last(); len(s.Sessions) != 0 {
		t.Fatalf("sessions before any: %+v", s.Sessions)
	}

	dir := t.TempDir()
	mark := path.Join(dir, "ran")
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	r, err := c.NewSession(ctx, proto.TmuxNewSessionParams{
		Name: "gt-proj-1", CWD: dir, Input: "echo ok > " + mark, Options: map[string]string{"status": "off"},
	})
	if err != nil || r.Name != "gt-proj-1" {
		t.Fatalf("new session: %+v, %v", r, err)
	}
	wait("the new session in a snapshot", has("gt-proj-1"))
	s, _ := last()
	if got := s.Sessions[0]; got.Path != dir || len(got.Windows) != 1 || len(got.Windows[0].Panes) != 1 {
		t.Errorf("session %+v", got)
	}
	wait("the input to run", func() bool { _, err := os.Stat(mark); return err == nil })

	if _, err := c.NewSession(ctx, proto.TmuxNewSessionParams{Name: "gt-proj-1", CWD: dir}); !isCode(err, proto.CodeInvalidParams) {
		t.Errorf("a second gt-proj-1: %v, want invalid_params", err)
	}
	if err := c.KillSession(ctx, "gt-proj-1"); err != nil {
		t.Fatalf("kill: %v", err)
	}
	wait("the session gone", func() bool { return !has("gt-proj-1")() })
	if err := c.KillSession(ctx, "gt-proj-1"); !isCode(err, proto.CodeNotFound) {
		t.Errorf("kill again: %v, want not_found", err)
	}
}

func isCode(err error, code int) bool {
	e, ok := proto.AsError(err)
	return ok && e.Code == code
}
