package localstate

import (
	"encoding/json"
	"maps"
	"path"
	"slices"
	"strings"
	"unicode"
)

// MaxProjects must match view.MaxProjects (ADR-0032).
const MaxProjects = 64

// Projects remembers a host's user-maintained sidebar. List order determines
// pinned order; an empty record still means migration has already happened.
type Projects struct {
	List      []Project `json:"list"`
	OtherOpen bool      `json:"otherOpen,omitempty"`
	// SessionsOnly lists only the projects with sessions (ADR-0116).
	SessionsOnly bool `json:"sessionsOnly,omitempty"`
}

type Project struct {
	Dir       string `json:"dir"`
	Label     string `json:"label,omitempty"`
	Pinned    bool   `json:"pinned,omitempty"`
	Collapsed bool   `json:"collapsed,omitempty"`
}

func cleanProjects(p Projects) Projects {
	out := Projects{OtherOpen: p.OtherOpen, SessionsOnly: p.SessionsOnly}
	seen := map[string]bool{}
	for _, item := range p.List {
		if !path.IsAbs(item.Dir) {
			continue
		}
		item.Dir = path.Clean(item.Dir)
		if seen[item.Dir] {
			continue
		}
		seen[item.Dir] = true
		item.Label = strings.TrimSpace(strings.Map(func(r rune) rune {
			if unicode.IsControl(r) {
				return -1
			}
			return r
		}, item.Label))
		runes := []rune(item.Label)
		item.Label = string(runes[:min(64, len(runes))])
		out.List = append(out.List, item)
		if len(out.List) == MaxProjects {
			break
		}
	}
	return out
}

func (s *State) decodeProjects(raw json.RawMessage) {
	var entries map[string]json.RawMessage
	if json.Unmarshal(raw, &entries) != nil {
		return
	}
	for _, key := range slices.Sorted(maps.Keys(entries)) {
		var p *Projects
		if !validTarget(key) || json.Unmarshal(entries[key], &p) != nil || p == nil {
			continue
		}
		if s.projects == nil {
			s.projects = map[string]Projects{}
		}
		canonical := setupKey(key)
		if _, exists := s.projects[canonical]; !exists && len(s.projects) < maxTabHosts {
			s.projects[canonical] = cleanProjects(*p)
		}
	}
}

// Projects returns a copy and whether target has a record, including an empty one.
func (s *State) Projects(target string) (Projects, bool) {
	s.mu.Lock()
	defer s.mu.Unlock()
	p, ok := s.projects[setupKey(target)]
	p.List = slices.Clone(p.List)
	return p, ok
}

// SetProjects schedules a save without disk I/O on the caller's thread.
// Hosts are bounded and evicted by the same recent-host policy as Tabs.
func (s *State) SetProjects(target string, p Projects) {
	if !validTarget(target) {
		return
	}
	p = cleanProjects(p)
	s.mu.Lock()
	defer s.mu.Unlock()
	key := setupKey(target)
	if old, ok := s.projects[key]; ok && old.OtherOpen == p.OtherOpen && old.SessionsOnly == p.SessionsOnly && slices.Equal(old.List, p.List) {
		return
	}
	projects := maps.Clone(s.projects)
	if projects == nil {
		projects = map[string]Projects{}
	}
	projects[key] = p
	recent := map[string]bool{key: true}
	for _, h := range s.recent {
		recent[setupKey(h.Target)] = true
	}
	for _, k := range slices.Sorted(maps.Keys(projects)) {
		if len(projects) > maxTabHosts && !recent[k] {
			delete(projects, k)
		}
	}
	for _, k := range slices.Sorted(maps.Keys(projects)) {
		if len(projects) > maxTabHosts && k != key {
			delete(projects, k)
		}
	}
	s.projects = projects
	s.schedule()
}
