package app

import (
	"context"
	"encoding/json"
	"fmt"
	"reflect"
	"strings"
	"testing"

	"golang.org/x/crypto/ssh"
	"phroura/internal/deploy"
	"phroura/internal/proto"
	"phroura/internal/ui/view"
)

func (f *fakeServe) published() []proto.LaunchSetParams {
	f.mu.Lock()
	defer f.mu.Unlock()
	return append([]proto.LaunchSetParams(nil), f.launches...)
}

func TestLaunchSettingsPublication(t *testing.T) {
	f := &fakeServe{snapshot: proto.TmuxSnapshot{Sessions: []proto.TmuxSession{}}}
	a, p, c := deployApp(t, func(context.Context, *ssh.Client, func(deploy.Progress)) (deploy.Result, error) {
		return deploy.Result{Version: "v", Path: "/helper"}, nil
	})
	a.o.ServeDial = f.dial
	a.m.Settings.Agents = view.DefaultAgents()
	a.m.Settings.Quick = []string{view.QuickShell, proto.AgentCodex, "preset:custom", proto.AgentClaude}
	a.m.Settings.Agents[0].Command = "custom-claude"
	a.m.Settings.Agents[0].Roots = " /srv/profile \n/srv/profile\ninvalid\n~/other "
	a.m.Settings.Agents = append(a.m.Settings.Agents, view.Agent{Kind: proto.AgentGemini, Command: "ignored"})
	a.hookRoots = map[string][]string{proto.AgentClaude: {"/srv/hook-only"}}
	a.deployHelper(c)
	until(t, p.drain, func() bool { return len(f.published()) == 1 && !c.launchBusy })
	sent := f.published()[0]
	if err := sent.Validate(); err != nil {
		t.Fatal(err)
	}
	if len(sent.Agents) != 4 || sent.Agents[0].Command != "custom-claude" || sent.Agents[0].Resume != "custom-claude --resume {id}" || !reflect.DeepEqual(sent.Agents[0].Roots, []string{"/srv/profile", "~/other"}) || !reflect.DeepEqual(sent.Order, []string{proto.AgentCodex, proto.AgentClaude}) {
		t.Fatal("published settings differ from effective local settings")
	}
	a.m.Settings.NotifyTurnEnd = !a.m.Settings.NotifyTurnEnd
	a.syncSettings()
	if c.launchBusy {
		t.Fatal("unrelated settings republished launch settings")
	}
	for _, edit := range []func(){
		func() { a.m.Settings.Agents[0].Command = "new-claude" },
		func() { a.m.Settings.Agents[0].Resume = "restore {id}" },
		func() { a.m.Settings.Agents[0].Roots = "" },
		func() { a.m.Settings.Quick = []string{proto.AgentClaude, proto.AgentPi} },
	} {
		count := len(f.published())
		edit()
		a.syncSettings()
		until(t, p.drain, func() bool { return len(f.published()) == count+1 && !c.launchBusy })
		wantJSON, _ := json.Marshal(launchSettings(a.m.Settings))
		var want proto.LaunchSetParams
		if err := json.Unmarshal(wantJSON, &want); err != nil {
			t.Fatal(err)
		}
		if !reflect.DeepEqual(f.published()[count], want) {
			t.Fatal("settings edit was not published")
		}
	}
	if roots := f.published()[3].Agents[0].Roots; len(roots) != 0 {
		t.Fatal("empty roots did not stay empty")
	}
	// A replacement serve on the same SSH connection needs a fresh publication.
	before := len(f.published())
	f.mu.Lock()
	server := f.servers[len(f.servers)-1]
	f.mu.Unlock()
	server.Close()
	until(t, p.drain, func() bool { return len(f.published()) == before+1 && !c.launchBusy })
}

func TestLaunchSettingsSerializeAndRejectInvalidCommands(t *testing.T) {
	gate := make(chan struct{})
	f := &fakeServe{snapshot: proto.TmuxSnapshot{Sessions: []proto.TmuxSession{}}, launchGate: gate}
	a, p, c := deployApp(t, func(context.Context, *ssh.Client, func(deploy.Progress)) (deploy.Result, error) {
		return deploy.Result{Version: "v", Path: "/helper"}, nil
	})
	var logs []string
	a.o.Logf = func(format string, args ...any) { // workers also log: use fakeServe's lock
		f.mu.Lock()
		defer f.mu.Unlock()
		logs = append(logs, fmt.Sprintf(format, args...))
	}
	a.o.ServeDial = f.dial
	a.m.Settings.Agents = view.DefaultAgents()
	a.deployHelper(c)
	until(t, p.drain, func() bool { return len(f.published()) == 1 })
	a.m.Settings.Agents[0].Command = "latest-command"
	a.syncSettings()
	if len(f.published()) != 1 {
		t.Fatal("publication raced the previous one")
	}
	close(gate)
	until(t, p.drain, func() bool { return len(f.published()) == 2 && !c.launchBusy })
	if f.published()[1].Agents[0].Command != "latest-command" {
		t.Fatal("edit during publication was lost")
	}
	const sentinel = "PRIVATE_LAUNCH_COMMAND"
	a.m.Settings.Agents[0].Command = sentinel + "\x1b"
	a.syncSettings()
	a.syncSettings()
	if c.launchBusy || len(f.published()) != 2 {
		t.Fatal("invalid command was sent")
	}
	a.m.Settings.Agents[0].Command = "valid-command"
	a.m.Settings.Agents[0].Resume = sentinel + "\ninvalid"
	a.syncSettings()
	if c.launchBusy || len(f.published()) != 2 {
		t.Fatal("invalid resume was sent")
	}
	f.mu.Lock()
	defer f.mu.Unlock()
	if !strings.Contains(strings.Join(logs, "\n"), "invalid settings") || strings.Contains(strings.Join(logs, "\n"), sentinel) {
		t.Fatal("invalid settings log was missing or disclosed the command")
	}
}

func TestLaunchSettingsFailureKeepsCommandsOutOfLogs(t *testing.T) {
	const sentinel = "PRIVATE_LAUNCH_SENTINEL"
	f := &fakeServe{snapshot: proto.TmuxSnapshot{Sessions: []proto.TmuxSession{}}, launchError: proto.Errorf(proto.CodeInternalError, sentinel)}
	a, p, c := deployApp(t, func(context.Context, *ssh.Client, func(deploy.Progress)) (deploy.Result, error) {
		return deploy.Result{Version: "v", Path: "/helper"}, nil
	})
	var logs []string
	a.o.Logf = func(format string, args ...any) {
		f.mu.Lock()
		defer f.mu.Unlock()
		logs = append(logs, fmt.Sprintf(format, args...))
	}
	a.m.Settings.Agents = []view.Agent{{Kind: proto.AgentClaude, Command: sentinel}}
	a.o.ServeDial = f.dial
	a.deployHelper(c)
	until(t, p.drain, func() bool { return len(f.published()) == 1 && !c.launchBusy })
	a.syncSettings()
	if c.launchBusy {
		t.Fatal("publication failure retried without a settings change or hello")
	}
	f.mu.Lock()
	defer f.mu.Unlock()
	joined := strings.Join(logs, "\n")
	if !strings.Contains(joined, "launch settings publish failed") || strings.Contains(joined, sentinel) {
		t.Fatal("publication error missing or leaked private text")
	}
}
