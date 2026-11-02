package deploy

import (
	"context"
	"crypto/ed25519"
	"crypto/rand"
	"encoding/json"
	"errors"
	"io"
	"net"
	"os"
	"path"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/pkg/sftp"
	"golang.org/x/crypto/ssh"

	"phroura/internal/proto"
)

// An isolated SSH peer, never the machine's sshd or real agent directories.
func setupSSH(t *testing.T, handler func(ssh.Channel, <-chan *ssh.Request)) *ssh.Client {
	t.Helper()
	_, key, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	signer, err := ssh.NewSignerFromKey(key)
	if err != nil {
		t.Fatal(err)
	}
	cfg := &ssh.ServerConfig{NoClientAuth: true}
	cfg.AddHostKey(signer)
	listener, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { listener.Close() })
	go func() {
		raw, err := listener.Accept()
		if err != nil {
			return
		}
		conn, channels, reqs, err := ssh.NewServerConn(raw, cfg)
		if err != nil {
			raw.Close()
			return
		}
		defer conn.Close()
		go ssh.DiscardRequests(reqs)
		for pending := range channels {
			channel, requests, err := pending.Accept()
			if err == nil {
				go func() { defer channel.Close(); handler(channel, requests) }()
			}
		}
	}()
	client, err := ssh.Dial("tcp", listener.Addr().String(), &ssh.ClientConfig{User: "fixture", HostKeyCallback: ssh.InsecureIgnoreHostKey(), Timeout: time.Second})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { client.Close() })
	return client
}

func TestRunSetupExitOneAndQuoting(t *testing.T) {
	opts := SetupOptions{Check: true, Dirs: map[string][]string{proto.AgentClaude: {"/home/u/.claude", "/home/u/profile ' $(sentinel)"}, proto.AgentCodex: {"/home/u/codex"}, proto.AgentPi: {"/home/u/.pi/agent"}}}
	report := proto.SetupReport{Mode: proto.SetupCheck, Targets: []proto.SetupTarget{}}
	for _, dir := range opts.Dirs[proto.AgentClaude] {
		report.Targets = append(report.Targets, proto.SetupTarget{Agent: proto.AgentClaude, Kind: proto.SetupDirectory, Path: dir, Status: proto.SetupSkipped, Action: proto.SetupNone})
	}
	report.Targets = append(report.Targets, proto.SetupTarget{Agent: proto.AgentCodex, Kind: proto.SetupDirectory, Path: opts.Dirs[proto.AgentCodex][0], Status: proto.SetupError, Action: proto.SetupNone, Message: "private sentinel"})
	report.Targets = append(report.Targets, proto.SetupTarget{Agent: proto.AgentPi, Kind: proto.SetupDirectory, Path: opts.Dirs[proto.AgentPi][0], Status: proto.SetupSkipped, Action: proto.SetupNone})
	commands := make(chan string, 1)
	client := setupSSH(t, func(ch ssh.Channel, reqs <-chan *ssh.Request) {
		for req := range reqs {
			if req.Type != "exec" {
				req.Reply(false, nil)
				continue
			}
			var payload struct{ Command string }
			_ = ssh.Unmarshal(req.Payload, &payload)
			commands <- payload.Command
			req.Reply(true, nil)
			_, _ = io.WriteString(ch.Stderr(), "stderr private sentinel")
			_ = json.NewEncoder(ch).Encode(report)
			_, _ = ch.SendRequest("exit-status", false, ssh.Marshal(struct{ Code uint32 }{1}))
			return
		}
	})
	got, err := RunSetup(context.Background(), client, "/home/u/helper ' quoted", opts)
	if err != nil || len(got.Targets) != 4 || got.Targets[2].Status != proto.SetupError {
		t.Fatalf("report %+v (%v)", got, err)
	}
	want := "'/home/u/helper '\\'' quoted' setup --json --check --agent-dir 'claude=/home/u/.claude' --agent-dir 'claude=/home/u/profile '\\'' $(sentinel)' --agent-dir 'codex=/home/u/codex' --agent-dir 'pi=/home/u/.pi/agent'"
	if command := <-commands; command != want {
		t.Fatalf("command %q, want %q", command, want)
	}
}

type setupExecFunc func(context.Context, string, int) ([]byte, error)

func (fn setupExecFunc) Run(ctx context.Context, command string, limit int) ([]byte, error) {
	return fn(ctx, command, limit)
}

func TestRunSetupRejectsInvalidOutputAndDirectories(t *testing.T) {
	opts := SetupOptions{Check: true, Dirs: map[string][]string{proto.AgentClaude: {"/home/u/.claude"}, proto.AgentCodex: {"/home/u/.codex"}, proto.AgentPi: {"/home/u/.pi/agent"}}}
	for _, response := range []string{"private sentinel", "null", "{}", `{"mode":"check","targets":[]}`, strings.Repeat("x", setupOutputLimit+1)} {
		_, err := runSetup(context.Background(), setupExecFunc(func(context.Context, string, int) ([]byte, error) { return []byte(response), nil }), "/helper", opts)
		if !errors.Is(err, ErrSetupReport) || strings.Contains(err.Error(), "sentinel") {
			t.Fatalf("unsafe or missing error: %v", err)
		}
	}
	called := false
	ex := setupExecFunc(func(context.Context, string, int) ([]byte, error) {
		called = true
		return nil, errors.New("private sentinel")
	})
	for _, dir := range []string{"", "~/.claude", "/home/*", "/home/u\nsecret"} {
		opts.Dirs[proto.AgentClaude] = []string{dir}
		if _, err := runSetup(context.Background(), ex, "/helper", opts); !errors.Is(err, ErrSetupDirectories) {
			t.Fatalf("directory %q: %v", dir, err)
		}
	}
	if called {
		t.Fatal("invalid directory reached exec")
	}
	opts.Dirs[proto.AgentClaude] = []string{"/home/u/.claude"}
	if _, err := runSetup(context.Background(), ex, "/helper", opts); err == nil || strings.Contains(err.Error(), "sentinel") {
		t.Fatalf("unsafe error %v", err)
	}
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	if _, err := runSetup(ctx, ex, "/helper", opts); !errors.Is(err, context.Canceled) {
		t.Fatal(err)
	}
}

func TestRunSetupDirectorySpecs(t *testing.T) {
	for _, tc := range []struct {
		name string
		dirs map[string][]string
	}{
		{"missing all", nil},
		{"missing claude", map[string][]string{proto.AgentCodex: {"/u/.codex"}, proto.AgentPi: {"/u/.pi/agent"}}},
		{"missing codex", map[string][]string{proto.AgentClaude: {"/u/.claude"}, proto.AgentPi: {"/u/.pi/agent"}}},
		{"empty kind directories", map[string][]string{proto.AgentClaude: {}, proto.AgentCodex: {"/u/.codex"}, proto.AgentPi: {"/u/.pi/agent"}}},
		{"unknown kind", map[string][]string{proto.AgentClaude: {"/u/.claude"}, proto.AgentCodex: {"/u/.codex"}, proto.AgentPi: {"/u/.pi/agent"}, "cursor": {"/u/cursor"}}},
		{"recognition only", map[string][]string{proto.AgentClaude: {"/u/.claude"}, proto.AgentCodex: {"/u/.codex"}, proto.AgentPi: {"/u/.pi/agent"}, proto.AgentGemini: {"/u/.gemini"}}},
		{"relative codex", map[string][]string{proto.AgentClaude: {"/u/.claude"}, proto.AgentCodex: {"relative"}, proto.AgentPi: {"/u/.pi/agent"}}},
		{"extra codex", map[string][]string{proto.AgentClaude: {"/u/.claude"}, proto.AgentCodex: {"/u/a", "/u/b"}, proto.AgentPi: {"/u/.pi/agent"}}},
		{"extra claude", map[string][]string{proto.AgentClaude: slices.Repeat([]string{"/u/.claude"}, proto.MaxSessionRoots+1), proto.AgentCodex: {"/u/.codex"}, proto.AgentPi: {"/u/.pi/agent"}}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			called := false
			ex := setupExecFunc(func(context.Context, string, int) ([]byte, error) { called = true; return nil, nil })
			if _, err := runSetup(context.Background(), ex, "/helper", SetupOptions{Dirs: tc.dirs}); !errors.Is(err, ErrSetupDirectories) || called {
				t.Fatalf("invalid directories reached exec: called=%v err=%v", called, err)
			}
		})
	}
}

func TestSetupReportAgentValidation(t *testing.T) {
	opts := SetupOptions{Check: true, Dirs: map[string][]string{proto.AgentClaude: {"/u/shared/.", "/u/other"}, proto.AgentCodex: {"/u/shared"}, proto.AgentPi: {"/u/.pi/agent"}}}
	base := proto.SetupReport{Mode: proto.SetupCheck}
	for _, spec := range proto.SetupAgents() {
		for _, dir := range opts.Dirs[spec.Kind] {
			for _, file := range spec.SetupFiles {
				base.Targets = append(base.Targets, proto.SetupTarget{Agent: spec.Kind, Kind: file.Kind, Path: path.Join(dir, file.Name), Status: proto.SetupMissing, Action: proto.SetupCreate})
			}
		}
	}
	for _, tc := range []struct {
		name   string
		change func(*proto.SetupReport)
		valid  bool
	}{
		{"complete files", func(*proto.SetupReport) {}, true},
		{"directory instead of files", func(r *proto.SetupReport) {
			r.Targets = append(r.Targets[2:], proto.SetupTarget{Agent: proto.AgentClaude, Kind: proto.SetupDirectory, Path: "/u/shared", Status: proto.SetupSkipped, Action: proto.SetupNone})
		}, true},
		{"extra directory layer", func(r *proto.SetupReport) { r.Targets[0].Path = "/u/shared/extra/settings.json" }, false},
		{"wrong filename", func(r *proto.SetupReport) { r.Targets[0].Path = "/u/shared/config.toml" }, false},
		{"unclean target path", func(r *proto.SetupReport) { r.Targets[0].Path = "/u/shared/./settings.json" }, false},
		{"wrong agent", func(r *proto.SetupReport) { r.Targets[0].Agent = proto.AgentCodex }, false},
		{"unknown agent", func(r *proto.SetupReport) { r.Targets[0].Agent = "cursor" }, false},
		{"recognition only", func(r *proto.SetupReport) { r.Targets[0].Agent = proto.AgentGemini }, false},
		{"unknown target kind", func(r *proto.SetupReport) { r.Targets[0].Kind = "unknown" }, false},
		{"missing file", func(r *proto.SetupReport) { r.Targets = r.Targets[1:] }, false},
		{"duplicate file", func(r *proto.SetupReport) { r.Targets = append(r.Targets, r.Targets[0]) }, false},
		{"directory and files", func(r *proto.SetupReport) {
			r.Targets = append(r.Targets, proto.SetupTarget{Agent: proto.AgentClaude, Kind: proto.SetupDirectory, Path: "/u/shared", Status: proto.SetupSkipped, Action: proto.SetupNone})
		}, false},
		{"changed during check", func(r *proto.SetupReport) { r.Targets[0].Changed = true }, false},
		{"untrusted hooks", func(r *proto.SetupReport) { r.Targets[4].Status = proto.SetupUntrusted }, true},
		{"untrusted notify", func(r *proto.SetupReport) { r.Targets[5].Status = proto.SetupUntrusted }, false},
		{"untrusted docs", func(r *proto.SetupReport) { r.Targets[6].Status = proto.SetupUntrusted }, false},
		{"untrusted directory", func(r *proto.SetupReport) {
			r.Targets = append(r.Targets[2:], proto.SetupTarget{Agent: proto.AgentClaude, Kind: proto.SetupDirectory, Path: "/u/shared", Status: proto.SetupUntrusted, Action: proto.SetupNone})
		}, false},
		{"untrusted changed during check", func(r *proto.SetupReport) { r.Targets[4].Status = proto.SetupUntrusted; r.Targets[4].Changed = true }, false},
		{"unknown status", func(r *proto.SetupReport) { r.Targets[0].Status = "unknown" }, false},
		{"unknown action", func(r *proto.SetupReport) { r.Targets[0].Action = "unknown" }, false},
		{"wrong mode", func(r *proto.SetupReport) { r.Mode = proto.SetupApply }, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			r := base
			r.Targets = slices.Clone(base.Targets)
			tc.change(&r)
			if got := validSetupReport(r, opts); got != tc.valid {
				t.Fatalf("validSetupReport = %v, want %v: %+v", got, tc.valid, r)
			}
		})
	}
}

func TestPathWrappers(t *testing.T) {
	home := t.TempDir()
	bashrc := path.Join(home, ".bashrc")
	if err := os.WriteFile(bashrc, []byte("# preserve\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	client := setupSSH(t, func(ch ssh.Channel, reqs <-chan *ssh.Request) {
		for req := range reqs {
			if req.Type != "subsystem" {
				req.Reply(false, nil)
				continue
			}
			req.Reply(true, nil)
			srv, err := sftp.NewServer(ch)
			if err != nil {
				return
			}
			defer srv.Close()
			_ = srv.Serve()
			return
		}
	})
	before, err := PathCheck(context.Background(), client, home)
	if err != nil || len(before.Pending) != 1 || len(before.Missing) != 1 {
		t.Fatalf("check %+v %v", before, err)
	}
	added, err := EnablePath(context.Background(), client, home)
	if err != nil || len(added.Added) != 1 {
		t.Fatalf("apply %+v %v", added, err)
	}
	again, err := PathCheck(context.Background(), client, home)
	if err != nil || len(again.Existing) != 1 || len(again.Pending) != 0 {
		t.Fatalf("verify %+v %v", again, err)
	}
	data, err := os.ReadFile(bashrc)
	if err != nil || string(data) != "# preserve\n"+pathBlock {
		t.Fatal("rc content changed unexpectedly", err)
	}
	if _, err := os.Stat(path.Join(home, ".zshrc")); !os.IsNotExist(err) {
		t.Fatal("created absent rc")
	}
	empty, err := PathCheck(context.Background(), client, t.TempDir())
	if err != nil || len(empty.Missing) != 2 || len(empty.Existing) != 0 {
		t.Fatalf("empty %+v %v", empty, err)
	}
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	if _, err := PathCheck(ctx, client, home); !errors.Is(err, context.Canceled) {
		t.Fatal(err)
	}
}

func TestRunSetupTmuxAndNoAgents(t *testing.T) {
	for _, noAgents := range []bool{false, true} {
		opts := SetupOptions{Check: true, Tmux: true, NoAgents: noAgents, Dirs: map[string][]string{proto.AgentClaude: {"/u/.claude"}, proto.AgentCodex: {"/u/.codex"}, proto.AgentPi: {"/u/.pi/agent"}}}
		targets := []proto.SetupTarget{{Kind: proto.SetupTmux, Status: proto.SetupSkipped, Action: proto.SetupNone, Message: "tmux not installed", Options: []string{}}}
		want := "'/helper' setup --json --check --tmux"
		if noAgents {
			opts.Dirs = map[string][]string{proto.AgentClaude: {"invalid ignored"}, proto.AgentCodex: {"relative ignored"}, "unknown": {"also ignored"}}
			want += " --no-agents"
		} else {
			want += " --agent-dir 'claude=/u/.claude' --agent-dir 'codex=/u/.codex' --agent-dir 'pi=/u/.pi/agent'"
			for _, spec := range proto.SetupAgents() {
				targets = append(targets, proto.SetupTarget{Agent: spec.Kind, Kind: proto.SetupDirectory, Path: opts.Dirs[spec.Kind][0], Status: proto.SetupSkipped, Action: proto.SetupNone})
			}
		}
		ex := setupExecFunc(func(_ context.Context, command string, _ int) ([]byte, error) {
			if command != want {
				t.Errorf("%q want %q", command, want)
			}
			return json.Marshal(proto.SetupReport{Mode: proto.SetupCheck, Targets: targets})
		})
		if _, err := runSetup(context.Background(), ex, "/helper", opts); err != nil {
			t.Fatal(err)
		}
	}
	called := false
	ex := setupExecFunc(func(context.Context, string, int) ([]byte, error) { called = true; return nil, nil })
	if _, err := runSetup(context.Background(), ex, "/helper", SetupOptions{NoAgents: true}); !errors.Is(err, ErrSetupDirectories) || called {
		t.Fatal("accepted no-agents without tmux", err)
	}
}

func TestSetupReportTmuxValidation(t *testing.T) {
	opts := SetupOptions{Check: true, Tmux: true, NoAgents: true}
	item := proto.SetupTarget{Kind: proto.SetupTmux, Path: "/u/.tmux.conf", Status: proto.SetupMissing, Action: proto.SetupUpdate, Options: []string{"focus-events"}}
	valid := func(targets []proto.SetupTarget, o SetupOptions) bool {
		return validSetupReport(proto.SetupReport{Mode: proto.SetupCheck, Targets: targets}, o)
	}
	if !valid([]proto.SetupTarget{item}, opts) {
		t.Fatal("rejected valid tmux report")
	}
	for _, options := range [][]string{{"unknown"}, {"focus-events", "focus-events"}} {
		bad := item
		bad.Options = options
		if valid([]proto.SetupTarget{bad}, opts) {
			t.Fatal("accepted options", options)
		}
	}
	for _, name := range []string{"relative", "~/.tmux.conf", "/u/\nsecret", "/u/*"} {
		bad := item
		bad.Path = name
		if valid([]proto.SetupTarget{bad}, opts) {
			t.Fatal("accepted path", name)
		}
	}
	bad := item
	bad.Status = proto.SetupUntrusted
	if valid([]proto.SetupTarget{bad}, opts) {
		t.Fatal("accepted untrusted tmux")
	}
	bad = item
	bad.Agent = proto.AgentClaude
	if valid([]proto.SetupTarget{bad}, opts) || valid([]proto.SetupTarget{item, item}, opts) || valid(nil, opts) {
		t.Fatal("accepted wrong/duplicate/missing tmux target")
	}
	opts.Tmux = false
	if valid([]proto.SetupTarget{item}, opts) {
		t.Fatal("accepted unrequested tmux")
	}
	opts = SetupOptions{Check: true, Tmux: true, Dirs: map[string][]string{proto.AgentClaude: {"/u/.claude"}, proto.AgentCodex: {"/u/.codex"}, proto.AgentPi: {"/u/.pi/agent"}}}
	agents := []proto.SetupTarget{
		{Agent: "claude", Kind: proto.SetupDirectory, Path: "/u/.claude", Status: proto.SetupSkipped, Action: proto.SetupNone},
		{Agent: "codex", Kind: proto.SetupDirectory, Path: "/u/.codex", Status: proto.SetupSkipped, Action: proto.SetupNone},
		{Agent: proto.AgentPi, Kind: proto.SetupDirectory, Path: "/u/.pi/agent", Status: proto.SetupSkipped, Action: proto.SetupNone},
	}
	if valid(agents, opts) {
		t.Fatal("accepted missing tmux alongside agents")
	}
	if !valid(append(agents, item), opts) {
		t.Fatal("rejected combined report")
	}
}

func TestSetupReportRejectsAgentOptions(t *testing.T) {
	opts := SetupOptions{Check: true, Dirs: map[string][]string{proto.AgentClaude: {"/u/.claude"}, proto.AgentCodex: {"/u/.codex"}, proto.AgentPi: {"/u/.pi/agent"}}}
	report := proto.SetupReport{Mode: proto.SetupCheck, Targets: []proto.SetupTarget{
		{Agent: "claude", Kind: proto.SetupDirectory, Path: "/u/.claude", Status: proto.SetupSkipped, Action: proto.SetupNone},
		{Agent: "codex", Kind: proto.SetupDirectory, Path: "/u/.codex", Status: proto.SetupSkipped, Action: proto.SetupNone},
		{Agent: proto.AgentPi, Kind: proto.SetupDirectory, Path: "/u/.pi/agent", Status: proto.SetupSkipped, Action: proto.SetupNone},
	}}
	if !validSetupReport(report, opts) {
		t.Fatal("invalid fixture")
	}
	for _, options := range [][]string{{}, {"focus-events"}} {
		report.Targets[0].Options = options
		if validSetupReport(report, opts) {
			t.Fatal("accepted non-tmux options", options)
		}
	}
	report.Targets[0].Options = nil
	for _, options := range []string{"null", "[]", `["focus-events"]`} {
		encoded, _ := json.Marshal(report)
		wire := strings.Replace(string(encoded), `"message":""`, `"message":"","options":`+options, 1)
		ex := setupExecFunc(func(context.Context, string, int) ([]byte, error) { return []byte(wire), nil })
		if _, err := runSetup(context.Background(), ex, "/helper", opts); !errors.Is(err, ErrSetupReport) {
			t.Fatal("accepted non-tmux JSON options", options, err)
		}
	}
	opts = SetupOptions{Check: true, Tmux: true, NoAgents: true}
	report.Targets = []proto.SetupTarget{{Kind: proto.SetupTmux, Status: proto.SetupSkipped, Action: proto.SetupNone}}
	encoded, _ := json.Marshal(report)
	wire := strings.Replace(string(encoded), `"message":""`, `"message":"","options":null`, 1)
	ex := setupExecFunc(func(context.Context, string, int) ([]byte, error) { return []byte(wire), nil })
	if _, err := runSetup(context.Background(), ex, "/helper", opts); !errors.Is(err, ErrSetupReport) {
		t.Fatal("accepted null tmux JSON options", err)
	}
}
