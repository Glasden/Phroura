package app

import (
	"slices"
	"strings"

	"phroura/internal/localsettings"
	"phroura/internal/ui/theme"
	"phroura/internal/ui/view"
)

var settingsCursors = [...]string{"block", "bar", "underline"}

var settingsLineHeights = [...]float64{1, 1.2, 1.4}

func defaultSettings() view.Settings {
	return view.Settings{
		UIFont: theme.SansFamily, UIFontSize: theme.DefaultUIFontSize,
		MonoFont: theme.MonoFamily, MonoFontSize: view.DefaultMonoFontSize, LineHeight: view.DefaultLineHeight,
		Agents: view.DefaultAgents(), Quick: view.DefaultQuick(), HoverHints: true,
	}
}

func settingsFromDisk(v localsettings.Snapshot) view.Settings {
	s := defaultSettings()
	if cursor := v.Terminal.Cursor; cursor.Present {
		if index := slices.Index(settingsCursors[:], cursor.V); index >= 0 {
			s.Cursor = index
		}
	}
	if v.Terminal.HoverHints.Present {
		s.HoverHints = v.Terminal.HoverHints.V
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
	v.Terminal = localsettings.Terminal{HoverHints: override(s.HoverHints, true)}
	if s.Cursor >= 0 && s.Cursor < len(settingsCursors) {
		v.Terminal.Cursor = override(settingsCursors[s.Cursor], settingsCursors[0])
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
	return v
}

func (s *Shell) saveSettings() {
	if s.o.Settings == nil {
		return
	}
	v := settingsProjection(s.Model().Settings)
	if !v.Equal(s.savedSettings) {
		s.o.Settings.Set(v)
		s.savedSettings = v
	}
}
