package app

import (
	"context"
	"errors"
	"path"
	"slices"
	"strings"
	"time"

	"golang.org/x/crypto/ssh"

	"glaterm/internal/deploy"
	"glaterm/internal/proto"
	"glaterm/internal/ui/view"
)

// RecommendedTmuxConfig is ADR-0002's five lines, for display and copying.
const RecommendedTmuxConfig = `set -s extended-keys on
set -as terminal-features 'xterm*:extkeys'
set -g allow-passthrough on
set -g set-clipboard on
set -g focus-events on`

const setupDebounce = 300 * time.Millisecond

// setupConnection is owned by the UI thread. Workers capture immutable inputs.
// A fresh instance invalidates timers and results from a previous deployment.
type setupConnection struct {
	c               *connection
	helper, home    string
	tmux            bool
	busy, checked   bool
	opts            deploy.SetupOptions
	timer           func()
	timerGeneration uint64
	recheck         bool
}

// setupDirs resolves the union without relying on the exec shell's environment.
// The default Claude root is reserved before the bounded discovery sources.
func setupDirs(home string, agents []view.Agent, hooks map[string][]string, history []proto.AgentSession) (o deploy.SetupOptions, ok bool) {
	expand := func(s string) string {
		if !proto.ValidSessionRoot(s) || strings.Contains(s, "*") {
			return ""
		}
		if s == "~" {
			s = home
		} else if strings.HasPrefix(s, "~/") {
			s = path.Join(home, s[2:])
		}
		if !path.IsAbs(s) || !proto.ValidSessionRoot(s) {
			return ""
		}
		return path.Clean(s)
	}
	if !path.IsAbs(home) || !proto.ValidSessionRoot(home) || strings.Contains(home, "*") {
		return o, false
	}
	add := func(dir string) {
		if dir = expand(dir); dir != "" && !slices.Contains(o.ClaudeDirs, dir) && len(o.ClaudeDirs) < proto.MaxSessionRoots {
			o.ClaudeDirs = append(o.ClaudeDirs, dir)
		}
	}
	add(path.Join(home, ".claude"))
	for _, dir := range hooks[proto.AgentClaude] {
		add(dir)
	}
	for _, h := range history {
		if h.Agent == proto.AgentClaude {
			add(h.Root)
		}
	}
	for _, ag := range agents {
		for _, line := range strings.Split(ag.Roots, "\n") {
			switch ag.Kind {
			case proto.AgentClaude:
				add(strings.TrimSpace(line))
			case proto.AgentCodex:
				if o.CodexDir == "" {
					o.CodexDir = expand(strings.TrimSpace(line))
				}
			}
		}
	}
	if o.CodexDir == "" {
		o.CodexDir = path.Join(home, ".codex")
	}
	// Discovery order does not cause redundant checks.
	slices.Sort(o.ClaudeDirs)
	o.Check = true
	return o, true
}

func sameSetupDirs(a, b deploy.SetupOptions) bool {
	return slices.Equal(a.ClaudeDirs, b.ClaudeDirs) && a.CodexDir == b.CodexDir
}

func (a *App) resetSetup(c *connection) {
	if a.setup != nil && a.setup.timer != nil {
		a.setup.timer()
	}
	a.setup = nil
	a.m.Setup = view.Setup{Memory: a.setupMemory, TmuxConfig: RecommendedTmuxConfig,
		Path:  view.SetupPath{SetupItem: view.SetupItem{State: view.SetupUnavailable}},
		Agent: view.SetupAgent{SetupItem: view.SetupItem{State: view.SetupUnavailable}},
		Tmux:  view.SetupItem{State: view.SetupUnavailable}}
	if c != nil {
		a.setup = &setupConnection{c: c}
	}
}

func (a *App) setupHello(c *connection, home string, tmux bool) {
	s := a.setup
	if s == nil || s.c != c || !a.live(c) {
		return
	}
	s.home, s.tmux = home, tmux
	a.showSetup()
	a.checkSetup(true)
}

// syncSetup runs after a frame and after discovery changes. No I/O on this path.
func (a *App) syncSetup() {
	s := a.setup
	if s == nil || !a.live(s.c) || s.helper == "" || s.home == "" {
		return
	}
	o, ok := setupDirs(s.home, a.m.Settings.Agents, a.hookRoots, a.history)
	if !ok || sameSetupDirs(o, s.opts) {
		return
	}
	if s.busy {
		s.recheck = true
		return
	}
	if s.timer != nil {
		return
	}
	s.timerGeneration++
	generation := s.timerGeneration
	s.timer = a.after(setupDebounce, func() {
		if a.setup != s || !a.live(s.c) || s.timerGeneration != generation {
			return
		}
		s.timer = nil
		a.checkSetup(false)
	})
}

func (a *App) checkSetup(force bool) {
	s := a.setup
	if s == nil || !a.live(s.c) || s.c.deploying || s.helper == "" || s.home == "" {
		return
	}
	if s.busy {
		s.recheck = s.recheck || force
		return
	}
	o, ok := setupDirs(s.home, a.m.Settings.Agents, a.hookRoots, a.history)
	if !ok {
		item := view.SetupItem{State: view.SetupFailed, Failure: view.SetupFailureDirectories}
		a.m.Setup.Path.SetupItem, a.m.Setup.Agent.SetupItem = item, item
		a.showSetup()
		return
	}
	if !force && sameSetupDirs(o, s.opts) {
		return
	}
	a.runSetup(s, o, view.DoSetupRecheck)
}

func (a *App) setupAction(kind view.ActionKind) {
	switch kind {
	case view.DoSetupTmuxAck:
		a.setupMemory.TmuxAck = true
		a.showSetup()
		return
	case view.DoSetupDismiss, view.DoSetupRestore:
		a.setupMemory.Dismissed = kind == view.DoSetupDismiss
		a.showSetup()
		return
	case view.DoSetupRecheck:
		a.checkSetup(true)
		return
	}
	s := a.setup
	if s == nil || !a.live(s.c) || s.busy || s.c.deploying || !s.checked {
		return
	}
	o, ok := setupDirs(s.home, a.m.Settings.Agents, a.hookRoots, a.history)
	if !ok || !sameSetupDirs(o, s.opts) {
		a.checkSetup(true)
		return
	}
	if kind == view.DoSetupPath && len(a.m.Setup.Path.Pending) == 0 {
		return
	}
	if kind == view.DoSetupAgent && !a.m.Setup.Agent.NeedsAction {
		return
	}
	a.runSetup(s, o, kind)
}

// runSetup serializes PATH's SFTP and setup's exec, including verification.
// deployHelper rejects a redeploy while this worker holds the setup slot.
func (a *App) runSetup(s *setupConnection, o deploy.SetupOptions, kind view.ActionKind) {
	if s.timer != nil {
		s.timer()
		s.timer = nil
	}
	s.timerGeneration++
	s.busy, s.recheck, s.opts = true, false, o
	a.m.Setup.Busy = true
	a.m.Setup.Path.SetupItem = view.SetupItem{State: view.SetupChecking}
	a.m.Setup.Agent.SetupItem = view.SetupItem{State: view.SetupChecking}
	a.m.Setup.Agent.ClaudeDirs, a.m.Setup.Agent.CodexDir = slices.Clone(o.ClaudeDirs), o.CodexDir
	if kind == view.DoSetupPath {
		a.m.Setup.Path.State = view.SetupApplying
	}
	if kind == view.DoSetupAgent {
		a.m.Setup.Agent.State = view.SetupApplying
	}
	// Capture all values before leaving the UI thread.
	c, home, helper := s.c, s.home, s.helper
	pathRun, setupRun := a.o.SetupPath, a.o.SetupAgent
	if pathRun == nil {
		pathRun = func(ctx context.Context, client *ssh.Client, home string, apply bool) (deploy.PathResult, error) {
			if apply {
				return deploy.EnablePath(ctx, client, home)
			}
			return deploy.PathCheck(ctx, client, home)
		}
	}
	if setupRun == nil {
		setupRun = deploy.RunSetup
	}
	a.worker(func() {
		// The wrappers have their own per-operation deadlines; this also bounds
		// injected implementations and the complete write/verification sequence.
		ctx, cancel := context.WithTimeout(c.ctx, 2*time.Minute)
		defer cancel()
		var added []string
		var pathApplyErr, agentApplyErr error
		if kind == view.DoSetupPath {
			r, err := pathRun(ctx, c.client, home, true)
			added, pathApplyErr = r.Added, err
		}
		if kind == view.DoSetupAgent {
			apply := o
			apply.Check = false
			_, agentApplyErr = setupRun(ctx, c.client, helper, apply)
		}
		pr, pathErr := pathRun(ctx, c.client, home, false)
		report, agentErr := setupRun(ctx, c.client, helper, o)
		// Only fixed categories and counts are logged, never output, paths or messages.
		a.logf("first setup checked (path=%d, agent=%d, targets=%d)", setupFailure(pathErr), setupFailure(agentErr), len(report.Targets))
		a.o.Platform.Post(func() {
			if a.setup != s || !a.live(c) {
				return
			}
			s.busy, s.checked = false, true
			a.m.Setup.Busy = false
			previousAdded := a.m.Setup.Path.Added
			a.m.Setup.Path = setupPathModel(pr, pathErr)
			changed := append(slices.Clone(previousAdded), added...)
			slices.Sort(changed)
			a.m.Setup.Path.Added = slices.Compact(changed)
			a.m.Setup.Agent = setupAgentModel(report, agentErr)
			a.m.Setup.Agent.ClaudeDirs, a.m.Setup.Agent.CodexDir = slices.Clone(o.ClaudeDirs), o.CodexDir
			if pathApplyErr != nil && a.m.Setup.Path.State != view.SetupComplete {
				a.m.Setup.Path.SetupItem = setupFailed(pathApplyErr)
			}
			if agentApplyErr != nil && a.m.Setup.Agent.State != view.SetupComplete {
				a.m.Setup.Agent.SetupItem = setupFailed(agentApplyErr)
			}
			a.showSetup()
			if s.recheck {
				s.opts = deploy.SetupOptions{}
			}
			a.syncSetup()
		})
	})
}

func setupFailure(err error) view.SetupFailure {
	if err == nil {
		return view.SetupFailureNone
	}
	var channel *ssh.OpenChannelError
	switch {
	case errors.Is(err, context.DeadlineExceeded):
		return view.SetupFailureTimeout
	case errors.As(err, &channel):
		return view.SetupFailureRetryable
	case errors.Is(err, deploy.ErrSetupReport):
		return view.SetupFailureReport
	case errors.Is(err, deploy.ErrSetupDirectories):
		return view.SetupFailureDirectories
	default:
		return view.SetupFailureIO
	}
}

func setupFailed(err error) view.SetupItem {
	return view.SetupItem{State: view.SetupFailed, Failure: setupFailure(err)}
}

func setupPathModel(r deploy.PathResult, err error) view.SetupPath {
	m := view.SetupPath{Pending: r.Pending, Existing: r.Existing, Added: r.Added, Missing: r.Missing}
	switch {
	case err != nil:
		m.SetupItem = setupFailed(err)
	case len(r.Pending) > 0:
		m.State = view.SetupPending
	case len(r.Existing) > 0 || len(r.Added) > 0:
		m.State = view.SetupComplete
	default:
		m.State = view.SetupNoRC
	}
	return m
}

func setupAgentModel(r proto.SetupReport, err error) view.SetupAgent {
	if err != nil {
		return view.SetupAgent{SetupItem: setupFailed(err)}
	}
	m := view.SetupAgent{SetupItem: view.SetupItem{State: view.SetupComplete}}
	allSkipped := len(r.Targets) > 0
	for _, t := range r.Targets {
		target := view.SetupTarget{Agent: t.Agent, Kind: t.Kind, Path: t.Path, Directory: t.Path}
		if t.Kind != proto.SetupDirectory {
			target.Directory = path.Dir(t.Path)
		}
		if t.Kind == proto.SetupDocs && t.Agent == proto.AgentClaude {
			target.Directory = path.Dir(path.Dir(target.Directory))
		}
		switch t.Status {
		case proto.SetupOK:
			target.State = view.SetupComplete
		case proto.SetupMissing, proto.SetupOutdated:
			target.State = view.SetupPending
			m.NeedsAction = true
		case proto.SetupSkipped:
			target.State = view.SetupSkipped
		case proto.SetupConflict:
			target.State, target.Failure = view.SetupConflict, view.SetupFailureConflict
		default:
			target.State, target.Failure = view.SetupFailed, view.SetupFailureConfiguration
		}
		allSkipped = allSkipped && target.State == view.SetupSkipped
		m.Targets = append(m.Targets, target)
		// Errors and conflicts dominate the summary while NeedsAction exposes
		// independent writable targets.
		if target.State == view.SetupFailed || target.State == view.SetupConflict && m.State != view.SetupFailed || target.State == view.SetupPending && m.State == view.SetupComplete {
			m.SetupItem = target.SetupItem
		}
	}
	if len(r.Targets) == 0 {
		m.SetupItem = setupFailed(deploy.ErrSetupReport)
	} else if allSkipped {
		m.State = view.SetupSkipped
	}
	return m
}

func (a *App) setSetupMemory(m view.SetupMemory) {
	a.setupMemory = m
	a.setupMemoryReady = true
	a.showSetup()
}

func (a *App) showSetup() {
	m := &a.m.Setup
	m.Memory, m.TmuxConfig = a.setupMemory, RecommendedTmuxConfig
	m.Tmux = view.SetupItem{State: view.SetupUnavailable}
	if s := a.setup; s != nil && a.live(s.c) && s.home != "" && s.tmux {
		m.Tmux.State = view.SetupPending
		if a.setupMemory.TmuxAck {
			m.Tmux.State = view.SetupComplete
		}
	}
	needs := func(state view.SetupState) bool {
		return state == view.SetupPending || state == view.SetupFailed || state == view.SetupConflict
	}
	m.Visible = a.setupMemoryReady && !a.setupMemory.Dismissed && a.setup != nil && a.live(a.setup.c) &&
		(needs(m.Path.State) || needs(m.Agent.State) || needs(m.Tmux.State) || m.Busy && m.Visible)
}
