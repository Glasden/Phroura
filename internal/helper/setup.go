package helper

import (
	"bytes"
	_ "embed"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path"
	"strings"

	"phroura/internal/proto"
)

//go:embed agentdocs/SKILL.md
var setupSkill []byte

//go:embed agentdocs/AGENTS.md
var setupAgents []byte

const usageSetup = "usage: phroura setup [--check | --dry-run] [--json] [--agent-dir KIND=DIR]... [--claude-dir DIR]... [--codex-dir DIR] [--no-hooks] [--no-docs] [--tmux] [--no-agents]"

func (c *cli) setup(args []string) int {
	// parseArgs intentionally keeps only the last value. Extract repeatable
	// directory flags here without changing other commands' flag semantics.
	agents := proto.SetupAgents()
	specs := make(map[string]proto.AgentSpec)
	for _, spec := range agents {
		specs[spec.Kind] = spec
	}
	dirs := make(map[string][]string)
	var rest []string
	for i := 0; i < len(args); i++ {
		name, value, equal := strings.Cut(args[i], "=")
		if name == "--" {
			rest = append(rest, args[i:]...)
			break
		}
		if name != "--agent-dir" && name != "--claude-dir" && name != "--codex-dir" {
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
	f, err := parseArgs(rest, flagSpec{"check": false, "dry-run": false, "json": false, "no-hooks": false, "no-docs": false, "tmux": false, "no-agents": false})
	if err != nil {
		return c.usageError(err.Error(), usageSetup)
	}
	if f.help {
		fmt.Fprintln(c.stdout, usageSetup)
		return 0
	}
	if len(f.args) != 0 || f.bools["check"] && f.bools["dry-run"] {
		return c.usageError("setup takes no positional arguments; --check and --dry-run are mutually exclusive", usageSetup)
	}
	if f.bools["no-agents"] && (!f.bools["tmux"] || len(dirs) > 0 || f.bools["no-hooks"] || f.bools["no-docs"]) {
		return c.usageError("--no-agents requires --tmux and excludes agent flags", usageSetup)
	}
	report := proto.SetupReport{Mode: proto.SetupApply, Targets: []proto.SetupTarget{}}
	if f.bools["check"] {
		report.Mode = proto.SetupCheck
	} else if f.bools["dry-run"] {
		report.Mode = proto.SetupDryRun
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
			installer, ok := lookupAdapter(spec.Kind).(setupInstaller)
			if !ok {
				continue
			}
			agentDirs := dirs[spec.Kind]
			if len(agentDirs) == 0 {
				dir := c.env.getenv(spec.SetupEnv)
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
					c.setupDir(&report, installer, dir, env, f.bools)
				}
			}
		}
	}
	if f.bools["tmux"] {
		report.Targets = append(report.Targets, c.setupTmux(home, report.Mode))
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
		if err := json.NewEncoder(c.stdout).Encode(report); err != nil {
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

func (c *cli) setupDir(r *proto.SetupReport, installer setupInstaller, dir string, env setupEnv, flags map[string]bool) {
	if flags["no-hooks"] && flags["no-docs"] {
		return
	}
	agent := installer.Kind()
	t := proto.SetupTarget{Agent: agent, Kind: proto.SetupDirectory, Path: dir, Action: proto.SetupNone}
	info, err := os.Stat(dir)
	switch {
	case !path.IsAbs(dir):
		t.Status, t.Message = proto.SetupError, "absolute target directory unavailable"
	case os.IsNotExist(err):
		t.Status, t.Message = proto.SetupSkipped, "directory missing"
	case err != nil || !info.IsDir():
		t.Status, t.Message = proto.SetupError, "cannot access target directory"
	}
	if t.Status != "" {
		r.Targets = append(r.Targets, t)
		return
	}
	for _, target := range installer.SetupTargets(dir, env) {
		if (target.Kind == proto.SetupHooks || target.Kind == proto.SetupNotify) && flags["no-hooks"] || target.Kind == proto.SetupDocs && flags["no-docs"] {
			continue
		}
		r.Targets = append(r.Targets, setupFile(agent, path.Join(dir, target.Name), r.Mode, target))
	}
}

type setupConflict string

func (e setupConflict) Error() string { return string(e) }

const errSetupConflict setupConflict = "Codex notify has only one slot; merge the existing notify command manually"

func setupFile(agent, name, mode string, target setupTarget) proto.SetupTarget {
	t := proto.SetupTarget{Agent: agent, Kind: target.Kind, Path: name, Status: proto.SetupError, Action: proto.SetupNone}
	resolved, err := setupResolve(name)
	if err != nil {
		t.Message = "cannot resolve target file or symbolic link"
		return t
	}
	if info, err := os.Stat(resolved); err == nil && !info.Mode().IsRegular() {
		t.Message = "target is not a regular file"
		return t
	}
	old, err := os.ReadFile(resolved)
	missing := os.IsNotExist(err)
	if err != nil && !missing {
		t.Message = "cannot read target file"
		return t
	}
	input := old
	if missing {
		input = target.Missing
	}
	next, err := target.Transform(input)
	if err != nil {
		t.Message = err.Error() // transforms return fixed messages, never config values.
		var conflict setupConflict
		if errors.As(err, &conflict) {
			t.Status = proto.SetupConflict
		}
		return t
	}
	var approval, message string
	if target.Approval != nil {
		approval, message = target.Approval(input, next)
		if approval == proto.SetupConflict {
			t.Status, t.Message = approval, message
			return t
		}
	}
	if !missing && bytes.Equal(old, next) {
		t.Status, t.Message = proto.SetupOK, "already configured"
		if approval == proto.SetupUntrusted {
			t.Status, t.Message = approval, message
		}
		return t
	}
	t.Status, t.Action, t.Message = proto.SetupOutdated, proto.SetupUpdate, "update required"
	if missing {
		t.Status, t.Action, t.Message = proto.SetupMissing, proto.SetupCreate, "file missing"
	}
	if mode != proto.SetupApply {
		return t
	}
	if err := setupWrite(resolved, next); err != nil {
		t.Status, t.Message = proto.SetupError, "cannot atomically write target file"
		return t
	}
	t.Status, t.Message, t.Changed = proto.SetupOK, "configured", true
	if approval == proto.SetupUntrusted {
		t.Status, t.Message = approval, message
	}
	return t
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
	return "", errors.New("too many symbolic links")
}

func setupWrite(name string, data []byte) error {
	mode := os.FileMode(0o600)
	if info, err := os.Stat(name); err == nil {
		if !info.Mode().IsRegular() {
			return errors.New("not a regular file")
		}
		mode = info.Mode() & (os.ModePerm | os.ModeSetuid | os.ModeSetgid | os.ModeSticky)
	} else if !os.IsNotExist(err) {
		return err
	}
	if err := os.MkdirAll(setupParent(name), 0o700); err != nil {
		return err
	}
	f, err := os.CreateTemp(setupParent(name), ".phroura-setup-*")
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
	return os.Rename(f.Name(), name)
}

func setupParent(name string) string {
	return name[:strings.LastIndexByte(name, '/')+1]
}

const setupBegin = "<!-- phroura:begin -->"
const setupEnd = "<!-- phroura:end -->"

func setupAgentBlock(old []byte) ([]byte, error) {
	block := []byte(setupBegin + "\n" + string(setupAgents) + setupEnd)
	begin, end := bytes.Index(old, []byte(setupBegin)), bytes.Index(old, []byte(setupEnd))
	if begin < 0 && end < 0 {
		next := bytes.Clone(old)
		if len(next) > 0 {
			if next[len(next)-1] != '\n' {
				next = append(next, '\n')
			}
			next = append(next, '\n')
		}
		return append(append(next, block...), '\n'), nil
	}
	if begin < 0 || end < begin || bytes.Count(old, []byte(setupBegin)) != 1 || bytes.Count(old, []byte(setupEnd)) != 1 {
		return nil, errors.New("invalid phroura documentation markers")
	}
	next := append(bytes.Clone(old[:begin]), block...)
	return append(next, old[end+len(setupEnd):]...), nil
}
