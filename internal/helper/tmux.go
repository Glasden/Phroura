package helper

import (
	"bytes"
	"cmp"
	"context"
	"errors"
	"io"
	"os"
	"os/exec"
	"path"
	"sort"
	"strconv"
	"strings"
	"sync/atomic"
	"time"

	"phroura/internal/proto"
)

const commandTimeout = 5 * time.Second

func findExecutable(e Env, name string) (string, error) {
	if e.LookPath == nil {
		return "", exec.ErrNotFound
	}
	return e.LookPath(name)
}

// runCommand bounds every external command and never invokes a shell.
// Its raw output is kept internal because tmux may echo sensitive arguments.
func runCommand(ctx context.Context, executable string, args ...string) ([]byte, error) {
	return runCommandIn(ctx, "", executable, args...)
}

// runCommandIn is runCommand in the directory dir, "" for the current one.
func runCommandIn(ctx context.Context, dir, executable string, args ...string) ([]byte, error) {
	return runCommandInLimit(ctx, dir, executable, 0, args...)
}

// A positive limit bounds retained output while still draining the child's pipes.
func runCommandInLimit(ctx context.Context, dir, executable string, limit int, args ...string) ([]byte, error) {
	return runCommandInputInLimit(ctx, dir, executable, limit, nil, args...)
}

func runCommandInputInLimit(ctx context.Context, dir, executable string, limit int, input io.Reader, args ...string) ([]byte, error) {
	ctx, cancel := context.WithTimeout(ctx, commandTimeout)
	defer cancel()
	cmd := exec.CommandContext(ctx, executable, args...)
	cmd.Dir = dir
	cmd.Stdin = input
	var output commandOutput
	output.limit = limit
	cmd.Stdout, cmd.Stderr = &output, &output
	err := cmd.Run()
	out := output.buffer.Bytes()
	if output.overflow {
		return nil, io.ErrShortBuffer
	}
	if ctx.Err() != nil {
		return out, ctx.Err()
	}
	return out, err
}

// commandOutput is shared by stdout and stderr; os/exec serializes their writes.
type commandOutput struct {
	buffer   bytes.Buffer
	limit    int
	overflow bool
}

func (o *commandOutput) Write(p []byte) (int, error) {
	n := len(p)
	if o.limit > 0 && len(p) > o.limit-o.buffer.Len() {
		p = p[:o.limit-o.buffer.Len()]
		o.overflow = true
	}
	_, _ = o.buffer.Write(p)
	return n, nil
}

type tmuxRunner struct {
	env                  Env
	socket               string
	selfStates           *agentStateCache
	roles                *roleStore
	unsupportedRoleQuery *atomic.Pointer[tmuxSnapshotServer]
}

func (t tmuxRunner) run(ctx context.Context, args ...string) ([]byte, error) {
	return t.runIn(ctx, "", args...)
}

// runIn is run with the tmux client in dir. A session made without -c starts
// there: -c is a format, and a directory's name is not to be read as one.
func (t tmuxRunner) runIn(ctx context.Context, dir string, args ...string) ([]byte, error) {
	return t.runEscapedIn(ctx, dir, tmuxArgs(args)...)
}

func tmuxArgs(args []string) []string {
	escaped := make([]string, len(args))
	for i, a := range args {
		escaped[i] = tmuxArg(a)
	}
	return escaped
}

// Callers escape values and insert the literal separator themselves.
func (t tmuxRunner) runEscaped(ctx context.Context, args ...string) ([]byte, error) {
	return t.runEscapedIn(ctx, "", args...)
}

func (t tmuxRunner) runEscapedIn(ctx context.Context, dir string, args ...string) ([]byte, error) {
	return t.runEscapedInLimit(ctx, dir, 0, args...)
}

func (t tmuxRunner) runEscapedInLimit(ctx context.Context, dir string, limit int, args ...string) ([]byte, error) {
	executable, err := findExecutable(t.env, "tmux")
	if err != nil {
		return nil, proto.Errorf(proto.CodeUnsupported, "tmux is unavailable")
	}
	flags := []string{"-u"}
	if t.socket != "" {
		flags = append(flags, "-S", t.socket)
	}
	for _, a := range args {
		flags = append(flags, a)
	}
	return runCommandInLimit(ctx, dir, executable, limit, flags...)
}

// tmuxArg keeps a an argument of the command it is given to: tmux ends a
// command at an argument ending in ";", and reads "\;" there as a literal
// ";" (cmd-parse). Without it a name or an option ending in ";" would run
// what follows as another tmux command, and an input line ending in ";"
// would lose it.
func tmuxArg(a string) string {
	if strings.HasSuffix(a, ";") {
		return a[:len(a)-1] + `\;`
	}
	return a
}

// paneFields are a snapshot's fields, one record a pane.
var paneFields = []string{
	"#{session_name}", "#{session_id}", "#{session_path}", "#{session_created}",
	"#{session_attached}", "#{window_id}", "#{window_name}", "#{window_active}",
	"#{pane_id}", "#{pane_pid}", "#{pane_current_path}", "#{pane_current_command}", "#{pane_active}",
	"#{socket_path}",
	"#{@phroura-spawn}", "#{@phroura-parent}", "#{@phroura-name}", "#{@phroura-preset}",
}

// paneFormat ends each pane's record with sep too: tmux ends it with a
// newline, which a path may hold.
func paneFormat(sep string) string { return strings.Join(paneFields, sep) + sep }

// The role marker uses the same random token as the field separator but
// cannot be formed by a pane field followed by its separator.
func snapshotRolePrefix(sep string) string { return "|role-" + strings.TrimPrefix(sep, "|") }

func noTmuxServer(output []byte) bool {
	text := string(output)
	return strings.Contains(text, "no server running") || strings.Contains(text, "error connecting to") || strings.Contains(text, "No such file or directory")
}

// query runs a command that only reads. A server whose last session has closed
// goes on accepting clients for a moment while it exits. One that connects then
// finds nothing to target ("no current target") or is cut off ("server exited
// unexpectedly"), and the server may be gone a moment later: asked again, tmux can
// tell. A server that goes on being cut off stays an error, never taken for one
// that is not there.
func (t tmuxRunner) query(ctx context.Context, args ...string) ([]byte, error) {
	return t.queryEscaped(ctx, tmuxArgs(args)...)
}

func (t tmuxRunner) queryEscaped(ctx context.Context, args ...string) ([]byte, error) {
	for wait := 5 * time.Millisecond; ; wait *= 2 {
		out, err := t.runEscaped(ctx, args...)
		text := string(out)
		if err == nil || wait > 100*time.Millisecond || !strings.Contains(text, "server exited unexpectedly") && !strings.Contains(text, "no current target") {
			return out, err
		}
		select {
		case <-ctx.Done():
			return out, err
		case <-time.After(wait):
		}
	}
}

type tmuxSnapshotServer struct {
	socket string
	pid    int
	start  string
}

func (t tmuxRunner) snapshotServer(out []byte, sep string, screens bool) tmuxSnapshotServer {
	fieldCount := len(paneFields) + 1 // #{pid} follows the protocol fields
	if screens {
		fieldCount += 2
	}
	for record := range strings.SplitSeq(proto.TmuxPrinted(string(out), sep), sep+"\n") {
		fields := strings.Split(record, sep)
		if len(fields) == fieldCount && fields[13] != "" {
			if pid, err := strconv.Atoi(fields[len(paneFields)]); err == nil && pid > 0 {
				return tmuxSnapshotServer{fields[13], pid, spawnServerStart(t.env, pid)}
			}
		}
	}
	return tmuxSnapshotServer{}
}

func (t tmuxRunner) querySnapshot(ctx context.Context, sep string, screens bool) ([]byte, error) {
	format := paneFormat(sep) + "#{pid}" + sep
	if screens {
		format += "#{pane_in_mode}" + sep + "#{pane_dead}" + sep
	}
	panes := []string{"list-panes", "-a", "-F", tmuxArg(format)}
	cache := t.unsupportedRoleQuery
	var server tmuxSnapshotServer
	if cache != nil {
		if cached := cache.Load(); cached != nil {
			out, err := t.queryEscaped(ctx, panes...)
			if err != nil {
				return out, err
			}
			server = t.snapshotServer(out, sep, screens)
			if server == *cached {
				return out, nil
			}
			cache.CompareAndSwap(cached, nil)
		}
	}
	// Formats (including list-sessions) resolve user options through the active
	// pane and window. Use the session scope of show-options instead. run-shell
	// -C expands the session loop into tmux commands on the same client.
	roleCommands := "#{S:display-message -p '" + snapshotRolePrefix(sep) + "#{session_id}" + sep + "' ; show-options -qv -t '#{session_id}' " + roleOption + " ; }"
	// Defer parsing -C until after list-panes so an older server still reports
	// its identity before rejecting the role lookup.
	roleQuery := "run-shell -C " + shellQuote(roleCommands)
	out, err := t.queryEscaped(ctx, append(panes, ";", "if-shell", "-F", "1", tmuxArg(roleQuery))...)
	if !tmuxRoleQueryUnsupported(out, sep, err) {
		return out, err
	}
	if rejected := t.snapshotServer(out, sep, screens); rejected.pid > 0 {
		server = rejected
	}
	out, err = t.queryEscaped(ctx, panes...)
	if err == nil && cache != nil {
		if current := t.snapshotServer(out, sep, screens); current.pid > 0 && (server.pid == 0 || server == current) {
			cache.CompareAndSwap(nil, &current)
		}
	}
	return out, err
}

func tmuxRoleQueryUnsupported(out []byte, sep string, err error) bool {
	var exit *exec.ExitError
	if !errors.As(err, &exit) || !exit.Exited() {
		return false
	}
	diagnostic := proto.TmuxPrinted(string(out), sep)
	if lastPane := strings.LastIndex(diagnostic, sep+"\n"); lastPane >= 0 {
		diagnostic = diagnostic[lastPane+len(sep)+1:]
	}
	unsupported := false
	for line := range strings.SplitSeq(diagnostic, "\n") {
		line = strings.TrimSpace(line)
		switch {
		case strings.HasPrefix(line, "error connecting to "), strings.HasPrefix(line, "no server running"), line == "server exited unexpectedly", line == "no current target":
			return false
		case line == "command run-shell: unknown flag -C", line == "unknown command: run-shell", strings.HasPrefix(line, "usage: run-shell "),
			line == "command if-shell: unknown flag -F", line == "unknown command: if-shell", strings.HasPrefix(line, "usage: if-shell "),
			line == "unknown command: show-options", strings.HasPrefix(line, "command show-options: unknown flag "), strings.HasPrefix(line, "usage: show-options "):
			unsupported = true
		}
	}
	return unsupported
}

func (t tmuxRunner) snapshot(ctx context.Context) (proto.TmuxSnapshot, error) {
	return t.snapshotWithScreens(ctx, false)
}

// Only the serve polling snapshot opts in; ports and spawn launch use snapshot.
func (t tmuxRunner) snapshotWithScreens(ctx context.Context, screens bool) (proto.TmuxSnapshot, error) {
	sep := proto.NewTmuxSep()
	out, err := t.querySnapshot(ctx, sep, screens)
	if err != nil {
		if e, ok := proto.AsError(err); ok {
			return proto.TmuxSnapshot{}, e
		}
		// Only a server that is not there has no sessions. One out of reach still has
		// them, and the terminal takes an empty list for their having ended (ADR-0019).
		if ctx.Err() == nil && !errors.Is(err, context.DeadlineExceeded) && tmuxSetupNoServer(out) {
			return proto.TmuxSnapshot{Sessions: []proto.TmuxSession{}}, nil
		}
		return proto.TmuxSnapshot{}, proto.Errorf(proto.CodeInternalError, "tmux snapshot failed")
	}
	rolePrefix := snapshotRolePrefix(sep)
	output, optionOutput, _ := strings.Cut(proto.TmuxPrinted(string(out), sep), rolePrefix)
	roleOptions := make(map[string]bool)
	for record := range strings.SplitSeq(optionOutput, rolePrefix) {
		id, value, _ := strings.Cut(record, sep+"\n")
		if value == proto.RoleCoordinator+"\n" && proto.ValidTmuxSessionID(id) {
			roleOptions[id] = true
		}
	}
	var capture map[string]bool
	if screens {
		output, capture = snapshotScreenPanes(output, sep)
	}
	snapshot := parsePanes(output, sep)
	procs := scanProcesses(ctx, t.env.ProcRoot)
	hookStates := readHookStates(ctx, t.env)
	captured := map[string]*agentScreen{}
	var roles map[roleKey]string
	if t.roles != nil {
		roles = t.roles.current(t.env)
	}
	var newRoles []roleKey
	for si := range snapshot.Sessions {
		session := &snapshot.Sessions[si]
		for wi := range session.Windows {
			for pi := range session.Windows[wi].Panes {
				pane := &session.Windows[wi].Panes[pi]
				pane.Agent = procs.agent(pane.PID)
				if pane.Agent == nil {
					continue
				}
				t.fillPaneAgentState(ctx, pane, snapshot.Socket, capture[pane.ID], captured, hookStates)
				if !proto.CanCoordinate(pane.Agent.Kind) {
					continue
				}
				key := roleKey{pane.Agent.Kind, pane.Agent.SessionID}
				if roles[key] != proto.RoleCoordinator {
					if !roleOptions[session.ID] {
						continue
					}
					spec, _ := proto.LookupAgent(pane.Agent.Kind)
					if !procs.paneHasArg(pane.PID, pane.Agent.PID, spec.CoordinatorFlag) {
						continue
					}
					if key.id != "" {
						newRoles = append(newRoles, key)
					}
				}
				session.Role = proto.RoleCoordinator
			}
		}
	}
	if t.roles != nil && ctx.Err() == nil {
		t.roles.remember(t.env, newRoles)
	}
	return snapshot, nil
}

func (t tmuxRunner) fillPaneAgentState(ctx context.Context, pane *proto.TmuxPane, socket string, capture bool, captured map[string]*agentScreen, hookStates []hookStateRecord) {
	if reader, ok := lookupAdapter(pane.Agent.Kind).(paneStateReader); ok {
		pane.Agent.State, pane.Agent.SessionID = reader.ReadPaneState(ctx, t.env, t.selfStates, pane.Agent.PID, pane.ID, socket)
		return
	}
	var screen *agentScreen
	if capture {
		if _, ok := lookupAdapter(pane.Agent.Kind).(screenStateReader); ok {
			var seen bool
			screen, seen = captured[pane.ID]
			if !seen {
				screen = t.captureAgentScreen(ctx, pane.ID)
				captured[pane.ID] = screen
			}
		}
	}
	readAgentSelfState(t.env, t.selfStates, pane.Agent, screen)
	readAgentHookState(hookStates, pane.Agent)
}

// Keep mode/dead metadata internal; it is only a capture guard, not protocol data.
func snapshotScreenPanes(output, sep string) (string, map[string]bool) {
	capture := map[string]bool{}
	var records strings.Builder
	for _, record := range strings.Split(output, sep+"\n") {
		fields := strings.Split(record, sep)
		if len(fields) == len(paneFields)+2 || len(fields) == len(paneFields)+3 {
			n := len(fields)
			capture[fields[8]] = fields[n-2] == "0" && fields[n-1] == "0"
			record = strings.Join(fields[:n-2], sep)
		}
		if record != "" {
			records.WriteString(record)
			records.WriteString(sep + "\n")
		}
	}
	return records.String(), capture
}

// parsePanes reads the records of paneFormat(sep), skipping malformed
// ones while preserving tmux's window and pane order. Only the session
// list is sorted by name.
func parsePanes(output, sep string) proto.TmuxSnapshot {
	sessions := map[string]*proto.TmuxSession{}
	windowIndexes := map[string]map[string]int{}
	socket := ""
	for _, record := range strings.Split(output, sep+"\n") {
		// What tmux wrote on stderr comes before a record, on lines of
		// its own: a session's name, the first field, holds no newline.
		if i := strings.Index(record, sep); i >= 0 {
			record = record[strings.LastIndexByte(record[:i], '\n')+1:]
		}
		f := strings.Split(record, sep)
		if len(f) != len(paneFields)+1 && len(f) != len(paneFields) && len(f) != 17 && len(f) != 14 {
			continue
		}
		socket = cmp.Or(socket, f[13])
		created, err1 := strconv.ParseInt(f[3], 10, 64)
		attached, err2 := strconv.Atoi(f[4])
		pid, err3 := strconv.Atoi(f[9])
		if err1 != nil || err2 != nil || err3 != nil {
			continue
		}
		session := sessions[f[0]]
		if session == nil {
			session = &proto.TmuxSession{Name: f[0], ID: f[1], Path: f[2], Created: time.Unix(created, 0).UTC().Format(time.RFC3339), Attached: attached, Windows: []proto.TmuxWindow{}}
			if len(f) >= 17 && proto.ValidSpawnID(f[14]) {
				session.Spawn = &proto.TmuxSpawn{ID: f[14], Parent: f[15], Name: f[16], State: proto.SpawnStateStarting}
				if len(f) >= len(paneFields) {
					session.Spawn.Preset = f[17]
				}
			}
			sessions[f[0]] = session
			windowIndexes[f[0]] = map[string]int{}
		}
		wi, found := windowIndexes[f[0]][f[5]]
		if !found {
			wi = len(session.Windows)
			windowIndexes[f[0]][f[5]] = wi
			session.Windows = append(session.Windows, proto.TmuxWindow{ID: f[5], Name: f[6], Active: f[7] == "1", Panes: []proto.TmuxPane{}})
		}
		window := &session.Windows[wi]
		window.Panes = append(window.Panes, proto.TmuxPane{ID: f[8], PID: pid, CWD: f[10], Command: f[11], Active: f[12] == "1"})
	}
	snapshot := proto.TmuxSnapshot{Socket: socket, Sessions: make([]proto.TmuxSession, 0, len(sessions))}
	for _, session := range sessions {
		snapshot.Sessions = append(snapshot.Sessions, *session)
	}
	sort.Slice(snapshot.Sessions, func(i, j int) bool { return snapshot.Sessions[i].Name < snapshot.Sessions[j].Name })
	return snapshot
}

// exists distinguishes a missing session from a command or transport failure.
func (t tmuxRunner) exists(ctx context.Context, name string) (bool, error) {
	out, err := t.query(ctx, "has-session", "-t", "="+name)
	if err == nil {
		return true, nil
	}
	if e, ok := proto.AsError(err); ok {
		return false, e
	}
	var exit *exec.ExitError
	// "no current target": a server with no sessions, as with exit-empty off.
	if errors.As(err, &exit) && (noTmuxServer(out) || strings.Contains(string(out), "can't find session:") || strings.Contains(string(out), "no current target")) {
		return false, nil
	}
	return false, proto.Errorf(proto.CodeInternalError, "tmux session lookup failed")
}

func (t tmuxRunner) newSession(ctx context.Context, p proto.TmuxNewSessionParams) (any, error) {
	// Capability detection precedes filesystem checks when tmux is absent.
	if _, err := findExecutable(t.env, "tmux"); err != nil {
		return nil, proto.Errorf(proto.CodeUnsupported, "tmux is unavailable")
	}
	cwd := p.CWD
	if cwd == "~" || strings.HasPrefix(cwd, "~/") {
		home, err := t.env.homeDir()
		if err != nil {
			return nil, proto.Errorf(proto.CodeNotFound, "home directory is unavailable")
		}
		cwd = path.Join(home, strings.TrimPrefix(cwd, "~"))
	}
	info, err := os.Stat(cwd)
	if err != nil || !info.IsDir() {
		return nil, proto.Errorf(proto.CodeNotFound, "cwd is not an existing directory")
	}
	exists, err := t.exists(ctx, p.Name)
	if err != nil {
		return nil, err
	}
	if exists {
		return nil, proto.Errorf(proto.CodeInvalidParams, "session already exists")
	}
	args := []string{"new-session", "-d", "-s", proto.TmuxLiteral(p.Name)}
	if p.Cols > 0 {
		args = append(args, "-x", strconv.Itoa(p.Cols))
	}
	if p.Rows > 0 {
		args = append(args, "-y", strconv.Itoa(p.Rows))
	}
	for _, key := range sortedKeys(p.Env) {
		args = append(args, "-e", key+"="+p.Env[key])
	}
	if len(p.Command) != 0 {
		quoted := make([]string, len(p.Command))
		for i, arg := range p.Command {
			quoted[i] = shellQuote(arg)
		}
		args = append(args, strings.Join(quoted, " "))
	}
	// The colon is required by tmux 3.4 set-option target parsing, too.
	target := "=" + p.Name + ":"
	if p.Options[roleOption] == proto.RoleCoordinator {
		// Publish the role and status with the session, before a snapshot can
		// see it and before the command can start an agent.
		for i := range args {
			args[i] = tmuxArg(args[i])
		}
		for _, key := range sortedKeys(p.Options) {
			args = append(args, ";", "set-option", "-t", tmuxArg(target), tmuxArg(key), tmuxArg(p.Options[key]))
		}
		if _, err := t.runEscapedIn(ctx, cwd, args...); err != nil {
			return nil, proto.Errorf(proto.CodeInternalError, "tmux session creation failed")
		}
	} else {
		if _, err := t.runIn(ctx, cwd, args...); err != nil {
			return nil, proto.Errorf(proto.CodeInternalError, "tmux session creation failed")
		}
		for _, key := range sortedKeys(p.Options) {
			if _, err := t.run(ctx, "set-option", "-t", target, key, p.Options[key]); err != nil {
				return nil, proto.Errorf(proto.CodeInternalError, "tmux session option failed")
			}
		}
	}
	if p.Input != "" {
		// The colon selects the current window/pane of this exact session.
		if _, err := t.run(ctx, "send-keys", "-t", target, "-l", "--", p.Input); err != nil {
			return nil, proto.Errorf(proto.CodeInternalError, "tmux session input failed")
		}
		if _, err := t.run(ctx, "send-keys", "-t", target, "Enter"); err != nil {
			return nil, proto.Errorf(proto.CodeInternalError, "tmux session input failed")
		}
	}
	return proto.TmuxNewSessionResult{Name: p.Name}, nil
}

func (t tmuxRunner) killSession(ctx context.Context, name string) error {
	exists, err := t.exists(ctx, name)
	if err != nil {
		return err
	}
	if !exists {
		return proto.Errorf(proto.CodeNotFound, "session does not exist")
	}
	if _, err := t.run(ctx, "kill-session", "-t", "="+name); err != nil {
		return proto.Errorf(proto.CodeInternalError, "tmux session termination failed")
	}
	return nil
}

func (t tmuxRunner) renameSession(ctx context.Context, p proto.TmuxRenameParams) (any, error) {
	exists, err := t.exists(ctx, p.Name)
	if err != nil {
		return nil, err
	}
	if !exists {
		return nil, proto.Errorf(proto.CodeNotFound, "session does not exist")
	}
	if p.NewName == p.Name {
		return proto.TmuxRenameResult{Name: p.NewName}, nil
	}
	taken, err := t.exists(ctx, p.NewName)
	if err != nil {
		return nil, err
	}
	if taken {
		return nil, proto.Errorf(proto.CodeInvalidParams, "session already exists")
	}
	// "--": a new name may start with "-".
	if _, err := t.run(ctx, "rename-session", "-t", "="+p.Name, "--", proto.TmuxLiteral(p.NewName)); err != nil {
		return nil, proto.Errorf(proto.CodeInternalError, "tmux session rename failed")
	}
	return proto.TmuxRenameResult{Name: p.NewName}, nil
}

func sortedKeys(values map[string]string) []string {
	keys := make([]string, 0, len(values))
	for key := range values {
		keys = append(keys, key)
	}
	sort.Strings(keys)
	return keys
}

func shellQuote(s string) string { return "'" + strings.ReplaceAll(s, "'", "'\\''") + "'" }

// runInput keeps paste contents off argv and bounds both command time and output.
func (t tmuxRunner) runInput(ctx context.Context, input string, args ...string) ([]byte, error) {
	executable, err := findExecutable(t.env, "tmux")
	if err != nil {
		return nil, proto.Errorf(proto.CodeUnsupported, "tmux is unavailable")
	}
	flags := []string{"-u"}
	if t.socket != "" {
		flags = append(flags, "-S", t.socket)
	}
	for _, arg := range args {
		flags = append(flags, tmuxArg(arg))
	}
	return runCommandInputInLimit(ctx, "", executable, 1024, strings.NewReader(input), flags...)
}
