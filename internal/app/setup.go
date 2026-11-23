package app

import (
	"context"
	"errors"
	"path"
	"slices"
	"strings"
	"time"
	"unicode/utf8"

	"golang.org/x/crypto/ssh"

	"phroura/internal/deploy"
	"phroura/internal/proto"
	"phroura/internal/textsafe"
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
	busy            bool
	opts            deploy.SetupOptions
	timer           func()
	timerGeneration uint64
	recheck         bool
	// chain is an agent's enabling or undoing whose keys targets are left for a
	// second run once the first has written the rest (ADR-0098: Codex's notify
	// and chords share config.toml, so the second goes by a fresh check).
	chain  view.Action
	report *proto.SetupReport
	// seen is the last report, kept while a check runs again: the Chat's sending
	// goes by it then, rather than stop at every check (chatSetup).
	seen *proto.SetupReport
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
	o.Check, o.Path, o.Tmux, o.Statusline, o.Plugin, o.Keys, o.OTel, o.Home = true, true, true, true, true, true, true, home
	return o, true
}

func sameSetupDirs(a, b deploy.SetupOptions) bool {
	if a.Tmux != b.Tmux || a.Path != b.Path || a.Statusline != b.Statusline || a.Plugin != b.Plugin || a.Keys != b.Keys || a.OTel != b.OTel || a.Home != b.Home || len(a.Dirs) != len(b.Dirs) {
		return false
	}
	for kind, dirs := range a.Dirs {
		if other, ok := b.Dirs[kind]; !ok || !slices.Equal(dirs, other) {
			return false
		}
	}
	return true
}

func setupModelDirs(o deploy.SetupOptions, home string) []view.SetupDir {
	var dirs []view.SetupDir
	for _, spec := range proto.SetupAgents() {
		for _, dir := range o.Dirs[spec.Kind] {
			dirs = append(dirs, view.SetupDir{Agent: spec.Kind, Dir: setupDisplayPath(home, dir)})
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
		Path:       view.SetupPath{SetupItem: view.SetupItem{State: view.SetupUnavailable}},
		Agent:      view.SetupAgent{SetupItem: view.SetupItem{State: view.SetupUnavailable}},
		Statusline: view.SetupAgent{SetupItem: view.SetupItem{State: view.SetupUnavailable}},
		Plugin:     view.SetupAgent{SetupItem: view.SetupItem{State: view.SetupUnavailable}},
		OTel:       view.SetupAgent{SetupItem: view.SetupItem{State: view.SetupUnavailable}},
		Tmux:       view.SetupTmux{SetupItem: view.SetupItem{State: view.SetupUnavailable}}}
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
		a.m.Setup.Stale = false
		item := view.SetupItem{State: view.SetupFailed, Failure: view.SetupFailureDirectories}
		a.m.Setup.Path.SetupItem, a.m.Setup.Agent.SetupItem = item, item
		a.m.Setup.Statusline.SetupItem, a.m.Setup.Tmux.SetupItem, a.m.Setup.Plugin.SetupItem = item, item, item
		a.m.Setup.OTel.SetupItem = item
		s.report = nil
		a.showSetup()
		return
	}
	if !force && sameSetupDirs(o, s.opts) {
		return
	}
	a.runSetup(s, o, view.Action{Kind: view.DoSetupRecheck}, deploy.SetupOptions{})
}

func (a *App) setupAction(action view.Action) { a.setupApply(action, false) }

// setupApply runs action; keysOnly is the second run of a chain, which
// writes or undoes only the agent's keys targets.
func (a *App) setupApply(action view.Action, keysOnly bool) {
	kind := action.Kind
	if a.setup != nil && a.setup.busy && kind != view.DoSetupDismiss && kind != view.DoSetupRestore {
		return
	}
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
	if s == nil || !a.live(s.c) || s.busy || s.c.deploying || s.report == nil {
		return
	}
	o, ok := setupDirs(s.home, a.m.Settings.Agents, a.hookRoots, a.history)
	if !ok || !sameSetupDirs(o, s.opts) {
		a.checkSetup(true)
		return
	}
	apply := deploy.SetupOptions{Home: s.home, Expect: map[string]string{}}
	var chain view.Action
	switch kind {
	case view.DoSetupPath, view.DoSetupPathRemove:
		apply.Path, apply.NoAgents = true, true
	case view.DoSetupTmux, view.DoSetupTmuxRemove:
		apply.Tmux, apply.NoAgents = true, true
	case view.DoSetupAgent, view.DoSetupAgentRemove:
		spec, valid := proto.LookupAgent(action.Agent)
		if !valid || len(spec.SetupFiles) == 0 {
			return
		}
		apply.Agents = []string{action.Agent}
		apply.Dirs = map[string][]string{action.Agent: slices.Clone(o.Dirs[action.Agent])}
		// The keys targets go in a run of their own (--no-hooks --no-docs --keys,
		// §7.6), after the rest when both have something to do.
		remove := kind == view.DoSetupAgentRemove
		rest := !keysOnly && setupAgentPending(s.report, action, false, remove)
		keys := setupAgentPending(s.report, action, true, remove)
		switch {
		case rest && keys:
			chain = action
		case rest:
		case keys:
			apply.Keys = true
		default:
			return
		}
	case view.DoSetupStatusline, view.DoSetupStatuslineRemove, view.DoSetupPlugin, view.DoSetupPluginRemove, view.DoSetupOTel, view.DoSetupOTelRemove:
		spec, valid := proto.LookupAgent(action.Agent)
		var targetKind string
		switch kind {
		case view.DoSetupStatusline, view.DoSetupStatuslineRemove:
			targetKind = proto.SetupStatusline
		case view.DoSetupPlugin, view.DoSetupPluginRemove:
			targetKind = proto.SetupPlugin
		case view.DoSetupOTel, view.DoSetupOTelRemove:
			targetKind = proto.SetupOTel
		}
		if !valid || !slices.ContainsFunc(spec.SetupFiles, func(f proto.SetupFile) bool { return f.Kind == targetKind }) {
			return
		}
		apply.Statusline, apply.Plugin, apply.OTel = targetKind == proto.SetupStatusline, targetKind == proto.SetupPlugin, targetKind == proto.SetupOTel
		apply.Agents = []string{action.Agent}
		apply.Dirs = map[string][]string{action.Agent: slices.Clone(o.Dirs[action.Agent])}

	default:
		return
	}
	apply.Remove = kind == view.DoSetupPathRemove || kind == view.DoSetupTmuxRemove || kind == view.DoSetupAgentRemove || kind == view.DoSetupStatuslineRemove || kind == view.DoSetupPluginRemove || kind == view.DoSetupOTelRemove
	available := false
	for _, target := range s.report.Targets {
		// A tmux target without a file (tmux unusable, nothing found) has
		// nothing to bind, and an empty path would make the request invalid.
		if target.Kind == proto.SetupDirectory || target.Path == "" || !setupPhaseTarget(target, action, apply.Keys) {
			continue
		}
		changes := target.Add
		if apply.Remove {
			changes = target.Remove
		}
		apply.Expect[target.Path] = proto.SetupDigest(changes)
		for _, ch := range changes {
			available = available || ch.Op != proto.SetupOpKeep
		}
	}
	if !available {
		return
	}
	s.chain = chain
	a.runSetup(s, o, action, apply)
}

// setupPhaseTarget is setupActionTarget for one run of an agent's enabling
// or undoing: its keys targets (keys) or the rest.
func setupPhaseTarget(t proto.SetupTarget, action view.Action, keys bool) bool {
	agent := action.Kind == view.DoSetupAgent || action.Kind == view.DoSetupAgentRemove
	return setupActionTarget(t, action) && (!agent || (t.Kind == proto.SetupKeys) == keys)
}

// setupAgentPending reports whether a run of action's for its keys targets
// (keys) or for the rest would change anything.
func setupAgentPending(r *proto.SetupReport, action view.Action, keys, remove bool) bool {
	for _, t := range r.Targets {
		if t.Kind == proto.SetupDirectory || t.Path == "" || !setupPhaseTarget(t, action, keys) {
			continue
		}
		changes := t.Add
		if remove {
			changes = t.Remove
		}
		if slices.ContainsFunc(changes, func(ch proto.SetupChange) bool { return ch.Op != proto.SetupOpKeep }) {
			return true
		}
	}
	return false
}

func setupActionTarget(t proto.SetupTarget, action view.Action) bool {
	switch action.Kind {
	case view.DoSetupPath, view.DoSetupPathRemove:
		return t.Kind == proto.SetupPath
	case view.DoSetupTmux, view.DoSetupTmuxRemove:
		return t.Kind == proto.SetupTmux
	case view.DoSetupAgent, view.DoSetupAgentRemove:
		return t.Agent == action.Agent && !setupOptional(t)
	case view.DoSetupStatusline, view.DoSetupStatuslineRemove:
		return t.Agent == action.Agent && t.Kind == proto.SetupStatusline
	case view.DoSetupPlugin, view.DoSetupPluginRemove:
		return t.Agent == action.Agent && t.Kind == proto.SetupPlugin
	case view.DoSetupOTel, view.DoSetupOTelRemove:
		return t.Agent == action.Agent && t.Kind == proto.SetupOTel
	}
	return false
}

// setupOptional reports whether t is one of the targets a check reports
// only when asked for (ADR-0037), shown in blocks of their own. The keys
// targets are asked for too, but they belong to enabling the agent (ADR-0098).
func setupOptional(t proto.SetupTarget) bool {
	return t.Kind != proto.SetupDirectory && t.Kind != proto.SetupKeys && proto.LookupSetupFile(t.Agent, t.Kind).Optional
}

// One worker holds the slot for both the optional mutation and its subsequent
// full read-only check. Only immutable requests cross the UI-thread boundary.
func (a *App) runSetup(s *setupConnection, o deploy.SetupOptions, action view.Action, apply deploy.SetupOptions) {
	if s.timer != nil {
		s.timer()
		s.timer = nil
	}
	s.timerGeneration++
	s.busy, s.recheck, s.opts = true, false, o
	s.report = nil
	a.m.Setup.Busy, a.m.Setup.Stale = true, false
	writing := action.Kind != view.DoSetupRecheck
	if writing {
		a.m.Setup.Run = view.SetupRun{Kind: action.Kind, Agent: action.Agent}
		item := view.SetupItem{State: view.SetupApplying}
		switch action.Kind {
		case view.DoSetupPath, view.DoSetupPathRemove:
			a.m.Setup.Path.SetupItem = item
		case view.DoSetupTmux, view.DoSetupTmuxRemove:
			a.m.Setup.Tmux.SetupItem = item
		case view.DoSetupAgent, view.DoSetupAgentRemove:
			setupAgentItem(&a.m.Setup.Agent, action.Agent, item)
		case view.DoSetupStatusline, view.DoSetupStatuslineRemove:
			setupAgentItem(&a.m.Setup.Statusline, action.Agent, item)
		case view.DoSetupPlugin, view.DoSetupPluginRemove:
			setupAgentItem(&a.m.Setup.Plugin, action.Agent, item)
		case view.DoSetupOTel, view.DoSetupOTelRemove:
			setupAgentItem(&a.m.Setup.OTel, action.Agent, item)
		}
	} else {
		a.m.Setup.Run = view.SetupRun{}
		item := view.SetupItem{State: view.SetupChecking}
		a.m.Setup.Path.SetupItem, a.m.Setup.Agent.SetupItem, a.m.Setup.Tmux.SetupItem = item, item, item
		a.m.Setup.Statusline.SetupItem = item
		a.m.Setup.Plugin.SetupItem = item
		a.m.Setup.OTel.SetupItem = item
	}
	a.m.Setup.Agent.Dirs = setupModelDirs(o, s.home)
	c, home, helper := s.c, s.home, s.helper
	setupRun := a.o.SetupExec
	if setupRun == nil {
		setupRun = deploy.RunSetup
	}
	a.worker(func() {
		ctx, cancel := context.WithTimeout(c.ctx, 2*time.Minute)
		defer cancel()
		call := func(options deploy.SetupOptions) (proto.SetupReport, error) {
			report, err := setupRun(ctx, c.client, helper, options)
			if err == nil && !deploy.ValidSetupReport(report, options) {
				return proto.SetupReport{}, deploy.ErrSetupReport
			}
			return report, err
		}
		var applied proto.SetupReport
		var applyErr error
		stale, changed := false, false
		if writing {
			applied, applyErr = call(apply)
			if applyErr == nil {
				for _, t := range applied.Targets {
					changed = changed || t.Changed
					if t.Status == proto.SetupConflict && t.Message == proto.SetupMessageChangedSinceCheck {
						stale = true
					}
					if t.Status == proto.SetupError {
						applyErr = errSetupApply
					}
				}
			}
		}
		report, checkErr := call(o)
		a.logf("first setup checked (failure=%d, targets=%d)", setupFailure(checkErr), len(report.Targets))
		a.o.Platform.Post(func() {
			if a.setup != s || !a.live(c) {
				return
			}
			s.busy = false
			a.m.Setup.Busy = false
			a.m.Setup.Run = view.SetupRun{}
			a.m.Setup.Stale = stale
			if checkErr == nil {
				s.report, s.seen = &report, &report
			}
			added, written := a.m.Setup.Path.Added, a.m.Setup.Tmux.Written
			a.m.Setup.Path = setupPathReportModel(report, checkErr, home)
			a.m.Setup.Agent = setupAgentModel(report, checkErr, home)
			a.m.Setup.Statusline = setupStatuslineModel(report, checkErr, home)
			a.m.Setup.Plugin = setupPluginModel(report, checkErr, home)
			a.m.Setup.OTel = setupAgentTargets(report, checkErr, home, proto.SetupOTel)
			a.m.Setup.Tmux = setupTmuxModel(report, checkErr, home)
			a.m.Setup.Agent.Dirs = setupModelDirs(o, home)
			if writing && applyErr == nil {
				if apply.Path {
					if apply.Remove {
						added = false
					} else {
						added = added || changed
					}
				}
				if apply.Tmux {
					if apply.Remove {
						written = false
					} else {
						written = written || changed
					}
				}
			}
			a.m.Setup.Path.Added, a.m.Setup.Tmux.Written = added, written
			if applyErr != nil {
				item := setupFailed(applyErr)
				switch action.Kind {
				case view.DoSetupPath, view.DoSetupPathRemove:
					a.m.Setup.Path.SetupItem = item
				case view.DoSetupTmux, view.DoSetupTmuxRemove:
					a.m.Setup.Tmux.SetupItem = item
				case view.DoSetupAgent, view.DoSetupAgentRemove:
					setupAgentItem(&a.m.Setup.Agent, action.Agent, item)
				case view.DoSetupStatusline, view.DoSetupStatuslineRemove:
					setupAgentItem(&a.m.Setup.Statusline, action.Agent, item)
				case view.DoSetupPlugin, view.DoSetupPluginRemove:
					setupAgentItem(&a.m.Setup.Plugin, action.Agent, item)
				case view.DoSetupOTel, view.DoSetupOTelRemove:
					setupAgentItem(&a.m.Setup.OTel, action.Agent, item)
				}
			}
			a.showSetup()
			next := s.chain
			s.chain = view.Action{}
			if s.recheck {
				s.opts = deploy.SetupOptions{}
			} else if next.Kind != 0 && applyErr == nil && !stale && checkErr == nil {
				a.setupApply(next, true)
			}
			a.syncSetup()
		})
	})
}

// setupAgentItem sets the state of an agent item and of kind's targets in it.
func setupAgentItem(m *view.SetupAgent, kind string, item view.SetupItem) {
	m.SetupItem = item
	for i := range m.Targets {
		if m.Targets[i].Agent == kind {
			m.Targets[i].SetupItem = item
		}
	}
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

const setupDisplayLimit = 4096

func setupDisplayPath(home, name string) string {
	return textsafe.Line(homePath(home, name), setupDisplayLimit)
}

var setupNotes = map[string]view.SetupNote{
	proto.SetupMessageAgentNotRun:        view.SetupNoteAgentNotRun,
	proto.SetupMessageNamedHooksConflict: view.SetupNoteNamedHooksConflict,
	proto.SetupMessageFileMissing:        view.SetupNoteFileMissing,
	proto.SetupMessageDirectoryMissing:   view.SetupNoteFileMissing,
	proto.SetupMessageChangedSinceCheck:  view.SetupNoteChanged,
	proto.SetupMessageCodexApprove:       view.SetupNoteApproveCodex,
	proto.SetupMessageCodexOff:           view.SetupNoteTurnedOffCodex,
	proto.SetupMessageCodexUnknown:       view.SetupNoteUnconfirmedCodex,
	proto.SetupMessageCodexHooksOff:      view.SetupNoteCodexHooksOff,
	proto.SetupMessageCodexTopLevel:      view.SetupNoteCodexHooksUnknown,
	proto.SetupMessageCodexHookType:      view.SetupNoteCodexHooksUnknown,
	proto.SetupMessageCodexNotify:        view.SetupNoteCodexNotify,
	proto.SetupMessagePiConflict:         view.SetupNotePiExtension,
	proto.SetupMessageCodexRulesConflict: view.SetupNoteCodexRules,
	proto.SetupMessageTmuxConflict:       view.SetupNoteTmuxConflict,
	proto.SetupMessageTmuxMissing:        view.SetupNoteTmuxMissing,
	proto.SetupMessageTmuxTooOld:         view.SetupNoteTmuxOld,
	proto.SetupMessageTooManyChanges:     view.SetupNoteTooMany,
	proto.SetupMessageStatuslineConflict: view.SetupNoteStatuslineConflict,
	proto.SetupMessagePluginTaken:        view.SetupNotePluginTaken,
	proto.SetupMessagePluginOff:          view.SetupNotePluginOff,
	proto.SetupMessageClaudeOTelConflict: view.SetupNoteClaudeOTel,
	proto.SetupMessageCodexOTelConflict:  view.SetupNoteCodexOTel,
	proto.SetupMessageClaudeKeysTaken:    view.SetupNoteKeysTaken,
	proto.SetupMessageClaudeKeysPrefix:   view.SetupNoteKeysPrefix,
	proto.SetupMessageCodexKeysPrefix:    view.SetupNoteKeysPrefix,
	proto.SetupMessageCodexKeysPlace:     view.SetupNoteKeysPlace,
}

func setupTargetItem(t proto.SetupTarget) view.SetupItem {
	switch t.Status {
	case proto.SetupOK:
		return view.SetupItem{State: view.SetupComplete}
	case proto.SetupMissing, proto.SetupOutdated:
		return view.SetupItem{State: view.SetupPending}
	case proto.SetupUntrusted:
		return view.SetupItem{State: view.SetupUntrusted}
	case proto.SetupSkipped:
		return view.SetupItem{State: view.SetupSkipped}
	case proto.SetupConflict:
		return view.SetupItem{State: view.SetupConflict, Failure: view.SetupFailureConflict}
	default:
		return view.SetupItem{State: view.SetupFailed, Failure: view.SetupFailureConfiguration}
	}
}
func setupFileModel(t proto.SetupTarget, home string) view.SetupFile {
	m := view.SetupFile{Agent: t.Agent, Kind: t.Kind, Path: setupDisplayPath(home, t.Path), Resolved: setupDisplayPath(home, t.Resolved), SetupItem: setupTargetItem(t), Note: setupNotes[t.Message], Options: slices.Clone(t.Options)}
	changes := func(source []proto.SetupChange) []view.SetupChange {
		var out []view.SetupChange
		for _, c := range source {
			text := c.Text
			if len(text) > proto.SetupMaxText {
				text = text[:proto.SetupMaxText]
			}
			// Keep code layout; only invisible, misleading characters become labels.
			text, _ = textsafe.Code(text)
			if len(text) > proto.SetupMaxText {
				text = text[:proto.SetupMaxText]
				for !utf8.ValidString(text) {
					text = text[:len(text)-1]
				}
			}
			// A suffix is only ever Phroura's own (deploy checks it).
			suffix, _ := textsafe.Code(c.Suffix)
			out = append(out, view.SetupChange{Op: c.Op, Line: c.Line, Lines: c.Lines, Pointer: textsafe.Line(c.Pointer, setupDisplayLimit), Path: setupDisplayPath(home, c.Path), Text: text, Suffix: suffix, Reason: c.Reason})
		}
		return out
	}
	m.Add, m.Remove = changes(t.Add), changes(t.Remove)
	return m
}
func setupPathReportModel(r proto.SetupReport, err error, home string) view.SetupPath {
	m := view.SetupPath{SetupItem: view.SetupItem{State: view.SetupComplete}}
	if err != nil {
		m.SetupItem = setupFailed(err)
		return m
	}
	skipped := 0
	pending, failed := false, false
	for _, t := range r.Targets {
		if t.Kind == proto.SetupPath {
			f := setupFileModel(t, home)
			m.Files = append(m.Files, f)
			if t.Status == proto.SetupSkipped {
				skipped++
			}
			pending = pending || t.Status == proto.SetupMissing || t.Status == proto.SetupOutdated
			failed = failed || t.Status == proto.SetupError
		}
	}
	switch {
	case len(m.Files) == 0:
		m.SetupItem = setupFailed(deploy.ErrSetupReport)
	case failed:
		m.SetupItem = setupFailed(errSetupApply)
	case pending:
		m.State = view.SetupPending
	case skipped == len(m.Files):
		m.State = view.SetupNoRC
	}
	return m
}

func setupAgentModel(r proto.SetupReport, err error, home string) view.SetupAgent {
	return setupAgentTargets(r, err, home, "")
}

// setupStatuslineModel is the agents' optional targets. None is no failure:
// an agent directory that does not exist reports only the directory.
func setupStatuslineModel(r proto.SetupReport, err error, home string) view.SetupAgent {
	if err == nil && !slices.ContainsFunc(r.Targets, func(t proto.SetupTarget) bool { return t.Kind == proto.SetupStatusline }) {
		return view.SetupAgent{SetupItem: view.SetupItem{State: view.SetupSkipped}}
	}
	return setupAgentTargets(r, err, home, proto.SetupStatusline)
}

func setupPluginModel(r proto.SetupReport, err error, home string) view.SetupAgent {
	if err == nil && !slices.ContainsFunc(r.Targets, func(t proto.SetupTarget) bool { return t.Kind == proto.SetupPlugin }) {
		return view.SetupAgent{SetupItem: view.SetupItem{State: view.SetupSkipped}}
	}
	return setupAgentTargets(r, err, home, proto.SetupPlugin)
}

func setupAgentTargets(r proto.SetupReport, err error, home string, optional string) view.SetupAgent {
	if err != nil {
		return view.SetupAgent{SetupItem: setupFailed(err)}
	}
	m := view.SetupAgent{SetupItem: view.SetupItem{State: view.SetupComplete}}
	allSkipped := true
	for _, t := range r.Targets {
		if t.Kind == proto.SetupTmux || t.Kind == proto.SetupPath || (optional == "" && setupOptional(t) || optional != "" && t.Kind != optional) {
			continue
		}
		dir := t.Path
		if t.Kind != proto.SetupDirectory {
			dir = path.Dir(t.Path)
			spec, _ := proto.LookupAgent(t.Agent)
			if name, ok := spec.SetupFileOf(t.Kind); ok && strings.HasSuffix(t.Path, "/"+name) {
				dir = path.Clean(strings.TrimSuffix(t.Path, name))
			}
		}
		target := view.SetupTarget{SetupFile: setupFileModel(t, home), Directory: setupDisplayPath(home, dir)}
		m.NeedsAction = m.NeedsAction || len(t.Add) > 0
		allSkipped = allSkipped && target.State == view.SetupSkipped
		m.Targets = append(m.Targets, target)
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
	if s := a.setup; s == nil || !a.live(s.c) || s.home == "" {
		m.Tmux = view.SetupTmux{SetupItem: view.SetupItem{State: view.SetupUnavailable}}
	} else if !s.tmux {
		m.Tmux.State = view.SetupUnavailable
	}
	needs := func(state view.SetupState) bool {
		return state == view.SetupPending || state == view.SetupFailed || state == view.SetupConflict || state == view.SetupUntrusted
	}
	m.Visible = a.setupMemoryReady && !a.setupMemory.Dismissed && a.setup != nil && a.live(a.setup.c) &&
		(needs(m.Path.State) || needs(m.Agent.State) || needs(m.Tmux.State) || m.Busy && m.Visible)
}

func setupTmuxModel(r proto.SetupReport, err error, home string) view.SetupTmux {
	m := view.SetupTmux{}
	if err != nil {
		m.SetupItem = setupFailed(err)
		return m
	}
	for _, t := range r.Targets {
		if t.Kind != proto.SetupTmux {
			continue
		}
		if t.Agent != "" || !proto.ValidTmuxOptions(t.Options) {
			return view.SetupTmux{SetupItem: setupFailed(deploy.ErrSetupReport)}
		}
		f := setupFileModel(t, home)
		if len(m.Files) == 0 {
			m.SetupItem = f.SetupItem
			if t.Status == proto.SetupSkipped {
				m.State = view.SetupUnavailable
			}
			if t.Running != nil {
				m.Running = *t.Running
			}
		}
		m.Files = append(m.Files, f)
	}
	if len(m.Files) == 0 {
		m.SetupItem = setupFailed(deploy.ErrSetupReport)
	}
	return m
}

// homePath writes a server path under home as "~/...", as the card shows it.
func homePath(home, name string) string {
	if home != "" && home != "/" && name == home {
		return "~"
	}
	if home != "" && home != "/" && strings.HasPrefix(name, home+"/") {
		return "~/" + name[len(home)+1:]
	}
	return name
}
