package view

import (
	"slices"
	"strconv"

	"github.com/egoist/mygo/i18n"
	"github.com/egoist/mygo/ui"
	"github.com/egoist/mygo/ui/markdown"

	"phroura/internal/textsafe"
	"phroura/internal/ui/icons"
	"phroura/internal/ui/locales"
	"phroura/internal/ui/theme"
	"phroura/internal/ui/widget"
)

// The settings groups (§11), in the navigation's order: this computer's,
// then the current server's (ADR-0105); About sits apart at the bottom.
const (
	setGeneral = iota
	setAppearance
	setChat
	setBar
	setFiles
	setNotifications
	setPermissions
	setSubagents
	setShortcuts
	setEnvironment
	setAgents
	setPresets
	setUsage
	setSpend
	setSecrets
	setAbout
)

// localGroups and serverGroups are the navigation's two groups (ADR-0105):
// what this computer keeps for every server, and the current server's.
var (
	localGroups  = []int{setGeneral, setAppearance, setChat, setBar, setFiles, setNotifications, setPermissions, setSubagents, setShortcuts}
	serverGroups = []int{setEnvironment, setAgents, setPresets, setUsage, setSpend, setSecrets}
)

// serverGroup reports whether group i is one of the current server's.
func serverGroup(i int) bool { return slices.Contains(serverGroups, i) }

// AppearanceSettingsOpen lets the controller defer system font enumeration
// until this group is actually opened.
func (m *Model) AppearanceSettingsOpen() bool {
	return m.Page == PageSettings && m.Settings.Group == setAppearance
}

// UsagePageOpen tells the controller to read the usage while the usage
// group shows (§11.7), the status bar's setting off too, and to ask the
// agents that tell theirs only when asked.
func (m *Model) UsagePageOpen() bool {
	return m.Page == PageSettings && m.Settings.Group == setUsage
}

// settingsGroupNames names the settings groups, by their constants.
func settingsGroupNames(tx locales.Messages) []string {
	return []string{
		setGeneral: tx.SettingsGeneral(), setAppearance: tx.SettingsAppearance(), setChat: tx.SettingsChat(), setBar: tx.SettingsBar(),
		setFiles: tx.SettingsFiles(), setNotifications: tx.SettingsNotifications(), setPermissions: tx.SettingsPermissions(),
		setSubagents: tx.SettingsSubagents(), setShortcuts: tx.SettingsShortcuts(), setEnvironment: tx.SettingsEnvironment(),
		setAgents: tx.SettingsAgents(), setPresets: tx.SettingsPresets(), setUsage: tx.SettingsUsage(), setSpend: tx.SettingsSpend(), setSecrets: tx.SettingsSecrets(),
		setAbout: tx.SettingsAbout(),
	}
}

// openGroup shows settings group i, a list at its top: an agent's detail and
// a preset's editor close (ADR-0105). Secrets are listed as their group
// opens: they come and go on the server.
func (m *Model) openGroup(i int) {
	if m.Settings.Group != i {
		m.Settings.recording, m.Settings.recordNote = "", shortcutNote{}
		m.Settings.AgentOpen, m.Settings.SubagentsPage.Edit = "", nil
	}
	m.Settings.Group = i
	if i == setSecrets && m.Host.State == ConnConnected && m.Settings.Secrets.State != SecretsLoading {
		m.Settings.Secrets.State = SecretsLoading
		m.do(Action{Kind: DoSecretsLoad})
	}
}

// settingsPage builds the settings page (§11): its navigation in place of
// the left column, the group shown in the center island. It is a page,
// not a dialog: the terminal keeps running behind it, and Escape goes back.
func settingsPage(c *ui.Context, t *theme.Tokens, m *Model) {
	tx := locales.In(c.Locale())
	l := t.Layout
	// Esc goes back wherever the focus is; and no terminal is built on
	// this page to want it. Recording a shortcut, it stops recording
	// instead: the window's shortcuts take a key before the focused
	// element's HandleInput, so the recording box never sees it.
	if c.Shortcut(0, ui.KeyEscape) {
		if m.Settings.recording != "" {
			m.Settings.recording, m.Settings.recordNote = "", shortcutNote{}
		} else {
			m.Page = PageMain
		}
	}
	width := l.Sidebar.Default
	if m.Panes.Left > 0 {
		width = max(l.Sidebar.Min, min(m.Panes.Left, l.Sidebar.Max))
	}
	ui.Column(c).Width(width).Shrink(0).Padding(theme.Space(1), l.Gap, theme.Space(2), l.Gap).Gap(theme.Space(.5)).Children(func() {
		back := navItem(c, t, tx.SettingsBack(), false, func() {
			icon(c, icons.ChevronLeft, t.Icon.Small, t.Color.TextMuted)
		}, func() { kbd(c, t, "Esc") })
		back.TextColor(t.Color.TextMuted).Margin(0, 0, theme.Space(1), 0)
		if back.Clicked() {
			m.Page = PageMain
		}
		names := settingsGroupNames(tx)
		item := func(i int) {
			b := navItem(c.Key(i), t, names[i], m.Settings.Group == i, nil, nil)
			if i == setBar {
				// The Chat's child (ADR-0105).
				b.Padding(0, theme.Space(2.5), 0, theme.Space(6))
			}
			if b.Clicked() {
				m.openGroup(i)
			}
		}
		// The middle scrolls where the window is short; back and About stay.
		ui.Scroll(c.Key("settings-nav")).Grow(1).Shrink(1).MinHeight(0).Children(func() {
			ui.Column(c).Gap(theme.Space(.5)).Children(func() {
				navHeading(c, t, func() { navHeadingText(c, t, tx.SettingsLocal()) })
				for _, i := range localGroups {
					item(i)
				}
				settingsServerHeading(c.Key("server-heading"), t, m)
				for _, i := range serverGroups {
					item(i)
				}
			})
		})
		if navItem(c.Key(setAbout), t, names[setAbout], m.Settings.Group == setAbout, nil, nil).Clicked() {
			m.openGroup(setAbout)
		}
	})
	ti := t.TerminalIsland
	ti.Elevation.Apply(ui.Column(c.Key("settings")).Grow(1).Shrink(1).MinWidth(0).Margin(0, l.Gap, 0, 0).
		Background(t.Color.Stage).Radius(t.Radius.Lg)).Clip().Children(func() {
		// Keyed by group: each group opens at its top, not at the offset the
		// previous one was scrolled to.
		ui.Scroll(c.Key(settingsScrollKey(&m.Settings))).Fill().Children(func() {
			ui.Column(c).Padding(theme.Space(7), theme.Space(9)).Gap(theme.Space(5.5)).Children(func() {
				switch m.Settings.Group {
				case setGeneral:
					generalSettings(c, t, &m.Settings)
				case setAgents:
					agentSettings(c, t, m)
				case setUsage:
					usageSettings(c, t, m)
				case setSpend:
					spendSettings(c, t, m)
				case setSubagents:
					subagentSettings(c, t, m)
				case setPresets:
					presetSettings(c, t, m)
				case setEnvironment:
					environmentSettings(c, t, m)
				case setBar:
					barSettings(c, t, m)
				case setChat:
					chatSettings(c, t, m)
				case setPermissions:
					permissionSettings(c, t, m)
				case setNotifications:
					notificationSettings(c, t, m)
				case setFiles:
					filesSettings(c, t, &m.Settings)
				case setSecrets:
					secretsSettings(c, t, m)
				case setShortcuts:
					shortcutSettings(c, t, &m.Settings)
				case setAbout:
					aboutSettings(c, t, m)
				default:
					appearance(c, t, m)
				}
			})
		})
	})
}

// navItem is one item of the settings navigation; lead and trail add what
// goes before and after its name.
func navItem(c *ui.Context, t *theme.Tokens, name string, on bool, lead, trail func()) ui.Element {
	b := ui.ButtonBase(c).Height(t.Height.Field).Shrink(0).Radius(t.Radius.Md).Padding(0, theme.Space(2.5)).
		Gap(theme.Space(2.5)).AlignItems(ui.Center).Label(name).TextColor(t.Color.TextSecondary)
	weight := t.Type.Body.Weight
	switch {
	case on:
		b.Background(t.Color.StateActive).TextColor(t.Color.Text)
		weight = theme.Medium
	case b.Hovered():
		b.Background(t.Color.StateHover)
	}
	return b.Children(func() {
		if lead != nil {
			lead()
		}
		ui.Text(c, name).SingleLine().FontSize(t.Type.Body.Size).FontWeight(weight).Grow(1)
		if trail != nil {
			trail()
		}
	})
}

// navHeading heads a group of the navigation (ADR-0105), in the inset of
// the items' names.
func navHeading(c *ui.Context, t *theme.Tokens, fn func()) {
	ui.Row(c).MinHeight(t.Height.Compact).Shrink(0).Padding(0, theme.Space(2.5)).Margin(theme.Space(3), 0, 0, 0).
		Gap(theme.Space(2)).AlignItems(ui.Center).Children(fn)
}

// navHeadingText is a navigation heading's words.
func navHeadingText(c *ui.Context, t *theme.Tokens, s string) ui.Element {
	return text(c, s, t.Type.Caption, t.Color.TextMuted).FontWeight(theme.Semibold).LetterSpacing(.2).Shrink(1).MinWidth(0)
}

// settingsScrollKey keys the page's scroll: each group, an agent's detail and a
// preset's editor open at their top, not where the last was scrolled to.
func settingsScrollKey(s *Settings) string {
	k := strconv.Itoa(s.Group)
	switch {
	case s.Group == setAgents && s.AgentOpen != "":
		k += "/" + s.AgentOpen
	case s.Group == setPresets && s.SubagentsPage.Edit != nil:
		k += "/edit"
	}
	return k
}

// field is one setting: its heading, its control and a note under it.
// reset, when not nil, puts back its defaults (§11.1): its button shows
// only while a value differs from them.
func field(c *ui.Context, t *theme.Tokens, heading, note string, reset func(), control func()) {
	tx := locales.In(c.Locale())
	ui.Column(c).Gap(theme.Space(2)).Children(func() {
		ui.Row(c).MinHeight(t.Height.Compact).Gap(theme.Space(2)).AlignItems(ui.Center).Children(func() {
			text(c, heading, t.Type.Caption, t.Color.TextMuted).FontWeight(theme.Semibold).LetterSpacing(.2).
				Shrink(1).MinWidth(0)
			grow(c)
			if reset != nil && widget.Button(c, widget.Ghost, tx.SettingsReset(), widget.Compact()).Shrink(0).Clicked() {
				reset()
			}
		})
		control()
		if note != "" {
			para(c, note, t.Type.Small, t.Color.TextMuted)
		}
	})
}

// appearance is the "Appearance and fonts" group (§11.1).
func appearance(c *ui.Context, t *theme.Tokens, m *Model) {
	s := &m.Settings
	tx := locales.In(c.Locale())
	groupTitle(c, t, tx.SettingsAppearance())
	ui.Row(c).Gap(theme.Space(10)).AlignItems(ui.Start).Children(func() {
		ui.Column(c).Grow(1).Shrink(1).MinWidth(0).Gap(theme.Space(6)).Children(func() {
			modeNotes := []string{tx.SettingsModeSystemNote(), tx.SettingsModeLightNote(), tx.SettingsModeDarkNote()}
			field(c, t, tx.SettingsColorMode(), modeNotes[s.ColorMode], nil, func() {
				ui.Row(c).Gap(theme.Space(2)).Wrap().Children(func() {
					for i, name := range []string{tx.SettingsModeSystem(), tx.SettingsModeLight(), tx.SettingsModeDark()} {
						if modeThumb(c.Key(i), t, i, name, s.ColorMode == i).Clicked() {
							s.ColorMode = i
						}
					}
				})
			})
			field(c, t, tx.SettingsAccent(), "", nil, func() {
				ui.Row(c).Gap(theme.Space(3)).AlignItems(ui.Center).Children(func() {
					ui.Box(c).Size(28, 28).Shrink(0).Radius(14).Border(1, t.Color.Border).Center().Children(func() {
						dot(c, 20, t.Color.Accent)
					})
					ui.Column(c).Grow(1).Shrink(1).MinWidth(0).Children(func() {
						text(c, tx.SettingsAccentKiln(), t.Type.BodyStrong, t.Color.Text)
						para(c, tx.SettingsAccentNote(), t.Type.Small, t.Color.TextMuted)
					})
				})
				widget.Switch(c, &s.SystemAccent, tx.SettingsSystemAccent())
			})
			field(c, t, tx.SettingsMotion(), tx.SettingsMotionNote(), nil, func() {
				widget.Segmented(c, &s.Motion, []string{tx.SettingsMotionSystem(), tx.SettingsMotionFull(), tx.SettingsMotionReduced()}).
					AlignSelf(ui.Start)
			})
			field(c, t, tx.SettingsLanguage(), tx.SettingsLanguageWebNote(), nil, func() {
				widget.Segmented(c, &s.Language, []string{tx.SettingsLanguageSystem(), i18n.Autonym("zh-Hans"), i18n.Autonym("en")}).
					AlignSelf(ui.Start)
			})
			zoomSettings(c, t, s)
		})
		ui.Column(c).Grow(1.12).Shrink(1).MinWidth(0).Gap(theme.Space(6)).Children(func() {
			var resetUI, resetMono func()
			if !s.uiDefault() {
				resetUI = s.resetUI
			}
			if !s.monoDefault() {
				resetMono = s.resetMono
			}
			field(c, t, tx.SettingsUIFont(), tx.SettingsUIFontNote(), resetUI, func() {
				ui.Row(c).Gap(theme.Space(2)).AlignItems(ui.Center).Children(func() {
					widget.FontPicker(c, &s.UIFont, s.UIFonts).Grow(1).Shrink(1).MinWidth(0).Label(tx.SettingsUIFont())
					stepper(c, t, &s.UIFontSize, theme.MinUIFontSize, theme.MaxUIFontSize, tx.SettingsUIFontSize())
				})
				uiSample(c, t, s)
			})
			field(c, t, tx.SettingsMonoFont(), tx.SettingsMonoFontNote(), resetMono, func() {
				ui.Row(c).Gap(theme.Space(2)).AlignItems(ui.Center).Children(func() {
					widget.FontPicker(c, &s.MonoFont, s.monoChoices(), widget.InstalledFonts(s.UIFonts)).Grow(1).Shrink(1).MinWidth(0).Label(tx.SettingsMonoFont())
					stepper(c, t, &s.MonoFontSize, MinMonoFontSize, MaxMonoFontSize, tx.SettingsMonoFontSize())
				})
				ui.Row(c).GapX(theme.Space(5)).GapY(theme.Space(2)).AlignItems(ui.Center).Wrap().Children(func() {
					ui.Row(c).Gap(theme.Space(2)).AlignItems(ui.Center).Children(func() {
						text(c, tx.SettingsLineHeight(), t.Type.Small, t.Color.TextSecondary)
						widget.Select(c, &s.LineHeight, []widget.Option[int]{
							{Value: 0, Label: "1.0"}, {Value: 1, Label: "1.2"}, {Value: 2, Label: "1.4"},
						}).Width(88).Label(tx.SettingsLineHeight())
					})
					widget.Switch(c, &s.Ligatures, tx.SettingsLigatures())
					widget.Switch(c, &s.AllMonoFonts, tx.SettingsAllFonts())
				})
				monoSample(c, t, s)
			})
			// The cursor's shape, beside the terminal's font (ADR-0105).
			field(c, t, tx.SettingsCursor(), tx.SettingsCursorNote(), nil, func() {
				widget.Segmented(c, &s.Cursor, []string{tx.SettingsCursorBlock(), tx.SettingsCursorBar(), tx.SettingsCursorUnderline()}).
					AlignSelf(ui.Start).Label(tx.SettingsCursor())
			})
			var resetChat func()
			if s.ChatFont != "" {
				resetChat = func() { s.ChatFont = "" }
			}
			field(c, t, tx.SettingsChatFont(), tx.SettingsChatFontNote(), resetChat, func() {
				widget.FontPicker(c, &s.ChatFont, s.chatChoices(tx), widget.InstalledFonts(s.UIFonts)).Label(tx.SettingsChatFont())
				chatSample(c, t, m)
			})
		})
	})
}

// zoomSettings is the Appearance group's zoom (§11.1): the interface's, the
// terminal's and the Chat's, each on its own (ADR-0029).
func zoomSettings(c *ui.Context, t *theme.Tokens, s *Settings) {
	tx := locales.In(c.Locale())
	areas := []struct {
		zoom        *int
		label, name string
	}{
		{&s.Zoom, tx.SettingsZoomUI(), tx.SettingsUIZoom()},
		{&s.TerminalZoom, tx.SettingsZoomTerminal(), tx.SettingsTerminalZoom()},
		{&s.ChatZoom, tx.SettingsZoomChat(), tx.SettingsChatZoom()},
	}
	var reset func()
	for _, a := range areas {
		*a.zoom = ZoomOf(*a.zoom)
		if *a.zoom != DefaultZoom {
			reset = func() { s.Zoom, s.TerminalZoom, s.ChatZoom = DefaultZoom, DefaultZoom, DefaultZoom }
		}
	}
	field(c, t, tx.SettingsZoom(), tx.SettingsZoomNote(), reset, func() {
		zooms := make([]widget.Option[int], len(ZoomSteps))
		for i, z := range ZoomSteps {
			zooms[i] = widget.Option[int]{Value: z, Label: strconv.Itoa(z) + "%"}
		}
		ui.Row(c).GapX(theme.Space(5)).GapY(theme.Space(2)).AlignItems(ui.Center).Wrap().Children(func() {
			for i, a := range areas {
				ui.Row(c.Key(i)).Gap(theme.Space(2)).AlignItems(ui.Center).Children(func() {
					text(c, a.label, t.Type.Small, t.Color.TextSecondary)
					widget.Select(c, a.zoom, zooms).Width(theme.Space(24)).Label(a.name)
				})
			}
		})
	})
}

// chatChoices are the fonts the Chat's font picker offers: the interface's first,
// which it follows, then every font; nil while they load.
func (s *Settings) chatChoices(tx locales.Messages) []widget.FontChoice {
	if s.UIFonts == nil {
		return nil
	}
	return append([]widget.FontChoice{{Family: "", Label: tx.FontSameAsUI()}}, s.UIFonts...)
}

// chatSample shows the Chat's font (§11.1): a reply mixing words, inline code and
// emphasis, drawn with the Chat's tokens, as large as the Chat shows it.
func chatSample(c *ui.Context, t *theme.Tokens, m *Model) {
	tx := locales.In(c.Locale())
	ct := m.chatTokens(t)
	box := ui.Themed(c, &ct.UI).Radius(t.Radius.Lg).Background(ct.TerminalIsland.Background).Border(1, t.Color.Hairline).
		Padding(theme.Space(3), theme.Space(3.5))
	md := ui.Local(box, "md", func() *markdown.Options { return &markdown.Options{} })
	(*md).Theme = ct.Chat.Markdown
	box.Children(func() { markdown.View(c, tx.SettingsChatSample(), *md) })
}

// agentSettings is the "Agents" group (§11.4, ADR-0105): the project row's
// shortcuts and a row for each agent; or, one opened, its detail.
func agentSettings(c *ui.Context, t *theme.Tokens, m *Model) {
	tx := locales.In(c.Locale())
	s := &m.Settings
	if i := slices.IndexFunc(s.Agents, func(a Agent) bool { return a.Kind == s.AgentOpen }); i >= 0 {
		agentDetail(c.Key("agent/"+s.AgentOpen), t, m, &s.Agents[i])
		return
	}
	s.AgentOpen = ""
	serverTitle(c, t, m, tx.SettingsAgents(), func() { serverCopyButton(c, m) })
	ui.Column(c).Gap(theme.Space(7)).Children(func() {
		quickPalette(c, t, m)
		if len(s.Agents) == 0 {
			return
		}
		ui.Column(c).MaxWidth(880).Gap(theme.Space(3)).Children(func() {
			ui.Column(c).Gap(theme.Space(1)).Children(func() {
				sectionTitle(c, t, tx.SettingsAgentList(), "", nil)
				para(c, tx.SettingsAgentListNote(), t.Type.Small, t.Color.TextMuted)
			})
			settingsList(c, t, func() {
				for i := range s.Agents {
					agentRow(c.Key(s.Agents[i].Kind), t, m, &s.Agents[i], i == 0)
				}
			})
		})
	})
}

// agentRow is an agent in the Agents group's list (ADR-0105): its mark and
// name over its launch command, how far Phroura is set up for it on this
// server; the whole row opens its detail.
func agentRow(c *ui.Context, t *theme.Tokens, m *Model, a *Agent, first bool) {
	tx := locales.In(c.Locale())
	if !first {
		ui.Box(c).Height(1).Shrink(0).Background(t.Color.Hairline)
	}
	command := a.Command
	if command == "" {
		command = Agent{Kind: a.Kind}.LaunchCommand()
	}
	state, summary := agentSummary(tx, m, a.Kind)
	b := ui.ButtonBase(c).Padding(theme.Space(3), theme.Space(4)).Gap(theme.Space(3.5)).AlignItems(ui.Center).
		Label(tx.SettingsAgentOpenFor(a.Name))
	if b.Hovered() {
		b.Background(t.Color.StateHover)
	}
	if b.Clicked() {
		m.Settings.AgentOpen = a.Kind
	}
	b.Children(func() {
		ui.Box(c).Size(t.Height.Field, t.Height.Field).Shrink(0).Radius(t.Radius.Md).Background(t.Color.Raised).
			Border(1, t.Color.Hairline).Center().Children(func() {
			icon(c, a.Icon, t.Icon.Medium, t.Color.Text)
		})
		ui.Column(c).Grow(1).Shrink(1).MinWidth(0).Gap(theme.Space(.5)).Children(func() {
			text(c, a.Name, t.Type.BodyStrong, t.Color.Text)
			if command != "" {
				mono(c, t, textsafe.Line(command, 96), t.Type.Caption, t.Color.TextMuted).Shrink(1).MinWidth(0)
			}
		})
		if summary != "" {
			ui.Row(c).Shrink(0).Gap(theme.Space(2)).AlignItems(ui.Center).Children(func() {
				setupMark(c, t, state)
				text(c, summary, t.Type.Small, t.Color.TextSecondary)
			})
		}
		icon(c, icons.ChevronRight, t.Icon.Small, t.Color.TextMuted)
	})
}

// agentSummary is how far Phroura is set up for kind on this server, as its
// row says it: the worst of its configuration directories, and how many of
// its optional parts are off. "" before a check, or for an agent setup does
// not know.
func agentSummary(tx locales.Messages, m *Model, kind string) (SetupState, string) {
	s := &m.Setup
	if s.Path.State == SetupUnavailable && s.Agent.State == SetupUnavailable {
		return SetupUnknown, ""
	}
	g := agentSetupOf(s.Agent, kind)
	if len(g.Dirs) == 0 {
		return SetupUnknown, ""
	}
	label := agentStateLabel(tx, g.State, g.Updates)
	off := 0
	for _, item := range []SetupAgent{s.Statusline, s.Plugin, s.OTel} {
		o := agentSetupOf(item, kind)
		if len(o.files) > 0 && o.State == SetupPending && !o.Updates {
			off++
		}
	}
	if off > 0 && label != "" {
		label = tx.SettingsAgentOptionalOff(label, off)
	}
	return g.State, label
}

// agentDetail is one agent's page under the Agents group (ADR-0105): Phroura
// set up for it on this server, its four blocks alike, then what Phroura runs
// and reads for it there (ADR-0006).
func agentDetail(c *ui.Context, t *theme.Tokens, m *Model, a *Agent) {
	tx := locales.In(c.Locale())
	crumbTitle(c, t, tx.SettingsAgents(), func() { m.Settings.AgentOpen = "" }, func() {
		icon(c, a.Icon, t.Icon.Large, t.Color.Text)
	}, a.Name, currentServerName(tx, m), nil)
	ui.Column(c).MaxWidth(880).Gap(theme.Space(7)).Children(func() {
		ui.Column(c).Gap(theme.Space(3)).Children(func() {
			sectionTitle(c, t, tx.SettingsAgentIntegration(), "", nil)
			agentEnable(c.Key(a.Kind+"/enable"), t, m, a)
			agentStatusline(c.Key(a.Kind+"/statusline"), t, m, a)
			agentPlugin(c.Key(a.Kind+"/plugin"), t, m, a)
			agentOTel(c.Key(a.Kind+"/otel"), t, m, a)
		})
		agentLaunch(c.Key(a.Kind), t, m, a)
	})
}

// crumbTitle is a detail page's title (ADR-0105): its list's name, a button
// going back to it, then lead and title, server after it in small print, and
// right at the row's end.
func crumbTitle(c *ui.Context, t *theme.Tokens, parent string, back func(), lead func(), title, server string, right func()) {
	tx := locales.In(c.Locale())
	ui.Row(c).MaxWidth(880).MinHeight(t.Height.Field).Gap(theme.Space(2)).AlignItems(ui.Center).Children(func() {
		b := ui.ButtonBase(c).Shrink(0).Height(t.Height.Field).Margin(0, 0, 0, -theme.Space(2)).Padding(0, theme.Space(2)).
			Radius(t.Radius.Md).AlignItems(ui.Center).Label(tx.SettingsBackTo(parent)).Tooltip(tx.SettingsBackTo(parent))
		col := t.Color.TextMuted
		switch {
		case b.Pressed():
			b.Background(t.Color.StateActive)
			col = t.Color.TextSecondary
		case b.Hovered():
			b.Background(t.Color.StateHover)
			col = t.Color.TextSecondary
		}
		b.Children(func() { text(c, parent, t.Type.Display, col) })
		if b.Clicked() {
			back()
		}
		icon(c, icons.ChevronRight, t.Icon.Medium, t.Color.TextMuted)
		ui.Row(c).Grow(1).Shrink(1).MinWidth(0).Gap(theme.Space(3)).AlignItems(ui.Baseline).Children(func() {
			ui.Row(c).Shrink(0).Gap(theme.Space(2.5)).AlignItems(ui.Center).Children(func() {
				if lead != nil {
					lead()
				}
				text(c, title, t.Type.Display, t.Color.Text)
			})
			if server != "" {
				text(c, server, t.Type.Small, t.Color.TextMuted).Shrink(1).MinWidth(0)
			}
		})
		if right != nil {
			right()
		}
	})
}

// agentLaunch is an agent's launch and resume settings, kept on this
// computer for each server (ADR-0086): its commands beside its
// conversations' folders.
func agentLaunch(c *ui.Context, t *theme.Tokens, m *Model, a *Agent) {
	tx := locales.In(c.Locale())
	// The fields left empty show what is used in their place.
	launch := Agent{Kind: a.Kind}.LaunchCommand()
	resume := Agent{Kind: a.Kind, Command: a.Command}.ResumeCommand()
	ui.Column(c).Gap(theme.Space(4)).Children(func() {
		ui.Column(c).Gap(theme.Space(1)).Children(func() {
			sectionTitle(c, t, tx.SettingsAgentLaunch(), "", nil)
			para(c, tx.SettingsAgentsNote(), t.Type.Small, t.Color.TextMuted)
			ui.Row(c).Gap(theme.Space(1)).AlignItems(ui.Center).Wrap().Children(func() {
				text(c, tx.SettingsAgentsBaseNote(), t.Type.Small, t.Color.TextMuted).Shrink(1).MinWidth(0)
				if widget.Button(c, widget.Ghost, tx.SettingsPresets(), widget.Compact()).Shrink(0).Clicked() {
					m.openGroup(setPresets)
				}
			})
		})
		ui.Row(c).Gap(theme.Space(10)).AlignItems(ui.Start).Children(func() {
			ui.Column(c).Grow(1).Shrink(1).MinWidth(0).Gap(theme.Space(5)).Children(func() {
				field(c, t, tx.SettingsAgentCommand(), tx.SettingsAgentCommandNote(), nil, func() {
					commandField(c, t, &a.Command, tx.SettingsAgentCommand(), launch)
				})
				field(c, t, tx.SettingsAgentResume(), tx.SettingsAgentResumeNote("{id}"), nil, func() {
					commandField(c, t, &a.Resume, tx.SettingsAgentResume(), resume)
				})
			})
			ui.Column(c).Grow(1).Shrink(1).MinWidth(0).Children(func() {
				field(c, t, tx.SettingsAgentRoots(), tx.SettingsAgentRootsNote(), nil, func() {
					ui.Column(c).MinHeight(3*t.Height.Field).Radius(t.Radius.Md).Background(t.Color.Raised).
						Border(1, t.Color.Border).Padding(theme.Space(2), theme.Space(2.5)).Children(func() {
						ui.TextAreaBase(c, &a.Roots).Grow(1).Font(t.Font.Mono).FontSize(t.Type.Small.Size).
							Label(tx.SettingsAgentRoots())
					})
				})
			})
		})
	})
}

// commandField is a one-line field for a command on the server, in the
// monospace font, showing placeholder while empty.
func commandField(c *ui.Context, t *theme.Tokens, v *string, label, placeholder string) {
	ui.Row(c).Height(t.Height.Field).Radius(t.Radius.Md).Background(t.Color.Raised).Border(1, t.Color.Border).
		Padding(0, theme.Space(2.5)).AlignItems(ui.Center).Children(func() {
		in := ui.TextInputBase(c, v).Grow(1).Shrink(1).MinWidth(0).Font(t.Font.Mono).
			FontSize(t.Type.Small.Size).Label(label)
		if placeholder != "" {
			in.Placeholder(placeholder)
		}
	})
}

// modeThumb is a color mode's choice: a small drawing of the window in
// that mode, both halves for the system's, and its name.
func modeThumb(c *ui.Context, t *theme.Tokens, mode int, name string, on bool) ui.Element {
	// All three as wide as their drawing, whatever their names' length.
	pad := theme.Space(1.5)
	b := ui.ButtonBase(c).Width(thumbWidth + 2*pad + 4).Shrink(0).Padding(pad).Gap(theme.Space(2)).Radius(t.Radius.Lg).
		AlignItems(ui.Center).Column().Label(name)
	switch {
	case on:
		b.Border(2, t.Color.Text)
	case b.Hovered():
		b.Background(t.Color.StateHover).Border(2, ui.Transparent)
	default:
		b.Border(2, ui.Transparent)
	}
	light := theme.Resolve(false, ui.Preferences{TextScale: 1}, theme.Settings{})
	dark := theme.Resolve(true, ui.Preferences{TextScale: 1}, theme.Settings{})
	return b.Children(func() {
		ui.Row(c).Size(thumbWidth, 84).Shrink(0).Radius(t.Radius.Md).Clip().Children(func() {
			switch mode {
			case 1:
				miniWindow(c, light, 0)
			case 2:
				miniWindow(c, dark, 0)
			default:
				// The light window's left half beside the dark one's right half.
				ui.Box(c).Width(68).Shrink(0).ClipX().Children(func() { miniWindow(c, light, 0) })
				ui.Box(c).Width(68).Shrink(0).ClipX().Children(func() { miniWindow(c, dark, 68) })
			}
		})
		text(c, name, t.Type.Label, t.Color.Text).FontWeight(t.Type.Body.Weight).MaxWidth(thumbWidth)
	})
}

// thumbWidth is the width of a color mode's drawing.
const thumbWidth = 136

// miniWindow draws the window in tk's colors, shifted left by offset: the
// left column with a waiting row, the terminal island and the right island.
func miniWindow(c *ui.Context, tk *theme.Tokens, offset float32) {
	col := tk.Color
	ui.Row(c).Width(136).Height(84).Shrink(0).Margin(0, 0, 0, -offset).Background(col.Base).Padding(10, 6, 6, 6).Gap(4).Children(func() {
		ui.Column(c).Width(26).Shrink(0).Gap(4).Padding(2, 0, 0, 0).Children(func() {
			ui.Box(c).Height(5).Radius(2).Background(col.Border)
			ui.Box(c).Height(5).WidthPercent(70).Radius(2).Background(col.AccentDot)
			ui.Box(c).Height(5).Radius(2).Background(col.Border)
		})
		ui.Box(c).Grow(1).Radius(5).Background(col.Stage).Border(1, col.Hairline)
		ui.Box(c).Width(34).Shrink(0).Radius(5).Background(col.Raised).Border(1, col.Hairline)
	})
}

// stepper is a number setting between lo and hi with − and + buttons.
func stepper(c *ui.Context, t *theme.Tokens, v *int, lo, hi int, label string) {
	tx := locales.In(c.Locale())
	ui.Row(c).Height(t.Height.Field).Shrink(0).Radius(t.Radius.Md).Border(1, t.Color.Border).
		Padding(0, theme.Space(.5)).AlignItems(ui.Center).Label(label).Children(func() {
		if widget.IconButton(c, icons.ChevronDown, tx.SettingsSmaller(), widget.Compact(), widget.Disabled(*v <= lo)).Clicked() {
			*v = max(lo, *v-1)
		}
		mono(c, t, strconv.Itoa(*v), t.Type.Label, t.Color.Text).Width(theme.Space(7)).TextAlign(ui.Center)
		if widget.IconButton(c, icons.ChevronUp, tx.SettingsLarger(), widget.Compact(), widget.Disabled(*v >= hi)).Clicked() {
			*v = min(hi, *v+1)
		}
	})
}

// sample is the box a font's sample sits in.
func sample(c *ui.Context, t *theme.Tokens, fn func()) {
	ui.Column(c).Radius(t.Radius.Lg).Background(t.Color.Raised).Border(1, t.Color.Hairline).
		Padding(theme.Space(3), theme.Space(3.5)).Gap(theme.Space(1)).Children(fn)
}

// uiSample shows the interface font in the font and size chosen (§11.1):
// a line mixing Chinese, English, numbers and emoji, a session's row and a
// button, in a theme of their own.
func uiSample(c *ui.Context, t *theme.Tokens, s *Settings) {
	tx := locales.In(c.Locale())
	pt := theme.Resolve(t.Dark, c.Preferences(), theme.Settings{
		UIFont: s.UIFont, UIFontSize: float32(s.UIFontSize), SystemAccent: s.SystemAccent,
	})
	ui.Themed(c, &pt.UI).Radius(pt.Radius.Lg).Background(pt.Color.Raised).Border(1, pt.Color.Hairline).
		Padding(theme.Space(3), theme.Space(3.5)).Gap(theme.Space(2.5)).Children(func() {
		para(c, tx.SettingsUISample(), pt.Type.Body, pt.Color.Text).FontFeatures(pt.Type.Tabular...)
		ui.Row(c).Gap(theme.Space(3)).AlignItems(ui.Center).Children(func() {
			ui.Column(c).Grow(1).Shrink(1).MinWidth(0).MaxWidth(280).Children(func() {
				widget.SessionRow(c.Key("sample-row"), widget.Session{
					Name: "ph-atlas-1", Title: tx.SettingsUISampleRow(), Icon: agentInfos[0].Icon,
					State: widget.SessionIdle, Updated: true,
				}, false, nil)
			})
			widget.Button(c, widget.Secondary, tx.SettingsUISampleButton()).Shrink(0)
		})
	})
}

// A span of the terminal font's sample, in one of the terminal's colors.
type sampleSpan struct {
	text  string
	color int
}

const (
	termFg = iota
	termBlue
	termMagenta
	termGreen
	termDim
	termYellow
)

// monoLines is the terminal font's sample: what a terminal shows, which no
// translation touches; the glyphs that tell monospace fonts apart, and
// Chinese in the cells.
var monoLines = [][]sampleSpan{
	{{"~/code/atlas-web ", termBlue}, {"feat/search ", termMagenta}, {"❯ ", termGreen}, {"go test ./... => ok", termFg}},
	{{"il1| O0o {}[] != >= -> ", termFg}, {"// ligatures", termDim}},
	{{"中文对齐 ab │ 宽度检查 ", termFg}, {"waiting…", termYellow}},
}

// monoSample shows the terminal font: monoLines in the terminal's colors,
// font, size and line height, with or without ligatures.
func monoSample(c *ui.Context, t *theme.Tokens, s *Settings) {
	tc := t.Terminal.Colors
	colors := []ui.Color{termFg: tc.Foreground, termBlue: tc.Blue, termMagenta: tc.Magenta,
		termGreen: tc.Green, termDim: tc.BrightBlack, termYellow: tc.Yellow}
	font := s.MonoFont
	if font == "" {
		font = t.Font.Mono
	}
	sz := float32(s.MonoFontSize)
	lh := []float32{1.0, 1.2, 1.4}[max(0, min(s.LineHeight, 2))]
	sample(c, t, func() {
		for _, line := range monoLines {
			spans := make([]ui.Span, len(line))
			for i, sp := range line {
				spans[i] = ui.Span{Text: sp.text, Font: font, Size: sz, Color: colors[sp.color]}
			}
			rt := ui.RichText(c, spans...).SingleLine().LineHeight(lh)
			if !s.Ligatures {
				rt.FontFeatures(noLigatures...)
			}
		}
	})
}

// The terminal's font sizes (§11.1).
const (
	MinMonoFontSize     = 10
	MaxMonoFontSize     = 20
	DefaultMonoFontSize = 13
	DefaultLineHeight   = 1 // 1.2
)

// uiDefault reports whether the interface font is the default: the
// embedded one at its default size.
func (s *Settings) uiDefault() bool {
	return (s.UIFont == "" || s.UIFont == theme.SansFamily) && s.UIFontSize == theme.DefaultUIFontSize
}

func (s *Settings) resetUI() {
	s.UIFont, s.UIFontSize = theme.SansFamily, theme.DefaultUIFontSize
}

// monoDefault reports whether the terminal's font settings are the
// defaults.
func (s *Settings) monoDefault() bool {
	return (s.MonoFont == "" || s.MonoFont == theme.MonoFamily) && s.MonoFontSize == DefaultMonoFontSize &&
		s.LineHeight == DefaultLineHeight && !s.Ligatures
}

func (s *Settings) resetMono() {
	s.MonoFont, s.MonoFontSize, s.LineHeight, s.Ligatures = theme.MonoFamily, DefaultMonoFontSize, DefaultLineHeight, false
}

// monoChoices is what the terminal's font picker offers: the monospace
// fonts, then, with "Show all fonts", the others after them (§11.1).
func (s *Settings) monoChoices() []widget.FontChoice {
	if !s.AllMonoFonts {
		return s.MonoFonts
	}
	out := append([]widget.FontChoice(nil), s.MonoFonts...)
	seen := map[string]bool{}
	for _, f := range s.MonoFonts {
		seen[f.Family] = true
	}
	for _, f := range s.UIFonts {
		if !seen[f.Family] {
			out = append(out, f)
		}
	}
	return out
}

// environmentSettings is the server's "Environment" (§11.3, ADR-0105): its PATH
// and tmux from its last check, then its helper with the button deploying it
// again (protocol §3).
func environmentSettings(c *ui.Context, t *theme.Tokens, m *Model) {
	tx := locales.In(c.Locale())
	serverTitle(c, t, m, tx.SettingsEnvironment(), nil)
	// As wide as the agents' blocks: a change box's lines want the room.
	ui.Column(c).MaxWidth(880).Gap(theme.Space(7)).Children(func() {
		terminalServer(c, t, m)
		ui.Column(c).Gap(theme.Space(3)).Children(func() {
			sectionTitle(c, t, tx.AboutHelper(), "", nil)
			helperBlock(c, t, m)
		})
	})
}
