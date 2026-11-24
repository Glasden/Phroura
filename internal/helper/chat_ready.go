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
	adapter := lookupAdapter(p.Agent)
	images, checkImages := adapter.(chatImageChips)
	checkImages = checkImages && p.Images > 0
	if p.Images > 0 && (!spec.ChatImageWait || !checkImages) {
		return zero, proto.Errorf(proto.CodeUnsupported, "agent chat image wait is unavailable")
	}
	exists, err := s.tmux.exists(ctx, p.Session)
	if err != nil {
		return zero, chatReadyError(err)
	}
	if !exists {
		return zero, proto.Errorf(proto.CodeNotFound, "session does not exist")
	}
	composer, checkComposer := adapter.(chatComposer)
	// Mid-send, the box holds what the send pasted (ADR-0063), as for drafts.
	checkComposer = checkComposer && !p.Interrupt && !checkImages
	drafts, checkDraft := adapter.(chatDraft)
	checkDraft = checkDraft && !p.Interrupt && !checkImages
	_, screenState := adapter.(screenStateReader)
	readiness, screenReadiness := adapter.(chatScreenReadiness)
	direct, directSend := adapter.(chatDirectSender)
	pane, err := s.captureChatActionPane(ctx, p.Session, checkComposer || checkDraft || checkImages || screenState || screenReadiness, directSend)
	if err != nil {
		return zero, err
	}
	pid, reason, err := chatReadyForeground(s.cli.env.ProcRoot, pane, p.Agent)
	if err != nil || reason != "" {
		return proto.ChatReadyResult{Reason: reason}, err
	}
	if directSend {
		reason := direct.ChatDirectReady(ctx, s.cli.env, pid, pane.paneID)
		return proto.ChatReadyResult{Ready: reason == "", Reason: reason}, nil
	}
	if screenReadiness {
		reason := readiness.ChatScreenReady(readiness.ChatSteerScreen(pane, ""), p.Interrupt)
		return proto.ChatReadyResult{Ready: reason == "", Reason: reason}, nil
	}
	agent := &proto.PaneAgent{Kind: p.Agent, PID: pid}
	readChatAgentSelfState(s.cli.env, &s.selfStates, agent, pane.plainScreen())
	switch agent.State {
	case proto.StateWaiting:
		return proto.ChatReadyResult{Reason: proto.ChatReadyWaiting}, nil
	case proto.StateRunning:
		if !p.Interrupt {
			return proto.ChatReadyResult{Reason: proto.ChatReadyRunning}, nil
		}
	case proto.StateIdle:
		if p.Interrupt {
			return proto.ChatReadyResult{Reason: proto.ChatReadyIdle}, nil
		}
	default:
		if p.Interrupt && screenState {
			return proto.ChatReadyResult{Reason: proto.ChatReadyIdle}, nil
		}
	}
	// Without the screen, shell mode cannot be ruled out: fail closed.
	if shell, ok := adapter.(chatShellComposer); !p.Interrupt && ok && (pane.rows == nil || shell.ChatShellComposer(pane.rows, pane.cols)) {
		return proto.ChatReadyResult{Reason: proto.ChatReadyComposer}, nil
	}
	if checkComposer && (!pane.cursorVisible || !composer.EmptyChatComposer(pane.rows, pane.cols, pane.cursorX, pane.cursorY)) {
		return proto.ChatReadyResult{Reason: proto.ChatReadyComposer}, nil
	}
	if checkDraft && pane.rows != nil && drafts.ChatDraft(pane.rows, pane.cols, pane.cursorY) {
		return proto.ChatReadyResult{Reason: proto.ChatReadyDraft}, nil
	}
	if checkImages {
		if pane.rows == nil {
			return proto.ChatReadyResult{Reason: proto.ChatReadyImages}, nil
		}
		if count, ok := images.ChatImageChips(pane.rows, pane.cols, pane.cursorY); !ok || count < p.Images {
			return proto.ChatReadyResult{Reason: proto.ChatReadyImages}, nil
		}
	}
	return proto.ChatReadyResult{Ready: true}, nil
}

// Chat input and interrupt target the parent composer, which stays active while
// an agy subagent waits for approval (§6.5).
func readChatAgentSelfState(env Env, cache *agentStateCache, agent *proto.PaneAgent, screen *agentScreen) {
	readAgentSelfState(env, cache, agent, screen)
	if agent.Waiting == proto.AgentWaitingSubagent {
		top, _, _ := agyComposerBox(screen.rows, screen.cols, screen.cursorX, screen.cursorY)
		activityTop, _ := agyApprovalBlock(screen.rows, top)
		agent.State, agent.Waiting, agent.Blocked = agyParentState(screen.rows, screen.cols, activityTop), "", nil
	}
}

func chatReadyForeground(root string, pane chatReadyPane, kind string) (int, string, error) {
	if pane.inMode {
		return 0, proto.ChatReadyInMode, nil
	}
	if pane.dead {
		return 0, proto.ChatReadyNoAgent, nil
	}
	tree, stats, err := chatReadyProcesses(root, pane.pid)
	if err != nil {
		return 0, "", err
	}
	paneStat, ok := stats[pane.pid]
	if !ok {
		return 0, "", chatReadyError(nil)
	}
	agent, err := chatReadyAgent(tree, pane.pid)
	if err != nil {
		return 0, "", err
	}
	if agent == nil || agent.Kind != kind {
		return 0, proto.ChatReadyNoAgent, nil
	}
	if group := stats[agent.PID].pgrp; group <= 0 || paneStat.tpgid <= 0 || group != paneStat.tpgid {
		return 0, proto.ChatReadyBackground, nil
	}
	return agent.PID, "", nil
}

const (
	chatReadyPaneFormat   = "#{pane_pid} #{pane_in_mode} #{pane_dead}"
	chatReadyCursorFormat = " #{pane_width} #{pane_height} #{cursor_x} #{cursor_y} #{cursor_flag}"
	maxChatComposerBytes  = 1 << 20
)

type chatReadyPane struct {
	pid             int
	agentPID        int // set by chat.send's checks once the foreground agent is known
	paneID, bracket string
	inMode, dead    bool
	cursorVisible   bool
	cols, cursorX   int
	// The whole screen and the cursor's row in it, whether or not the cursor shows: an
	// agent can draw its own. Nil when the capture is not the pane's size.
	rows    []string
	cursorY int
}

// Read pane metadata and, when the agent can recognize its composer, the styled
// screen in the same tmux command.
func (s *serveState) captureChatReadyPane(ctx context.Context, session string, capture bool) (chatReadyPane, error) {
	return s.captureChatActionPane(ctx, session, capture, false)
}

func (s *serveState) captureChatActionPane(ctx context.Context, session string, capture, identity bool) (chatReadyPane, error) {
	var zero chatReadyPane
	target := tmuxArg("=" + session + ":")
	args := []string{"display-message", "-p", "-t", target, chatReadyPaneFormat}
	limit := 1024
	if capture {
		args[4] += chatReadyCursorFormat
		args = append(args, ";", "capture-pane", "-e", "-p", "-t", target)
		limit = maxChatComposerBytes
	}
	if identity {
		args[4] += " #{pane_id} #{bracket_paste_flag}"
	}
	out, err := s.tmux.runEscapedInLimit(ctx, "", limit, args...)
	if err != nil {
		return zero, chatReadyError(err)
	}
	return parseChatPaneCapture(out, capture, identity)
}

func parseChatPaneCapture(out []byte, capture, identity bool) (chatReadyPane, error) {
	var zero chatReadyPane
	wantFields := 3
	if capture {
		wantFields = 8
	}
	if identity {
		wantFields += 2
	}
	var screen string
	output := string(out)
	header := strings.TrimSuffix(output, "\n")
	if capture {
		var ok bool
		header, screen, ok = strings.Cut(output, "\n")
		if !ok {
			return zero, chatReadyError(nil)
		}
	}
	fields := strings.Split(header, " ")
	if len(fields) != wantFields {
		return zero, chatReadyError(nil)
	}
	var numbers [8]int
	numberFields := fields
	if identity {
		numberFields = fields[:len(fields)-2]
	}
	for i, field := range numberFields {
		value, ok := chatReadyDecimal(field)
		if !ok {
			return zero, chatReadyError(nil)
		}
		numbers[i] = value
	}
	if numbers[0] <= 0 || numbers[1] > 1 || numbers[2] > 1 {
		return zero, chatReadyError(nil)
	}
	pane := chatReadyPane{pid: numbers[0], inMode: numbers[1] == 1, dead: numbers[2] == 1}
	if identity {
		pane.paneID, pane.bracket = fields[len(fields)-2], fields[len(fields)-1]
		if !strings.HasPrefix(pane.paneID, "%") {
			return zero, chatReadyError(nil)
		}
		if _, ok := chatReadyDecimal(strings.TrimPrefix(pane.paneID, "%")); !ok {
			return zero, chatReadyError(nil)
		}
		if pane.bracket != "" && pane.bracket != "0" && pane.bracket != "1" {
			return zero, chatReadyError(nil)
		}
	}
	if capture {
		cols, rows, x, y, cursor := numbers[3], numbers[4], numbers[5], numbers[6], numbers[7]
		if cols <= 0 || rows <= 0 || cursor > 1 {
			return zero, chatReadyError(nil)
		}
		// The screen stands without the cursor: a cursor outside the pane leaves the
		// composer unlocated (cursorY -1), while modes read from rows alone still apply.
		pane.cols, pane.cursorY = cols, -1
		if lines := chatReadyRows(screen, rows); lines != nil {
			pane.rows = lines
			if x < cols && y < rows {
				pane.cursorX, pane.cursorY = x, y
				pane.cursorVisible = cursor == 1
			}
		}
	}
	return pane, nil
}

// chatReadyRows splits a captured screen into the pane's rows, or returns nil when it
// is not exactly that many complete lines.
func chatReadyRows(screen string, rows int) []string {
	if !strings.HasSuffix(screen, "\n") {
		return nil
	}
	lines := make([]string, 0, rows)
	for line := range strings.Lines(screen) {
		if len(lines) == rows {
			return nil
		}
		lines = append(lines, strings.TrimSuffix(line, "\n"))
	}
	if len(lines) != rows {
		return nil
	}
	return lines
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
