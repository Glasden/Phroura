package helper

import (
	"context"
	"errors"
	"io/fs"
	"os"
	"path"
	"sort"
	"strconv"
	"strings"
	"syscall"

	"phroura/internal/proto"
)

func (s *serveState) chatReady(ctx context.Context, p proto.ChatReadyParams) (proto.ChatReadyResult, error) {
	var zero proto.ChatReadyResult
	spec, ok := proto.LookupAgent(p.Agent)
	if !ok || p.Interrupt && !spec.ChatInterrupt || !p.Interrupt && !spec.ChatSend {
		return zero, proto.Errorf(proto.CodeUnsupported, "agent chat is unavailable")
	}
	exists, err := s.tmux.exists(ctx, p.Session)
	if err != nil {
		return zero, chatReadyError(err)
	}
	if !exists {
		return zero, proto.Errorf(proto.CodeNotFound, "session does not exist")
	}
	out, err := s.tmux.runEscapedInLimit(ctx, "", 1024,
		"display-message", "-p", "-t", tmuxArg("="+p.Session+":"), "#{pane_pid} #{pane_in_mode} #{pane_dead}")
	if err != nil {
		return zero, chatReadyError(err)
	}
	fields := strings.Split(strings.TrimSuffix(string(out), "\n"), " ")
	if len(fields) != 3 {
		return zero, chatReadyError(nil)
	}
	var numbers [3]int
	for i, field := range fields {
		numbers[i], ok = chatReadyDecimal(field)
		if !ok {
			return zero, chatReadyError(nil)
		}
	}
	if numbers[0] <= 0 || numbers[1] > 1 || numbers[2] > 1 {
		return zero, chatReadyError(nil)
	}
	if numbers[1] == 1 {
		return proto.ChatReadyResult{Reason: proto.ChatReadyInMode}, nil
	}
	if numbers[2] == 1 {
		return proto.ChatReadyResult{Reason: proto.ChatReadyNoAgent}, nil
	}
	tree, stats, err := chatReadyProcesses(s.cli.env.ProcRoot, numbers[0])
	if err != nil {
		return zero, err
	}
	pane, ok := stats[numbers[0]]
	if !ok {
		return zero, chatReadyError(nil)
	}
	agent, err := chatReadyAgent(tree, numbers[0])
	if err != nil {
		return zero, err
	}
	if agent == nil || agent.Kind != p.Agent {
		return proto.ChatReadyResult{Reason: proto.ChatReadyNoAgent}, nil
	}
	if group := stats[agent.PID].pgrp; group <= 0 || pane.tpgid <= 0 || group != pane.tpgid {
		return proto.ChatReadyResult{Reason: proto.ChatReadyBackground}, nil
	}
	return proto.ChatReadyResult{Ready: true}, nil
}

func chatReadyError(err error) error {
	if e, ok := proto.AsError(err); ok && e.Code == proto.CodeUnsupported {
		return e
	}
	return proto.Errorf(proto.CodeInternalError, "chat readiness check failed")
}

func chatReadyDecimal(field string) (int, bool) {
	if field == "" || strings.Trim(field, "0123456789") != "" {
		return 0, false
	}
	n, err := strconv.Atoi(field)
	return n, err == nil
}

type chatReadyStat struct {
	comm                string
	parent, pgrp, tpgid int
}

// Linux stat's comm may contain spaces and ')' characters. Fields following
// the last ')' start with state (field 3); pgrp is field 5, tpgid field 8.
func readChatReadyStat(root string, pid int) (chatReadyStat, error) {
	var zero chatReadyStat
	b, err := readFileLimit(path.Join(root, strconv.Itoa(pid), "stat"), maxStatSize+1)
	if err != nil {
		// Preserve the underlying error until the caller has distinguished a
		// disappeared/hidden process from malformed data or other I/O failures.
		return zero, err
	}
	if len(b) > maxStatSize {
		return zero, chatReadyError(nil)
	}
	s := string(b)
	open, end := strings.IndexByte(s, '('), strings.LastIndexByte(s, ')')
	if open < 0 || end <= open || end+1 >= len(s) || s[end+1] != ' ' || s[:open] != strconv.Itoa(pid)+" " {
		return zero, chatReadyError(nil)
	}
	fields := strings.Fields(s[end+1:])
	if len(fields) < 6 || len(fields[0]) != 1 || !strings.ContainsAny(fields[0], "RSDZTtXxKWPI") {
		return zero, chatReadyError(nil)
	}
	parent, parentOK := chatReadyDecimal(fields[1])
	pgrp, groupOK := chatReadyDecimal(fields[2])
	_, sessionOK := chatReadyDecimal(fields[3])
	tty := strings.TrimPrefix(fields[4], "-")
	_, ttyOK := chatReadyDecimal(tty)
	tpgid, foregroundOK := chatReadyDecimal(fields[5])
	// -1 is the kernel's value when the process has no controlling terminal.
	if fields[5] == "-1" {
		tpgid, foregroundOK = -1, true
	}
	if !parentOK || !groupOK || !sessionOK || !ttyOK || !foregroundOK {
		return zero, chatReadyError(nil)
	}
	return chatReadyStat{comm: s[open+1 : end], parent: parent, pgrp: pgrp, tpgid: tpgid}, nil
}

// Short-lived processes can exit during the scan; hidepid can hide another
// user's processes. Neither requires a complete tree: the final pgrp/tpgid
// comparison rejects an agent when another process group owns the foreground.
// The pane's own agent runs as the current user and remains readable. A process
// passed over here that would have been the nearest agent is another user's, as
// under sudo, or gone: it decides nothing unless it is in the foreground job with
// the agent found, at its depth or nearer, which no pane runs.
func chatReadyProcesses(root string, panePID int) (processTree, map[int]chatReadyStat, error) {
	tree := processTree{root: root, processes: map[int]*paneProcess{}}
	stats := map[int]chatReadyStat{}
	entries, err := os.ReadDir(root)
	if err != nil {
		return tree, nil, chatReadyError(nil)
	}
	for _, entry := range entries {
		pid, ok := chatReadyDecimal(entry.Name())
		if !ok || pid <= 0 || entry.Name() != strconv.Itoa(pid) || !entry.IsDir() {
			continue
		}
		stat, err := readChatReadyStat(root, pid)
		if err != nil {
			if pid != panePID && chatReadyProcessUnavailable(err) {
				continue
			}
			return tree, nil, chatReadyError(err)
		}
		stats[pid] = stat
		tree.processes[pid] = &paneProcess{comm: stat.comm, parent: stat.parent}
	}
	for pid, process := range tree.processes {
		if parent := tree.processes[process.parent]; parent != nil {
			parent.children = append(parent.children, pid)
		}
	}
	return tree, stats, nil
}

func chatReadyProcessUnavailable(err error) bool {
	return errors.Is(err, fs.ErrNotExist) || errors.Is(err, fs.ErrPermission) || errors.Is(err, syscall.ESRCH)
}

// Follow processTree.agent's breadth-first, lowest-PID rule. A process whose
// command line can't be read, as it went in the scan, may have been the nearest
// agent: one found after it is not known to be the nearest, and the check fails.
// Malformed input fails too.
func chatReadyAgent(tree processTree, panePID int) (*proto.PaneAgent, error) {
	level := []int{panePID}
	visited := map[int]bool{}
	passed := false
	for depth := 0; depth < maxAncestors && len(level) != 0; depth++ {
		sort.Ints(level)
		var next []int
		for _, pid := range level {
			process := tree.processes[pid]
			if process == nil || visited[pid] {
				continue
			}
			visited[pid] = true
			kind := agentKind(process.comm, nil)
			if kind == "" {
				b, err := readFileLimit(path.Join(tree.root, strconv.Itoa(pid), "cmdline"), maxCmdlineSize+1)
				if err != nil {
					if pid != panePID && chatReadyProcessUnavailable(err) {
						passed = true
						continue
					}
					return nil, chatReadyError(err)
				}
				if len(b) > maxCmdlineSize || len(b) > 0 && b[len(b)-1] != 0 {
					return nil, chatReadyError(nil)
				}
				argv := strings.Split(strings.TrimRight(string(b), "\x00"), "\x00")
				kind = agentKind(process.comm, argv)
			}
			if kind != "" {
				if passed {
					return nil, chatReadyError(nil)
				}
				return &proto.PaneAgent{Kind: kind, PID: pid}, nil
			}
			next = append(next, process.children...)
		}
		level = next
	}
	return nil, nil
}
