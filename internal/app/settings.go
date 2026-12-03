package app

import (
	"maps"
	"slices"
	"strings"
	"sync"
	"time"

	"phroura/internal/chana"
	"phroura/internal/conn"
	"phroura/internal/localsettings"
	"phroura/internal/proto"
	"phroura/internal/ui/theme"
	"phroura/internal/ui/view"
	"phroura/internal/version"
)

var settingsGiveUps = []string{"5m", "30m", "2h", "never"}

var settingsCloseActions = []string{view.CloseAsk: "ask", view.CloseQuit: "quit", view.CloseToTray: "tray"}

var settingsCursors = [...]string{"block", "bar", "underline"}

var settingsChatRings = [...]string{view.ChatRingModel: "model", view.ChatRingCompact: "compact"}

// settingsAgentCards and settingsDelegationCards are the levels of the Chat's
// cards as saved, in the order their controls offer them (ADR-0060).
var (
	settingsAgentCards      = [...]string{"hidden", "line", "compact", "full"}
	settingsDelegationCards = [...]string{"line", "compact", "full"}
)

var settingsLineHeights = [...]float64{1, 1.2, 1.4}

func defaultSettings() view.Settings {
	s := view.Settings{
		UIFont: theme.SansFamily, UIFontSize: theme.DefaultUIFontSize,
		MonoFont: theme.MonoFamily, MonoFontSize: view.DefaultMonoFontSize, LineHeight: view.DefaultLineHeight,
		Zoom: view.DefaultZoom, TerminalZoom: view.DefaultZoom, ChatZoom: view.DefaultZoom,
		Agents: view.DefaultAgents(), Quick: view.DefaultQuick(), HoverHints: true, ChatChanges: true, ChatImages: true,
		ChatAgentCards: view.DefaultAgentCards, ChatDelegationCards: view.DefaultDelegationCards,
		ConnectLast: true, AutoSplit: view.AutoSplitOff, AutoBrowse: true, AutoChanges: true, BrowseTree: true, DiffTree: true,
		AutoReconnect: true, MaxRetry: view.DefaultMaxRetry, GiveUp: view.DefaultGiveUp,
		NotifyWaiting: true, NotifyTurnEnd: true, NotifyRequests: true, NotifyMerge: true,
		AgentTunnelCloseAfter: view.DefaultAgentTunnelCloseAfter,
		Shortcuts:             view.DefaultShortcuts(), Version: version.Version, Protocol: proto.Version,
		CoordinatorSystem: proto.DefaultCoordinatorSystem, CoordinatorDefault: true,
	}
	for _, m := range chana.Configurable() {
		level := slices.Index([]chana.Level{chana.Auto, chana.Confirm, chana.Disabled}, m.Default)
		if m.Input {
			level = 0
		}
		s.Permissions = append(s.Permissions, view.Permission{Method: m.Method, Input: m.Input,
			AlwaysConfirm: m.AlwaysConfirm, ConfirmCase: m.ConfirmCase, Level: level, Default: level})
	}
	return s
}

func settingsFromDisk(v localsettings.Snapshot) view.Settings {
	s := defaultSettings()
	if v.AlwaysAllowed != nil {
		s.AlwaysAllowed = make([]view.AlwaysAllowed, 0, len(v.AlwaysAllowed))
		for _, g := range v.AlwaysAllowed {
			s.AlwaysAllowed = append(s.AlwaysAllowed, view.AlwaysAllowed(g))
		}
	}
	if proto.ValidCoordinatorSystem(v.CoordinatorSystem) {
		s.CoordinatorSystem = v.CoordinatorSystem
		s.CoordinatorDefault = v.CoordinatorSystem == proto.DefaultCoordinatorSystem
	}
	sub := v.Subagents
	s.Subagents = view.Subagents{
		Off: sub.Enabled.Present && !sub.Enabled.V, Visibility: maps.Clone(sub.Visibility), VisibilityKept: maps.Clone(sub.VisibilityKept),
		KeepEndedTabs: sub.CloseEndedTabs.Present && !sub.CloseEndedTabs.V,
		NoUnattended:  sub.Unattended.Present && !sub.Unattended.V,
		NoQuietRemind: sub.QuietRemind.Present && !sub.QuietRemind.V,
		HideFooter:    maps.Clone(sub.HideFooter), SystemPrompt: sub.SystemPrompt.V,
	}
	if sub.Places != nil {
		s.Subagents.Places = make([]view.SpawnPlace, 0, len(sub.Places))
		for _, p := range sub.Places {
			s.Subagents.Places = append(s.Subagents.Places, view.SpawnPlace{Host: p.Host, Repo: p.Repo, Dir: p.Dir})
		}
	}
	for kind, visible := range s.Subagents.Visibility {
		s.Subagents.Visibility[kind] = slices.Clone(visible)
	}
	for kind, kept := range s.Subagents.VisibilityKept {
		s.Subagents.VisibilityKept[kind] = slices.Clone(kept)
	}
	if sub.MaxRunning.Present && sub.MaxRunning.V >= 1 && sub.MaxRunning.V <= 8 {
		s.Subagents.MaxRunning = sub.MaxRunning.V
	}
	switch sub.AutoClose.V {
	case "5m":
		s.Subagents.AutoClose = 5 * time.Minute
	case "15m":
		s.Subagents.AutoClose = 15 * time.Minute
	case "60m":
		s.Subagents.AutoClose = time.Hour
	}
	for _, p := range v.Presets {
		s.Subagents.Presets = append(s.Subagents.Presets, view.Preset{
			Name: p.Name, Kind: p.Kind, Mode: p.Mode, Command: p.Command, Resume: p.Resume,
			Description: p.Description, Level: p.Level, Base: p.Base, Model: p.Model, Effort: p.Effort,
			Tier: p.Tier, Permission: p.Permission, System: p.System, Args: p.Args, Disabled: p.Disabled, Split: p.Split, Origin: p.Origin,
		})
	}
	for _, b := range []struct {
		saved localsettings.Value[bool]
		dst   *bool
	}{
		{v.General.ConnectLastHost, &s.ConnectLast},
		{v.General.AutoCollapseRight, &s.AutoCollapseRight},
		{v.General.AutoReconnect, &s.AutoReconnect}, {v.Notifications.SessionWaiting, &s.NotifyWaiting},
		{v.Notifications.TurnEnd, &s.NotifyTurnEnd},
		{v.Notifications.PendingRequests, &s.NotifyRequests}, {v.Notifications.Merge, &s.NotifyMerge},
		{v.Notifications.SubagentTurnEnd, &s.NotifySubagents},
		{v.Preview.AutoBrowse, &s.AutoBrowse},
		{v.Preview.AutoChanges, &s.AutoChanges}, {v.Preview.Wrap, &s.PreviewWrap},
		{v.Preview.AutoZoomImage, &s.AutoZoomImage}, {v.Preview.BrowserControl, &s.BrowserControl},
		{v.Preview.BrowseTree, &s.BrowseTree}, {v.Preview.DiffTree, &s.DiffTree},
		{v.Chat.ChangeSummary, &s.ChatChanges}, {v.Chat.ReadImages, &s.ChatImages}, {v.Chat.OpenInChat, &s.ChatOpen},
	} {
		if b.saved.Present {
			*b.dst = b.saved.V
		}
	}
	// The status bar's windows (ADR-0114); the switch they took the place of,
	// off, chose none.
	switch old := v.General.StatusUsage; {
	case v.UsageItems != nil:
		s.StatusUsage = view.StatusUsageOf(v.UsageItems)
	case old.Present && !old.V:
		s.StatusUsage = []string{}
	}
	if where := v.Preview.OpenIn; where.Present && (where.V == view.OpenInRight || where.V == view.OpenInCenter) {
		s.OpenIn = where.V
	}
	if x := v.General.MaxIntervalSeconds; x.Present && x.V >= view.MinMaxRetry && x.V <= view.MaxMaxRetry {
		s.MaxRetry = x.V
	}
	if x := v.General.AutoSplit; x.Present {
		s.AutoSplit = view.AutoSplit(x.V)
	}
	if x := v.General.CloseAction; x.Present {
		if i := slices.Index(settingsCloseActions, x.V); i >= 0 {
			s.CloseAction = i
		}
	}
	if x := v.General.GiveUp; x.Present {
		if i := slices.Index(settingsGiveUps, x.V); i >= 0 {
			s.GiveUp = i
		}
	}
	for i := range s.Permissions {
		p := &s.Permissions[i]
		x := v.Permissions[p.Method]
		if !x.Present {
			continue
		}
		if p.Input {
			if x.V == "disabled" {
				p.Level = 1
			}
		} else if level := slices.Index([]string{"auto", "confirm", "disabled"}, x.V); level >= 0 && !(p.AlwaysConfirm && level == view.LevelAuto) {
			p.Level = level
		}
	}
	if x := v.Ports.AgentTunnelCloseSeconds; x.Present && x.V >= 0 && int64(x.V) <= int64((1<<63-1)/time.Second) {
		s.AgentTunnelCloseAfter = time.Duration(x.V) * time.Second
	}
	shortcuts := map[string]view.KeyCombo{}
	for action, x := range v.Shortcuts {
		if k, ok := view.ParseKeyCombo(x.V); x.Present && ok {
			shortcuts[action] = k
		}
	}
	s.Shortcuts = view.NormalizeShortcuts(shortcuts)
	if cursor := v.Terminal.Cursor; cursor.Present {
		if index := slices.Index(settingsCursors[:], cursor.V); index >= 0 {
			s.Cursor = index
		}
	}
	if v.Terminal.HoverHints.Present {
		s.HoverHints = v.Terminal.HoverHints.V
	}
	if ring := v.Chat.ContextRing; ring.Present {
		if index := slices.Index(settingsChatRings[:], ring.V); index >= 0 {
			s.ChatRing = index
		}
	}
	if bar := v.Chat.Bar; bar.Present {
		s.ChatBar = view.ChatBarOf(bar.Left, bar.Right)
	}
	if x := v.Chat.AgentCards; x.Present {
		if index := slices.Index(settingsAgentCards[:], x.V); index >= 0 {
			s.ChatAgentCards = index
		}
	}
	if x := v.Chat.DelegationCards; x.Present {
		if index := slices.Index(settingsDelegationCards[:], x.V); index >= 0 {
			s.ChatDelegationCards = index
		}
	}
	p := v.Appearance
	s.ColorMode = slices.Index([]string{"", "light", "dark"}, p.ColorMode.V)
	s.Motion = slices.Index([]string{"", "full", "reduced"}, p.Motion.V)
	s.Language = slices.Index([]string{"", "zh-Hans", "en"}, p.Language.V)
	if p.UIFont.Present {
		s.UIFont = p.UIFont.V
	}
	if p.MonoFont.Present {
		s.MonoFont = p.MonoFont.V
	}
	if p.UIFontSize.Present {
		s.UIFontSize = p.UIFontSize.V
	}
	if p.MonoFontSize.Present {
		s.MonoFontSize = p.MonoFontSize.V
	}
	if p.LineHeight.Present {
		s.LineHeight = slices.Index(settingsLineHeights[:], p.LineHeight.V)
	}
	s.Zoom = view.ZoomOf(p.Zoom.V)
	s.TerminalZoom, s.ChatZoom = view.ZoomOf(p.TerminalZoom.V), view.ZoomOf(p.ChatZoom.V)
	s.ChatFont = p.ChatFont.V
	s.SystemAccent, s.Ligatures, s.AllMonoFonts = p.SystemAccent.V, p.Ligatures.V, p.AllMonoFonts.V
	for i := range s.Agents {
		a := &s.Agents[i]
		saved := v.Agents[a.Kind]
		if saved.Command.Present {
			a.Command = saved.Command.V
		}
		if saved.Resume.Present {
			a.Resume = saved.Resume.V
		}
		if saved.Roots != nil {
			a.Roots = strings.Join(saved.Roots, "\n")
		}
	}
	if v.Quick != nil {
		s.Quick = view.NormalizeQuick(v.Quick)
	}
	return s
}

// applyServerLayer puts layer, a server's settings (ADR-0086), in s in place
// of the ones there, the defaults where layer has nothing. A preset being
// edited was the other layer's: the page lets it go.
func applyServerLayer(s *view.Settings, layer localsettings.Server) {
	var v localsettings.Snapshot
	v.SetTopServer(layer)
	from := settingsFromDisk(v)
	s.Agents, s.Quick = from.Agents, from.Quick
	s.CoordinatorSystem, s.CoordinatorDefault = from.CoordinatorSystem, from.CoordinatorDefault
	s.Subagents.Presets = from.Subagents.Presets
	s.Subagents.Visibility, s.Subagents.VisibilityKept = from.Subagents.Visibility, from.Subagents.VisibilityKept
	s.SubagentsPage = view.Settings{}.SubagentsPage
}

// keepServerLayer gives dst src's server layer (ADR-0086), the fields
// applyServerLayer sets, as they are: the editor's page with them, as it
// edits them.
func keepServerLayer(dst *view.Settings, src view.Settings) {
	dst.Agents, dst.Quick = src.Agents, src.Quick
	dst.CoordinatorSystem, dst.CoordinatorDefault = src.CoordinatorSystem, src.CoordinatorDefault
	dst.Subagents.Presets = src.Subagents.Presets
	dst.Subagents.Visibility, dst.Subagents.VisibilityKept = src.Subagents.Visibility, src.Subagents.VisibilityKept
	dst.SubagentsPage = src.SubagentsPage
}

// normalServer is layer as the window saves it: put in the settings page
// and projected back (ADR-0086). Layers read from the file are kept so, for
// a comparison with what the window saves to see no change where there is
// none.
func normalServer(layer localsettings.Server) localsettings.Server {
	s := defaultSettings()
	applyServerLayer(&s, layer)
	return serverLayerOf(s)
}

// serverLayerOf is the server's layer of the settings s holds (ADR-0086).
func serverLayerOf(s view.Settings) localsettings.Server { return settingsProjection(s).TopServer() }

// defaultServerLayer is serverLayerOf the defaults: what a server given
// them saves.
var defaultServerLayer = sync.OnceValue(func() localsettings.Server { return serverLayerOf(defaultSettings()) })

func override[T comparable](value, def T) localsettings.Value[T] {
	if value == def {
		return localsettings.Value[T]{}
	}
	return localsettings.Of(value)
}
func enumOverride(index int, options []string) localsettings.Value[string] {
	if index <= 0 || index >= len(options) {
		return localsettings.Value[string]{}
	}
	return localsettings.Of(options[index])
}
func roots(value string) []string {
	out := []string{}
	for _, line := range strings.Split(value, "\n") {
		if line = strings.TrimSpace(line); line != "" {
			out = append(out, line)
		}
	}
	return out
}

// settingsProjection excludes page state and defaults. Comparing these small
// values each frame needs no JSON, reflection or disk access.
func settingsProjection(s view.Settings) localsettings.Snapshot {
	p := localsettings.Appearance{
		ColorMode:    enumOverride(s.ColorMode, []string{"", "light", "dark"}),
		Motion:       enumOverride(s.Motion, []string{"", "full", "reduced"}),
		Language:     enumOverride(s.Language, []string{"", "zh-Hans", "en"}),
		SystemAccent: override(s.SystemAccent, false), Ligatures: override(s.Ligatures, false), AllMonoFonts: override(s.AllMonoFonts, false),
		UIFontSize: override(s.UIFontSize, theme.DefaultUIFontSize), MonoFontSize: override(s.MonoFontSize, view.DefaultMonoFontSize),
		Zoom: override(view.ZoomOf(s.Zoom), view.DefaultZoom), TerminalZoom: override(view.ZoomOf(s.TerminalZoom), view.DefaultZoom),
		ChatZoom: override(view.ZoomOf(s.ChatZoom), view.DefaultZoom), ChatFont: override(s.ChatFont, ""),
	}
	if s.UIFont != "" {
		p.UIFont = override(s.UIFont, theme.SansFamily)
	}
	if s.MonoFont != "" {
		p.MonoFont = override(s.MonoFont, theme.MonoFamily)
	}
	if s.LineHeight >= 0 && s.LineHeight < len(settingsLineHeights) {
		p.LineHeight = override(settingsLineHeights[s.LineHeight], settingsLineHeights[view.DefaultLineHeight])
	}
	v := localsettings.Snapshot{Appearance: p, Agents: map[string]localsettings.Agent{}}
	if s.AlwaysAllowed != nil {
		v.AlwaysAllowed = make([]localsettings.AlwaysAllowed, 0, len(s.AlwaysAllowed))
		for _, g := range s.AlwaysAllowed {
			v.AlwaysAllowed = append(v.AlwaysAllowed, localsettings.AlwaysAllowed(g))
		}
	}
	if s.CoordinatorSystem != proto.DefaultCoordinatorSystem && proto.ValidCoordinatorSystem(s.CoordinatorSystem) {
		v.CoordinatorSystem = s.CoordinatorSystem
	}
	v.Presets = []localsettings.SpawnPreset{}
	sub := s.Subagents
	if sub.Places != nil {
		v.Subagents.Places = make([]localsettings.SpawnPlace, 0, len(sub.Places))
		for _, p := range sub.Places {
			v.Subagents.Places = append(v.Subagents.Places, localsettings.SpawnPlace{Host: p.Host, Repo: p.Repo, Dir: p.Dir})
		}
	}
	for _, p := range sub.Presets {
		v.Presets = append(v.Presets, localsettings.SpawnPreset{
			Name: p.Name, Kind: p.Kind, Mode: p.Mode, Command: p.Command, Resume: p.Resume,
			Description: p.Description, Level: p.Level, Base: p.Base, Model: p.Model, Effort: p.Effort,
			Tier: p.Tier, Permission: p.Permission, System: p.System, Args: p.Args, Disabled: p.Disabled, Split: p.Split, Origin: p.Origin,
		})
	}
	if sub.Off {
		v.Subagents.Enabled = localsettings.Of(false)
	}
	if sub.KeepEndedTabs {
		v.Subagents.CloseEndedTabs = localsettings.Of(false)
	}
	if sub.NoUnattended {
		v.Subagents.Unattended = localsettings.Of(false)
	}
	if sub.NoQuietRemind {
		v.Subagents.QuietRemind = localsettings.Of(false)
	}
	v.Subagents.SystemPrompt = override(sub.SystemPrompt, "")
	if sub.MaxRunning != 0 && sub.MaxRunning != 8 {
		v.Subagents.MaxRunning = localsettings.Of(sub.MaxRunning)
	}
	switch sub.AutoClose {
	case 5 * time.Minute:
		v.Subagents.AutoClose = localsettings.Of("5m")
	case 15 * time.Minute:
		v.Subagents.AutoClose = localsettings.Of("15m")
	case time.Hour:
		v.Subagents.AutoClose = localsettings.Of("60m")
	}
	if len(sub.Visibility) > 0 {
		v.Subagents.Visibility = maps.Clone(sub.Visibility)
		for kind, visible := range v.Subagents.Visibility {
			v.Subagents.Visibility[kind] = slices.Clone(visible)
		}
	}
	if len(sub.VisibilityKept) > 0 {
		v.Subagents.VisibilityKept = maps.Clone(sub.VisibilityKept)
		for kind, kept := range v.Subagents.VisibilityKept {
			v.Subagents.VisibilityKept[kind] = slices.Clone(kept)
		}
	}
	for kind, hidden := range sub.HideFooter {
		if hidden {
			if v.Subagents.HideFooter == nil {
				v.Subagents.HideFooter = map[string]bool{}
			}
			v.Subagents.HideFooter[kind] = true
		}
	}
	v.Terminal = localsettings.Terminal{HoverHints: override(s.HoverHints, true)}
	v.Preview = localsettings.Preview{AutoBrowse: override(s.AutoBrowse, true), AutoChanges: override(s.AutoChanges, true), Wrap: override(s.PreviewWrap, false), AutoZoomImage: override(s.AutoZoomImage, false), BrowseTree: override(s.BrowseTree, true), DiffTree: override(s.DiffTree, true), BrowserControl: override(s.BrowserControl, false)}
	switch s.OpenIn {
	case view.OpenInRight, view.OpenInCenter:
		v.Preview.OpenIn = localsettings.Of(s.OpenIn)
	}
	if s.Cursor >= 0 && s.Cursor < len(settingsCursors) {
		v.Terminal.Cursor = override(settingsCursors[s.Cursor], settingsCursors[0])
	}
	if s.ChatRing >= 0 && s.ChatRing < len(settingsChatRings) {
		v.Chat.ContextRing = override(settingsChatRings[s.ChatRing], settingsChatRings[view.ChatRingModel])
	}
	if bar := s.ChatBar; !bar.IsDefault() && !bar.Equal(view.DefaultChatBar()) {
		v.Chat.Bar = localsettings.ChatBar{Present: true, Left: slices.Clone(bar.Left), Right: slices.Clone(bar.Right)}
	}
	v.Chat.ChangeSummary, v.Chat.ReadImages = override(s.ChatChanges, true), override(s.ChatImages, true)
	v.Chat.OpenInChat = override(s.ChatOpen, false)
	if s.ChatAgentCards >= 0 && s.ChatAgentCards < len(settingsAgentCards) {
		v.Chat.AgentCards = override(settingsAgentCards[s.ChatAgentCards], settingsAgentCards[view.DefaultAgentCards])
	}
	if s.ChatDelegationCards >= 0 && s.ChatDelegationCards < len(settingsDelegationCards) {
		v.Chat.DelegationCards = override(settingsDelegationCards[s.ChatDelegationCards], settingsDelegationCards[view.DefaultDelegationCards])
	}
	for _, a := range s.Agents {
		info := view.AgentInfoOf(a.Kind)
		saved := localsettings.Agent{Command: override(a.LaunchCommand(), info.Command)}
		// Empty resumes follow the launch command, including custom launch commands.
		resume := strings.TrimSpace(a.Resume)
		if resume != "" {
			saved.Resume = override(resume, (view.Agent{Kind: a.Kind, Command: a.Command}).ResumeCommand())
		}
		r := roots(a.Roots)
		if !slices.Equal(r, roots(info.Roots)) {
			saved.Roots = r
		}
		v.Agents[a.Kind] = saved
	}
	quick := view.NormalizeQuick(s.Quick)
	if !slices.Equal(quick, view.DefaultQuick()) {
		v.Quick = quick
	}
	v.General = localsettings.General{
		ConnectLastHost:   override(s.ConnectLast, true),
		AutoCollapseRight: override(s.AutoCollapseRight, false),
		AutoSplit:         override(string(s.AutoSplit), string(view.AutoSplitOff)),
		AutoReconnect:     override(s.AutoReconnect, true), MaxIntervalSeconds: override(s.MaxRetry, view.DefaultMaxRetry),
	}
	if s.StatusUsage != nil && !slices.Equal(s.StatusUsage, view.DefaultStatusUsage()) {
		v.UsageItems = append([]string{}, s.StatusUsage...)
	}
	if s.CloseAction >= 0 && s.CloseAction < len(settingsCloseActions) {
		v.General.CloseAction = override(settingsCloseActions[s.CloseAction], settingsCloseActions[view.CloseAsk])
	}
	if s.GiveUp >= 0 && s.GiveUp < len(settingsGiveUps) {
		v.General.GiveUp = override(settingsGiveUps[s.GiveUp], settingsGiveUps[view.DefaultGiveUp])
	}
	// The store merges these maps by key, keeping keys it is not given (a
	// newer build's methods and actions): a method or action back at its
	// default is given as absent, which removes it from the file.
	for _, p := range s.Permissions {
		if v.Permissions == nil {
			v.Permissions = map[string]localsettings.Value[string]{}
		}
		v.Permissions[p.Method] = localsettings.Value[string]{}
		if p.Level != p.Default {
			v.Permissions[p.Method] = localsettings.Of(string(permissionLevel(p)))
		}
	}
	v.Notifications = localsettings.Notifications{SessionWaiting: override(s.NotifyWaiting, true), TurnEnd: override(s.NotifyTurnEnd, true),
		PendingRequests: override(s.NotifyRequests, true), Merge: override(s.NotifyMerge, true), SubagentTurnEnd: override(s.NotifySubagents, false)}
	v.Ports = localsettings.Ports{AgentTunnelCloseSeconds: override(int(s.AgentTunnelCloseAfter/time.Second), int(view.DefaultAgentTunnelCloseAfter/time.Second))}
	def := view.DefaultShortcuts()
	v.Shortcuts = map[string]localsettings.Value[string]{}
	for action, k := range view.NormalizeShortcuts(s.Shortcuts) {
		v.Shortcuts[action] = localsettings.Value[string]{}
		if k != def[action] {
			v.Shortcuts[action] = localsettings.Of(k.String())
		}
	}
	return v
}

// saveSettings keeps what the window's settings say: the server's layer
// under its key once its question is decided, the top level's while the
// window has no host, which is while no server has a layer (ADR-0086). The
// other servers' layers stay as saved.
func (s *Shell) saveSettings() {
	saved := s.savedSettings
	v := settingsProjection(s.Model().Settings)
	v.Servers, v.ServersRead = saved.Servers, saved.ServersRead
	if s.layer.key != "" && saved.ServersRead {
		layer := v.TopServer()
		v.SetTopServer(saved.TopServer())
		if s.layer.open && !layer.Equal(defaultServerLayer()) {
			// Changing one of them decides the card's question (§6).
			s.decideServer()
		}
		if !s.layer.open {
			v.Servers = maps.Clone(saved.Servers)
			if v.Servers == nil {
				v.Servers = map[string]localsettings.Server{}
			}
			v.Servers[s.layer.key] = layer
		}
	}
	if v.Equal(saved) && sameOrigins(v.Presets, saved.Presets) && serversSame(v.Servers, saved.Servers) {
		return
	}
	s.savedSettings = v
	if s.o.Settings != nil {
		// Only the servers whose layer changed: the store keeps the others
		// as the file has them.
		send := v
		if v.Servers != nil {
			send.Servers = map[string]localsettings.Server{}
			for k, layer := range v.Servers {
				if old, ok := saved.Servers[k]; !ok || !old.Equal(layer) || !sameOrigins(old.Presets, layer.Presets) {
					send.Servers[k] = layer
				}
			}
		}
		s.o.Settings.Set(send)
	}
}

// sameOrigins says that presets equal in their values are the same presets
// of the file: Equal leaves which one each is aside, and a swap of two
// alike changes only that.
func sameOrigins(a, b []localsettings.SpawnPreset) bool {
	return slices.EqualFunc(a, b, func(x, y localsettings.SpawnPreset) bool { return x.Origin == y.Origin })
}

func serversSame(a, b map[string]localsettings.Server) bool {
	for k, x := range a {
		if !sameOrigins(x.Presets, b[k].Presets) {
			return false
		}
	}
	return true
}

func permissionLevel(p view.Permission) chana.Level {
	if p.Input {
		if p.Level == 1 {
			return chana.Disabled
		}
		return chana.Input
	}
	switch p.Level {
	case view.LevelAuto:
		return chana.Auto
	case view.LevelConfirm:
		return chana.Confirm
	default:
		return chana.Disabled
	}
}

func reconnectSettings(s view.Settings) conn.Settings {
	giveUp := view.DefaultGiveUp
	if s.GiveUp >= 0 && s.GiveUp < len(view.GiveUps) {
		giveUp = s.GiveUp
	}
	return conn.Settings{AutoReconnect: s.AutoReconnect, MaxInterval: time.Duration(s.MaxRetry) * time.Second, GiveUp: view.GiveUps[giveUp]}
}

func (a *App) syncSettings() {
	a.syncLaunchSettings()
	a.syncSpawnSettings()
	a.syncBrowserState()
	settings := reconnectSettings(a.m.Settings)
	if a.manager != nil && settings != a.appliedReconnect {
		a.manager.UpdateSettings(settings)
		a.appliedReconnect = settings
	}
	if !slices.Equal(a.appliedPermissions, a.m.Settings.Permissions) {
		levels := map[string]chana.Level{}
		for _, p := range a.m.Settings.Permissions {
			if p.Level != p.Default {
				levels[p.Method] = permissionLevel(p)
			}
		}
		a.permissions.SetLevels(levels)
		for id, card := range a.permissionCards {
			if a.permissions.Level(card.request.Method, chana.Situation{}) == chana.Disabled {
				a.resolveCard(id, card.connection, card.request.End(chana.EndMethodDisabled), false)
			}
		}
		a.appliedPermissions = slices.Clone(a.m.Settings.Permissions)
	}
	a.syncAlwaysAllowed()
	a.syncPublishedPresets()
	a.syncChildNews()
	a.syncGrants()
	a.syncTunnelSettings()
	a.syncSpawnExpiry()
}

func (a *App) syncAlwaysAllowed() {
	grants := a.m.Settings.AlwaysAllowed
	if slices.Equal(a.appliedAlwaysAllowed, grants) {
		return
	}
	a.appliedAlwaysAllowed = slices.Clone(grants)
	var serverGrants []localsettings.AlwaysAllowed
	for _, g := range grants {
		if g.Host == a.o.Host {
			serverGrants = append(serverGrants, localsettings.AlwaysAllowed(g))
		}
	}
	a.permissions.SetAlwaysAllowed(serverGrants)
}

func (a *App) syncGrants() {
	v := a.permissions.GrantsVersion()
	if a.grantsSynced && a.grantsVersion == v {
		return
	}
	a.grantsSynced, a.grantsVersion = true, v
	a.m.Settings.Grants = nil
	for _, g := range a.permissions.Grants() {
		a.m.Settings.Grants = append(a.m.Settings.Grants, view.Grant{Session: g.Session, Method: g.Method, Key: g.Key})
	}
}
