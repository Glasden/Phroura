package helper

import (
	"crypto/rand"
	_ "embed"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path"
	"slices"
	"strings"

	"phroura/internal/proto"
)

//go:embed agentdocs/SKILL.md
var setupSkill []byte

//go:embed agentdocs/AGENTS.md
var setupAgents []byte

const usageSetup = "usage: phroura setup [--check | --dry-run | --remove] [--json] [--agent KIND]... [--agent-dir KIND=DIR]... [--claude-dir DIR]... [--codex-dir DIR] [--no-hooks] [--no-docs] [--statusline] [--plugin] [--keys] [--otel] [--tmux] [--path] [--no-agents] [--expect PATH=DIGEST]..."

func (c *cli) setup(args []string) int {
	// parseArgs intentionally keeps only the last value. Extract repeatable
	// directory flags here without changing other commands' flag semantics.
	agents := proto.SetupAgents()
	specs := make(map[string]proto.AgentSpec)
	for _, spec := range agents {
		specs[spec.Kind] = spec
	}
	dirs := make(map[string][]string)
	selected := map[string]bool{}
	expectations := map[string]string{}
	var rest []string
	for i := 0; i < len(args); i++ {
		name, value, equal := strings.Cut(args[i], "=")
		if name == "--" {
			rest = append(rest, args[i:]...)
			break
		}
		if name != "--agent-dir" && name != "--claude-dir" && name != "--codex-dir" && name != "--agent" && name != "--expect" {
			rest = append(rest, args[i])
			continue
		}
		if !equal {
			if i+1 == len(args) || strings.HasPrefix(args[i+1], "--") {
				return c.usageError("directory flag needs a value", usageSetup)
			}
			i++
			value = args[i]
		}
		if name == "--expect" {
			split := strings.LastIndexByte(value, '=')
			if split <= 0 {
				return c.usageError("--expect needs PATH=DIGEST", usageSetup)
			}
			p, digest := value[:split], value[split+1:]
			decoded, err := hex.DecodeString(digest)
			if !path.IsAbs(p) || err != nil || len(decoded) != 32 || digest != strings.ToLower(digest) {
				return c.usageError("invalid setup expectation", usageSetup)
			}
			expectations[p] = digest
			continue
		}
		if name == "--agent" {
			if !proto.ValidAgentKind(value) {
				return c.usageError("invalid setup agent kind", usageSetup)
			}
			if _, ok := specs[value]; !ok {
				return c.usageError("unknown setup agent", usageSetup)
			}
			selected[value] = true
			continue
		}
		kind := proto.AgentClaude
		switch name {
		case "--codex-dir":
			kind = proto.AgentCodex
		case "--agent-dir":
			var assigned bool
			kind, value, assigned = strings.Cut(value, "=")
			if !assigned {
				return c.usageError("--agent-dir needs KIND=DIR", usageSetup)
			}
		}
		if !proto.ValidAgentKind(kind) {
			return c.usageError("invalid setup agent kind", usageSetup)
		}
		spec, ok := specs[kind]
		if !ok {
			return c.usageError("unknown setup agent", usageSetup)
		}
		if value == "" {
			return c.usageError("directory must not be empty", usageSetup)
		}
		if len(dirs[kind]) >= spec.SetupMaxDirs {
			if name == "--codex-dir" {
				return c.usageError("--codex-dir may only be given once", usageSetup)
			}
			return c.usageError(fmt.Sprintf("%s takes at most %d directories", spec.Kind, spec.SetupMaxDirs), usageSetup)
		}
		dirs[kind] = append(dirs[kind], value)
	}
	f, err := parseArgs(rest, flagSpec{"check": false, "dry-run": false, "json": false, "no-hooks": false, "no-docs": false, "statusline": false, "plugin": false, "keys": false, "otel": false, "tmux": false, "no-agents": false, "path": false, "remove": false})
	if err != nil {
		return c.usageError("invalid setup arguments", usageSetup)
	}
	if f.help {
		fmt.Fprintln(c.stdout, usageSetup)
		return 0
	}
	modes := 0
	for _, flag := range []string{"check", "dry-run", "remove"} {
		if f.bools[flag] {
			modes++
		}
	}
	if len(f.args) != 0 || modes > 1 {
		return c.usageError("setup takes no positional arguments; setup modes are mutually exclusive", usageSetup)
	}
	if len(expectations) > 0 && (f.bools["check"] || f.bools["dry-run"]) {
		return c.usageError("--expect requires apply or remove", usageSetup)
	}
	for _, flag := range []string{proto.SetupStatusline, proto.SetupPlugin, proto.SetupKeys, proto.SetupOTel} {
		if !f.bools[flag] {
			continue
		}
		// The flags are the optional targets' kinds: some selected agent has to have it.
		has := false
		for _, spec := range proto.SetupAgents() {
			if len(selected) == 0 || selected[spec.Kind] {
				has = has || slices.ContainsFunc(spec.SetupFiles, func(f proto.SetupFile) bool { return f.Kind == flag })
			}
		}
		if f.bools["no-agents"] || !has {
			message := "--plugin requires Claude"
			switch flag {
			case proto.SetupStatusline:
				message = "--statusline requires an agent with a status line"
			case proto.SetupKeys:
				message = "--keys requires Claude or Codex"
			case proto.SetupOTel:
				message = "--otel requires Claude or Codex"
			}
			return c.usageError(message, usageSetup)
		}
		if !f.bools["check"] && !f.bools["dry-run"] {
			if !f.bools["no-hooks"] {
				return c.usageError("--"+flag+" requires --no-hooks when writing or removing", usageSetup)
			}
			if f.bools["otel"] && (f.bools["statusline"] || f.bools["plugin"] || f.bools["keys"]) {
				return c.usageError("--otel cannot be written or removed with --statusline, --plugin or --keys", usageSetup)
			}
			if f.bools["keys"] && (f.bools["statusline"] || f.bools["plugin"]) {
				return c.usageError("--keys cannot be written or removed with --statusline or --plugin", usageSetup)
			}
			if f.bools["statusline"] && f.bools["plugin"] {
				return c.usageError("--plugin and --statusline cannot be written or removed together", usageSetup)
			}
		}
	}

	if len(selected) > 0 {
		for kind := range dirs {
			if !selected[kind] {
				return c.usageError("directory given for an unselected agent", usageSetup)
			}
		}
	}
	if f.bools["no-agents"] && (!(f.bools["tmux"] || f.bools["path"]) || len(dirs) > 0 || len(selected) > 0 || f.bools["no-hooks"] || f.bools["no-docs"]) {
		return c.usageError("--no-agents requires --tmux or --path and excludes agent flags", usageSetup)
	}
	report := proto.SetupReport{Mode: proto.SetupApply, Targets: []proto.SetupTarget{}}
	if f.bools["check"] {
		report.Mode = proto.SetupCheck
	} else if f.bools["dry-run"] {
		report.Mode = proto.SetupDryRun
	} else if f.bools["remove"] {
		report.Mode = proto.SetupRemove
	}
	// UserHomeDir honors HOME and does not inspect agent configuration.
	home, homeErr := os.UserHomeDir()
	if homeErr != nil || !path.IsAbs(home) {
		c.stderr.printf("phroura: error: absolute home directory unavailable\n")
		return 1
	}
	if !f.bools["no-agents"] {
		env := setupEnv{Home: home, Helper: path.Join(home, proto.BinDir, proto.HelperName)}
		for _, spec := range agents {
			if len(selected) > 0 && !selected[spec.Kind] {
				continue
			}
			installer, ok := lookupAdapter(spec.Kind).(setupInstaller)
			if !ok {
				continue
			}
			agentDirs := dirs[spec.Kind]
			if len(agentDirs) == 0 {
				var dir string
				if spec.SetupEnv != "" {
					dir = c.env.getenv(spec.SetupEnv)
				}
				if dir == "" && spec.SetupXDGConfig != "" {
					if xdg := c.env.getenv("XDG_CONFIG_HOME"); path.IsAbs(xdg) {
						dir = path.Join(xdg, spec.SetupXDGConfig)
					}
				}
				if dir == "" {
					dir = path.Join(home, spec.SetupDefault)
				}
				agentDirs = []string{dir}
			}
			seen := map[string]bool{}
			for _, dir := range agentDirs {
				dir = setupAbs(dir)
				if !seen[dir] {
					seen[dir] = true
					c.setupDir(&report, installer, dir, env, f.bools, expectations)
				}
			}
		}
	}
	if f.bools["path"] {
		for _, rc := range []string{".bashrc", ".zshrc"} {
			name := path.Join(home, rc)
			report.Targets = append(report.Targets, setupFile("", name, report.Mode, setupTarget{Kind: proto.SetupPath, Name: rc, ExistingOnly: true, Plan: setupPathPlan}, expectations[name]))
		}
	}
	if f.bools["tmux"] {
		report.Targets = append(report.Targets, c.setupTmuxTargets(home, report.Mode, expectations)...)
	}
	code := 0
	for _, t := range report.Targets {
		if t.Status == proto.SetupError || t.Status == proto.SetupConflict {
			code = 1
			c.stderr.printf("phroura: %s: %s: %s\n", t.Status, t.Path, t.Message)
		}
		if !f.bools["json"] {
			fmt.Fprintf(c.stdout, "%s %s %s: %s (%s)\n", t.Agent, t.Kind, t.Path, t.Status, t.Message)
		}
	}
	if f.bools["json"] {
		encoder := json.NewEncoder(c.stdout)
		encoder.SetEscapeHTML(false)
		if err := encoder.Encode(report); err != nil {
			c.stderr.printf("phroura: error: cannot write setup report\n")
			return 1
		}
	}
	return code
}

func setupAbs(name string) string {
	if path.IsAbs(name) {
		return path.Clean(name)
	}
	wd, err := os.Getwd()
	if err != nil {
		return name // setupDir reports an error without attempting relative I/O.
	}
	return path.Join(wd, name)
}

func (c *cli) setupDir(r *proto.SetupReport, installer setupInstaller, dir string, env setupEnv, flags map[string]bool, expectations map[string]string) {
	targets := installer.SetupTargets(dir, env)
	if flags["no-hooks"] && flags["no-docs"] && !slices.ContainsFunc(targets, func(t setupTarget) bool { return t.Optional && flags[t.Kind] }) {
		return
	}
	agent := installer.Kind()
	t := proto.SetupTarget{Agent: agent, Kind: proto.SetupDirectory, Path: dir, Action: proto.SetupNone}
	info, err := os.Stat(dir)
	switch {
	case !path.IsAbs(dir):
		t.Status, t.Message = proto.SetupError, proto.SetupMessageAbsoluteDirectory
	case os.IsNotExist(err):
		t.Status, t.Message = proto.SetupSkipped, proto.SetupMessageDirectoryMissing
	case err != nil || !info.IsDir():
		t.Status, t.Message = proto.SetupError, proto.SetupMessageAccessDirectory
	}
	if t.Status != "" {
		r.Targets = append(r.Targets, t)
		return
	}
	spec, _ := proto.LookupAgent(agent)
	if spec.SetupRequiredDir != "" {
		probe, err := os.Stat(path.Join(dir, spec.SetupRequiredDir))
		if err != nil || !probe.IsDir() {
			t.Status, t.Message = proto.SetupError, proto.SetupMessageAccessDirectory
			if os.IsNotExist(err) {
				t.Status, t.Message = proto.SetupSkipped, proto.SetupMessageAgentNotRun
			}
			r.Targets = append(r.Targets, t)
			return
		}
	}
	for _, target := range targets {
		if target.Optional && !flags[target.Kind] {
			continue
		}
		if (target.Kind == proto.SetupHooks || target.Kind == proto.SetupNotify || target.Kind == proto.SetupRules) && flags["no-hooks"] || target.Kind == proto.SetupDocs && flags["no-docs"] {
			continue
		}
		name := path.Join(dir, target.Name)
		result := setupFile(agent, name, r.Mode, target, expectations[name])
		if target.AfterSetup != nil {
			target.AfterSetup(r.Mode, result, c.env.now)
		}
		r.Targets = append(r.Targets, result)
	}
}

type setupConflict string

func (e setupConflict) Error() string { return string(e) }

const errSetupConflict setupConflict = proto.SetupMessageCodexNotify

func setupFile(agent, name, mode string, target setupTarget, expectations ...string) proto.SetupTarget {
	t := proto.SetupTarget{Agent: agent, Kind: target.Kind, Path: name, Status: proto.SetupError, Action: proto.SetupNone}
	check := mode == proto.SetupCheck || mode == proto.SetupDryRun
	if check {
		t.Add, t.Remove = []proto.SetupChange{}, []proto.SetupChange{}
	} else if mode == proto.SetupRemove {
		t.Remove = []proto.SetupChange{}
	} else {
		t.Add = []proto.SetupChange{}
	}
	fail := func(err error) proto.SetupTarget {
		t.Status, t.Message = proto.SetupError, setupMessage(err)
		var conflict setupConflict
		if errors.As(err, &conflict) {
			t.Status = proto.SetupConflict
		}
		return t
	}
	// Deleting owned files never follows a final symbolic link, including a
	// dangling one. Updating block/JSON files does follow it.
	link, linkErr := os.Lstat(name)
	if mode == proto.SetupRemove && target.DeleteFile && linkErr == nil && link.Mode()&os.ModeSymlink != 0 {
		t.Status, t.Message = proto.SetupOK, proto.SetupMessageAlreadyConfigured
		t.Remove = []proto.SetupChange{{Op: proto.SetupOpKeep, Reason: proto.SetupKeepSymlink}}
		if len(expectations) > 0 && expectations[0] != "" && proto.SetupDigest(t.Remove) != expectations[0] {
			t.Status, t.Message = proto.SetupConflict, proto.SetupMessageChangedSinceCheck
			t.Remove = []proto.SetupChange{}
			return t
		}
		if resolved, err := setupResolve(name); err == nil {
			t.Resolved = setupRealFile(resolved)
		}
		return t
	}
	resolved, err := setupResolve(name)
	if err != nil {
		return fail(err)
	}
	if linkErr == nil && link.Mode()&os.ModeSymlink != 0 {
		t.Resolved = setupRealFile(resolved)
	}
	info, err := os.Stat(resolved)
	missing := os.IsNotExist(err)
	if err != nil && !missing {
		return fail(err)
	}
	if !missing && !info.Mode().IsRegular() {
		return fail(errors.New(proto.SetupMessageNotRegular))
	}
	if !missing && info.Size() > tmuxSetupLimit {
		return fail(errors.New(proto.SetupMessageSizeLimit))
	}
	var old []byte
	if !missing {
		f, err := openRegularFile(resolved)
		if err != nil {
			return fail(err)
		}
		old, err = io.ReadAll(io.LimitReader(f, tmuxSetupLimit+1))
		f.Close()
		if err != nil {
			return fail(err)
		}
		if len(old) > tmuxSetupLimit {
			return fail(errors.New(proto.SetupMessageSizeLimit))
		}
	}
	if missing && (target.ExistingOnly || mode == proto.SetupRemove) {
		t.Status, t.Message = proto.SetupSkipped, proto.SetupMessageFileMissing
		if !check && len(expectations) > 0 && expectations[0] != "" && proto.SetupDigest(nil) != expectations[0] {
			t.Status, t.Message = proto.SetupConflict, proto.SetupMessageChangedSinceCheck
		}
		return t
	}
	input := old
	if missing {
		input = target.Missing
	}
	// Compute both directions before any mutation. A write-only conflict does
	// not suppress the independent removal plan.
	removed, removals, removeErr := setupPlanFile(old, target, true)
	if missing {
		removed, removals, removeErr = old, nil, nil
	}
	if target.DeleteFile && linkErr == nil && link.Mode()&os.ModeSymlink != 0 {
		removed, removals, removeErr = old, []proto.SetupChange{{Op: proto.SetupOpKeep, Reason: proto.SetupKeepSymlink}}, nil
	}
	if target.DeleteFile && len(removals) > 0 && removals[0].Op == proto.SetupOpRemove {
		removals = append(removals, setupRmdirs(name, target.Name, setupCleanupBoundary(agent, name, target.Name))...)
	}
	var next []byte
	var additions []proto.SetupChange
	var addErr error
	if mode != proto.SetupRemove {
		next, additions, addErr = setupPlanFile(input, target, false)
	}
	if addErr == nil && mode != proto.SetupRemove {
		if missing {
			next = setupCreateContent(agent, target, next)
			additions = []proto.SetupChange{{Op: proto.SetupOpCreate, Text: strings.ReplaceAll(string(next), "\r\n", "\n")}}
		}
		if target.DeleteFile && len(additions) > 0 {
			additions = append(setupMkdirs(name), additions...)
		}
		if len(next) > tmuxSetupLimit {
			addErr = errors.New(proto.SetupMessageSizeLimit)
		}
	}
	if !proto.ValidSetupChanges(additions) || !proto.ValidSetupChanges(removals) {
		if check {
			t.Add, t.Remove = []proto.SetupChange{}, []proto.SetupChange{}
		}
		return fail(errors.New(proto.SetupMessageTooManyChanges))
	}
	if removeErr != nil {
		var conflict setupConflict
		if target.Kind == proto.SetupNotify && errors.As(addErr, &conflict) {
			removals = nil
		} else {
			return fail(removeErr)
		}
	}
	if check {
		t.Remove = append(t.Remove, removals...)
	}
	if mode == proto.SetupRemove {
		t.Status, t.Message = proto.SetupOK, proto.SetupMessageAlreadyConfigured
		if len(expectations) > 0 && expectations[0] != "" && proto.SetupDigest(removals) != expectations[0] {
			t.Status, t.Message = proto.SetupConflict, proto.SetupMessageChangedSinceCheck
			return t
		}
		active := false
		for _, ch := range removals {
			active = active || ch.Op != proto.SetupOpKeep
		}
		if active {
			if target.DeleteFile {
				if err := setupCheckStat(resolved, info); err != nil {
					return fail(err)
				}
				if err := os.Remove(resolved); err != nil {
					return fail(err)
				}
				t.Action = proto.SetupDelete
				// rmdir only; a concurrently populated directory is never recursed into.
				t.Remove = append(t.Remove, removals[0])
				for _, ch := range removals[1:] {
					if !setupRealSubdir(setupConfigRoot(name, target.Name), ch.Path) {
						t.Changed = true
						return fail(errors.New(proto.SetupMessageTargetChanged))
					}
					if err := os.Remove(ch.Path); err != nil {
						t.Changed = true
						return fail(err)
					}
					t.Remove = append(t.Remove, ch)
				}
			} else {
				if err := setupWriteChecked(resolved, removed, info); err != nil {
					return fail(err)
				}
				t.Action = proto.SetupUpdate
				t.Remove = append(t.Remove, removals...)
			}
			t.Changed = true
			t.Message = proto.SetupMessageConfigured
		} else {
			t.Remove = append(t.Remove, removals...)
		}
		return t
	}
	if addErr != nil {
		var conflict setupConflict
		if !errors.As(addErr, &conflict) && check {
			t.Remove = []proto.SetupChange{}
		}
		return fail(addErr)
	}
	var approval, message string
	if target.Approval != nil {
		approval, message = target.Approval(input, next)
		if approval == proto.SetupConflict {
			return fail(setupConflict(message))
		}
		if approval == proto.SetupError {
			return fail(errors.New(message))
		}
	}
	t.Status, t.Message = proto.SetupOK, proto.SetupMessageAlreadyConfigured
	if !check && len(expectations) > 0 && expectations[0] != "" && proto.SetupDigest(additions) != expectations[0] {
		t.Status, t.Message = proto.SetupConflict, proto.SetupMessageChangedSinceCheck
		return t
	}
	if !check && target.BeforeWrite != nil {
		if err := target.BeforeWrite(); err != nil {
			return fail(err)
		}
	}
	if len(additions) == 0 {
		if approval == proto.SetupUntrusted {
			t.Status, t.Message = approval, message
		}
		return t
	}
	t.Status, t.Action, t.Message = proto.SetupOutdated, proto.SetupUpdate, proto.SetupMessageUpdateRequired
	if missing {
		t.Status, t.Action, t.Message = proto.SetupMissing, proto.SetupCreate, proto.SetupMessageFileMissing
	}
	if target.ExistingOnly && len(removals) == 0 ||
		!missing && (target.Kind == proto.SetupStatusline || target.Kind == proto.SetupPlugin || target.Kind == proto.SetupKeys ||
			target.Kind == proto.SetupOTel && additions[0].Op == proto.SetupOpInsert) {
		t.Status, t.Action, t.Message = proto.SetupMissing, proto.SetupUpdate, proto.SetupMessageConfigurationMissing
	}
	if check {
		t.Add = append(t.Add, additions...)
		return t
	}
	if target.Kind == proto.SetupOTel {
		// Its plan uses placeholders. The writer renders only the new content
		// after the expectation check, leaving existing bytes untouched.
		next, err = target.Transform(input)
		if err != nil {
			return fail(err)
		}
		if missing {
			next = setupCreateContent(agent, target, next)
		}
		if len(next) > tmuxSetupLimit {
			return fail(errors.New(proto.SetupMessageSizeLimit))
		}
	}
	// Record mkdirs as they succeed, including if a later file write fails.
	for _, ch := range additions {
		if ch.Op != proto.SetupOpMkdir {
			continue
		}
		if err := os.Mkdir(ch.Path, 0o700); err != nil {
			return fail(err)
		}
		t.Add = append(t.Add, ch)
		t.Changed = true
	}
	if err := setupWriteCheckedMode(resolved, next, info, target.Kind == proto.SetupOTel); err != nil {
		return fail(err)
	}
	for _, ch := range additions {
		if ch.Op != proto.SetupOpMkdir {
			t.Add = append(t.Add, ch)
		}
	}
	t.Status, t.Message, t.Changed = proto.SetupOK, proto.SetupMessageConfigured, true
	if approval == proto.SetupUntrusted {
		t.Status, t.Message = approval, message
	}
	return t
}

func setupCreateContent(agent string, target setupTarget, data []byte) []byte {
	if target.Name != "" && proto.LookupSetupFile(agent, target.Kind).JSONPointers {
		return []byte(setupJSONText(data) + "\n")
	}
	return data
}

// Errors exposed to agents belong to the protocol's closed diagnostic set.
func setupMessage(err error) string {
	switch err.Error() {
	case string(claudeSteerTaken), string(claudePrefixTaken), string(codexPrefixTaken), string(codexKeysPlacement),
		proto.SetupMessageAgentNotRun, proto.SetupMessageNamedHooksConflict, proto.SetupMessageFileMissing,
		proto.SetupMessageStatuslineConflict,
		proto.SetupMessagePluginTaken, proto.SetupMessagePluginOff,
		proto.SetupMessageClaudeOTelConflict, proto.SetupMessageCodexOTelConflict,
		proto.SetupMessageDirectoryMissing,
		proto.SetupMessageConfigurationMissing,
		proto.SetupMessageAlreadyConfigured,
		proto.SetupMessageUpdateRequired,
		proto.SetupMessageChangedSinceCheck,
		proto.SetupMessageTargetChanged,
		proto.SetupMessageInvalidTarget,
		proto.SetupMessageTooManyChanges,
		proto.SetupMessageAnotherConfig,
		proto.SetupMessageCodexApprove,
		proto.SetupMessageCodexOff,
		proto.SetupMessageCodexUnknown,
		proto.SetupMessageCodexHooksOff,
		proto.SetupMessageCodexTopLevel,
		proto.SetupMessageCodexHookType,
		proto.SetupMessageCodexNotify,
		proto.SetupMessageCodexRulesConflict,
		proto.SetupMessagePiConflict,
		proto.SetupMessageOpenCodeConflict,
		proto.SetupMessageTmuxConflict,
		proto.SetupMessageTmuxMissing,
		proto.SetupMessageTmuxTooOld,
		proto.SetupMessageTmuxVersion,
		proto.SetupMessageTmuxRead,
		proto.SetupMessageTmuxApply,
		proto.SetupMessageSizeLimit,
		proto.SetupMessageResolve,
		proto.SetupMessageNotRegular,
		proto.SetupMessageRead,
		proto.SetupMessageWrite,
		proto.SetupMessageConfigured,
		proto.SetupMessageAbsoluteDirectory,
		proto.SetupMessageAccessDirectory,
		proto.SetupMessageDocMarkers,
		proto.SetupMessageTmuxMarkers,
		proto.SetupMessageTmuxParse:
		return err.Error()
	default:
		return proto.SetupMessageInvalidTarget
	}
}

func setupRealFile(name string) string {
	f, err := openRegularFile(name)
	if err != nil {
		return name
	}
	defer f.Close()
	real, err := os.Readlink(fmt.Sprintf("/proc/self/fd/%d", f.Fd()))
	if err != nil {
		return name
	}
	return real
}

// Follow the final link ourselves: rename must replace its referent, not it.
// Parent directory symlinks are naturally followed by the filesystem.
func setupResolve(name string) (string, error) {
	for range 40 {
		info, err := os.Lstat(name)
		if os.IsNotExist(err) {
			return name, nil
		}
		if err != nil {
			return "", err
		}
		if info.Mode()&os.ModeSymlink == 0 {
			return name, nil
		}
		target, err := os.Readlink(name)
		if err != nil {
			return "", err
		}
		if !path.IsAbs(target) {
			// Do not clean '..' across a symlinked parent directory: the
			// kernel must resolve it relative to the physical directory.
			target = setupParent(name) + target
		}
		name = target
		if _, err := os.Stat(name); err != nil { // dangling links are not new files.
			return "", err
		}
	}
	return "", errors.New(proto.SetupMessageInvalidTarget)
}

// Tests can change the target after the temporary file has been written.
var setupBeforeRename func(string)

func setupCheckStat(name string, before os.FileInfo) error {
	if setupBeforeRename != nil {
		setupBeforeRename(name)
	}
	after, err := os.Stat(name)
	if before == nil && os.IsNotExist(err) {
		return nil
	}
	if err != nil {
		return errors.New(proto.SetupMessageTargetChanged)
	}
	if before == nil || !os.SameFile(before, after) || before.Size() != after.Size() || !before.ModTime().Equal(after.ModTime()) {
		return errors.New(proto.SetupMessageTargetChanged)
	}
	return nil
}

func setupWrite(name string, data []byte) error {
	info, err := os.Stat(name)
	if err != nil && !os.IsNotExist(err) {
		return err
	}
	return setupWriteChecked(name, data, info)
}
func setupWriteChecked(name string, data []byte, before os.FileInfo) error {
	return setupWriteCheckedMode(name, data, before, false)
}

func setupWriteCheckedMode(name string, data []byte, before os.FileInfo, private bool) error {
	mode := os.FileMode(0o600)
	if before != nil {
		if !before.Mode().IsRegular() {
			return errors.New(proto.SetupMessageNotRegular)
		}
		mode = before.Mode() & (os.ModePerm | os.ModeSetuid | os.ModeSetgid | os.ModeSticky)
	}
	if private {
		mode &^= 0o077
	}
	if err := os.MkdirAll(setupParent(name), 0o700); err != nil {
		return err
	}
	var f *os.File
	var err error
	if private {
		// CreateTemp always starts at 0600, which can exceed the target's
		// owner permissions (for example, when replacing a read-only file).
		temp := setupParent(name) + ".phroura-setup-" + rand.Text()
		f, err = os.OpenFile(temp, os.O_WRONLY|os.O_CREATE|os.O_EXCL, mode&0o600)
	} else {
		f, err = os.CreateTemp(setupParent(name), ".phroura-setup-*")
	}
	if err != nil {
		return err
	}
	defer os.Remove(f.Name())
	defer f.Close()
	if _, err := f.Write(data); err != nil {
		return err
	}
	if err := f.Chmod(mode); err != nil {
		return err
	}
	if err := f.Close(); err != nil {
		return err
	}
	if err := setupCheckStat(name, before); err != nil {
		return err
	}
	return os.Rename(f.Name(), name)
}

func setupParent(name string) string {
	return name[:strings.LastIndexByte(name, '/')+1]
}

const setupBegin = "<!-- phroura:begin -->"
const setupEnd = "<!-- phroura:end -->"

func setupAgentBlock(old []byte) ([]byte, error) {
	next, _, err := setupDocsPlan(old, false)
	return next, err
}
