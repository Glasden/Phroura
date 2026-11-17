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
}

func (s Subagents) clone() Subagents {
	s.Places = slices.Clone(s.Places)
	s.Visibility = maps.Clone(s.Visibility)
	for k, v := range s.Visibility {
		s.Visibility[k] = slices.Clone(v)
	}
	s.HideFooter = maps.Clone(s.HideFooter)
	return s
}

func (s Subagents) Equal(o Subagents) bool {
	return (s.Places == nil) == (o.Places == nil) && slices.Equal(s.Places, o.Places) &&
		s.Enabled == o.Enabled && s.SystemPrompt == o.SystemPrompt &&
		s.MaxRunning == o.MaxRunning && s.AutoClose == o.AutoClose && s.CloseEndedTabs == o.CloseEndedTabs &&
		maps.Equal(s.HideFooter, o.HideFooter) && maps.EqualFunc(s.Visibility, o.Visibility, func(a, b []string) bool {
		return (a == nil) == (b == nil) && slices.Equal(a, b)
	})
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
	}
	visibility := obj(m["visibility"])
	for k := range visibility {
		if v := array(visibility, k); subagentKind.MatchString(k) && v != nil {
			if s.Visibility == nil {
				s.Visibility = map[string][]string{}
			}
			s.Visibility[k] = v
		}
	}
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

func putSubagents(fields object, s Subagents) {
	m := obj(fields["subagents"])
	mergeSpawnPlaces(m, s.Places)
	enabled, system, maxRunning, autoClose := s.Enabled, s.SystemPrompt, s.MaxRunning, s.AutoClose
	if enabled.V {
		enabled = Value[bool]{}
	}
	closeEnded := s.CloseEndedTabs
	if closeEnded.V {
		closeEnded = Value[bool]{}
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
	visibility := obj(m["visibility"])
	for k := range visibility {
		if subagentKind.MatchString(k) && array(visibility, k) != nil {
			delete(visibility, k)
		}
	}
	for k, v := range s.Visibility {
		if subagentKind.MatchString(k) && v != nil {
			putArray(visibility, k, v)
		}
	}
	putObject(m, "visibility", visibility)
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
	putObject(m, "hideFooter", footer)
	putObject(fields, "subagents", m)
}
