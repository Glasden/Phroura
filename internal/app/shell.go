package app

import (
	"context"
	"maps"
	"net"
	"slices"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/egoist/mygo/ui"

	"phroura/internal/localsettings"
	"phroura/internal/localstate"
	"phroura/internal/panes"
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
	readHosts       func(string) ([]localstate.Host, []string, error)
	loadConfig      func(string) (*sshx.Config, error)
	now             func() time.Time
	teardownTimeout time.Duration
	fontFamilies    func() []ui.FontFamily // worker-only; defaults to the process cache
}

// Shell owns the window's servers (ADR-0088): an App for each, connected side
// by side, and which of them the window shows. Its public methods except
// Teardown belong to the UI thread, just like App's methods.
type Shell struct {
	o            ShellOptions
	idle         view.Model
	desktopInput atomic.Int64
	// app is the current server's App, whose model the window builds; nil
	// while the window has none. apps are all of the window's, in the order
	// they came, the left column's (§9.13), each with what the Shell keeps of
	// it in hosted.
	app                         *App
	apps                        []*App
	hosted                      map[*App]*hosted
	hosts                       view.HostList
	cfg                         *sshx.Config
	started, shutdown, selected bool
	stateLoaded, configLoaded   bool
	configGeneration            uint64
	closeConfirmed              bool
	nextOpenAsk                 int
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
	// layer is whose layer of the settings (ADR-0086) the window's settings
	// hold: the current App's, or with none idleLayer, the idle window's.
	layer     *serverLayer
	idleLayer serverLayer
	// icon is what the window's icon shows, the most any App asks of the
	// user (ADR-0088 §4).
	icon IconState
	// shared is the local layer of the settings (ADR-0086) as last given to
	// every App (ADR-0088 §5).
	shared    localsettings.Snapshot
	sharedSet bool
	// peekRecent are the recent hosts read as the window was made, which
	// recent gives until the state is open (ADR-0086).
	peekRecent []localstate.Host
	// center is the window's tree of stacks, which its servers' models share
	// (ADR-0089), and savedPanes what of it the state keeps.
	center     *view.Center
	savedPanes *panes.Layout
}

// hosted is what the Shell keeps of one of its Apps.
type hosted struct {
	layer serverLayer
	// title and icon are what the App last said the window's title and icon
	// are: shown while it is the current one, and the icon with the others'.
	title string
	icon  IconState
}

// serverLayer says whose layer of the settings (ADR-0086) a model holds.
type serverLayer struct {
	// key is the host whose layer it is, "" for the top level's. open says
	// the layer is not decided: the server has the defaults, and nothing is
	// saved for it until the user picks on the card or changes one.
	key  string
	open bool
	// first is the host that takes the top level's layer when it connects,
	// no server having one yet (§6); till then the layer is the top level's.
	first string
}

func NewShell(o ShellOptions) *Shell {
	if o.App.Platform == nil {
		panic("app: nil Platform")
	}
	if o.openState == nil {
		o.openState = localstate.Open
	}
	if o.readHosts == nil {
		o.readHosts = localstate.ReadHosts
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
	s := &Shell{o: o, idle: defaultModel(), stateOpened: make(chan struct{}), teardownDone: make(chan struct{}), hosted: map[*App]*hosted{},
		center: view.NewCenter()}
	s.layer = &s.idleLayer
	var disk localsettings.Snapshot
	if o.Settings != nil {
		disk = o.Settings.Snapshot()
		s.idle.Settings = settingsFromDisk(disk)
		s.idle.Settings.File = o.SettingsFile
	}
	s.savedSettings = settingsProjection(s.idle.Settings)
	s.savedSettings.Servers, s.savedSettings.ServersRead = canonicalServers(disk.Servers), disk.ServersRead
	for k, layer := range s.savedSettings.Servers {
		s.savedSettings.Servers[k] = normalServer(layer)
	}
	// Before App.Run, like settings.json: which hosts there are, so the
	// first run's copy and the host whose settings the window shows are
	// settled before anything can be changed (ADR-0086 §5, §7).
	var known []string
	if o.StatePath != "" {
		recent, hosts, err := o.readHosts(o.StatePath)
		if err != nil {
			s.logf("local state read failed (%T)", err)
		}
		s.peekRecent, known = recent, hosts
	}
	s.copyServers(known)
	if key := s.lastServer(); key != "" {
		s.showServer(&s.idleLayer, &s.idle, key)
	}
	s.idle.Do = s.do
	// Before App.Run: settings.json wins over mygo's saved language and
	// appearance without drawing a frame in the old language or mode.
	s.appliedColorMode, s.appliedLanguage = -1, -1
	s.applyAppearance()
	return s
}

func (s *Shell) Model() *view.Model {
	if s.app != nil {
		m := s.app.Model()
		s.syncSections(m)
		return m
	}
	return &s.idle
}

// syncSections gives m, the current model, the window's servers while it has
// two or more, for the left column's sections (§9.13).
func (s *Shell) syncSections(m *view.Model) {
	if len(s.apps) < 2 {
		m.Servers = nil
		return
	}
	m.Servers = m.Servers[:0]
	for _, a := range s.apps {
		m.Servers = append(m.Servers, view.ServerSection{Key: localstate.HostKey(a.o.Host), Name: a.o.Host, Model: &a.m, Current: a == s.app})
	}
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
		// The local settings first: a permission's level the user changed
		// holds every server's agents to it before the current one's too.
		s.shareSettings()
		s.app.AfterFrame()
		s.app.syncFocusReports()
		// The others go on behind it (ADR-0088): their routes, Chats,
		// mounts and rows follow their servers as the current one's do.
		for _, a := range slices.Clone(s.apps) {
			if a != s.app && s.hosted[a] != nil {
				a.AfterFrame()
				a.syncFocusReports()
			}
		}
	}
	if snap := s.center.Snapshot(); !s.shutdown && !panes.Equal(snap, s.savedPanes) {
		s.savedPanes = snap
		s.saveOpen()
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
				s.stateServers()
				for _, a := range s.apps {
					s.applySetupMemory(a)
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
				// The hosts the window had when it closed, the current one
				// as it was (ADR-0088 §6); a state from before that knows
				// only the last one.
				if open := s.state.Open(); len(open.Hosts) > 0 {
					s.restoreOpen(open)
				} else if recent := s.state.Recent(); len(recent) > 0 {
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
	s.idle.Hosts = s.hosts
	for _, a := range s.apps {
		a.m.Hosts = s.hosts
	}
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

// Connect connects the window to target as well as to its other servers
// (ADR-0088 §6), and makes it the current one: a host already in the window
// is shown, or made again in its place while it is down.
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
	a := s.find(target)
	if a == nil {
		s.add(target, true)
		return
	}
	s.makeCurrent(a)
	switch a.m.Host.State {
	case view.ConnConnecting, view.ConnConnected, view.ConnReconnecting:
		return
	}
	// Made again, its files go with the one it replaces: asked about first,
	// where they show.
	if !a.UnsavedAsk(func() { s.Connect(target) }) {
		return
	}
	s.replace(a, target)
}

// find is the window's App of target's host, nil for none: the host as the
// local state keys it, whose user in another case is another account
// (localstate.HostKey). Another name of the same account is another server
// (ADR-0088 §1): what a name reaches, through which jump and as which key,
// is ssh_config's to say, and it can change while the App is connected.
func (s *Shell) find(target string) *App {
	key := localstate.HostKey(target)
	for _, a := range s.apps {
		if localstate.HostKey(a.o.Host) == key {
			return a
		}
	}
	return nil
}

// add connects the window to target, a host it has no App of, at the end
// of the left column; current makes it the current one.
func (s *Shell) add(target string, current bool) {
	a := s.newApp(target)
	s.apps = append(s.apps, a)
	s.center.Add(&a.m, localstate.HostKey(target))
	if current || s.app == nil {
		s.install(a, s.Model())
	} else {
		s.placeBehind(a)
	}
	a.Start()
	s.saveOpen()
}

// replace makes the App of old's host, which is down, again, in its place
// in the left column, the current one if old was.
func (s *Shell) replace(old *App, target string) {
	i := slices.Index(s.apps, old)
	if i < 0 {
		return
	}
	a := s.newApp(target)
	s.apps[i] = a
	s.center.Replace(&old.m, &a.m, localstate.HostKey(target))
	if s.app == old {
		s.install(a, &old.m)
	} else {
		s.placeBehind(a)
	}
	s.retire(old)
	a.Start()
	s.saveOpen()
}

// placeBehind gives a, a new App behind the current one, the window's local
// settings and its own server's layer of the settings (ADR-0086).
func (s *Shell) placeBehind(a *App) {
	s.saveSettings()
	shareLocalSettings(&a.m.Settings, s.Model().Settings)
	s.showServer(&s.hosted[a].layer, &a.m, localstate.HostKey(a.o.Host))
}

// install makes a, a new App, the current one, with the window's
// preferences as previous held them, and its own server's layer of the
// settings (ADR-0086).
func (s *Shell) install(a *App, previous *view.Model) {
	// What the window's settings hold is saved first, the layer they show
	// with it: the new server's layer is read back from what was saved.
	s.saveSettings()
	if s.app != nil {
		s.app.m.Servers = nil
	}
	a.m.Panes, a.m.Page, a.m.Settings = previous.Panes, previous.Page, previous.Settings
	// "Copy from another server…" asked about the server before it.
	a.m.Settings.KeepServerForms(view.Settings{})
	a.m.Settings.Secrets = view.Secrets{State: view.SecretsIdle}
	a.m.Settings.Grants = nil
	a.m.Closing = previous.Closing
	s.app, s.layer = a, &s.hosted[a].layer
	s.showServer(s.layer, &a.m, localstate.HostKey(a.o.Host))
	s.o.App.Platform.SetTitle(s.hosted[a].title)
}

// newApp makes the App of target, not yet started, with what the window
// keeps of the host.
func (s *Shell) newApp(target string) *App {
	o := s.o.App
	o.desktopInput = &s.desktopInput
	o.Host = target
	if logf := s.o.App.Logf; logf != nil {
		// The window's log has every server's lines: each says its own
		// (ADR-0088).
		o.Logf = func(format string, args ...any) { logf("%s: "+format, append([]any{target}, args...)...) }
	}
	o.SetupMemory = view.SetupMemory{}
	o.SetupMemoryPending = !s.stateLoaded && s.o.StatePath != ""
	if s.stateLoaded && s.state != nil {
		memory := s.state.Setup(target)
		o.SetupMemory = view.SetupMemory{Dismissed: memory.Dismissed}
	}
	var a *App
	o.Current = func() bool { return s.app == a }
	o.windowPage = func() view.Page {
		if s.app != nil {
			return s.app.m.Page
		}
		return s.idle.Page
	}
	o.Connected = func() {
		now := s.o.now()
		s.changeState(func(state *localstate.State) { state.Touch(target, now) })
		if h := s.hosted[a]; h != nil {
			if key := localstate.HostKey(target); h.layer.first == key && len(s.savedSettings.Servers) == 0 {
				s.takeTopLevel(a, key)
			}
		}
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
	o.Reconnect = func() {
		if s.hosted[a] != nil {
			s.replace(a, target)
		}
	}
	p := &appPlatform{Platform: s.o.App.Platform, s: s}
	o.Platform = p
	a = New(o)
	p.a = a
	a.newOpenAskID = func() int {
		for _, other := range s.apps {
			other.cancelOpenAsk()
		}
		s.nextOpenAsk++
		return s.nextOpenAsk
	}
	a.m.Do = func(action view.Action) { s.doFrom(a, action) }
	a.onAlwaysAllowed = func(g view.AlwaysAllowed) {
		// The card may belong to a server behind the current one. Update the
		// window's settings before sharing them back to its Apps.
		s.app.addAlwaysAllowed(g)
		s.shareSettings()
		s.saveSettings()
	}
	a.m.Hosts = s.hosts
	s.hosted[a] = &hosted{}
	return a
}

// makeCurrent makes a the window's current server's App (ADR-0088 §2): the
// window's preferences go along to it, its own server's layer of the
// settings, sessions, tabs and right island are its own. Only the user's
// doing calls it, never an agent's (invariant 4).
func (s *Shell) makeCurrent(a *App) {
	h := s.hosted[a]
	if s.shutdown || h == nil || s.app == a {
		return
	}
	s.saveSettings()
	previous := s.Model()
	if s.app != nil {
		s.app.m.Servers = nil
	}
	a.m.Panes, a.m.Page, a.m.Closing = previous.Panes, previous.Page, previous.Closing
	previous.Closing = false
	shareLocalSettings(&a.m.Settings, previous.Settings)
	a.m.Hosts = s.hosts
	s.app, s.layer = a, &h.layer
	// The keyboard goes along to its cell, if it has one (ADR-0089 §3).
	a.m.FocusOwn()
	if h.layer.key == "" {
		// The top level's layer, which the others show too before their first
		// connection (ADR-0086 §6): as saved, with what they changed in it.
		applyServerLayer(&a.m.Settings, s.savedSettings.TopServer())
	}
	s.syncServerNames(s.layer, &a.m)
	if s.layer.open {
		if from, ok := s.serverFrom(s.layer.key); ok {
			a.m.ServerCard = &view.ServerCard{From: from}
		}
	}
	s.o.App.Platform.SetTitle(h.title)
	s.saveOpen()
	// In front now: what shows in it is seen while the window has the
	// keyboard.
	a.seeShown()
	a.syncIcon()
}

// disconnect takes a out of the window (§9.13), once its files with unsaved
// changes are asked about where they show: its connection closes, its
// sessions go on on the server. The server next to it becomes the current
// one, or with none the window goes back to the start page.
func (s *Shell) disconnect(a *App) {
	i := slices.Index(s.apps, a)
	if s.shutdown || i < 0 {
		return
	}
	if !a.unsavedOK && len(a.dirtyFiles(nil)) > 0 {
		s.makeCurrent(a)
	}
	if !a.UnsavedAsk(func() { s.disconnect(a) }) {
		return
	}
	if s.app == a {
		if next := s.neighbor(i); next != nil {
			s.makeCurrent(next)
		} else {
			s.saveSettings()
			s.idle.Panes, s.idle.Page = a.m.Panes, a.m.Page
			shareLocalSettings(&s.idle.Settings, a.m.Settings)
			s.app, s.layer = nil, &s.idleLayer
			s.idleLayer = serverLayer{}
			if key := s.lastServer(); key != "" {
				s.showServer(&s.idleLayer, &s.idle, key)
			} else {
				applyServerLayer(&s.idle.Settings, s.savedSettings.TopServer())
				s.syncServerNames(&s.idleLayer, &s.idle)
			}
			s.idle.Hosts = s.hosts
			s.o.App.Platform.SetTitle("")
		}
	}
	s.center.Remove(&a.m)
	s.retire(a)
	s.syncIcon()
	s.saveOpen()
}

// neighbor is the App the window shows once the one at i goes: the one
// before it in the left column, else the one after, nil for none.
func (s *Shell) neighbor(i int) *App {
	switch {
	case i > 0:
		return s.apps[i-1]
	case i+1 < len(s.apps):
		return s.apps[i+1]
	}
	return nil
}

// retire takes a out of the window and shuts it down, its network cleanup
// going on off the UI thread, which Teardown still waits for.
func (s *Shell) retire(a *App) {
	s.apps = slices.DeleteFunc(s.apps, func(x *App) bool { return x == a })
	delete(s.hosted, a)
	a.Shutdown()
	// No network work starts from now on, as a dial that ends meanwhile
	// would: Teardown, which says so too, runs apart.
	a.refuseWork()
	s.syncIcon()
	s.retired.Add(1)
	go func() {
		defer s.retired.Done()
		// Past its own deadline it forces its connection closed; the
		// window's Teardown still waits for what is left.
		a.Teardown(s.o.teardownTimeout)
		<-a.teardownDone
	}()
}

// restoreOpen connects the hosts the window had when it closed last, the
// current one as it was (ADR-0088 §6).
func (s *Shell) restoreOpen(open localstate.OpenHosts) {
	for _, h := range open.Hosts {
		if _, err := (*sshx.Config)(nil).Target(h); err == nil && s.find(h) == nil {
			s.add(h, false)
		}
	}
	// Several servers' tree comes back whole, each server's cells waiting
	// for it to open its tabs (ADR-0089 §5).
	s.center.Hold(open.Panes)
	if a := s.find(open.Current); a != nil {
		s.makeCurrent(a)
	}
}

// saveOpen keeps the window's hosts and the current one, for the next start.
func (s *Shell) saveOpen() {
	if s.shutdown {
		return
	}
	var open localstate.OpenHosts
	for _, a := range s.apps {
		open.Hosts = append(open.Hosts, a.o.Host)
	}
	if s.app != nil {
		open.Current = s.app.o.Host
	}
	open.Panes = s.center.Snapshot()
	s.changeState(func(state *localstate.State) { state.SetOpen(open) })
}

// shareLocalSettings gives dst, an App's settings, src's local layer and
// page state (ADR-0088 §5): dst keeps its own server's layer, and what its
// App keeps of its own, the run's grants, the secrets and the servers named.
func shareLocalSettings(dst *view.Settings, src view.Settings) {
	own := *dst
	*dst = src
	keepServerLayer(dst, own)
	dst.Grants, dst.Secrets = own.Grants, own.Secrets
	dst.Server, dst.Servers = own.Server, own.Servers
	dst.KeepServerForms(own)
}

// shareSettings gives the other Apps the window's local settings as the
// current one's changed (ADR-0088 §5): a permission's level, the
// notifications, reconnecting, apply to every server at once.
func (s *Shell) shareSettings() {
	if s.app == nil {
		return
	}
	v := settingsProjection(s.app.m.Settings)
	v.SetTopServer(localsettings.Server{})
	if s.sharedSet && v.Equal(s.shared) {
		return
	}
	s.shared, s.sharedSet = v, true
	for _, a := range s.apps {
		if a != s.app {
			shareLocalSettings(&a.m.Settings, s.app.m.Settings)
			a.syncSettings()
		}
	}
}

// syncIcon shows the most any App asks of the user on the window's icon
// (ADR-0088 §4).
func (s *Shell) syncIcon() {
	state := IconIdle
	for _, a := range s.apps {
		if h := s.hosted[a]; h != nil {
			state = max(state, h.icon)
		}
	}
	if state != s.icon {
		s.icon = state
		s.o.App.Platform.SetIcon(state)
	}
}

// doFrom carries out what the user did in a's model (ADR-0088): the window's
// actions as the window's, the others as a's. Seeing a session of another
// server makes it the current one.
func (s *Shell) doFrom(a *App, action view.Action) {
	if s.shutdown || s.hosted[a] == nil {
		return
	}
	switch action.Kind {
	case view.DoChooseServer:
		s.makeCurrent(a)
		return
	case view.DoDisconnectServer:
		s.disconnect(a)
		return
	case view.DoOpenSession, view.DoNewSession, view.DoNewCoordinatorSession, view.DoResume, view.DoBrowseProject, view.DoOpenChanges:
		// What shows in the center or the right island: the server's
		// becomes the window's.
		s.makeCurrent(a)
	case view.DoNewWorktree:
		if action.On {
			s.makeCurrent(a)
		}
	}
	if a == s.app {
		s.do(action)
		return
	}
	switch action.Kind {
	case view.DoCloseWindow, view.DoHideToTray, view.DoTestNotification, view.DoConnect, view.DoSwitchHost,
		view.DoLayoutChanged, view.DoForgetHost:
		s.do(action)
	default:
		a.do(action)
	}
}

// showServer puts the layer of the settings of the host keyed key in m
// (ADR-0086), which l then says: its own; the top level's while no server
// has one; else the defaults, with the card asking which it takes.
func (s *Shell) showServer(l *serverLayer, m *view.Model, key string) {
	saved := s.savedSettings
	*l = serverLayer{key: key}
	m.ServerCard = nil
	layer, ok := saved.Servers[key]
	switch {
	case key == "" || !saved.ServersRead:
		layer = saved.TopServer()
	case ok:
	case len(saved.Servers) == 0:
		// The first server to connect takes what was set before there was
		// any (§6): one that does not connect takes nothing.
		layer = saved.TopServer()
		l.key, l.first = "", key
	default:
		layer = localsettings.Server{}
		if from, ok := s.serverFrom(key); ok {
			l.open = true
			m.ServerCard = &view.ServerCard{From: from}
		}
	}
	applyServerLayer(&m.Settings, layer)
	s.syncServerNames(l, m)
}

// takeTopLevel makes the top level's layer the first connected server's,
// a's (§6): saved under its key at once. What it carries of the top level's
// presets is their known fields. The other servers waiting for it ask which
// settings they take from then on.
func (s *Shell) takeTopLevel(a *App, key string) {
	h := s.hosted[a]
	// What the window's settings hold first: the top level's, while the
	// current server waits for its first connection too.
	s.saveSettings()
	layer := s.savedSettings.TopServer()
	layer.Presets = localsettings.RebasePresets(layer.Presets, nil)
	applyServerLayer(&a.m.Settings, layer)
	h.layer.key, h.layer.first = key, ""
	s.syncServerNames(&h.layer, &a.m)
	if a == s.app {
		s.saveSettings()
	} else {
		s.storeLayer(key, layer)
	}
	for _, b := range s.apps {
		if hb := s.hosted[b]; hb != nil && b != a && hb.layer.first != "" {
			s.showServer(&hb.layer, &b.m, hb.layer.first)
		}
	}
}

// storeLayer saves layer as the server keyed key's, which the window does
// not show.
func (s *Shell) storeLayer(key string, layer localsettings.Server) {
	v := s.savedSettings
	v.Servers = maps.Clone(v.Servers)
	if v.Servers == nil {
		v.Servers = map[string]localsettings.Server{}
	}
	v.Servers[key] = layer
	s.savedSettings = v
	if s.o.Settings != nil {
		send := v
		send.Servers = map[string]localsettings.Server{key: layer}
		s.o.Settings.Set(send)
	}
}

// decideServer ends the card's question: what the window's settings hold
// is the server's from now on, saved under its key.
func (s *Shell) decideServer() {
	s.layer.open = false
	s.Model().ServerCard = nil
}

// copyServers gives every host known before this build kept settings per
// server the top level's layer, which all of them used (ADR-0086 §5): once,
// as the window is made, marked by "servers" in the file. With no state
// read, none are known: the first to connect takes the top level's, and the
// others ask (§6).
func (s *Shell) copyServers(known []string) {
	if s.savedSettings.ServersRead {
		return
	}
	v := s.savedSettings
	top := v.TopServer()
	top.Presets = localsettings.RebasePresets(top.Presets, nil)
	v.Servers, v.ServersRead = map[string]localsettings.Server{}, true
	for _, k := range known {
		if localsettings.ValidServerKey(k) {
			v.Servers[k] = top
		}
	}
	s.savedSettings = v
	if s.o.Settings != nil {
		s.o.Settings.Set(v)
	}
}

// stateServers brings, once the state is open, what goes by the recent
// hosts up to date with this run's connections: which server the card
// offers, the names on the settings page. UI thread.
func (s *Shell) stateServers() {
	sync := func(l *serverLayer, m *view.Model) {
		if l.open {
			if from, ok := s.serverFrom(l.key); ok {
				m.ServerCard = &view.ServerCard{From: from}
			}
		}
		s.syncServerNames(l, m)
	}
	sync(&s.idleLayer, &s.idle)
	for _, a := range s.apps {
		sync(&s.hosted[a].layer, &a.m)
	}
}

// recent is the recent hosts: the state's once the UI thread has it, as
// read when the window was made before.
func (s *Shell) recent() []localstate.Host {
	if !s.stateLoaded || s.state == nil {
		return s.peekRecent
	}
	return s.state.Recent()
}

// lastServer is whose settings a window that has chosen no host shows
// (ADR-0086 §7): "" while no server has settings, for then they are the top
// level's, which the first server takes; else the host used last, or with
// none used the first by key of those with settings.
func (s *Shell) lastServer() string {
	if len(s.savedSettings.Servers) == 0 {
		return ""
	}
	for _, h := range s.recent() {
		if key := localstate.HostKey(h.Target); localsettings.ValidServerKey(key) {
			return key
		}
	}
	if keys := slices.Sorted(maps.Keys(s.savedSettings.Servers)); len(keys) > 0 {
		return keys[0]
	}
	return ""
}

func (s *Shell) hasServer(key string) bool {
	_, ok := s.savedSettings.Servers[key]
	return ok
}

// serverFrom is the other server the card offers the settings of: the one
// used last with settings of its own, else the first by key.
func (s *Shell) serverFrom(key string) (view.ServerChoice, bool) {
	for _, h := range s.recent() {
		if k := localstate.HostKey(h.Target); k != key && s.hasServer(k) {
			return view.ServerChoice{Key: k, Name: h.Target}, true
		}
	}
	for _, k := range slices.Sorted(maps.Keys(s.savedSettings.Servers)) {
		if k != key {
			return view.ServerChoice{Key: k, Name: s.serverName(k)}, true
		}
	}
	return view.ServerChoice{}, false
}

// serverName is how the host list writes the host keyed key: as connected,
// as last used, else the key itself.
func (s *Shell) serverName(key string) string {
	for _, a := range s.apps {
		if localstate.HostKey(a.o.Host) == key {
			return a.o.Host
		}
	}
	for _, h := range s.recent() {
		if localstate.HostKey(h.Target) == key {
			return h.Target
		}
	}
	return key
}

// syncServerNames names, for the settings page, the server whose layer m
// shows, as l says, and the others with settings of their own, used last
// first.
func (s *Shell) syncServerNames(l *serverLayer, m *view.Model) {
	m.Settings.Server = ""
	if l.key != "" {
		m.Settings.Server = s.serverName(l.key)
	}
	m.Settings.Servers = nil
	seen := map[string]bool{l.key: true}
	add := func(key string) {
		if !seen[key] && s.hasServer(key) {
			seen[key] = true
			m.Settings.Servers = append(m.Settings.Servers, view.ServerChoice{Key: key, Name: s.serverName(key)})
		}
	}
	for _, h := range s.recent() {
		add(localstate.HostKey(h.Target))
	}
	for _, k := range slices.Sorted(maps.Keys(s.savedSettings.Servers)) {
		add(k)
	}
}

// canonicalServers are the servers' layers read from the file whose keys
// are written as the local state keys hosts (localstate.HostKey). Others,
// written by hand, are no server's here; the file keeps them as they are.
func canonicalServers(m map[string]localsettings.Server) map[string]localsettings.Server {
	if m == nil {
		return nil
	}
	out := make(map[string]localsettings.Server, len(m))
	for k, v := range m {
		if localstate.HostKey(k) == k {
			out[k] = v
		}
	}
	return out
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
	case view.DoServerSettingsCopy:
		layer, ok := s.savedSettings.Servers[action.Name]
		if !ok || s.layer.key == "" || localstate.HostKey(action.Name) == s.layer.key || !s.savedSettings.ServersRead {
			return
		}
		s.decideServer()
		// The copy's presets are this server's own where it has them under
		// the same names: what the file has on them stays theirs.
		layer.Presets = localsettings.RebasePresets(layer.Presets, s.savedSettings.Servers[s.layer.key].Presets)
		applyServerLayer(&s.Model().Settings, layer)
	case view.DoServerSettingsDefault:
		// Only the card offers it, while the question is open.
		if !s.layer.open {
			return
		}
		s.decideServer()
		applyServerLayer(&s.Model().Settings, localsettings.Server{})
	case view.DoSetCoordinatorSystem, view.DoResetCoordinatorSystem:
		if s.app != nil {
			s.app.do(action)
		} else {
			editCoordinatorSystem(&s.idle, nil, action)
		}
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
	for _, a := range s.apps {
		a.Shutdown()
	}
}

// Teardown gives all Apps and local writers one shared deadline. It also
// owns a state opened after Shutdown whose UI post will never be delivered.
func (s *Shell) Teardown(timeout time.Duration) {
	s.teardownOnce.Do(func() {
		s.saveSettings()
		ctx, cancel := context.WithTimeout(context.Background(), max(0, timeout))
		pending, started, apps := s.pending, s.started, slices.Clone(s.apps)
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
			for _, a := range apps {
				cleanup.Add(1)
				go func() {
					defer cleanup.Done()
					a.Teardown(timeout)
					<-a.teardownDone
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
		return s.unsavedAsk(s.closeWindow)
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
	if !s.unsavedAsk(s.closeWindow) {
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
	if s.closeConfirmed || s.shutdown {
		return true
	}
	return s.unsavedAsk(s.closeWindow)
}

// unsavedAsk asks about the files with unsaved changes of the window's
// servers (ADR-0059), the first server's that has any, made the current one
// to ask where they show; then goes on as the user chose. It reports whether
// there were none to ask about.
func (s *Shell) unsavedAsk(then func()) bool {
	for _, a := range s.apps {
		if !a.unsavedOK && len(a.dirtyFiles(nil)) > 0 {
			s.makeCurrent(a)
			return a.UnsavedAsk(then)
		}
	}
	return true
}

// AllowClose lets the window close from now on, whatever the setting says:
// the app is quitting, by the tray's menu or a signal, and a window kept open
// would cancel that.
func (s *Shell) AllowClose() { s.closeConfirmed = true }
