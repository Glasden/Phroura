package helper

import (
	"io"
	"os"
	"path"
	"strconv"
	"strings"

	"glaterm/internal/proto"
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
// $TMUX_PANE, the tab from $GLATERM_TAB, and the coding agent found among
// the ancestors in /proc. It never calls tmux. Via is proto.ViaCLI.
func DetectOrigin(env Env) proto.Origin {
	o := proto.Origin{PID: env.getppid(), CWD: env.getwd(), Via: proto.ViaCLI}
	if t := env.getenv("TMUX"); t != "" {
		socket, _, _ := strings.Cut(t, ",")
		o.Tmux = &proto.TmuxOrigin{Pane: env.getenv("TMUX_PANE"), Socket: socket}
	}
	if tab := env.getenv("GLATERM_TAB"); tab != "" {
		o.Tab = &tab
	}
	if env.ProcRoot != "" {
		o.Agent = findAgent(env.ProcRoot, o.PID)
	}
	return o
}

// findAgent walks up the process tree from pid, at most maxAncestors
// processes, and returns the first coding agent on the way. It stops at
// pid 1, at the tmux server, which is above every pane, and at a process
// whose stat it cannot read.
func findAgent(procRoot string, pid int) *proto.AgentOrigin {
	for range maxAncestors {
		if pid <= 1 {
			return nil
		}
		dir := path.Join(procRoot, strconv.Itoa(pid)) // a server path: package path (AGENTS.md invariant 1)
		comm, ppid, ok := readStat(path.Join(dir, "stat"))
		if !ok || strings.HasPrefix(comm, "tmux") {
			return nil
		}
		// An unreadable cmdline reads as empty: comm can still match.
		if kind := agentKind(comm, readCmdline(path.Join(dir, "cmdline"))); kind != "" {
			cwd, err := os.Readlink(path.Join(dir, "cwd"))
			if err != nil {
				cwd = ""
			}
			return &proto.AgentOrigin{Kind: kind, Name: comm, PID: pid, CWD: cwd}
		}
		pid = ppid
	}
	return nil
}

// agentKind returns the kind of agent a process is (§5.2), or "".
func agentKind(comm, cmdline string) string {
	switch {
	case comm == "claude" || strings.Contains(cmdline, "@anthropic-ai/claude-code"):
		return proto.AgentClaude
	case comm == "codex" || strings.HasPrefix(comm, "codex-"):
		return proto.AgentCodex
	case comm == "gemini" || strings.Contains(cmdline, "@google/gemini-cli"):
		return proto.AgentGemini
	}
	return ""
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

// readCmdline returns the command line of a process from its
// /proc/<pid>/cmdline, arguments joined by spaces; "" when unreadable.
func readCmdline(name string) string {
	b, err := readFileLimit(name, maxCmdlineSize)
	if err != nil {
		return ""
	}
	return strings.TrimSpace(strings.ReplaceAll(string(b), "\x00", " "))
}

// readFileLimit reads at most limit bytes of a file. Files in /proc
// report size 0, so it reads to the end rather than trusting the size.
func readFileLimit(name string, limit int64) ([]byte, error) {
	f, err := os.Open(name)
	if err != nil {
		return nil, err
	}
	defer f.Close()
	return io.ReadAll(io.LimitReader(f, limit))
}
