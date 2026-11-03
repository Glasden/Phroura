package app

import (
	"context"
	"errors"
	"path"
	"slices"
	"strings"
	"time"

	"golang.org/x/crypto/ssh"

	"phroura/internal/deploy"
	"phroura/internal/proto"
	"phroura/internal/ui/view"
)

// RecommendedTmuxConfig is ADR-0002's five lines, for display and copying.
var RecommendedTmuxConfig = proto.TmuxRecommendedConfig()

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
// Each multi-directory agent's default root is reserved before discovery sources.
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
	o.Dirs = make(map[string][]string)
	for _, spec := range proto.SetupAgents() {
		var dirs []string
		if spec.SetupMaxDirs > 1 {
			add := func(dir string) {
				if dir = expand(dir); dir != "" && !slices.Contains(dirs, dir) && len(dirs) < spec.SetupMaxDirs {
					dirs = append(dirs, dir)
				}
			}
			add(path.Join(home, spec.SetupDefault))
			for _, dir := range hooks[spec.Kind] {
				add(dir)
			}
			for _, h := range history {
				if h.Agent == spec.Kind {
					add(h.Root)
				}
			}
			for _, ag := range agents {
				if ag.Kind == spec.Kind {
					for _, line := range strings.Split(ag.Roots, "\n") {
						add(strings.TrimSpace(line))
					}
				}
			}
			// Discovery order does not cause redundant checks.
			slices.Sort(dirs)
		} else {
			dir := ""
			for _, ag := range agents {
				if ag.Kind == spec.Kind {
					for _, line := range strings.Split(ag.Roots, "\n") {
						if dir == "" {
							dir = expand(strings.TrimSpace(line))
						}
					}
				}
			}
			if dir == "" {
				dir = path.Join(home, spec.SetupDefault)
			}
			dirs = []string{dir}
		}
		o.Dirs[spec.Kind] = dirs
	}
	o.Check = true
	return o, true
}

func sameSetupDirs(a, b deploy.SetupOptions) bool {
	if a.Tmux != b.Tmux || len(a.Dirs) != len(b.Dirs) {
		return false
	}
	for kind, dirs := range a.Dirs {
		if other, ok := b.Dirs[kind]; !ok || !slices.Equal(dirs, other) {
			return false
		}
	}
	return true
}

func setupModelDirs(o deploy.SetupOptions) []view.SetupDir {
	var dirs []view.SetupDir
	for _, spec := range proto.SetupAgents() {
		for _, dir := range o.Dirs[spec.Kind] {
			dirs = append(dirs, view.SetupDir{Agent: spec.Kind, Dir: dir})
		}
	}
	return dirs
}

func (a *App) resetSetup(c *connection) {
	if a.setup != nil && a.setup.timer != nil {
		a.setup.timer()
	}
	a.setup = nil
	a.m.Setup = view.Setup{Memory: a.setupMemory, TmuxConfig: RecommendedTmuxConfig,
		Path:  view.SetupPath{SetupItem: view.SetupItem{State: view.SetupUnavailable}},
		Agent: view.SetupAgent{SetupItem: view.SetupItem{State: view.SetupUnavailable}},
		Tmux:  view.SetupTmux{SetupItem: view.SetupItem{State: view.SetupUnavailable}}}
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
	o.Tmux = s.tmux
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
	o.Tmux = s.tmux
	if !ok {
		item := view.SetupItem{State: view.SetupFailed, Failure: view.SetupFailureDirectories}
		a.m.Setup.Path.SetupItem, a.m.Setup.Agent.SetupItem = item, item
		if s.tmux {
			a.m.Setup.Tmux.SetupItem = item
		}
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
	if kind == view.DoSetupTmux && a.m.Setup.Tmux.State != view.SetupPending {
		return
	}
	o, ok := setupDirs(s.home, a.m.Settings.Agents, a.hookRoots, a.history)
	o.Tmux = s.tmux
	if !ok || !sameSetupDirs(o, s.opts) {
		a.checkSetup(true)
		return
	}
	if kind == view.DoSetupPath && a.m.Setup.Path.State != view.SetupPending {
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
	if o.Tmux {
		a.m.Setup.Tmux.SetupItem = view.SetupItem{State: view.SetupChecking}
	}
	a.m.Setup.Agent.Dirs = setupModelDirs(o)
	if kind == view.DoSetupPath {
		a.m.Setup.Path.State = view.SetupApplying
	}
	if kind == view.DoSetupAgent {
		a.m.Setup.Agent.State = view.SetupApplying
	}
	if kind == view.DoSetupTmux {
		a.m.Setup.Tmux.State = view.SetupApplying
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
		var pathApplyErr, agentApplyErr, tmuxApplyErr error
		if kind == view.DoSetupPath {
			r, err := pathRun(ctx, c.client, home, true)
			added, pathApplyErr = r.Added, err
		}
		if kind == view.DoSetupAgent {
			apply := o
			apply.Check, apply.Tmux = false, false
			_, agentApplyErr = setupRun(ctx, c.client, helper, apply)
		}
		if kind == view.DoSetupTmux {
			var r proto.SetupReport
			r, tmuxApplyErr = setupRun(ctx, c.client, helper, deploy.SetupOptions{Tmux: true, NoAgents: true})
			// A failed write or set exits 1 with a complete report: keep the
			// failure, which the read-only check after it may not see.
			if tmuxApplyErr == nil && slices.ContainsFunc(r.Targets, func(t proto.SetupTarget) bool {
				return t.Kind == proto.SetupTmux && t.Status == proto.SetupError
			}) {
				tmuxApplyErr = errSetupApply
			}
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
			previousAdded, written := a.m.Setup.Path.Added, a.m.Setup.Tmux.Written
			a.m.Setup.Path = setupPathModel(pr, pathErr)
			a.m.Setup.Path.Added = previousAdded || len(added) > 0
			a.m.Setup.Agent = setupAgentModel(report, agentErr)
			if o.Tmux {
				a.m.Setup.Tmux = setupTmuxModel(report, agentErr)
				for i := range a.m.Setup.Tmux.Files {
					a.m.Setup.Tmux.Files[i].Path = homePath(home, a.m.Setup.Tmux.Files[i].Path)
				}
				a.m.Setup.Tmux.Written = written || kind == view.DoSetupTmux && tmuxApplyErr == nil
			}
			a.m.Setup.Agent.Dirs = setupModelDirs(o)
			if pathApplyErr != nil && a.m.Setup.Path.State != view.SetupComplete {
				a.m.Setup.Path.SetupItem = setupFailed(pathApplyErr)
			}
			if agentApplyErr != nil && a.m.Setup.Agent.State != view.SetupComplete {
				a.m.Setup.Agent.SetupItem = setupFailed(agentApplyErr)
			}
			if tmuxApplyErr != nil && a.m.Setup.Tmux.State != view.SetupComplete {
				a.m.Setup.Tmux.SetupItem = setupFailed(tmuxApplyErr)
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
	case errors.Is(err, errSetupApply):
		return view.SetupFailureConfiguration
	default:
		return view.SetupFailureIO
	}
}

// errSetupApply is a write the helper reported failed in its report.
var errSetupApply = errors.New("setup apply failed")

func setupFailed(err error) view.SetupItem {
	return view.SetupItem{State: view.SetupFailed, Failure: setupFailure(err)}
}

func setupPathModel(r deploy.PathResult, err error) view.SetupPath {
	var m view.SetupPath
	files := func(names []string, item view.SetupItem, note view.SetupNote) {
		for _, n := range names {
			m.Files = append(m.Files, view.SetupFile{Kind: "path", Path: "~/" + n, SetupItem: item, Note: note})
		}
	}
	files(r.Pending, view.SetupItem{State: view.SetupPending}, view.SetupNoteNone)
	files(r.Existing, view.SetupItem{State: view.SetupComplete}, view.SetupNoteNone)
	files(r.Added, view.SetupItem{State: view.SetupComplete}, view.SetupNoteNone)
	files(r.Missing, view.SetupItem{State: view.SetupSkipped}, view.SetupNoteFileMissing)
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
		if t.Kind == proto.SetupTmux {
			continue
		}
		target := view.SetupTarget{SetupFile: view.SetupFile{Agent: t.Agent, Kind: t.Kind, Path: t.Path}, Directory: t.Path}
		if t.Kind != proto.SetupDirectory {
			target.Directory = path.Dir(t.Path)
			spec, _ := proto.LookupAgent(t.Agent)
			if name, ok := spec.SetupFileOf(t.Kind); ok && strings.HasSuffix(t.Path, "/"+name) {
				target.Directory = path.Clean(strings.TrimSuffix(t.Path, name))
			}
		}
		switch t.Status {
		case proto.SetupOK:
			target.State = view.SetupComplete
		case proto.SetupMissing, proto.SetupOutdated:
			target.State = view.SetupPending
			m.NeedsAction = true
		case proto.SetupUntrusted:
			target.State = view.SetupUntrusted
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
		// independent writable targets; an approval left to the agent counts
		// only once nothing here is left to write.
		if setupRank(target.State) < setupRank(m.State) {
			m.SetupItem = target.SetupItem
		}
	}
	if len(m.Targets) == 0 {
		m.SetupItem = setupFailed(deploy.ErrSetupReport)
	} else if allSkipped {
		m.State = view.SetupSkipped
	}
	return m
}

// setupRank orders an agent target's states for the item's summary, the
// worst first; skipped targets never stand for the item.
func setupRank(s view.SetupState) int {
	switch s {
	case view.SetupFailed:
		return 0
	case view.SetupConflict:
		return 1
	case view.SetupPending:
		return 2
	case view.SetupUntrusted:
		return 3
	}
	return 4
}

func (a *App) setSetupMemory(m view.SetupMemory) {
	a.setupMemory = m
	a.setupMemoryReady = true
	a.showSetup()
}

func (a *App) showSetup() {
	m := &a.m.Setup
	m.Memory, m.TmuxConfig = a.setupMemory, RecommendedTmuxConfig
	if s := a.setup; s == nil || !a.live(s.c) || s.home == "" || !s.tmux {
		m.Tmux = view.SetupTmux{SetupItem: view.SetupItem{State: view.SetupUnavailable}}
	}
	needs := func(state view.SetupState) bool {
		return state == view.SetupPending || state == view.SetupFailed || state == view.SetupConflict || state == view.SetupUntrusted
	}
	m.Visible = a.setupMemoryReady && !a.setupMemory.Dismissed && a.setup != nil && a.live(a.setup.c) &&
		(needs(m.Path.State) || needs(m.Agent.State) || needs(m.Tmux.State) || m.Busy && m.Visible)
}

func setupTmuxModel(r proto.SetupReport, err error) view.SetupTmux {
	m := view.SetupTmux{}
	if err != nil {
		m.SetupItem = setupFailed(err)
		return m
	}
	found := false
	for _, t := range r.Targets {
		if t.Kind != proto.SetupTmux {
			continue
		}
		if found || t.Agent != "" || !proto.ValidTmuxOptions(t.Options) || t.Path != "" && (!path.IsAbs(t.Path) || !proto.ValidSessionRoot(t.Path) || strings.Contains(t.Path, "*")) {
			return view.SetupTmux{SetupItem: setupFailed(deploy.ErrSetupReport)}
		}
		found = true
		switch t.Status {
		case proto.SetupOK:
			m.State = view.SetupComplete
		case proto.SetupMissing, proto.SetupOutdated:
			m.State = view.SetupPending
		case proto.SetupConflict:
			m.State, m.Failure = view.SetupConflict, view.SetupFailureConflict
		case proto.SetupSkipped:
			m.State = view.SetupUnavailable
		default:
			m.State, m.Failure = view.SetupFailed, view.SetupFailureConfiguration
		}
		m.Files = []view.SetupFile{{Kind: proto.SetupTmux, Path: t.Path, SetupItem: m.SetupItem, Options: slices.Clone(t.Options)}}
	}
	if !found {
		m.SetupItem = setupFailed(deploy.ErrSetupReport)
	}
	return m
}

// homePath writes a server path under home as "~/...", as the card shows it.
func homePath(home, name string) string {
	if home != "" && home != "/" && strings.HasPrefix(name, home+"/") {
		return "~/" + name[len(home)+1:]
	}
	return name
}
