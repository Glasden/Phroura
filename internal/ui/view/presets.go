package view

import (
	"bytes"
	"cmp"
	"encoding/json"
	"fmt"
	"maps"
	"path"
	"regexp"
	"slices"
	"strings"
	"time"
	"unicode/utf8"

	"phroura/internal/proto"
	"phroura/internal/textsafe"
)

// Preset is one entry of the settings' presets (ADR-0018): the user's new preset,
// their overlay of a built-in one, or (Command set) a raw command.
type Preset struct {
	Name, Kind, Mode                                    string
	Command, Resume                                     string
	Base, Model, Effort, Tier, Permission, System, Args string
	Description, Level, Split                           string
	Disabled                                            bool
	Origin                                              string // the key it was read under; a rename keeps it
}

// Subagents is the sub-agents group's settings (§11).
type Subagents struct {
	Off          bool
	Presets      []Preset
	Visibility   map[string][]string // caller's kind -> kind/name; absent sees all
	HideFooter   map[string]bool
	SystemPrompt string
	MaxRunning   int           // 1-8; 0 is the default, 8
	AutoClose    time.Duration // 0 is off
	// VisibilityKept is what a caller seeing all chose before, set aside for
	// switching back to only those chosen: caller's kind -> kind/name, never empty.
	VisibilityKept map[string][]string
	// KeepEndedTabs keeps a child's tab as its session ends (ADR-0019); the zero value
	// closes it.
	KeepEndedTabs bool
	// NoUnattended keeps the server from starting auto presets while no device
	// is online (ADR-0097); the zero value lets it.
	NoUnattended bool
	// NoQuietRemind keeps a delegating agent waiting through quiet background
	// work without a reminder every half hour (ADR-0125); the zero value reminds.
	NoQuietRemind bool
	// Places are where sub-agents start without a card for their folder, as the
	// user allowed on the cards (ADR-0066), in the order allowed.
	Places []SpawnPlace
}

// SpawnPlace is a place on a server where agent.spawn needs no card for a
// child's folder (ADR-0066): Host is the ssh config alias the terminal
// connects with; Repo a repository's git common dir, as agent.checkCwd's repo,
// which covers all its worktrees, or else Dir, a folder outside any repository,
// by itself.
type SpawnPlace struct{ Host, Repo, Dir string }

// Path is where p is, as the user knows it: a repository by its main working
// tree, the folder its common dir is the .git of; a bare one and a folder as
// they are.
func (p SpawnPlace) Path() string {
	if p.Repo == "" {
		return p.Dir
	}
	if dir, base := path.Split(p.Repo); base == ".git" && dir != "" && dir != "/" {
		return strings.TrimSuffix(dir, "/")
	}
	return p.Repo
}

func (s Subagents) Equal(o Subagents) bool {
	return s.Off == o.Off && s.SystemPrompt == o.SystemPrompt && s.MaxRunning == o.MaxRunning &&
		s.AutoClose == o.AutoClose && s.KeepEndedTabs == o.KeepEndedTabs && s.NoUnattended == o.NoUnattended && s.NoQuietRemind == o.NoQuietRemind &&
		slices.Equal(s.Presets, o.Presets) &&
		(s.Places == nil) == (o.Places == nil) && slices.Equal(s.Places, o.Places) &&
		maps.Equal(s.HideFooter, o.HideFooter) && visibilityEqual(s.Visibility, o.Visibility) &&
		visibilityEqual(s.VisibilityKept, o.VisibilityKept)
}

func visibilityEqual(a, b map[string][]string) bool {
	return maps.EqualFunc(a, b, func(a, b []string) bool { return (a == nil) == (b == nil) && slices.Equal(a, b) })
}

func cloneVisibility(m map[string][]string) map[string][]string {
	m = maps.Clone(m)
	for k, v := range m {
		m[k] = slices.Clone(v)
	}
	return m
}

func (s Subagents) Clone() Subagents {
	s.Presets = slices.Clone(s.Presets)
	s.Visibility, s.VisibilityKept = cloneVisibility(s.Visibility), cloneVisibility(s.VisibilityKept)
	s.HideFooter = maps.Clone(s.HideFooter)
	s.Places = slices.Clone(s.Places)
	return s
}

const MaxPresetCommandBytes = 3072
const MaxPresetDescriptionRunes = 200

type PresetProblemCode int

const (
	ProblemName PresetProblemCode = iota
	ProblemNameTaken
	ProblemKindUnsupported
	ProblemMode
	ProblemLine
	ProblemIDInArgs
	ProblemSecondSettings
	ProblemModel
	ProblemEffort
	ProblemPermission
	ProblemTier
	ProblemTooLong
	ProblemSystemTooLong
	WarnHookBreaker
	WarnDangerous
	WarnNoRequiredBase
	WarnUpgradeModel
	WarnFastIgnored
	WarnOverridesBuiltin
	WarnRawUnchecked
)

func (c PresetProblemCode) Warning() bool { return c >= WarnHookBreaker && c <= WarnRawUnchecked }

type PresetProblem struct {
	Code PresetProblemCode
	Arg  string
}

// ResolvedPreset is a preset as the terminal offers it.
type ResolvedPreset struct {
	Name, Kind, Mode string
	Builtin          bool
	Overlaid         bool
	Raw              bool
	Entry            Preset
	Command, Resume  string
	// DelegateCommand and DelegateResume are what a delegation runs (ADR-0027):
	// the same lines with the harness's question dialog turned off where it can
	// be, since nobody who could answer it watches.
	DelegateCommand, DelegateResume string
	Description                     string
	Level                           string
	System                          string // as typed, for the card
	SystemPayload                   string // for agent.launch
	NoSplit                         bool
	Disabled                        bool
	Problems                        []PresetProblem
}

func (p ResolvedPreset) Usable() bool {
	return !slices.ContainsFunc(p.Problems, func(p PresetProblem) bool { return !p.Code.Warning() })
}

func presetKey(p Preset) string { return p.Kind + "/" + p.Name }

func presetAgent(agents []Agent, kind string) Agent {
	for _, a := range agents {
		if a.Kind == kind {
			return a
		}
	}
	return Agent{Kind: kind}
}

func builtinPresets(agents []Agent) []Preset {
	var out []Preset
	for _, spec := range proto.Agents {
		a := presetAgent(agents, spec.Kind)
		if spec.Spawn && a.LaunchCommand() != "" {
			out = append(out, Preset{Name: proto.DefaultSpawnPreset, Kind: spec.Kind, Mode: proto.SpawnModeTUI})
		}
		if tmpl := AgentInfoOf(spec.Kind).Spawn; tmpl != nil && tmpl.ExecProgram != "" {
			out = append(out, Preset{Name: proto.SpawnExecPreset, Kind: spec.Kind, Mode: proto.SpawnModeExec})
		}
	}
	return out
}

// ResolvePresets is every preset, including overlays, sorted by kind and name.
func ResolvePresets(agents []Agent, s Subagents) []ResolvedPreset {
	entries := map[string]Preset{}
	builtins := map[string]Preset{}
	overlaid := map[string]bool{}
	for _, p := range builtinPresets(agents) {
		entries[presetKey(p)], builtins[presetKey(p)] = p, p
	}
	for _, p := range s.Presets {
		key := presetKey(p)
		entries[key] = p
		_, overlaid[key] = builtins[key]
	}
	out := make([]ResolvedPreset, 0, len(entries))
	for key, entry := range entries {
		p := entry
		builtin, ok := builtins[key]
		if ok && p.Command == "" {
			p.Mode = builtin.Mode
		}
		resolved := compilePreset(presetAgent(agents, p.Kind), s, p)
		resolved.Entry, resolved.Builtin, resolved.Overlaid = entry, ok, overlaid[key]
		if !proto.ValidSpawnName(p.Name) {
			resolved.add(ProblemName, "")
		}
		out = append(out, resolved)
	}
	slices.SortFunc(out, func(a, b ResolvedPreset) int {
		return cmp.Or(cmp.Compare(a.Kind, b.Kind), cmp.Compare(a.Name, b.Name))
	})
	return out
}

// CheckPreset compiles an edited entry and checks its name against the list.
// original is its kind/name before editing, or empty for a new entry.
func CheckPreset(agents []Agent, s Subagents, entry Preset, original string) ResolvedPreset {
	p := entry
	key := presetKey(p)
	builtin := false
	for _, b := range builtinPresets(agents) {
		if presetKey(b) == key {
			builtin = true
			if p.Command == "" {
				p.Mode = b.Mode
			}
			break
		}
	}
	out := compilePreset(presetAgent(agents, p.Kind), s, p)
	out.Entry, out.Builtin, out.Overlaid = entry, builtin, builtin
	if !proto.ValidSpawnName(p.Name) {
		out.add(ProblemName, "")
	}
	for _, other := range s.Presets {
		if presetKey(other) == key && presetKey(other) != original {
			out.add(ProblemNameTaken, "")
			break
		}
	}
	if builtin && original != key {
		out.add(WarnOverridesBuiltin, "")
	}
	return out
}

func (p *ResolvedPreset) add(code PresetProblemCode, arg string) {
	p.Problems = append(p.Problems, PresetProblem{Code: code, Arg: arg})
}

var presetBare = regexp.MustCompile(`^[A-Za-z0-9._:/=@%+,-]+$`)
var presetPermission = regexp.MustCompile(`^[A-Za-z0-9_-]{1,32}$`)

func quotePreset(s string) string {
	if presetBare.MatchString(s) {
		return s
	}
	return "'" + s + "'"
}

func presetLine(parts ...string) string {
	return strings.Join(slices.DeleteFunc(parts, func(s string) bool { return s == "" }), " ")
}

// presetToken checks both standalone options and assignments, including an
// option nested in a quoted -c value. It does not interpret shell syntax.
func presetToken(line, token string) bool {
	if token == "" {
		return false
	}
	for _, word := range strings.Fields(line) {
		word = strings.Trim(word, "'\"")
		if word == token || strings.HasPrefix(word, token+"=") || strings.Contains(word, "="+token) ||
			!strings.HasPrefix(token, "--") && strings.Contains(word, token) {
			return true
		}
	}
	return false
}

func compilePreset(agent Agent, s Subagents, entry Preset) ResolvedPreset {
	p := ResolvedPreset{Name: entry.Name, Kind: entry.Kind, Mode: entry.Mode, Entry: entry,
		Description: textsafe.Line(entry.Description, MaxPresetDescriptionRunes), Level: entry.Level,
		Disabled: entry.Disabled, NoSplit: entry.Split == "skip"}
	info := AgentInfoOf(entry.Kind)
	tmpl := info.Spawn
	spec, known := proto.LookupAgent(entry.Kind)
	p.Raw = entry.Command != ""
	if !known || entry.Mode != proto.SpawnModeTUI && entry.Mode != proto.SpawnModeExec ||
		entry.Mode == proto.SpawnModeTUI && !spec.Spawn ||
		!p.Raw && entry.Mode == proto.SpawnModeExec && (tmpl == nil || tmpl.ExecProgram == "") {
		p.add(ProblemMode, "")
	}
	if p.Raw {
		p.Command, p.Resume = entry.Command, entry.Resume
		p.DelegateCommand, p.DelegateResume = entry.Command, entry.Resume
		if entry.Base != "" || entry.Model != "" || entry.Effort != "" || entry.Tier != "" ||
			entry.Permission != "" || entry.System != "" || entry.Args != "" {
			p.add(WarnRawUnchecked, "")
		}
	} else if tmpl == nil {
		p.add(ProblemKindUnsupported, "")
	} else {
		for _, line := range []string{entry.Base, entry.Args} {
			if !proto.ValidInputLine(line) {
				p.add(ProblemLine, "")
			}
			if strings.Contains(line, "{id}") {
				p.add(ProblemIDInArgs, "")
			}
		}
		var flags, settings []string
		addPiece := func(piece SpawnPiece) {
			if piece.Flag != "" {
				flags = append(flags, piece.Flag)
			}
			if piece.Setting != "" {
				settings = append(settings, piece.Setting)
			}
		}
		if entry.Model != "" {
			if !proto.ValidPresetModel(entry.Model) || tmpl.Model == "" {
				p.add(ProblemModel, "")
			} else {
				flags = append(flags, fmt.Sprintf(tmpl.Model, quotePreset(entry.Model)))
			}
		}
		if entry.Effort != "" {
			if !proto.ValidPresetEffort(entry.Effort) || !slices.Contains(tmpl.Efforts, entry.Effort) || tmpl.Effort == "" {
				p.add(ProblemEffort, "")
			} else {
				flags = append(flags, fmt.Sprintf(tmpl.Effort, entry.Effort))
			}
		}
		if entry.Permission != "" {
			if !presetPermission.MatchString(entry.Permission) || !slices.Contains(tmpl.Permissions, entry.Permission) || tmpl.Permission == "" {
				p.add(ProblemPermission, "")
			} else {
				flags = append(flags, fmt.Sprintf(tmpl.Permission, entry.Permission))
			}
		}
		switch entry.Tier {
		case "":
		case "fast":
			if tmpl.TierFast == (SpawnPiece{}) {
				p.add(ProblemTier, "")
			} else {
				addPiece(tmpl.TierFast)
			}
		case "standard":
			if tmpl.TierStandard == (SpawnPiece{}) {
				p.add(ProblemTier, "")
			} else {
				addPiece(tmpl.TierStandard)
			}
		case "ultrafast":
			if tmpl.TierUltrafast == (SpawnPiece{}) {
				p.add(ProblemTier, "")
			} else {
				addPiece(tmpl.TierUltrafast)
			}
		default:
			p.add(ProblemTier, "")
		}
		if s.HideFooter[entry.Kind] && entry.Mode == proto.SpawnModeTUI {
			addPiece(tmpl.HideFooter)
		}
		if len(settings) > 0 {
			if presetToken(entry.Base+" "+entry.Args, tmpl.Settings) {
				p.add(ProblemSecondSettings, "")
			}
			flags = append(flags, tmpl.Settings+" '{"+strings.Join(settings, ",")+"}'")
		}
		system := entry.System
		if s.SystemPrompt != "" {
			system = s.SystemPrompt
			if entry.System != "" {
				system += "\n\n" + entry.System
			}
		}
		p.System = strings.TrimSpace(system)
		p.SystemPayload = p.System
		if p.System != "" {
			if !utf8.ValidString(p.System) || strings.ContainsRune(p.System, 0) {
				p.add(ProblemLine, "system")
			}
			if tmpl.SystemTOML {
				var buf bytes.Buffer
				enc := json.NewEncoder(&buf)
				enc.SetEscapeHTML(false)
				_ = enc.Encode(p.System)
				p.SystemPayload = strings.TrimSuffix(buf.String(), "\n")
			}
			flags = append(flags, tmpl.System)
		}
		if len(p.SystemPayload) > proto.MaxSpawnSystemBytes {
			p.add(ProblemSystemTooLong, "")
		}
		lines := func(options string) (command, resume string) {
			if entry.Mode == proto.SpawnModeExec {
				program := entry.Base
				if program == "" {
					program = tmpl.ExecProgram
				}
				return presetLine(program, tmpl.ExecArgs, options, entry.Args, tmpl.ExecTail),
					presetLine(program, tmpl.ExecArgs, options, entry.Args, tmpl.ExecResume, tmpl.ExecTail)
			}
			launch, resumed := agent.LaunchCommand(), agent.ResumeCommand()
			if entry.Base != "" {
				launch, resumed = entry.Base, presetLine(entry.Base, info.ResumeArgs)
			}
			command = presetLine(launch, options, entry.Args)
			if resumed != "" {
				if head, ok := strings.CutSuffix(resumed, " "+info.ResumeArgs); info.ResumeArgs != "" && ok {
					resume = presetLine(head, options, entry.Args, info.ResumeArgs)
				} else {
					resume = presetLine(resumed, options, entry.Args)
				}
			}
			return command, resume
		}
		p.Command, p.Resume = lines(presetLine(flags...))
		// The question flag goes last, so that what follows it is the preset's
		// args, the resume or the tail: a flag taking several values must not
		// swallow another flag's value.
		p.DelegateCommand, p.DelegateResume = lines(presetLine(append(flags, tmpl.DisableAsk)...))
		if entry.Mode == proto.SpawnModeExec && entry.Split == "" {
			p.NoSplit = tmpl.ExecNoSplit
		}
		line := entry.Base + " " + entry.Args
		for _, token := range tmpl.HookBreakers {
			if entry.Mode == proto.SpawnModeTUI && presetToken(line, token) {
				p.add(WarnHookBreaker, token)
			}
		}
		for _, token := range tmpl.Dangerous {
			if presetToken(line, token) {
				p.add(WarnDangerous, token)
			}
		}
		if entry.Mode == proto.SpawnModeTUI && entry.Base != "" && tmpl.RequiredBase != "" && !presetToken(entry.Base, tmpl.RequiredBase) {
			p.add(WarnNoRequiredBase, tmpl.RequiredBase)
		}
		for _, prefix := range tmpl.UpgradeModels {
			if entry.Mode == proto.SpawnModeTUI && strings.HasPrefix(entry.Model, prefix) {
				p.add(WarnUpgradeModel, prefix)
				break
			}
		}
		if entry.Tier == "fast" && entry.Model != "" && len(tmpl.FastModels) > 0 &&
			!slices.ContainsFunc(tmpl.FastModels, func(model string) bool { return strings.Contains(entry.Model, model) }) {
			p.add(WarnFastIgnored, "")
		}
	}
	for _, line := range []string{p.Command, p.Resume, p.DelegateCommand, p.DelegateResume} {
		if !proto.ValidInputLine(line) {
			p.add(ProblemLine, "")
		}
		if len(line) > MaxPresetCommandBytes {
			p.add(ProblemTooLong, "")
			break
		}
	}
	return p
}
