package helper

import (
	"context"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path"
	"slices"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"

	"phroura/internal/proto"
)

// Opening the directory resolves symlinks in the kernel; reading our own fd
// gives a canonical Linux path without host-platform filepath operations.
func spawnRealDir(name string) (string, error) {
	if !path.IsAbs(name) {
		return "", os.ErrInvalid
	}
	f, err := openDirectory(path.Clean(name))
	if err != nil {
		return "", err
	}
	defer f.Close()
	return os.Readlink("/proc/self/fd/" + strconv.Itoa(int(f.Fd())))
}
func (s *serveState) checkSpawnCwd(ctx context.Context, p proto.AgentCheckCwdParams) (any, error) {
	cwd, err := spawnRealDir(p.CWD)
	if err != nil {
		return nil, proto.Errorf(proto.CodeNotFound, "cwd is not an existing directory")
	}
	r := proto.AgentCheckCwdResult{CWD: cwd, Sessions: []string{}}
	snapshotCtx := ctx
	ctx, cancel := context.WithTimeout(ctx, commandTimeout)
	defer cancel()
	git, err := findExecutable(s.cli.env, "git")
	// query prints one line per argument. A path with a newline in it makes
	// more lines and counts as a failed query, which only ever asks for a card.
	query := func(dir string, args ...string) []string {
		out, err := (gitRunner{executable: git, repo: dir, env: s.cli.env}).layout(ctx, append([]string{"rev-parse"}, args...)...)
		if err != nil || ctx.Err() != nil {
			return nil
		}
		text, whole := strings.CutSuffix(string(out), "\n")
		lines := strings.Split(text, "\n")
		if !whole || len(lines) != len(args) || slices.Contains(lines, "") {
			return nil
		}
		return lines
	}
	commonDir := func(dir, name string) string {
		if !path.IsAbs(name) {
			name = path.Join(dir, name)
		}
		real, _ := spawnRealDir(name)
		return real
	}
	if err == nil {
		// The child's and the parent's queries run at once: on a loaded server
		// each git process can wait a second for the CPU (§6.12).
		var parentCommon string
		var wg sync.WaitGroup
		if p.ParentCWD != "" {
			wg.Go(func() {
				// Opening the parent's directory can be slow too; repo does
				// not depend on it (§6.12).
				parent, err := spawnRealDir(p.ParentCWD)
				if err != nil {
					return
				}
				if lines := query(parent, "--git-common-dir"); lines != nil {
					parentCommon = commonDir(parent, lines[0])
				}
			})
		}
		var common string
		// Git before 2.25 printed nothing for --show-toplevel outside a work
		// tree, so the first answer says whether there is one.
		if lines := query(cwd, "--is-inside-work-tree", "--show-toplevel", "--git-common-dir"); lines != nil && lines[0] == "true" {
			r.Worktree, _ = spawnRealDir(lines[1])
			common = commonDir(cwd, lines[2])
		}
		wg.Wait()
		if r.Worktree != "" && common != "" {
			r.Repo = common
			r.SameRepo = ctx.Err() == nil && common == parentCommon
		}
	}
	// Snapshot lookup has its own budget; a failed optional git query must not
	// prevent the card's concurrent-session warning.
	snap, err := s.tmux.snapshot(snapshotCtx)
	if err == nil {
		base := cwd
		if r.Worktree != "" {
			base = r.Worktree
		}
		for _, session := range snap.Sessions {
			found := false
			for _, w := range session.Windows {
				for _, pane := range w.Panes {
					dir, err := spawnRealDir(pane.CWD)
					if err == nil && (dir == base || strings.HasPrefix(dir, strings.TrimSuffix(base, "/")+"/")) {
						found = true
					}
				}
			}
			if found {
				r.Sessions = append(r.Sessions, session.Name)
			}
		}
	}
	sort.Strings(r.Sessions)
	return r, nil
}
func (t tmuxRunner) spawnLine(ctx context.Context, p proto.AgentLaunchParams) (string, error) {
	var launcher spawnLauncher
	if p.Mode == proto.SpawnModeTUI {
		spec, ok := proto.LookupAgent(p.Kind)
		launcher, _ = lookupAdapter(p.Kind).(spawnLauncher)
		if !ok || !spec.Spawn || launcher == nil {
			return "", proto.Errorf(proto.CodeUnsupported, "agent does not support tui spawn")
		}
	}
	input := strings.TrimLeft(strings.TrimRight(p.Input, " \t;"), " \t")
	if input == "" || strings.ContainsAny(input[len(input)-1:], "&|\\") || input == "exec" || strings.HasPrefix(input, "exec ") || strings.HasPrefix(input, "exec\t") {
		return "", proto.Errorf(proto.CodeInvalidParams, "preset must leave the shell waiting for its foreground command")
	}
	if launcher != nil {
		input += " " + strings.Join(launcher.SpawnWords(`"$PHROURA_PROMPT_FILE"`), " ")
	}
	out, err := t.run(ctx, "show-options", "-gv", "default-shell")
	if err != nil {
		return "", proto.Errorf(proto.CodeInternalError, "shell lookup failed")
	}
	shell := strings.TrimSpace(string(out))
	out, err = t.run(ctx, "show-options", "-gv", "default-command")
	if err != nil {
		return "", proto.Errorf(proto.CodeInternalError, "shell lookup failed")
	}
	if command := strings.Fields(string(out)); len(command) > 0 {
		shell = strings.Trim(command[0], "'\"")
	}
	status := "$?"
	base := path.Base(shell)
	switch base {
	case "sh", "bash", "dash", "zsh", "ksh":
	case "fish":
		status = "$status"
		if launcher != nil || p.System != "" {
			check, cancel := context.WithTimeout(ctx, 2*time.Second)
			version, err := exec.CommandContext(check, shell, "--version").Output()
			cancel()
			if err == nil && spawnOldFish(string(version)) {
				return "", proto.Errorf(proto.CodeUnsupported, "spawn with prompt files requires fish 3.4 or later")
			}
		}
	default:
		return "", proto.Errorf(proto.CodeUnsupported, "shell is unsupported")
	}
	helper, err := os.Executable()
	if err != nil {
		return "", proto.Errorf(proto.CodeInternalError, "helper path is unavailable")
	}
	prefix := shellQuote(helper) + " __spawn " + shellQuote(p.ID)
	line := prefix + " started; " + input + "; " + prefix + " exited " + status
	if len(line) > proto.MaxSpawnLineBytes {
		return "", proto.Errorf(proto.CodeInvalidParams, "launch line is too long")
	}
	if !proto.ValidInputLine(line) {
		return "", proto.Errorf(proto.CodeInvalidParams, "launch line is invalid")
	}
	args := []string{"-n", "-c", line}
	if base == "zsh" {
		args = append([]string{"-f"}, args...)
	}
	if base == "fish" {
		args = append([]string{"--no-config"}, args...)
	}
	check, cancel := context.WithTimeout(ctx, 2*time.Second)
	defer cancel()
	// Discard diagnostics: shell errors may echo a command containing private
	// text. Protocol asks for its first line; invariant 3 takes precedence.
	err = exec.CommandContext(check, shell, args...).Run()
	var exit *exec.ExitError
	if errors.As(err, &exit) && check.Err() == nil {
		return "", proto.Errorf(proto.CodeInvalidParams, "preset failed shell syntax check")
	}
	return line, nil // missing shell/timeouts are optional checks
}
func (s *serveState) launchSpawn(ctx context.Context, p proto.AgentLaunchParams) (result any, err error) {
	// The child's prompt goes into its own conversation. Protect every channel
	// token regardless of where the launch was approved (invariant 3).
	tokens := s.cli.publishedChannelTokens()
	if tokens.contains(standinJSON(p)) {
		return nil, proto.Errorf(proto.CodeInvalidParams, "spawn parameters contain protected channel data")
	}
	if _, e := findExecutable(s.cli.env, "tmux"); e != nil {
		return nil, proto.Errorf(proto.CodeUnsupported, "tmux is unavailable")
	}
	cwd, e := spawnRealDir(p.CWD)
	if e != nil {
		return nil, proto.Errorf(proto.CodeNotFound, "cwd is not an existing directory")
	}
	// p.CWD is what checkCwd resolved and the card showed. Resolving elsewhere now
	// means it was swapped, and the child would start where no one agreed to.
	if cwd != p.CWD {
		return nil, proto.Errorf(proto.CodeNotFound, "cwd changed after it was checked")
	}
	exists, e := s.tmux.exists(ctx, p.Session)
	if e != nil {
		return nil, e
	}
	if exists {
		return nil, proto.Errorf(proto.CodeInvalidParams, "session already exists")
	}
	line, e := s.tmux.spawnLine(ctx, p)
	if e != nil {
		return nil, e
	}
	if !proto.ValidSpawnID(p.ID) {
		return nil, proto.Errorf(proto.CodeInvalidParams, "invalid spawn id")
	}
	// A delegation's next round: what it replaces is closed first and not
	// brought back by a later failure (§6.12 step 1).
	if p.Replace != nil {
		if e = s.replaceSpawn(ctx, *p.Replace); e != nil {
			return nil, e
		}
	}
	base, e := spawnBase(s.cli.env, true)
	if e != nil {
		return nil, proto.Errorf(proto.CodeInternalError, "spawn directory could not be created")
	}
	defer base.Close()
	if e = base.Mkdir(p.ID, 0700); e != nil {
		return nil, proto.Errorf(proto.CodeInternalError, "spawn directory could not be created")
	}
	tmuxID := ""
	defer func() {
		if err != nil {
			if tmuxID != "" {
				s.tmux.run(context.WithoutCancel(ctx), "kill-session", "-t", tmuxID)
			}
			base.RemoveAll(p.ID)
		}
	}()
	dir, e := openCleanupRoot(base, p.ID)
	if e != nil {
		return nil, proto.Errorf(proto.CodeInternalError, "spawn directory could not be opened")
	}
	defer dir.Close()
	prompt := fmt.Sprintf(proto.SpawnPromptSource, p.ParentName) + "\n" + p.Prompt
	spec, _ := proto.LookupAgent(p.Kind)
	systemFile := p.System != "" && !spec.SpawnSystemInPrompt
	if spec.SpawnSystemInPrompt && p.System != "" && p.Resume == "" {
		prompt = proto.SpawnPromptWithSystem(p.System, prompt)
	}
	if e = spawnAtomic(dir, proto.SpawnPromptFile, []byte(prompt)); e != nil {
		return nil, proto.Errorf(proto.CodeInternalError, "prompt could not be written")
	}
	if systemFile {
		if e = spawnAtomic(dir, proto.SpawnSystemFile, []byte(p.System)); e != nil {
			return nil, proto.Errorf(proto.CodeInternalError, "system prompt could not be written")
		}
	}
	// The facts' starting point, before the child can change anything; written
	// with its reason when git cannot tell (§6.12).
	if p.Round > 0 {
		snapshot := s.delegationGit().Snapshot(ctx, p.CWD, s.cli.env.now())
		if e = spawnWriteJSON(dir, proto.SpawnBaseFile, snapshot); e != nil {
			return nil, proto.Errorf(proto.CodeInternalError, "facts could not be written")
		}
	}
	location, e := spawnPath(s.cli.env, p.ID)
	if e != nil {
		return nil, proto.Errorf(proto.CodeInternalError, "spawn directory is unavailable")
	}
	sep := proto.NewTmuxSep()
	args := []string{"new-session", "-d", "-s", proto.TmuxLiteral(p.Session), "-P", "-F", strings.Join([]string{"#{session_id}", "#{session_created}", "#{pid}", "#{socket_path}"}, sep)}
	if p.Cols > 0 {
		args = append(args, "-x", strconv.Itoa(p.Cols))
	}
	if p.Rows > 0 {
		args = append(args, "-y", strconv.Itoa(p.Rows))
	}
	for _, v := range []string{proto.SpawnEnvID + "=" + p.ID, proto.SpawnEnvPromptFile + "=" + path.Join(location, proto.SpawnPromptFile), proto.SpawnEnvResultFile + "=" + path.Join(location, proto.SpawnResultFile)} {
		args = append(args, "-e", v)
	}
	if systemFile {
		args = append(args, "-e", proto.SpawnEnvSystemFile+"="+path.Join(location, proto.SpawnSystemFile))
	}
	// Escape all values before adding the literal command separators.
	for i := range args {
		args[i] = tmuxArg(args[i])
	}
	for _, option := range [][2]string{{"status", "off"}, {proto.SpawnOptionID, p.ID}, {proto.SpawnOptionParent, p.Parent}, {proto.SpawnOptionName, p.Name}, {proto.SpawnOptionPreset, p.Preset}} {
		args = append(args, ";", "set-option", "-t", tmuxArg("="+p.Session+":"), option[0], tmuxArg(option[1]))
	}
	out, e := s.tmux.runEscapedIn(ctx, p.CWD, args...)
	// new-session may have succeeded before a later set-option failed.
	first := strings.SplitN(strings.TrimSuffix(proto.TmuxPrinted(string(out), sep), "\n"), sep, 4)
	if len(first) > 0 && proto.ValidTmuxSessionID(first[0]) {
		tmuxID = first[0]
	}
	if e != nil || len(first) != 4 || tmuxID == "" {
		return nil, proto.Errorf(proto.CodeInternalError, "spawn session could not be created")
	}
	seconds, e := strconv.ParseInt(first[1], 10, 64)
	if e != nil {
		return nil, proto.Errorf(proto.CodeInternalError, "spawn identity is invalid")
	}
	serverPid, e := strconv.Atoi(first[2])
	if e != nil || serverPid <= 0 {
		return nil, proto.Errorf(proto.CodeInternalError, "spawn identity is invalid")
	}
	created := time.Unix(seconds, 0).UTC().Format(time.RFC3339)
	meta := proto.SpawnMeta{ID: p.ID, Kind: p.Kind, Preset: p.Preset, Mode: p.Mode, Parent: p.Parent, ParentSocket: p.ParentSocket, Resume: p.Resume, Name: p.Name, Session: p.Session, TmuxID: tmuxID, Socket: first[3], Created: created, CWD: p.CWD, ServerPid: serverPid, ServerStart: spawnServerStart(s.cli.env, serverPid),
		Round: p.Round, Prev: p.Prev, MsgKey: p.MsgKey, Writes: p.Writes, Checks: p.Checks, PresetFp: p.PresetFp, Model: p.Model, Effort: p.Effort}
	if e = spawnWriteJSON(dir, proto.SpawnMetaFile, meta); e != nil {
		return nil, proto.Errorf(proto.CodeInternalError, "spawn metadata could not be written")
	}
	s.spawnMu.Lock()
	if s.spawnKnown == nil {
		s.spawnKnown = map[string]proto.SpawnMeta{}
	}
	s.spawnKnown[meta.ID] = meta
	s.spawnMu.Unlock()
	s.nudgeTmux()
	if _, e = s.tmux.run(ctx, "send-keys", "-t", tmuxID+":", "-l", "--", line); e != nil {
		return nil, proto.Errorf(proto.CodeInternalError, "spawn input failed")
	}
	if _, e = s.tmux.run(ctx, "send-keys", "-t", tmuxID+":", "Enter"); e != nil {
		return nil, proto.Errorf(proto.CodeInternalError, "spawn input failed")
	}
	return proto.AgentLaunchResult{ID: p.ID, Session: p.Session, TmuxID: tmuxID, Created: created}, nil
}

func spawnOldFish(version string) bool {
	fields := strings.Fields(version)
	if len(fields) == 0 {
		return false
	}
	parts := strings.Split(fields[len(fields)-1], ".")
	if len(parts) < 2 {
		return false
	}
	major, a := strconv.Atoi(parts[0])
	minor, b := strconv.Atoi(parts[1])
	return a == nil && b == nil && (major < 3 || major == 3 && minor < 4)
}
