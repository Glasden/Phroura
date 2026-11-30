package helper

import (
	"io"
	"os"
	"path"
	"strconv"
	"strings"

	"phroura/internal/proto"
)

// maxAncestors bounds the walk up the process tree (§5.2).
const maxAncestors = 32

// Size caps of what is read from /proc.
const (
	maxStatSize    = 4 << 10
	maxCmdlineSize = 64 << 10
)

// DetectOrigin returns where a CLI call comes from (§5.2): the parent
// process and the working directory, the tmux pane from $TMUX and
// $TMUX_PANE, the tab from $PHROURA_TAB, and the coding agent found among
// the ancestors in /proc. It never calls tmux. Via is proto.ViaCLI.
//
// Under an agent process that serves several panes (Codex's app-server
// daemon) the environment is the one that process started with, naming
// whichever pane started it: the pane and the tab are left out rather than
// routing to the wrong session (spikes/04-codex-hooks).
func DetectOrigin(env Env) proto.Origin {
	o := proto.Origin{PID: env.getppid(), CWD: env.getwd(), Via: proto.ViaCLI}
	if t := env.getenv("TMUX"); t != "" {
		socket, _, _ := strings.Cut(t, ",")
		o.Tmux = &proto.TmuxOrigin{Pane: env.getenv("TMUX_PANE"), Socket: socket}
	}
	if tab := env.getenv("PHROURA_TAB"); tab != "" {
		o.Tab = &tab
	}
	if env.ProcRoot != "" {
		var shared bool
		o.Agent, shared = findAgent(env.ProcRoot, o.PID)
		if shared {
			o.Tmux, o.Tab = nil, nil
		}
	}
	return o
}

// reporterPID returns the agent process a report comes from, or 0 when no agent
// is among the ancestors. The report caches key on it with the conversation
// (§7.5): the terminal keeps reports by tmux session and forgets them when that
// session goes or its agent ends, so a conversation resumed in another process
// must be told again even when nothing else changed.
func reporterPID(env Env) int {
	if env.ProcRoot == "" {
		return 0
	}
	agent, _ := findAgent(env.ProcRoot, env.getppid())
	if agent == nil {
		return 0
	}
	return agent.PID
}

// findAgent walks up the process tree from pid, at most maxAncestors
// processes, and returns the first coding agent on the way, and whether
// that process serves several panes. It stops at pid 1, at the tmux
// server, which is above every pane, and at a process whose stat it cannot
// read.
func findAgent(procRoot string, pid int) (agent *proto.AgentOrigin, shared bool) {
	for range maxAncestors {
		if pid <= 1 {
			return nil, false
		}
		dir := path.Join(procRoot, strconv.Itoa(pid)) // a server path: package path (AGENTS.md invariant 1)
		comm, ppid, ok := readStat(path.Join(dir, "stat"))
		if !ok || strings.HasPrefix(comm, "tmux") {
			return nil, false
		}
		// An unreadable cmdline reads as empty: comm can still match.
		argv := readArgv(path.Join(dir, "cmdline"))
		if kind := agentKind(comm, argv); kind != "" {
			cwd, err := os.Readlink(path.Join(dir, "cwd"))
			if err != nil {
				cwd = ""
			}
			host, ok := lookupAdapter(kind).(sharedHost)
			return &proto.AgentOrigin{Kind: kind, Name: comm, PID: pid, CWD: cwd}, ok && host.SharedProcess(argv)
		}
		pid = ppid
	}
	return nil, false
}

// nestedAgent reports whether the first agent above pid, the one findAgent
// returns, runs under an agent of another kind, met before the tmux server or
// the head of the chain: the outer one ran it as a command, as pi or Claude run
// "agy -p" in their shell tool. Its hooks tell its own conversation, while the
// pane's agent is the outer one, nearest the pane (protocol §6.5, §7.5).
// Nesting within one kind is the kind's to tell: agy runs commands in agy
// processes too.
func nestedAgent(procRoot string, pid int) bool {
	if procRoot == "" {
		return false
	}
	first := ""
	for range maxAncestors {
		if pid <= 1 {
			return false
		}
		dir := path.Join(procRoot, strconv.Itoa(pid))
		comm, ppid, ok := readStat(path.Join(dir, "stat"))
		if !ok || strings.HasPrefix(comm, "tmux") {
			return false
		}
		if kind := agentKind(comm, readArgv(path.Join(dir, "cmdline"))); kind != "" {
			if first == "" {
				first = kind
			} else if kind != first {
				return true
			}
		}
		pid = ppid
	}
	return false
}

// agentKind returns the kind of agent a process is (§5.2), or "". The name
// decides first: a process named after one agent is that agent, whatever
// its arguments say.
func agentKind(comm string, argv []string) string {
	recognizers := capable[processRecognizer]()
	for _, a := range recognizers {
		if a.MatchProcess(comm, "") {
			return a.Kind()
		}
	}
	if target := runTarget(argv); target != "" {
		for _, a := range recognizers {
			if a.MatchProcess(comm, target) {
				return a.Kind()
			}
		}
	}
	return ""
}

// runTarget returns what a process runs: its program and, for an interpreter
// like node, the script, which is the first argument that is not a flag.
// The rest is data, and may be a prompt that names another agent (ADR-0016),
// so it is not looked at. Nor is an argument with a space in it, like the
// command of "sh -c", and nothing after "--".
//
// Telling flags' values from scripts would take each interpreter's options, so
// "node --require x cli.js" and a script path with a space read as no agent:
// a miss, never the wrong agent (protocol §5.2).
func runTarget(argv []string) string {
	if len(argv) == 0 {
		return ""
	}
	for _, arg := range argv[1:] {
		if arg == "--" {
			break
		}
		if !strings.HasPrefix(arg, "-") {
			if strings.ContainsAny(arg, " \t\n") {
				break
			}
			return argv[0] + " " + arg
		}
	}
	return argv[0]
}

// readStat returns the name and the parent of a process from its
// /proc/<pid>/stat: "<pid> (<comm>) <state> <ppid> ...". The name may
// hold spaces and parentheses, so it runs from the first "(" to the last
// ")".
func readStat(name string) (comm string, ppid int, ok bool) {
	b, err := readFileLimit(name, maxStatSize)
	if err != nil {
		return "", 0, false
	}
	s := string(b)
	open, end := strings.IndexByte(s, '('), strings.LastIndexByte(s, ')')
	if open < 0 || end < open {
		return "", 0, false
	}
	fields := strings.Fields(s[end+1:])
	if len(fields) < 2 {
		return "", 0, false
	}
	ppid, err = strconv.Atoi(fields[1])
	if err != nil {
		return "", 0, false
	}
	return s[open+1 : end], ppid, true
}

// readArgv returns the arguments of a process from its /proc/<pid>/cmdline,
// which ends each with a NUL; nil when unreadable or empty.
func readArgv(name string) []string {
	b, err := readFileLimit(name, maxCmdlineSize)
	if err != nil {
		return nil
	}
	s := strings.TrimRight(string(b), "\x00")
	if s == "" {
		return nil
	}
	return strings.Split(s, "\x00")
}

// readFileLimit reads at most limit bytes of a file. Files in /proc
// report size 0, so it reads to the end rather than trusting the size.
func readFileLimit(name string, limit int64) ([]byte, error) {
	f, err := openRegularFile(name)
	if err != nil {
		return nil, err
	}
	defer f.Close()
	return io.ReadAll(io.LimitReader(f, limit))
}
