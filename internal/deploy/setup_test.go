package deploy

import (
	"context"
	"crypto/ed25519"
	"crypto/rand"
	"encoding/json"
	"errors"
	"io"
	"net"
	"path"
	"slices"
	"strings"
	"testing"
	"time"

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
	opts := SetupOptions{Check: true, Dirs: map[string][]string{
		proto.AgentClaude:   {"/home/u/.claude", "/home/u/profile ' $(sentinel)"},
		proto.AgentCodex:    {"/home/u/codex"},
		proto.AgentPi:       {"/home/u/.pi/agent"},
		proto.AgentAgy:      {"/u/.gemini"},
		proto.AgentOpenCode: {"/u/.config/opencode"},
	}}
	report := proto.SetupReport{Mode: proto.SetupCheck, Targets: []proto.SetupTarget{}}
	for _, dir := range opts.Dirs[proto.AgentClaude] {
		report.Targets = append(report.Targets, proto.SetupTarget{Agent: proto.AgentClaude, Kind: proto.SetupDirectory, Path: dir, Status: proto.SetupSkipped, Action: proto.SetupNone})
	}
	report.Targets = append(report.Targets, proto.SetupTarget{Agent: proto.AgentCodex, Kind: proto.SetupDirectory, Path: opts.Dirs[proto.AgentCodex][0], Status: proto.SetupError, Action: proto.SetupNone, Message: "private sentinel"})
	for _, agent := range []string{proto.AgentPi, proto.AgentAgy, proto.AgentOpenCode} {
		report.Targets = append(report.Targets, proto.SetupTarget{Agent: agent, Kind: proto.SetupDirectory, Path: opts.Dirs[agent][0], Status: proto.SetupSkipped, Action: proto.SetupNone})
	}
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
	if err != nil || len(got.Targets) != 6 || got.Targets[2].Status != proto.SetupError {
		t.Fatalf("report %+v (%v)", got, err)
	}
	want := "'/home/u/helper '\\'' quoted' setup --json --check --agent-dir 'claude=/home/u/.claude' --agent-dir 'claude=/home/u/profile '\\'' $(sentinel)' --agent-dir 'codex=/home/u/codex' --agent-dir 'pi=/home/u/.pi/agent' --agent-dir 'agy=/u/.gemini' --agent-dir 'opencode=/u/.config/opencode'"
	if command := <-commands; command != want {
		t.Fatalf("command %q, want %q", command, want)
	}
}

type setupExecFunc func(context.Context, string, int) ([]byte, error)

func (fn setupExecFunc) Run(ctx context.Context, command string, limit int) ([]byte, error) {
	return fn(ctx, command, limit)
}

func TestRunSetupRejectsInvalidOutputAndDirectories(t *testing.T) {
	opts := SetupOptions{Check: true, Dirs: map[string][]string{
		proto.AgentClaude: {"/home/u/.claude"}, proto.AgentCodex: {"/home/u/.codex"}, proto.AgentPi: {"/home/u/.pi/agent"},
		proto.AgentAgy: {"/u/.gemini"}, proto.AgentOpenCode: {"/u/.config/opencode"},
	}}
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
		{"missing claude", map[string][]string{proto.AgentCodex: {"/u/.codex"}, proto.AgentPi: {"/u/.pi/agent"}, proto.AgentAgy: {"/u/.gemini"}}},
		{"missing codex", map[string][]string{proto.AgentClaude: {"/u/.claude"}, proto.AgentPi: {"/u/.pi/agent"}, proto.AgentAgy: {"/u/.gemini"}}},
		{"empty kind directories", map[string][]string{proto.AgentClaude: {}, proto.AgentCodex: {"/u/.codex"}, proto.AgentPi: {"/u/.pi/agent"}, proto.AgentAgy: {"/u/.gemini"}}},
		{"unknown kind", map[string][]string{proto.AgentClaude: {"/u/.claude"}, proto.AgentCodex: {"/u/.codex"}, proto.AgentPi: {"/u/.pi/agent"}, "cursor": {"/u/cursor"}}},
		{"recognition only", map[string][]string{proto.AgentClaude: {"/u/.claude"}, proto.AgentCodex: {"/u/.codex"}, proto.AgentPi: {"/u/.pi/agent"}, proto.AgentGemini: {"/u/.gemini"}}},
		{"relative codex", map[string][]string{proto.AgentClaude: {"/u/.claude"}, proto.AgentCodex: {"relative"}, proto.AgentPi: {"/u/.pi/agent"}, proto.AgentAgy: {"/u/.gemini"}}},
		{"extra codex", map[string][]string{proto.AgentClaude: {"/u/.claude"}, proto.AgentCodex: {"/u/a", "/u/b"}, proto.AgentPi: {"/u/.pi/agent"}, proto.AgentAgy: {"/u/.gemini"}}},
		{"extra claude", map[string][]string{proto.AgentClaude: slices.Repeat([]string{"/u/.claude"}, proto.MaxSessionRoots+1), proto.AgentCodex: {"/u/.codex"}, proto.AgentPi: {"/u/.pi/agent"}, proto.AgentAgy: {"/u/.gemini"}}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			if tc.dirs != nil {
				tc.dirs[proto.AgentOpenCode] = []string{"/u/.config/opencode"}
			}
			called := false
			ex := setupExecFunc(func(context.Context, string, int) ([]byte, error) { called = true; return nil, nil })
			if _, err := runSetup(context.Background(), ex, "/helper", SetupOptions{Dirs: tc.dirs}); !errors.Is(err, ErrSetupDirectories) || called {
				t.Fatalf("invalid directories reached exec: called=%v err=%v", called, err)
			}
		})
	}
}

func TestSetupReportAgentValidation(t *testing.T) {
	opts := SetupOptions{Check: true, Dirs: map[string][]string{
		proto.AgentClaude: {"/u/shared/.", "/u/other"}, proto.AgentCodex: {"/u/shared"}, proto.AgentPi: {"/u/.pi/agent"},
		proto.AgentAgy: {"/u/.gemini"}, proto.AgentOpenCode: {"/u/.config/opencode"},
	}}
	base := proto.SetupReport{Mode: proto.SetupCheck}
	for _, spec := range proto.SetupAgents() {
		for _, dir := range opts.Dirs[spec.Kind] {
			for _, file := range SetupFilesOf(spec, opts) {
				base.Targets = append(base.Targets, proto.SetupTarget{Agent: spec.Kind, Kind: file.Kind, Path: path.Join(dir, file.Name), Status: proto.SetupMissing, Action: proto.SetupCreate, Add: []proto.SetupChange{}, Remove: []proto.SetupChange{}})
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
		{"untrusted rules", func(r *proto.SetupReport) { r.Targets[6].Status = proto.SetupUntrusted }, false},
		{"untrusted docs", func(r *proto.SetupReport) { r.Targets[7].Status = proto.SetupUntrusted }, false},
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

func TestRunSetupTmuxAndNoAgents(t *testing.T) {
	for _, noAgents := range []bool{false, true} {
		opts := SetupOptions{Check: true, Tmux: true, NoAgents: noAgents, Dirs: map[string][]string{
			proto.AgentClaude: {"/u/.claude"}, proto.AgentCodex: {"/u/.codex"}, proto.AgentPi: {"/u/.pi/agent"},
			proto.AgentAgy: {"/u/.gemini"}, proto.AgentOpenCode: {"/u/.config/opencode"},
		}}
		targets := []proto.SetupTarget{{Kind: proto.SetupTmux, Status: proto.SetupSkipped, Action: proto.SetupNone, Message: "tmux not installed", Options: []string{}, Running: setupBool(false), Add: []proto.SetupChange{}, Remove: []proto.SetupChange{}}}
		want := "'/helper' setup --json --check --tmux"
		if noAgents {
			opts.Dirs = nil
			want += " --no-agents"
		} else {
			want += " --agent-dir 'claude=/u/.claude' --agent-dir 'codex=/u/.codex' --agent-dir 'pi=/u/.pi/agent' --agent-dir 'agy=/u/.gemini' --agent-dir 'opencode=/u/.config/opencode'"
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
	item := proto.SetupTarget{Kind: proto.SetupTmux, Path: "/u/.tmux.conf", Status: proto.SetupMissing, Action: proto.SetupUpdate, Options: []string{"focus-events"}, Running: setupBool(false), Add: []proto.SetupChange{}, Remove: []proto.SetupChange{}}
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
	opts = SetupOptions{Check: true, Tmux: true, Dirs: map[string][]string{
		proto.AgentClaude: {"/u/.claude"}, proto.AgentCodex: {"/u/.codex"}, proto.AgentPi: {"/u/.pi/agent"},
		proto.AgentAgy: {"/u/.gemini"}, proto.AgentOpenCode: {"/u/.config/opencode"},
	}}
	agents := []proto.SetupTarget{
		{Agent: "claude", Kind: proto.SetupDirectory, Path: "/u/.claude", Status: proto.SetupSkipped, Action: proto.SetupNone},
		{Agent: "codex", Kind: proto.SetupDirectory, Path: "/u/.codex", Status: proto.SetupSkipped, Action: proto.SetupNone},
		{Agent: proto.AgentPi, Kind: proto.SetupDirectory, Path: "/u/.pi/agent", Status: proto.SetupSkipped, Action: proto.SetupNone},
		{Agent: proto.AgentAgy, Kind: proto.SetupDirectory, Path: "/u/.gemini", Status: proto.SetupSkipped, Action: proto.SetupNone},
		{Agent: proto.AgentOpenCode, Kind: proto.SetupDirectory, Path: "/u/.config/opencode", Status: proto.SetupSkipped, Action: proto.SetupNone},
	}
	if valid(agents, opts) {
		t.Fatal("accepted missing tmux alongside agents")
	}
	if !valid(append(agents, item), opts) {
		t.Fatal("rejected combined report")
	}
}

func TestSetupReportRejectsAgentOptions(t *testing.T) {
	opts := SetupOptions{Check: true, Dirs: map[string][]string{
		proto.AgentClaude: {"/u/.claude"}, proto.AgentCodex: {"/u/.codex"}, proto.AgentPi: {"/u/.pi/agent"},
		proto.AgentAgy: {"/u/.gemini"}, proto.AgentOpenCode: {"/u/.config/opencode"},
	}}
	report := proto.SetupReport{Mode: proto.SetupCheck, Targets: []proto.SetupTarget{
		{Agent: "claude", Kind: proto.SetupDirectory, Path: "/u/.claude", Status: proto.SetupSkipped, Action: proto.SetupNone},
		{Agent: "codex", Kind: proto.SetupDirectory, Path: "/u/.codex", Status: proto.SetupSkipped, Action: proto.SetupNone},
		{Agent: proto.AgentPi, Kind: proto.SetupDirectory, Path: "/u/.pi/agent", Status: proto.SetupSkipped, Action: proto.SetupNone},
		{Agent: proto.AgentAgy, Kind: proto.SetupDirectory, Path: "/u/.gemini", Status: proto.SetupSkipped, Action: proto.SetupNone},
		{Agent: proto.AgentOpenCode, Kind: proto.SetupDirectory, Path: "/u/.config/opencode", Status: proto.SetupSkipped, Action: proto.SetupNone},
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

func setupBool(v bool) *bool { return &v }

func TestSetupKeysReportValidation(t *testing.T) {
	empty := []proto.SetupChange{}
	claudeRoot := "/home/u/.claude"
	codexRoot := "/home/u/.codex"
	claudeOptions := SetupOptions{Check: true, Keys: true, Agents: []string{proto.AgentClaude},
		Dirs: map[string][]string{proto.AgentClaude: {claudeRoot}}}
	codexOptions := SetupOptions{Check: true, Keys: true, Agents: []string{proto.AgentCodex},
		Dirs: map[string][]string{proto.AgentCodex: {codexRoot}}}
	for _, tc := range []struct {
		name, agent string
		change      proto.SetupChange
		remove, ok  bool
	}{
		{"Claude create", "claude", proto.SetupChange{Op: "create", Text: `{"bindings":[{"context":"Chat","bindings":{"ctrl+x ctrl+y":"chat:queueSubmit"}}]}`}, false, true},
		{"Claude array insert", "claude", proto.SetupChange{Op: "insert", Line: 1, Pointer: "/bindings", Text: `[{"context":"Chat","bindings":{"ctrl+x ctrl+y":"chat:queueSubmit"}}]`}, false, true},
		{"Claude member insert", "claude", proto.SetupChange{Op: "insert", Line: 2, Pointer: "/bindings/1/bindings/ctrl+x ctrl+y", Text: `"chat:queueSubmit"`}, false, true},
		{"Claude block delete", "claude", proto.SetupChange{Op: "delete", Line: 3, Lines: 2, Pointer: "/bindings/0"}, true, true},
		{"Claude alias keep", "claude", proto.SetupChange{Op: "keep", Line: 1, Lines: 1, Pointer: "/bindings/1", Reason: "modified"}, true, true},
		{"Claude invalid pointer", "claude", proto.SetupChange{Op: "delete", Line: 1, Lines: 1, Pointer: "/bindings/-1"}, true, false},
		{"Claude alias in report", "claude", proto.SetupChange{Op: "keep", Line: 1, Lines: 1, Pointer: "/bindings/0/bindings/Control+x Control+y", Reason: "modified"}, true, false},
		{"Claude wrong action", "claude", proto.SetupChange{Op: "insert", Line: 2, Pointer: "/bindings/1/bindings/ctrl+x ctrl+y", Text: `"chat:other"`}, false, false},
		{"Claude duplicate JSON key", "claude", proto.SetupChange{Op: "insert", Line: 2, Pointer: "/bindings/1", Text: `{"context":"Chat","context":"Chat","bindings":{"ctrl+x ctrl+y":"chat:queueSubmit"}}`}, false, false},
		{"Codex create", "codex", proto.SetupChange{Op: "create", Text: "[tui.keymap.composer]\nsubmit = [\"enter\", \"ctrl-x ctrl-y\"]\nqueue = [\"tab\", \"ctrl-x ctrl-t\"]\n"}, false, true},
		{"Codex insert", "codex", proto.SetupChange{Op: "insert", Line: 1, Text: "keymap.composer.submit = [\"enter\", \"ctrl-x ctrl-y\"]\n"}, false, true},
		{"Codex unsupported root key", "codex", proto.SetupChange{Op: "insert", Line: 1, Text: "tui.keymap.composer.submit = [\"enter\", \"ctrl-x ctrl-y\"]\n"}, false, false},
		{"Codex wrap", "codex", proto.SetupChange{Op: "wrap", Line: 2, Suffix: `, "ctrl-x ctrl-y"`}, false, true},
		{"Codex wrap no line", "codex", proto.SetupChange{Op: "wrap", Suffix: `, "ctrl-x ctrl-y"`}, false, false},
		{"Codex wrap user text", "codex", proto.SetupChange{Op: "wrap", Line: 2, Suffix: `, "ctrl-x ctrl-y"`, Text: "untrusted"}, false, false},
		{"Codex wrap in remove", "codex", proto.SetupChange{Op: "wrap", Line: 2, Suffix: `, "ctrl-x ctrl-y"`}, true, false},
		{"Codex unwrap", "codex", proto.SetupChange{Op: "unwrap", Line: 2, Suffix: `, "ctrl-x ctrl-t"`}, true, true},
		{"Codex unwrap with pointer", "codex", proto.SetupChange{Op: "unwrap", Line: 2, Pointer: "/submit", Suffix: `, "ctrl-x ctrl-y"`}, true, false},
		{"Codex unwrap bad suffix", "codex", proto.SetupChange{Op: "unwrap", Line: 2, Suffix: `, "ctrl-x ctrl-z"`}, true, false},
		{"Codex delete", "codex", proto.SetupChange{Op: "delete", Line: 1, Lines: 1, Text: "[tui.keymap.composer]\n"}, true, true},
		{"Codex delete multiple lines", "codex", proto.SetupChange{Op: "delete", Line: 1, Lines: 2}, true, false},
		{"Codex keep comment", "codex", proto.SetupChange{Op: "keep", Line: 2, Lines: 1, Reason: "modified"}, true, true},
		{"Codex keep symlink", "codex", proto.SetupChange{Op: "keep", Line: 2, Lines: 1, Reason: "symlink"}, true, false},
		{"Codex line out of bounds", "codex", proto.SetupChange{Op: "keep", Line: (1 << 20) + 1, Lines: 1, Reason: "modified"}, true, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			opts, dir := claudeOptions, claudeRoot
			if tc.agent == proto.AgentCodex {
				opts, dir = codexOptions, codexRoot
			}
			spec, _ := proto.LookupAgent(tc.agent)
			report := proto.SetupReport{Mode: proto.SetupCheck}
			for _, file := range SetupFilesOf(spec, opts) {
				target := proto.SetupTarget{Kind: file.Kind, Agent: tc.agent, Path: path.Join(dir, file.Name),
					Status: proto.SetupOK, Action: proto.SetupNone, Add: empty, Remove: empty}
				if file.Kind == proto.SetupKeys {
					if tc.remove {
						target.Remove = []proto.SetupChange{tc.change}
					} else {
						target.Add = []proto.SetupChange{tc.change}
					}
				}
				report.Targets = append(report.Targets, target)
			}
			if got := ValidSetupReport(report, opts); got != tc.ok {
				t.Fatalf("validation: got %t, want %t for %+v", got, tc.ok, tc.change)
			}
		})
	}
}

func TestRunSetupKeysOptions(t *testing.T) {
	const agent, root = proto.AgentCodex, "/home/u/.codex"
	opts := SetupOptions{Keys: true, Agents: []string{agent}, Dirs: map[string][]string{agent: {root}}}
	spec, _ := proto.LookupAgent(agent)
	for _, mode := range []string{proto.SetupCheck, proto.SetupApply, proto.SetupRemove} {
		t.Run(mode, func(t *testing.T) {
			options := opts
			options.Check, options.Remove = mode == proto.SetupCheck, mode == proto.SetupRemove
			report := proto.SetupReport{Mode: mode}
			for _, file := range SetupFilesOf(spec, options) {
				target := proto.SetupTarget{Agent: agent, Kind: file.Kind, Path: path.Join(root, file.Name), Status: proto.SetupOK, Action: proto.SetupNone}
				if options.Check || !options.Remove {
					target.Add = []proto.SetupChange{}
				}
				if options.Check || options.Remove {
					target.Remove = []proto.SetupChange{}
				}
				report.Targets = append(report.Targets, target)
			}
			ex := setupExecFunc(func(_ context.Context, command string, _ int) ([]byte, error) {
				if !strings.Contains(command, " --keys") || strings.Contains(command, " --no-hooks --no-docs") == options.Check || strings.Contains(command, " --remove") != options.Remove {
					t.Fatalf("command: %s", command)
				}
				return json.Marshal(report)
			})
			got, err := runSetup(context.Background(), ex, "/home/u/.phroura/bin/phroura", options)
			if err != nil || got.Mode != mode || len(got.Targets) != len(report.Targets) || len(got.Targets) != 1 && !options.Check {
				t.Fatalf("report: %+v, %v", got, err)
			}
		})
	}
	unsupported := opts
	unsupported.Agents = []string{proto.AgentPi}
	unsupported.Dirs = map[string][]string{proto.AgentPi: {"/home/u/.pi/agent"}}
	for _, invalid := range []SetupOptions{
		unsupported,
		{NoAgents: true, Tmux: true, Keys: true, Check: true},
		{Keys: true, Statusline: true, Agents: []string{proto.AgentClaude}, Dirs: map[string][]string{proto.AgentClaude: {"/home/u/.claude"}}},
	} {
		if validSetupDirectories(invalid) {
			t.Fatalf("invalid options accepted: %+v", invalid)
		}
	}
}
