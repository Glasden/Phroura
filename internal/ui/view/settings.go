package view

import (
	"strconv"

	"github.com/egoist/mygo/i18n"
	"github.com/egoist/mygo/ui"
	"github.com/egoist/mygo/ui/markdown"

	"phroura/internal/ui/icons"
	"phroura/internal/ui/locales"
	"phroura/internal/ui/theme"
	"phroura/internal/ui/widget"
)

// The settings groups (§11), in the navigation's order; About sits apart
// at the bottom.
const (
	setGeneral = iota
	setAppearance
	setTerminal
	setChat
	setBar
	setAgents
	setUsage
	setSubagents
	setPermissions
	setNotifications
	setTunnels
	setSecrets
	setShortcuts
	setAbout
)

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
		setGeneral: tx.SettingsGeneral(), setAppearance: tx.SettingsAppearance(), setTerminal: tx.SettingsTerminal(), setChat: tx.SettingsChat(), setBar: tx.SettingsBar(),
		setAgents: tx.SettingsAgents(), setUsage: tx.SettingsUsage(), setSubagents: tx.SettingsSubagents(), setPermissions: tx.SettingsPermissions(), setNotifications: tx.SettingsNotifications(),
		setTunnels: tx.SettingsTunnels(), setSecrets: tx.SettingsSecrets(), setShortcuts: tx.SettingsShortcuts(), setAbout: tx.SettingsAbout(),
	}
}

// openGroup shows settings group i. Secrets are listed as their group
// opens: they come and go on the server.
func (m *Model) openGroup(i int) {
	if m.Settings.Group != i {
		m.Settings.recording, m.Settings.recordNote = "", shortcutNote{}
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
		back.TextColor(t.Color.TextMuted).Margin(0, 0, theme.Space(2), 0)
		if back.Clicked() {
			m.Page = PageMain
		}
		if len(m.Servers) > 1 {
			settingsServerPick(c, t, m)
		}
		names := settingsGroupNames(tx)
		for i, n := range names[:setAbout] {
			if navItem(c.Key(i), t, n, m.Settings.Group == i, nil, nil).Clicked() {
				m.openGroup(i)
			}
		}
		grow(c)
		if navItem(c.Key(setAbout), t, names[setAbout], m.Settings.Group == setAbout, nil, nil).Clicked() {
			m.openGroup(setAbout)
		}
	})
	ti := t.TerminalIsland
	ti.Elevation.Apply(ui.Column(c.Key("settings")).Grow(1).Shrink(1).MinWidth(0).Margin(0, l.Gap, 0, 0).
		Background(t.Color.Stage).Radius(t.Radius.Lg)).Clip().Children(func() {
		// Keyed by group: each group opens at its top, not at the offset the
		// previous one was scrolled to.
		ui.Scroll(c.Key(m.Settings.Group)).Fill().Children(func() {
			ui.Column(c).Padding(theme.Space(7), theme.Space(9)).Gap(theme.Space(5.5)).Children(func() {
				switch m.Settings.Group {
				case setGeneral:
					generalSettings(c, t, &m.Settings)
				case setAgents:
					agentSettings(c, t, m)
				case setUsage:
					usageSettings(c, t, m)
				case setSubagents:
					subagentSettings(c, t, m)
				case setTerminal:
					terminalSettings(c, t, m)
				case setBar:
					barSettings(c, t, m)
				case setChat:
					chatSettings(c, t, m)
				case setPermissions:
					permissionSettings(c, t, m)
				case setNotifications:
					notificationSettings(c, t, m)
				case setTunnels:
					tunnelSettings(c, t, &m.Settings)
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
	ui.Column(c).Gap(theme.Space(1)).Children(func() {
		text(c, tx.SettingsAppearance(), t.Type.Display, t.Color.Text)
		text(c, tx.SettingsAutoSave(), t.Type.Small, t.Color.TextMuted)
	})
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

// agentSettings is the "Agents" group (§11.4): the project row's shortcuts,
// then a tab for each agent: Phroura enabled for it on this server, and
// what Phroura runs and reads for it there (ADR-0006).
func agentSettings(c *ui.Context, t *theme.Tokens, m *Model) {
	tx := locales.In(c.Locale())
	s := &m.Settings
	ui.Row(c).MaxWidth(880).Gap(theme.Space(4)).AlignItems(ui.End).Children(func() {
		ui.Column(c).Grow(1).Shrink(1).MinWidth(0).Gap(theme.Space(1)).Children(func() {
			text(c, tx.SettingsAgents(), t.Type.Display, t.Color.Text)
			text(c, tx.SettingsAutoSave(), t.Type.Small, t.Color.TextMuted)
		})
		serverCopyButton(c, m)
	})
	quickPalette(c, t, m)
	if len(s.Agents) == 0 {
		return
	}
	ui.Box(c).Height(1).Shrink(0).Background(t.Color.Hairline)
	tabs := make([]widget.Tab, len(s.Agents))
	for i, a := range s.Agents {
		tabs[i] = widget.Tab{Icon: a.Icon, Title: a.Name}
	}
	s.AgentTab = max(0, min(s.AgentTab, len(s.Agents)-1))
	ui.Row(c).Children(func() {
		ui.Row(c).Shrink(1).MinWidth(0).Radius(t.Radius.Lg).Border(1, t.Color.Hairline).Children(func() {
			widget.TabBar(c, &s.AgentTab, tabs)
		})
	})
	a := &s.Agents[s.AgentTab]
	agentEnable(c.Key(a.Kind+"/enable"), t, m, a)
	agentStatusline(c.Key(a.Kind+"/statusline"), t, m, a)
	agentPlugin(c.Key(a.Kind+"/plugin"), t, m, a)
	agentOTel(c.Key(a.Kind+"/otel"), t, m, a)
	ui.Box(c).Height(1).Shrink(0).Background(t.Color.Hairline)
	agentLaunch(c.Key(a.Kind), t, m, a)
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
			ui.Row(c).Gap(theme.Space(3)).AlignItems(ui.Baseline).Wrap().Children(func() {
				text(c, tx.SettingsAgentLaunch(), t.Type.Heading, t.Color.Text)
				text(c, serverScope(tx, &m.Settings), t.Type.Caption, t.Color.TextMuted)
			})
			para(c, tx.SettingsAgentsNote(), t.Type.Small, t.Color.TextMuted)
			ui.Row(c).Gap(theme.Space(1)).AlignItems(ui.Center).Wrap().Children(func() {
				text(c, tx.SettingsAgentsBaseNote(), t.Type.Small, t.Color.TextMuted).Shrink(1).MinWidth(0)
				if widget.Button(c, widget.Ghost, tx.SettingsSubagents(), widget.Compact()).Shrink(0).Clicked() {
					m.openGroup(setSubagents)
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

// terminalSettings is the "Terminal" group (§11.3): this server's PATH and
// tmux, from its last check, then what this computer's terminals do.
func terminalSettings(c *ui.Context, t *theme.Tokens, m *Model) {
	tx := locales.In(c.Locale())
	ui.Column(c).Gap(theme.Space(1)).Children(func() {
		text(c, tx.SettingsTerminal(), t.Type.Display, t.Color.Text)
		text(c, tx.SettingsAutoSave(), t.Type.Small, t.Color.TextMuted)
	})
	// Wider than the appearance: a change box's lines want the room.
	ui.Column(c).MaxWidth(880).Gap(theme.Space(7)).Children(func() {
		terminalServer(c, t, m)
		ui.Box(c).Height(1).Shrink(0).Background(t.Color.Hairline)
		terminalLocal(c, t, &m.Settings)
	})
}

// terminalLocal is the Terminal group's "This computer": the cursor's
// shape, for every server. The switch for hints on hover waits for mygo
// to report the link under the pointer without Ctrl (§13): until then the
// hints show only while Ctrl is held, and the switch would do nothing.
func terminalLocal(c *ui.Context, t *theme.Tokens, s *Settings) {
	tx := locales.In(c.Locale())
	ui.Column(c).Gap(theme.Space(5)).Children(func() {
		ui.Row(c).Gap(theme.Space(3)).AlignItems(ui.Baseline).Wrap().Children(func() {
			text(c, tx.SettingsLocal(), t.Type.Heading, t.Color.Text)
			text(c, tx.SettingsEveryServer(), t.Type.Caption, t.Color.TextMuted)
		})
		field(c, t, tx.SettingsCursor(), tx.SettingsCursorNote(), nil, func() {
			widget.Segmented(c, &s.Cursor, []string{tx.SettingsCursorBlock(), tx.SettingsCursorBar(), tx.SettingsCursorUnderline()}).
				AlignSelf(ui.Start)
		})
	})
}
