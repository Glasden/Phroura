package helper

import (
	"errors"
	"fmt"
	"os"
	"path"
	"reflect"
	"strconv"
	"strings"
	"testing"

	"phroura/internal/proto"
)

// fakeProc is a process of a fake /proc.
type fakeProc struct {
	pid, ppid int
	comm      string
	cmdline   []string // nil writes no cmdline file
	cwd       string   // "" writes no cwd link
}

// writeProcTree writes a fake /proc holding procs and returns its root.
func writeProcTree(t *testing.T, procs ...fakeProc) string {
	t.Helper()
	root := t.TempDir()
	for _, p := range procs {
		dir := path.Join(root, strconv.Itoa(p.pid))
		if err := os.MkdirAll(dir, 0o755); err != nil {
			t.Fatal(err)
		}
		stat := fmt.Sprintf("%d (%s) S %d %d %d 34817 %d 4194560 2034 0 0 0 9 3 0 0 20 0 1 0 1234567 9437184 1024 18446744073709551615\n",
			p.pid, p.comm, p.ppid, p.pid, p.pid, p.pid)
		if err := os.WriteFile(path.Join(dir, "stat"), []byte(stat), 0o644); err != nil {
			t.Fatal(err)
		}
		if p.cmdline != nil {
			cmdline := strings.Join(p.cmdline, "\x00") + "\x00"
			if err := os.WriteFile(path.Join(dir, "cmdline"), []byte(cmdline), 0o644); err != nil {
				t.Fatal(err)
			}
		}
		if p.cwd != "" {
			if err := os.Symlink(p.cwd, path.Join(dir, "cwd")); err != nil {
				t.Fatal(err)
			}
		}
	}
	return root
}

// chain returns n processes from pid down to its ancestors, each the
// parent of the one before, named comm; the last one's parent is ppid.
func chain(pid, n int, comm string, ppid int) []fakeProc {
	var procs []fakeProc
	for i := range n {
		parent := pid + i + 1
		if i == n-1 {
			parent = ppid
		}
		procs = append(procs, fakeProc{pid: pid + i, ppid: parent, comm: comm})
	}
	return procs
}

func TestFindAgent(t *testing.T) {
	nodeClaude := []string{"node", "/usr/lib/node_modules/@anthropic-ai/claude-code/cli.js", "--resume"}
	nodeGemini := []string{"node", "/home/u/.npm-global/lib/node_modules/@google/gemini-cli/dist/index.js"}
	tests := []struct {
		name  string
		start int
		procs []fakeProc
		want  *proto.AgentOrigin
	}{
		{
			name:  "claude by comm",
			start: 4242,
			procs: []fakeProc{
				{pid: 4242, ppid: 4000, comm: "bash", cmdline: []string{"/bin/bash", "-c", "phroura ping"}},
				{pid: 4000, ppid: 3500, comm: "claude", cwd: "/home/u/proj"},
				{pid: 3500, ppid: 3000, comm: "bash"},
				{pid: 3000, ppid: 1, comm: "tmux: server"},
			},
			want: &proto.AgentOrigin{Kind: proto.AgentClaude, Name: "claude", PID: 4000, CWD: "/home/u/proj"},
		},
		{
			name:  "claude through node's cmdline",
			start: 4242,
			procs: []fakeProc{
				{pid: 4242, ppid: 4100, comm: "bash"},
				{pid: 4100, ppid: 3500, comm: "node", cmdline: nodeClaude, cwd: "/home/u/proj"},
				{pid: 3500, ppid: 1, comm: "bash"},
			},
			want: &proto.AgentOrigin{Kind: proto.AgentClaude, Name: "node", PID: 4100, CWD: "/home/u/proj"},
		},
		{
			name:  "codex",
			start: 4242,
			procs: []fakeProc{{pid: 4242, ppid: 4200, comm: "sh"}, {pid: 4200, ppid: 1, comm: "codex", cwd: "/srv/app"}},
			want:  &proto.AgentOrigin{Kind: proto.AgentCodex, Name: "codex", PID: 4200, CWD: "/srv/app"},
		},
		{
			name:  "codex- prefix",
			start: 4242,
			procs: []fakeProc{{pid: 4242, ppid: 4200, comm: "bash"}, {pid: 4200, ppid: 1, comm: "codex-aarch64-u", cwd: "/srv/app"}},
			want:  &proto.AgentOrigin{Kind: proto.AgentCodex, Name: "codex-aarch64-u", PID: 4200, CWD: "/srv/app"},
		},
		{
			name:  "gemini by comm",
			start: 4242,
			procs: []fakeProc{{pid: 4242, ppid: 4300, comm: "bash"}, {pid: 4300, ppid: 1, comm: "gemini"}},
			want:  &proto.AgentOrigin{Kind: proto.AgentGemini, Name: "gemini", PID: 4300},
		},
		{
			name:  "gemini through node's cmdline",
			start: 4242,
			procs: []fakeProc{{pid: 4242, ppid: 4300, comm: "bash"}, {pid: 4300, ppid: 1, comm: "node", cmdline: nodeGemini, cwd: "/w"}},
			want:  &proto.AgentOrigin{Kind: proto.AgentGemini, Name: "node", PID: 4300, CWD: "/w"},
		},
		{
			name:  "the nearest agent wins",
			start: 4242,
			procs: []fakeProc{
				{pid: 4242, ppid: 4200, comm: "bash"},
				{pid: 4200, ppid: 4000, comm: "codex"},
				{pid: 4000, ppid: 1, comm: "claude"},
			},
			want: &proto.AgentOrigin{Kind: proto.AgentCodex, Name: "codex", PID: 4200},
		},
		{
			name:  "stops at the tmux server",
			start: 4242,
			procs: []fakeProc{
				{pid: 4242, ppid: 3000, comm: "bash"},
				{pid: 3000, ppid: 2000, comm: "tmux: server"},
				{pid: 2000, ppid: 1, comm: "claude"},
			},
		},
		{
			name:  "comm with spaces and parentheses",
			start: 4242,
			procs: []fakeProc{
				{pid: 4242, ppid: 4241, comm: "(sd-pam) x)"},
				{pid: 4241, ppid: 4000, comm: ") S 1 (x"}, // naive parsing would read ppid 1
				{pid: 4000, ppid: 1, comm: "claude", cwd: "/home/u/proj"},
			},
			want: &proto.AgentOrigin{Kind: proto.AgentClaude, Name: "claude", PID: 4000, CWD: "/home/u/proj"},
		},
		{
			name:  "32nd process is examined",
			start: 5000,
			procs: append(chain(5000, 31, "bash", 6000), fakeProc{pid: 6000, ppid: 1, comm: "claude"}),
			want:  &proto.AgentOrigin{Kind: proto.AgentClaude, Name: "claude", PID: 6000},
		},
		{
			name:  "33rd process is not",
			start: 5000,
			procs: append(chain(5000, 32, "bash", 6000), fakeProc{pid: 6000, ppid: 1, comm: "claude"}),
		},
		{
			name:  "a cycle ends at the depth limit",
			start: 5000,
			procs: chain(5000, 3, "bash", 5000),
		},
		{
			name:  "no proc dir",
			start: 4242,
		},
		{
			name:  "missing parent",
			start: 4242,
			procs: []fakeProc{{pid: 4242, ppid: 4000, comm: "bash"}},
		},
		{
			name:  "parent is init",
			start: 1,
			procs: []fakeProc{{pid: 1, ppid: 0, comm: "claude"}},
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			root := writeProcTree(t, tt.procs...)
			got, _ := findAgent(root, tt.start)
			if !reflect.DeepEqual(got, tt.want) {
				t.Errorf("got %+v, want %+v", got, tt.want)
			}
		})
	}
}

func TestReadStatMalformed(t *testing.T) {
	dir := t.TempDir()
	for _, s := range []string{"", "4242 bash S 1", "4242 (bash", "4242 (bash) S", "4242 (bash) S x"} {
		name := path.Join(dir, "stat")
		if err := os.WriteFile(name, []byte(s), 0o644); err != nil {
			t.Fatal(err)
		}
		if comm, ppid, ok := readStat(name); ok {
			t.Errorf("%q: got %q %d ok", s, comm, ppid)
		}
	}
}

func TestCodexSharedProcess(t *testing.T) {
	for _, c := range []struct {
		argv []string
		want bool
	}{
		{[]string{"/home/u/.codex/packages/app-server-daemon/releases/0.162.1/bin/codex", "app-server", "--listen", "unix://", "--managed-daemon"}, true},
		{[]string{"/home/my user/.codex/packages/app-server-daemon/releases/0.162.1/bin/codex", "app-server"}, true},
		{[]string{"codex", "-c", "model=x", "app-server", "--managed-daemon"}, true},
		{[]string{"codex", "app-server"}, true},
		{[]string{"codex"}, false},
		{[]string{"codex", "--no-daemon"}, false},
		{[]string{"codex", "fix the app-server"}, false},
		{[]string{"codex", "--no-daemon", "resume", "app-server"}, false},
		{nil, false},
	} {
		if got := (codexAgent{}).SharedProcess(c.argv); got != c.want {
			t.Errorf("SharedProcess(%q) = %v, want %v", c.argv, got, c.want)
		}
	}
}

func TestDetectOrigin(t *testing.T) {
	procRoot := writeProcTree(t,
		fakeProc{pid: 48211, ppid: 47002, comm: "bash"},
		fakeProc{pid: 47002, ppid: 1, comm: "claude", cwd: "/home/u/proj"},
	)
	tab := "t_2"
	daemonRoot := writeProcTree(t,
		fakeProc{pid: 52001, ppid: 51000, comm: "bash", cmdline: []string{"/bin/bash", "-c", "phroura preview 5173"}},
		fakeProc{pid: 51000, ppid: 50000, comm: "codex", cwd: "/srv/app", cmdline: []string{
			"/home/u/.codex/packages/app-server-daemon/releases/0.162.1/bin/codex", "app-server", "--listen", "unix:///home/u/.codex/app-server.sock", "--managed-daemon"}},
		fakeProc{pid: 50000, ppid: 1, comm: "codex", cmdline: []string{"codex"}},
		fakeProc{pid: 53001, ppid: 53000, comm: "bash"},
		fakeProc{pid: 53000, ppid: 1, comm: "codex", cwd: "/srv/app", cmdline: []string{"codex", "--no-daemon"}},
	)
	tests := []struct {
		name string
		env  Env
		want proto.Origin
	}{
		{
			name: "tmux pane with an agent",
			env: Env{
				Getenv:   mapEnv(map[string]string{"TMUX": "/tmp/tmux-1000/default,12345,0", "TMUX_PANE": "%3"}),
				Getwd:    func() (string, error) { return "/home/u/proj/web", nil },
				Getppid:  func() int { return 48211 },
				ProcRoot: procRoot,
			},
			want: proto.Origin{
				PID: 48211, CWD: "/home/u/proj/web",
				Tmux:  &proto.TmuxOrigin{Pane: "%3", Socket: "/tmp/tmux-1000/default"},
				Agent: &proto.AgentOrigin{Kind: proto.AgentClaude, Name: "claude", PID: 47002, CWD: "/home/u/proj"},
				Via:   proto.ViaCLI,
			},
		},
		{
			name: "tab, not in tmux",
			env: Env{
				Getenv:   mapEnv(map[string]string{"PHROURA_TAB": "t_2", "TMUX_PANE": "%9"}),
				Getwd:    func() (string, error) { return "", errors.New("deleted") },
				Getppid:  func() int { return 777 },
				ProcRoot: procRoot,
			},
			want: proto.Origin{PID: 777, Tab: &tab, Via: proto.ViaCLI},
		},
		{
			// Codex's app-server daemon runs hooks and agent commands with the
			// environment of the TUI that started it: pane %2, not this one.
			name: "under Codex's shared daemon",
			env: Env{
				Getenv:   mapEnv(map[string]string{"TMUX": "/tmp/tmux-1000/default,12345,0", "TMUX_PANE": "%2", "PHROURA_TAB": "t_1"}),
				Getwd:    func() (string, error) { return "/srv/app", nil },
				Getppid:  func() int { return 52001 },
				ProcRoot: daemonRoot,
			},
			want: proto.Origin{
				PID: 52001, CWD: "/srv/app",
				Agent: &proto.AgentOrigin{Kind: proto.AgentCodex, Name: "codex", PID: 51000, CWD: "/srv/app"},
				Via:   proto.ViaCLI,
			},
		},
		{
			name: "Codex with --no-daemon keeps the pane",
			env: Env{
				Getenv:   mapEnv(map[string]string{"TMUX": "/tmp/tmux-1000/default,12345,0", "TMUX_PANE": "%24"}),
				Getwd:    func() (string, error) { return "/srv/app", nil },
				Getppid:  func() int { return 53001 },
				ProcRoot: daemonRoot,
			},
			want: proto.Origin{
				PID: 53001, CWD: "/srv/app",
				Tmux:  &proto.TmuxOrigin{Pane: "%24", Socket: "/tmp/tmux-1000/default"},
				Agent: &proto.AgentOrigin{Kind: proto.AgentCodex, Name: "codex", PID: 53000, CWD: "/srv/app"},
				Via:   proto.ViaCLI,
			},
		},
		{
			name: "TMUX without commas",
			env:  Env{Getenv: mapEnv(map[string]string{"TMUX": "/tmp/s"})},
			want: proto.Origin{Tmux: &proto.TmuxOrigin{Socket: "/tmp/s"}, Via: proto.ViaCLI},
		},
		{
			name: "no proc root",
			env:  Env{Getppid: func() int { return 48211 }},
			want: proto.Origin{PID: 48211, Via: proto.ViaCLI},
		},
		{
			name: "zero Env",
			want: proto.Origin{Via: proto.ViaCLI},
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := DetectOrigin(tt.env); !reflect.DeepEqual(got, tt.want) {
				t.Errorf("got  %s\nwant %s", describeOrigin(got), describeOrigin(tt.want))
			}
		})
	}
}

func mapEnv(vars map[string]string) func(string) string {
	return func(k string) string { return vars[k] }
}

func describeOrigin(o proto.Origin) string {
	s := fmt.Sprintf("pid=%d cwd=%q via=%q", o.PID, o.CWD, o.Via)
	if o.Tmux != nil {
		s += fmt.Sprintf(" tmux=%+v", *o.Tmux)
	}
	if o.Tab != nil {
		s += fmt.Sprintf(" tab=%q", *o.Tab)
	}
	if o.Agent != nil {
		s += fmt.Sprintf(" agent=%+v", *o.Agent)
	}
	return s
}
