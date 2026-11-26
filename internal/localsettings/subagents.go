package localsettings

import (
	"encoding/json"
	"maps"
	"regexp"
	"slices"
)

// Subagents contains local overrides for sub-agent dispatch (ADR-0018).
type Subagents struct {
	Places       []SpawnPlace        // nil means no allowed places
	Enabled      Value[bool]         // absent is on
	Visibility   map[string][]string // nil is absent; an empty slice sees none
	HideFooter   map[string]bool     // only true is stored
	SystemPrompt Value[string]
	MaxRunning   Value[int]    // 1-8
	AutoClose    Value[string] // off, 5m, 15m, 60m
	// CloseEndedTabs is closing a child's tab as its session ends; absent is on.
	CloseEndedTabs Value[bool]
	// Unattended is starting auto presets with no device online (ADR-0097);
	// absent is on.
	Unattended Value[bool]
	// QuietRemind is waking a delegating agent once per quiet half hour of a
	// round's background work (ADR-0125); absent is on.
	QuietRemind Value[bool]
	// VisibilityKept is what a caller seeing all (absent from Visibility) chose
	// before, for switching back. Builds without it ignore the key: all stays all.
	VisibilityKept map[string][]string
}

func (s Subagents) clone() Subagents {
	s.Places = slices.Clone(s.Places)
	s.Visibility, s.VisibilityKept = cloneVisibility(s.Visibility), cloneVisibility(s.VisibilityKept)
	s.HideFooter = maps.Clone(s.HideFooter)
	return s
}

func cloneVisibility(m map[string][]string) map[string][]string {
	m = maps.Clone(m)
	for k, v := range m {
		m[k] = slices.Clone(v)
	}
	return m
}

func visibilityEqual(a, b map[string][]string) bool {
	return maps.EqualFunc(a, b, func(a, b []string) bool { return (a == nil) == (b == nil) && slices.Equal(a, b) })
}

func (s Subagents) Equal(o Subagents) bool {
	return (s.Places == nil) == (o.Places == nil) && slices.Equal(s.Places, o.Places) &&
		s.Enabled == o.Enabled && s.SystemPrompt == o.SystemPrompt &&
		s.MaxRunning == o.MaxRunning && s.AutoClose == o.AutoClose && s.CloseEndedTabs == o.CloseEndedTabs && s.Unattended == o.Unattended &&
		s.QuietRemind == o.QuietRemind &&
		maps.Equal(s.HideFooter, o.HideFooter) && visibilityEqual(s.Visibility, o.Visibility) &&
		visibilityEqual(s.VisibilityKept, o.VisibilityKept)
}

var subagentKind = regexp.MustCompile(`^[a-z][a-z0-9_-]{0,31}$`)

func decodeSubagents(data json.RawMessage) Subagents {
	m := obj(data)
	s := Subagents{
		Places:         decodeSpawnPlaces(m["allowedPlaces"]),
		Enabled:        read[bool](m, "enabled", nil),
		SystemPrompt:   read(m, "systemPrompt", validSystem),
		MaxRunning:     read(m, "maxRunning", func(v int) bool { return v >= 1 && v <= 8 }),
		AutoClose:      read(m, "autoClose", oneOf("off", "5m", "15m", "60m")),
		CloseEndedTabs: read[bool](m, "closeEndedTabs", nil),
		Unattended:     read[bool](m, "unattended", nil),
		QuietRemind:    read[bool](m, "quietRemind", nil),
	}
	s.Visibility, s.VisibilityKept = decodeVisibility(m["visibility"]), decodeVisibility(m["visibilityKept"])
	footer := obj(m["hideFooter"])
	for k := range footer {
		if v := read[bool](footer, k, nil); subagentKind.MatchString(k) && v.Present && v.V {
			if s.HideFooter == nil {
				s.HideFooter = map[string]bool{}
			}
			s.HideFooter[k] = true
		}
	}
	return s
}

// decodeVisibility reads caller kinds to lists of preset keys, skipping what
// it does not understand.
func decodeVisibility(data json.RawMessage) map[string][]string {
	var out map[string][]string
	m := obj(data)
	for k := range m {
		if v := array(m, k); subagentKind.MatchString(k) && v != nil {
			if out == nil {
				out = map[string][]string{}
			}
			out[k] = v
		}
	}
	return out
}

// putVisibility writes rules under key, keeping the entries decodeVisibility
// skipped.
func putVisibility(fields object, key string, rules map[string][]string, depth int) {
	m := obj(fields[key])
	for k := range m {
		if subagentKind.MatchString(k) && array(m, k) != nil {
			delete(m, k)
		}
	}
	for k, v := range rules {
		if subagentKind.MatchString(k) && v != nil {
			putArray(m, k, v)
		}
	}
	putObject(fields, key, m, depth)
}

func putSubagents(fields object, s Subagents) {
	m := obj(fields["subagents"])
	mergeSpawnPlaces(m, s.Places)
	enabled, system, maxRunning, autoClose := s.Enabled, s.SystemPrompt, s.MaxRunning, s.AutoClose
	if enabled.V {
		enabled = Value[bool]{}
	}
	closeEnded, unattended, quiet := s.CloseEndedTabs, s.Unattended, s.QuietRemind
	if closeEnded.V {
		closeEnded = Value[bool]{}
	}
	if unattended.V {
		unattended = Value[bool]{}
	}
	if quiet.V {
		quiet = Value[bool]{}
	}
	if system.V == "" || !validSystem(system.V) {
		system = Value[string]{}
	}
	if maxRunning.V < 1 || maxRunning.V >= 8 {
		maxRunning = Value[int]{}
	}
	if autoClose.V == "off" || !oneOf("5m", "15m", "60m")(autoClose.V) {
		autoClose = Value[string]{}
	}
	put(m, "enabled", enabled)
	put(m, "systemPrompt", system)
	put(m, "maxRunning", maxRunning)
	put(m, "autoClose", autoClose)
	put(m, "closeEndedTabs", closeEnded)
	put(m, "unattended", unattended)
	put(m, "quietRemind", quiet)
	putVisibility(m, "visibility", s.Visibility, 2)
	putVisibility(m, "visibilityKept", s.VisibilityKept, 2)
	footer := obj(m["hideFooter"])
	for k := range footer {
		if subagentKind.MatchString(k) && read[bool](footer, k, nil).Present {
			delete(footer, k)
		}
	}
	for k, v := range s.HideFooter {
		if subagentKind.MatchString(k) && v {
			footer[k] = raw(true)
		}
	}
	putObject(m, "hideFooter", footer, 2)
	putObject(fields, "subagents", m, 1)
}
