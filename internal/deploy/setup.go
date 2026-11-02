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
	ClaudeDirs     []string
	CodexDir       string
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

func runSetup(parent context.Context, ex executor, helper string, o SetupOptions) (r proto.SetupReport, err error) {
	if !absoluteSetupDir(helper) || o.NoAgents && !o.Tmux || !o.NoAgents && (len(o.ClaudeDirs) == 0 || len(o.ClaudeDirs) > proto.MaxSessionRoots || !absoluteSetupDir(o.CodexDir)) {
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
		for _, dir := range o.ClaudeDirs {
			if !absoluteSetupDir(dir) {
				return r, ErrSetupDirectories
			}
			command += " --claude-dir " + shellQuote(dir)
		}
		command += " --codex-dir " + shellQuote(o.CodexDir)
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

// Validate the bounded report against the exact requested targets. Unknown
// JSON fields are ignored; unrecognized states cannot look like success.
func validSetupReport(r proto.SetupReport, o SetupOptions) bool {
	mode := proto.SetupApply
	if o.Check {
		mode = proto.SetupCheck
	}
	if r.Mode != mode || len(r.Targets) == 0 || len(r.Targets) > 2*(proto.MaxSessionRoots+1)+1 {
		return false
	}
	expected := map[string]string{}
	for _, dir := range o.ClaudeDirs {
		if o.NoAgents {
			break
		}
		dir = path.Clean(dir)
		expected[dir] = proto.AgentClaude
	}
	expectedCodex := path.Clean(o.CodexDir)
	seen := map[string]bool{}
	counts := map[string]int{}
	tmuxCount := 0
	for _, t := range r.Targets {
		if !slices.Contains([]string{proto.SetupOK, proto.SetupMissing, proto.SetupOutdated, proto.SetupConflict, proto.SetupSkipped, proto.SetupError}, t.Status) || !slices.Contains([]string{proto.SetupNone, proto.SetupCreate, proto.SetupUpdate}, t.Action) || o.Check && t.Changed {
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
		dir := t.Path
		switch t.Kind {
		case proto.SetupDirectory:
		case proto.SetupHooks:
			dir = path.Dir(dir)
			name := "settings.json"
			if t.Agent == proto.AgentCodex {
				name = "config.toml"
			}
			if path.Base(t.Path) != name {
				return false
			}
		case proto.SetupDocs:
			if t.Agent == proto.AgentClaude {
				dir = path.Dir(path.Dir(path.Dir(dir)))
				if t.Path != path.Join(dir, "skills/phroura/SKILL.md") {
					return false
				}
			} else {
				dir = path.Dir(dir)
				if path.Base(t.Path) != "AGENTS.md" {
					return false
				}
			}
		default:
			return false
		}
		if t.Agent == proto.AgentClaude {
			if expected[dir] != t.Agent {
				return false
			}
		} else if t.Agent != proto.AgentCodex || dir != expectedCodex {
			return false
		}
		key := t.Agent + "\x00" + dir
		item := key + "\x00" + t.Kind
		if seen[item] {
			return false
		}
		seen[item] = true
		counts[key]++
	}
	if o.Tmux != (tmuxCount == 1) {
		return false
	}
	if o.NoAgents {
		return true
	}
	for dir, agent := range expected {
		if !completeSetupTargets(seen, counts, agent+"\x00"+dir) {
			return false
		}
	}
	return completeSetupTargets(seen, counts, proto.AgentCodex+"\x00"+expectedCodex)
}

func completeSetupTargets(seen map[string]bool, counts map[string]int, key string) bool {
	return counts[key] == 1 && seen[key+"\x00"+proto.SetupDirectory] || counts[key] == 2 && seen[key+"\x00"+proto.SetupHooks] && seen[key+"\x00"+proto.SetupDocs]
}
