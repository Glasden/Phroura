package app

import (
	"context"
	"net"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/egoist/mygo/ui"

	"phroura/internal/localsettings"
	"phroura/internal/localstate"
	"phroura/internal/sshx"
	"phroura/internal/ui/view"
	"phroura/internal/ui/widget"
)

// SettingsStore is the local preference store, injectable for window tests.
type SettingsStore interface {
	Snapshot() localsettings.Snapshot
	Set(localsettings.Snapshot)
	Close(context.Context) error
}

// ShellOptions configures one window and the Apps it creates.
type ShellOptions struct {
	App          Options
	Host         string        // Explicit startup target, ahead of recent hosts.
	StatePath    string        // Empty disables connection history.
	Settings     SettingsStore // Opened synchronously before the event loop; nil disables persistence.
	SettingsFile string        // Display path, empty when storage is unavailable.

	// Test hooks keep startup races and cleanup deadlines controllable.
	openState       func(string) (*localstate.State, error)
	loadConfig      func(string) (*sshx.Config, error)
	now             func() time.Time
	teardownTimeout time.Duration
	fontFamilies    func() []ui.FontFamily // worker-only; defaults to the process cache
}

// Shell owns the window's host selection. Its public methods except Teardown
// belong to the UI thread, just like App's methods.
type Shell struct {
	o                           ShellOptions
	idle                        view.Model
	app                         *App
	hosts                       view.HostList
	cfg                         *sshx.Config
	started, shutdown, selected bool
	stateLoaded, configLoaded   bool
	configGeneration            uint64
	closeConfirmed              bool
	// state is published by the initial loader before it closes
	// stateOpened, and before its Post.
	state         *localstate.State
	stateOpened   chan struct{}
	pending       []func(*localstate.State)
	retired       sync.WaitGroup
	teardownOnce  sync.Once
	teardownDone  chan struct{}
	savedSettings localsettings.Snapshot

	appliedColorMode, appliedLanguage int
	fontsLoading                      bool
	// minimized is set while the window is minimized or in the tray:
	// ambient animations ask for no frames then (DESIGN §7.3). UI thread.
	minimized    bool
	fontFamilies []ui.FontFamily
	fontsLocale  string

	// keys are the private keys unlocked with a passphrase, for every
	// App of the window (DESIGN §9.10).
	keys sshx.KeyCache
	// layout is the panes as last kept in the state (DESIGN §2.2);
	// layoutSet asks to keep them after the frame, as a drag ended.
	layout    localstate.Layout
	layoutSet bool
	// tabsWaiting load the tabs of connections made before the state
	// was read, once it is.
	tabsWaiting []func()
}

func NewShell(o ShellOptions) *Shell {
	if o.App.Platform == nil {
		panic("app: nil Platform")
	}
	if o.openState == nil {
		o.openState = localstate.Open
	}
	if o.loadConfig == nil {
		o.loadConfig = sshx.LoadConfig
	}
	if o.now == nil {
		o.now = time.Now
	}
	if o.teardownTimeout == 0 {
		o.teardownTimeout = 8 * time.Second
	}
	if o.fontFamilies == nil {
		o.fontFamilies = installedFonts
	}
	s := &Shell{o: o, idle: defaultModel(), stateOpened: make(chan struct{}), teardownDone: make(chan struct{})}
	if o.Settings != nil {
		s.idle.Settings = settingsFromDisk(o.Settings.Snapshot())
		s.idle.Settings.File = o.SettingsFile
	}
	s.savedSettings = settingsProjection(s.idle.Settings)
	s.idle.Do = s.do
	// Before App.Run: settings.json wins over mygo's saved language and
	// appearance without drawing a frame in the old language or mode.
	s.appliedColorMode, s.appliedLanguage = -1, -1
	s.applyAppearance()
	return s
}

func (s *Shell) Model() *view.Model {
	if s.app != nil {
		return s.app.Model()
	}
	return &s.idle
}

func (s *Shell) Start() {
	if s.started || s.shutdown {
		return
	}
	s.started = true
	s.o.App.Platform.SetTitle("")
	s.loadHosts(true)
	if s.o.Host != "" {
		s.Connect(s.o.Host)
	}
}

func (s *Shell) AfterFrame() {
	if !s.shutdown {
		s.applyAppearance()
		s.loadFonts()
		s.saveSettings()
		s.saveLayout()
	}
	if s.app != nil && !s.shutdown {
		s.app.AfterFrame()
	}
}

// loadHosts opens local state only on startup. Generations prevent an older
// config read from replacing a newer switcher's result.
func (s *Shell) loadHosts(initial bool) {
	s.configGeneration++
	generation := s.configGeneration
	go func() {
		if initial {
			if s.o.StatePath != "" {
				state, err := s.o.openState(s.o.StatePath)
				s.state = state
				if err != nil {
					s.logf("local state read failed (%T)", err)
				}
			}
			// Teardown saves the state once it is open, without waiting for
			// the config read after it.
			close(s.stateOpened)
		}
		configPath := s.o.App.ConfigPath
		var cfg *sshx.Config
		var err error
		if configPath == "" {
			configPath, err = sshx.DefaultConfigPath()
		}
		if err == nil {
			cfg, err = s.o.loadConfig(configPath)
		}
		problem := err != nil
		if problem {
			s.logf("ssh config read failed (%T)", err)
		}
		s.o.App.Platform.Post(func() {
			if s.shutdown {
				return
			}
			if initial {
				s.stateLoaded = true
				if s.state != nil {
					for _, change := range s.pending {
						change(s.state)
					}
				}
				s.pending = nil
				if s.app != nil {
					s.applySetupMemory(s.app)
				}
				s.restoreLayout()
				waiting := s.tabsWaiting
				s.tabsWaiting = nil
				for _, load := range waiting {
					load()
				}
			}
			if generation == s.configGeneration {
				s.cfg, s.configLoaded = cfg, true
				s.hosts.ConfigProblem = problem
			}
			s.updateHosts()
			if initial && !s.selected && s.o.Host == "" && s.state != nil && s.Model().Settings.ConnectLast {
				if recent := s.state.Recent(); len(recent) > 0 {
					s.Connect(recent[0].Target)
				}
			}
		})
	}()
}

func (s *Shell) updateHosts() {
	var recent []localstate.Host
	if s.stateLoaded && s.state != nil {
		recent = s.state.Recent()
	}
	s.hosts.Entries = mergeHosts(s.cfg, recent)
	s.hosts.Loaded = s.stateLoaded && s.configLoaded
	s.Model().Hosts = s.hosts
}

func mergeHosts(cfg *sshx.Config, recent []localstate.Host) []view.HostEntry {
	aliases := cfg.Hosts()
	canonical := make(map[string]string, len(aliases))
	for _, alias := range aliases {
		canonical[strings.ToLower(alias)] = alias
	}
	recent = slices.Clone(recent)
	slices.SortStableFunc(recent, func(a, b localstate.Host) int { return b.Used.Compare(a.Used) })
	seen := map[string]bool{}
	var entries []view.HostEntry
	add := func(target string, used time.Time) {
		key := strings.ToLower(target)
		if seen[key] {
			return
		}
		seen[key] = true
		alias, config := canonical[key]
		if config {
			target = alias
		}
		entry := view.HostEntry{Target: target, Used: used, Config: config}
		if host, err := cfg.Target(target); err == nil {
			address := host.HostName
			if host.Port != 22 {
				address = net.JoinHostPort(address, strconv.Itoa(host.Port))
			}
			entry.Address = host.User + "@" + address
			if entry.Address == target {
				entry.Address = ""
			}
		}
		entries = append(entries, entry)
	}
	for _, h := range recent {
		add(h.Target, h.Used)
	}
	for _, alias := range aliases {
		add(alias, time.Time{})
	}
	return entries
}

// Connect replaces the App, preserving only the window's UI preferences.
func (s *Shell) Connect(target string) {
	if s.shutdown {
		return
	}
	target = strings.TrimSpace(target)
	if _, err := (*sshx.Config)(nil).Target(target); err != nil {
		s.logf("invalid connection target")
		return
	}
	s.selected = true
	if s.app != nil && strings.EqualFold(s.app.o.Host, target) {
		switch s.app.m.Host.State {
		case view.ConnConnecting, view.ConnConnected, view.ConnReconnecting:
			return
		}
	}
	// Another host takes the window: the files of this one go with it.
	if s.app != nil && !s.app.UnsavedAsk(func() { s.Connect(target) }) {
		return
	}
	previous := s.Model()
	if old := s.app; old != nil {
		old.Shutdown()
		s.retired.Add(1)
		go func() {
			defer s.retired.Done()
			// Past its own deadline it forces its connection closed; the
			// window's Teardown still waits for what is left.
			old.Teardown(s.o.teardownTimeout)
			<-old.teardownDone
		}()
	}
	o := s.o.App
	o.Host = target
	o.SetupMemory = view.SetupMemory{}
	o.SetupMemoryPending = !s.stateLoaded && s.o.StatePath != ""
	if s.stateLoaded && s.state != nil {
		memory := s.state.Setup(target)
		o.SetupMemory = view.SetupMemory{Dismissed: memory.Dismissed}
	}
	o.Connected = func() {
		now := s.o.now()
		s.changeState(func(state *localstate.State) { state.Touch(target, now) })
		if s.o.App.Connected != nil {
			s.o.App.Connected()
		}
	}
	o.Keys = &s.keys
	o.LoadTabs = func(done func(localstate.Tabs)) {
		load := func() {
			var t localstate.Tabs
			if s.state != nil {
				t = s.state.Tabs(target)
			}
			done(t)
		}
		// -host may connect before the state is read: the tabs wait for
		// it, or the defaults would replace them (DESIGN §9.14).
		if !s.stateLoaded {
			s.tabsWaiting = append(s.tabsWaiting, load)
			return
		}
		load()
	}
	o.TabsChanged = func(tabs localstate.Tabs) {
		s.changeState(func(state *localstate.State) {
			state.SetTabs(target, tabs)
		})
	}
	o.LoadProjects = func(done func(localstate.Projects, bool)) {
		load := func() {
			var p localstate.Projects
			var exists bool
			if s.state != nil {
				p, exists = s.state.Projects(target)
			}
			done(p, exists)
		}
		if !s.stateLoaded {
			s.tabsWaiting = append(s.tabsWaiting, load)
			return
		}
		load()
	}
	o.ProjectsChanged = func(p localstate.Projects) {
		s.changeState(func(state *localstate.State) { state.SetProjects(target, p) })
	}
	var a *App
	o.Reconnect = func() {
		if s.app == a {
			s.Connect(target)
		}
	}
	a = New(o)
	a.m.Panes, a.m.Page, a.m.Settings = previous.Panes, previous.Page, previous.Settings
	a.m.Settings.Secrets = view.Secrets{State: view.SecretsIdle}
	a.m.Closing = previous.Closing
	a.m.Do, a.m.Hosts = s.do, s.hosts
	s.app = a
	a.Start()
}

// restoreLayout shows the panes as the user left them last run, unless
// they moved one already. UI thread.
func (s *Shell) restoreLayout() {
	if s.state == nil {
		return
	}
	l, ok := s.state.Layout()
	if !ok {
		return
	}
	p := &s.Model().Panes
	if *p != defaultModel().Panes {
		// Moved before the state was read: that wins, and is kept.
		return
	}
	if l.Left > 0 {
		p.Left = l.Left
	}
	if l.Right > 0 {
		p.Right = l.Right
	}
	if l.DiffList > 0 {
		p.DiffList = l.DiffList
	}
	p.LeftHidden, p.RightHidden = l.LeftHidden, l.RightHidden
	s.layout = layoutOf(*p)
}

// saveLayout keeps the panes once a drag ended (DoLayoutChanged) or a
// pane was hidden or shown: widths change every frame of a drag, which
// would be a write each. UI thread.
func (s *Shell) saveLayout() {
	l := layoutOf(s.Model().Panes)
	if !s.stateLoaded || l == s.layout ||
		!s.layoutSet && l.LeftHidden == s.layout.LeftHidden && l.RightHidden == s.layout.RightHidden {
		return
	}
	s.layout, s.layoutSet = l, false
	s.changeState(func(state *localstate.State) { state.SetLayout(l) })
}

func layoutOf(p widget.Panes) localstate.Layout {
	return localstate.Layout{Left: p.Left, Right: p.Right, DiffList: p.DiffList, LeftHidden: p.LeftHidden, RightHidden: p.RightHidden}
}

func (s *Shell) changeState(change func(*localstate.State)) {
	if !s.stateLoaded {
		s.pending = append(s.pending, change)
	} else if s.state != nil {
		change(s.state)
	}
	s.updateHosts()
}

func (s *Shell) applySetupMemory(a *App) {
	if s.state == nil {
		a.setSetupMemory(a.setupMemory)
		return
	}
	memory := s.state.Setup(a.o.Host)
	a.setSetupMemory(view.SetupMemory{Dismissed: memory.Dismissed})
}

func (s *Shell) do(action view.Action) {
	if s.shutdown {
		return
	}
	switch action.Kind {
	case view.DoCloseWindow:
		s.closeWindow()
	case view.DoHideToTray:
		// Only this close: the window comes back, and closing it asks again.
		s.o.App.Platform.Post(s.o.App.Platform.HideToTray)
	case view.DoTestNotification:
		testNotification(s.o.App.Platform, func() {
			if !s.shutdown {
				s.o.App.Platform.Activate()
				s.Model().Page = view.PageMain
			}
		})
	case view.DoSecretsLoad, view.DoSecretDelete:
		if s.app != nil {
			s.app.do(action)
		} else {
			s.Model().Settings.Secrets = view.Secrets{State: view.SecretsFailed}
		}
	case view.DoSetupDismiss, view.DoSetupRestore:
		if s.app == nil {
			return
		}
		a := s.app
		a.do(action)
		target := a.o.Host
		s.changeState(func(state *localstate.State) {
			memory := state.Setup(target)
			memory.Dismissed = action.Kind == view.DoSetupDismiss
			state.SetSetup(target, memory)
		})
	case view.DoConnect:
		s.Connect(action.Name)
	case view.DoSwitchHost:
		s.loadHosts(false)
	case view.DoLayoutChanged:
		s.layoutSet = true
	case view.DoForgetHost:
		for _, entry := range s.hosts.Entries {
			if strings.EqualFold(entry.Target, action.Name) && entry.Config {
				return
			}
		}
		s.changeState(func(state *localstate.State) { state.Forget(action.Name) })
	default:
		if s.app != nil {
			s.app.do(action)
		}
	}
}

func (s *Shell) Shutdown() {
	if s.shutdown {
		return
	}
	s.shutdown = true
	if s.app != nil {
		s.app.Shutdown()
	}
}

// Teardown gives all Apps and local writers one shared deadline. It also
// owns a state opened after Shutdown whose UI post will never be delivered.
func (s *Shell) Teardown(timeout time.Duration) {
	s.teardownOnce.Do(func() {
		s.saveSettings()
		ctx, cancel := context.WithTimeout(context.Background(), max(0, timeout))
		pending, started, current := s.pending, s.started, s.app
		go func() {
			defer close(s.teardownDone)
			defer cancel()
			var cleanup sync.WaitGroup
			if s.o.Settings != nil {
				cleanup.Add(1)
				go func() {
					defer cleanup.Done()
					if err := s.o.Settings.Close(ctx); err != nil {
						s.logf("settings save failed (%T)", err)
					}
				}()
			}
			if current != nil {
				cleanup.Add(1)
				go func() {
					defer cleanup.Done()
					current.Teardown(timeout)
					<-current.teardownDone
				}()
			}
			cleanup.Add(1)
			go func() {
				defer cleanup.Done()
				if !started {
					return
				}
				<-s.stateOpened
				if s.state != nil {
					for _, change := range pending {
						change(s.state)
					}
					if err := s.state.Close(ctx); err != nil {
						s.logf("local state save failed (%T)", err)
					}
				}
			}()
			s.retired.Wait()
			cleanup.Wait()
		}()
	})
	timer := time.NewTimer(max(0, timeout))
	defer timer.Stop()
	select {
	case <-s.teardownDone:
	case <-timer.C:
		s.logf("shell teardown timed out")
	}
}

func (s *Shell) logf(format string, args ...any) {
	if s.o.App.Logf != nil {
		s.o.App.Logf(format, args...)
	}
}

// BeforeClose reports whether the native window may close, as the setting
// says (DESIGN §9.19): at once, not until the user chose in the dialog this
// asks with, or not at all, the window going to the tray instead.
func (s *Shell) BeforeClose() bool {
	if s.closeConfirmed {
		return true
	}
	switch s.Model().Settings.CloseAction {
	case view.CloseQuit:
		// Unless files have unsaved changes: then the user is asked first,
		// and their answer closes the window (ADR-0059).
		return s.app == nil || s.app.UnsavedAsk(s.closeWindow)
	case view.CloseToTray:
		s.o.App.Platform.Post(s.o.App.Platform.HideToTray)
	default:
		s.Model().Closing = true
	}
	return false
}

// closeWindow closes the native window, as the user chose, once no unsaved
// changes are in its way.
func (s *Shell) closeWindow() {
	if s.app != nil && !s.app.UnsavedAsk(s.closeWindow) {
		return
	}
	// After the frame that asked: closing destroys the window that frame
	// is being built in.
	s.closeConfirmed = true
	s.o.App.Platform.Post(s.o.App.Platform.Close)
}

// BeforeQuit reports whether the app may quit now, as from the tray's menu:
// not while files have unsaved changes. Then it asks, the caller shows the
// window, and the user's answer closes it.
func (s *Shell) BeforeQuit() bool {
	if s.closeConfirmed || s.shutdown || s.app == nil {
		return true
	}
	return s.app.UnsavedAsk(s.closeWindow)
}

// AllowClose lets the window close from now on, whatever the setting says:
// the app is quitting, by the tray's menu or a signal, and a window kept open
// would cancel that.
func (s *Shell) AllowClose() { s.closeConfirmed = true }
