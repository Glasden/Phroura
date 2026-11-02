package deploy

import (
	"context"
	"encoding/json"
	"errors"
	"path"
	"slices"
	"strings"
	"time"

	"github.com/pkg/sftp"
	"golang.org/x/crypto/ssh"

	"phroura/internal/fsx"
	"phroura/internal/proto"
)

const setupTimeout = 30 * time.Second
const setupOutputLimit = 1 << 20

var ErrSetupReport = errors.New("invalid setup report")
var ErrSetupDirectories = errors.New("invalid setup directories")

// SetupOptions names explicit agent directories unless NoAgents is set.
type SetupOptions struct {
	Check          bool
	Tmux, NoAgents bool
	Dirs           map[string][]string
}

// PathCheck opens a dedicated SFTP session and inspects existing rc files.
func PathCheck(ctx context.Context, client *ssh.Client, home string) (PathResult, error) {
	return runPath(ctx, func(ctx context.Context) (*sftp.Client, func(), error) { return fsx.Connect(ctx, client) }, home, false)
}

// EnablePath appends the PATH block only to rc files that already exist.
func EnablePath(ctx context.Context, client *ssh.Client, home string) (PathResult, error) {
	return runPath(ctx, func(ctx context.Context) (*sftp.Client, func(), error) { return fsx.Connect(ctx, client) }, home, true)
}

func runPath(parent context.Context, open openSFTP, home string, apply bool) (r PathResult, err error) {
	if !absoluteSetupDir(home) {
		return r, ErrSetupDirectories
	}
	ctx, cancel := context.WithTimeout(parent, setupTimeout)
	defer cancel()
	if ctx.Err() != nil {
		return r, ctx.Err()
	}
	sc, closeSFTP, err := open(ctx)
	if err != nil {
		return r, &OpError{"PATH sftp", err}
	}
	defer closeSFTP()
	stop := context.AfterFunc(ctx, closeSFTP)
	defer stop()
	if apply {
		r, err = AddToPath(sc, home)
	} else {
		r, err = PathState(sc, home)
	}
	if ctx.Err() != nil {
		return r, ctx.Err()
	}
	return r, err
}

// RunSetup uses one exec session. A status-1 exit still carries the full report;
// neither stderr nor arbitrary output is included in returned errors.
func RunSetup(ctx context.Context, client *ssh.Client, helperPath string, opts SetupOptions) (proto.SetupReport, error) {
	return runSetup(ctx, sshExecutor{client}, helperPath, opts)
}

func absoluteSetupDir(s string) bool {
	return proto.ValidSessionRoot(s) && path.IsAbs(s) && !strings.Contains(s, "*")
}

func validSetupDirectories(o SetupOptions) bool {
	if o.NoAgents {
		return o.Tmux
	}
	for kind := range o.Dirs {
		if spec, ok := proto.LookupAgent(kind); !ok || len(spec.SetupFiles) == 0 {
			return false
		}
	}
	for _, spec := range proto.SetupAgents() {
		dirs := o.Dirs[spec.Kind]
		if !proto.ValidAgentKind(spec.Kind) || len(dirs) == 0 || len(dirs) > spec.SetupMaxDirs {
			return false
		}
		for _, dir := range dirs {
			if !absoluteSetupDir(dir) {
				return false
			}
		}
	}
	return true
}

func runSetup(parent context.Context, ex executor, helper string, o SetupOptions) (r proto.SetupReport, err error) {
	if !absoluteSetupDir(helper) || !validSetupDirectories(o) {
		return r, ErrSetupDirectories
	}
	command := shellQuote(helper) + " setup --json"
	if o.Check {
		command += " --check"
	}
	if o.Tmux {
		command += " --tmux"
	}
	if o.NoAgents {
		command += " --no-agents"
	} else {
		for _, spec := range proto.SetupAgents() {
			for _, dir := range o.Dirs[spec.Kind] {
				command += " --agent-dir " + shellQuote(spec.Kind+"="+dir)
			}
		}
	}
	ctx, cancel := context.WithTimeout(parent, setupTimeout)
	defer cancel()
	if ctx.Err() != nil {
		return r, ctx.Err()
	}
	out, execErr := ex.Run(ctx, command, setupOutputLimit)
	if ctx.Err() != nil {
		return r, ctx.Err()
	}
	if execErr != nil {
		var exit *ssh.ExitError
		if !errors.As(execErr, &exit) || exit.ExitStatus() != 1 {
			return r, &OpError{"setup exec", execErr}
		}
	}
	if len(out) > setupOutputLimit || json.Unmarshal(out, &r) != nil || !validSetupReport(r, o) {
		return proto.SetupReport{}, ErrSetupReport
	}
	return r, nil
}

// ValidSetupReport lets tests and callers recheck a report against its requested options.
func ValidSetupReport(r proto.SetupReport, o SetupOptions) bool {
	return validSetupReport(r, o)
}

// Validate the bounded report against the exact requested targets. Unknown
// JSON fields are ignored; unrecognized states cannot look like success.
func validSetupReport(r proto.SetupReport, o SetupOptions) bool {
	mode := proto.SetupApply
	if o.Check {
		mode = proto.SetupCheck
	}
	if r.Mode != mode || len(r.Targets) == 0 || !validSetupDirectories(o) {
		return false
	}
	type directory struct{ agent, dir string }
	expected := map[directory]proto.AgentSpec{}
	maxTargets := 1
	if !o.NoAgents {
		for _, spec := range proto.SetupAgents() {
			maxTargets += len(o.Dirs[spec.Kind]) * len(spec.SetupFiles)
			for _, dir := range o.Dirs[spec.Kind] {
				expected[directory{spec.Kind, path.Clean(dir)}] = spec
			}
		}
	}
	if len(r.Targets) > maxTargets {
		return false
	}
	seen := map[directory]map[string]bool{}
	tmuxCount := 0
	for _, t := range r.Targets {
		if !slices.Contains([]string{proto.SetupOK, proto.SetupMissing, proto.SetupOutdated, proto.SetupUntrusted, proto.SetupConflict, proto.SetupSkipped, proto.SetupError}, t.Status) || !slices.Contains([]string{proto.SetupNone, proto.SetupCreate, proto.SetupUpdate}, t.Action) || o.Check && t.Changed || t.Status == proto.SetupUntrusted && t.Kind != proto.SetupHooks {
			return false
		}
		if t.Kind == proto.SetupTmux {
			tmuxCount++
			if !o.Tmux || tmuxCount != 1 || t.Agent != "" || t.Path != "" && !absoluteSetupDir(t.Path) || !proto.ValidTmuxOptions(t.Options) {
				return false
			}
			continue
		}
		if o.NoAgents || !absoluteSetupDir(t.Path) || t.Options != nil {
			return false
		}
		spec, ok := proto.LookupAgent(t.Agent)
		if !ok || len(spec.SetupFiles) == 0 {
			return false
		}
		name, file := spec.SetupFileOf(t.Kind)
		if t.Kind != proto.SetupDirectory && !file {
			return false
		}
		var key directory
		found := false
		for _, dir := range o.Dirs[t.Agent] {
			dir = path.Clean(dir)
			if t.Kind == proto.SetupDirectory && t.Path == dir || file && t.Path == path.Join(dir, name) {
				key, found = directory{t.Agent, dir}, true
				break
			}
		}
		if !found || seen[key][t.Kind] {
			return false
		}
		if seen[key] == nil {
			seen[key] = map[string]bool{}
		}
		seen[key][t.Kind] = true
	}
	if o.Tmux != (tmuxCount == 1) {
		return false
	}
	for key, spec := range expected {
		items := seen[key]
		if len(items) == 1 && items[proto.SetupDirectory] {
			continue
		}
		if len(items) != len(spec.SetupFiles) || items[proto.SetupDirectory] {
			return false
		}
		for _, file := range spec.SetupFiles {
			if !items[file.Kind] {
				return false
			}
		}
	}
	return true
}
