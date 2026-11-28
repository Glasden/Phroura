package localsettings

import (
	"encoding/json"
	"maps"
	"slices"
	"strings"
	"unicode"
	"unicode/utf8"

	"phroura/internal/proto"
)

// Server is one server's layer of the settings (ADR-0086): what describes that
// server rather than this computer, kept under "servers" by the host's key.
// Its fields are the top level's of the same names, which hold the layer used
// before any server has one of its own.
type Server struct {
	Agents  map[string]Agent // command, resume and roots by kind
	Quick   []string         // nil is the default quick area; [] explicitly clears it.
	Presets []SpawnPreset    // nil means no edits to the presets
	// CoordinatorSystem overrides the coordinator's explanation; "" uses the default.
	CoordinatorSystem string
	// Visibility and VisibilityKept are the sub-agents' preset lists by caller,
	// as Subagents has them: they name this server's presets.
	Visibility, VisibilityKept map[string][]string
}

func (v Server) clone() Server {
	v.Agents = maps.Clone(v.Agents)
	for k, a := range v.Agents {
		a.Roots = slices.Clone(a.Roots)
		v.Agents[k] = a
	}
	v.Quick, v.Presets = slices.Clone(v.Quick), slices.Clone(v.Presets)
	v.Visibility, v.VisibilityKept = cloneVisibility(v.Visibility), cloneVisibility(v.VisibilityKept)
	return v
}

// Equal compares persistent values, including absent versus empty arrays.
// Preset origins are edit metadata.
func (v Server) Equal(b Server) bool {
	return agentsEqual(v.Agents, b.Agents) &&
		(v.Quick == nil) == (b.Quick == nil) && slices.Equal(v.Quick, b.Quick) &&
		presetsEqual(v.Presets, b.Presets) && v.CoordinatorSystem == b.CoordinatorSystem &&
		visibilityEqual(v.Visibility, b.Visibility) && visibilityEqual(v.VisibilityKept, b.VisibilityKept)
}

// agentsEqual compares agents' overrides: a kind with none is as one absent.
func agentsEqual(a, b map[string]Agent) bool {
	same := func(x, y Agent) bool {
		return x.Command == y.Command && x.Resume == y.Resume && (x.Roots == nil) == (y.Roots == nil) && slices.Equal(x.Roots, y.Roots)
	}
	for k, x := range a {
		if !same(x, b[k]) {
			return false
		}
	}
	for k, y := range b {
		if _, ok := a[k]; !ok && !same(Agent{}, y) {
			return false
		}
	}
	return true
}

func cloneServers(m map[string]Server) map[string]Server {
	if m == nil {
		return nil
	}
	out := make(map[string]Server, len(m))
	for k, v := range m {
		out[k] = v.clone()
	}
	return out
}

// ValidServerKey says that key can name a server under "servers": a host's
// key as the local state makes it, one line without spaces.
func ValidServerKey(key string) bool {
	return key != "" && len(key) <= 255 && utf8.ValidString(key) &&
		!strings.ContainsFunc(key, func(r rune) bool { return unicode.IsSpace(r) || unicode.IsControl(r) })
}

// TopServer is the layer the top level holds: the one used where no server
// has its own yet (ADR-0086).
func (v Snapshot) TopServer() Server {
	return Server{
		Agents: v.Agents, Quick: v.Quick, Presets: v.Presets, CoordinatorSystem: v.CoordinatorSystem,
		Visibility: v.Subagents.Visibility, VisibilityKept: v.Subagents.VisibilityKept,
	}.clone()
}

// SetTopServer puts layer in the top level's fields.
func (v *Snapshot) SetTopServer(layer Server) {
	layer = layer.clone()
	v.Agents, v.Quick, v.Presets = layer.Agents, layer.Quick, layer.Presets
	v.CoordinatorSystem = layer.CoordinatorSystem
	v.Subagents.Visibility, v.Subagents.VisibilityKept = layer.Visibility, layer.VisibilityKept
}

func decodeAgents(raw json.RawMessage) map[string]Agent {
	agents := map[string]Agent{}
	for k, raw := range obj(raw) {
		if a := readObject(raw); a != nil {
			agents[k] = Agent{read[string](a, "command", nil), read[string](a, "resume", nil), array(a, "roots")}
		}
	}
	return agents
}

func putAgents(fields object, agents map[string]Agent, depth int) {
	if len(agents) == 0 {
		return
	}
	m := obj(fields["agents"])
	for k, agent := range agents {
		a := readObject(m[k])
		if a == nil {
			// A value that is no object is kept until this kind is given
			// one of its own.
			if m[k] != nil && !agent.Command.Present && !agent.Resume.Present && agent.Roots == nil {
				continue
			}
			a = object{}
		}
		put(a, "command", agent.Command)
		put(a, "resume", agent.Resume)
		putArray(a, "roots", agent.Roots)
		putObject(m, k, a, depth+1)
	}
	putObject(fields, "agents", m, depth)
}

// decodeServers reads "servers"; present says the file has the key, even
// with nothing usable in it, so a first run's copy does not happen twice.
func decodeServers(raw json.RawMessage, present bool) (map[string]Server, bool) {
	if !present {
		return nil, false
	}
	out := map[string]Server{}
	for k, entry := range obj(raw) {
		// An entry that is no object is no server's: kept as it is, until
		// one is written in its place.
		if m := readObject(entry); ValidServerKey(k) && m != nil {
			out[k] = decodeServer(m)
		}
	}
	return out, true
}

func decodeServer(m object) Server {
	sub := obj(m["subagents"])
	return Server{
		Agents: decodeAgents(m["agents"]), Quick: array(m, "quick"), Presets: decodePresets(m["presets"]),
		CoordinatorSystem: decodeCoordinator(m),
		Visibility:        decodeVisibility(sub["visibility"]), VisibilityKept: decodeVisibility(sub["visibilityKept"]),
	}
}

func decodeCoordinator(fields object) string {
	m := obj(fields["coordinator"])
	return read(m, "system", func(s string) bool {
		return utf8.Valid(m["system"]) && coordinatorOverride(s) != ""
	}).V
}

func coordinatorOverride(system string) string {
	if system == proto.DefaultCoordinatorSystem || !proto.ValidCoordinatorSystem(system) {
		return ""
	}
	return system
}

func putCoordinator(fields object, system string, depth int) {
	m := obj(fields["coordinator"])
	if system = coordinatorOverride(system); system != "" {
		m["system"] = raw(system)
	} else if _, present := m["system"]; present {
		delete(m, "system")
	} else {
		return
	}
	putObject(fields, "coordinator", m, depth)
}

// putServers changes only supplied layers that differ from their saved values.
func putServers(fields object, original json.RawMessage, updates, current map[string]Server) {
	m := obj(fields["servers"])
	opened := obj(original)
	changed := fields["servers"] == nil
	for k, v := range updates {
		if !ValidServerKey(k) {
			continue
		}
		old, exists := current[k]
		next := v
		next.CoordinatorSystem = coordinatorOverride(v.CoordinatorSystem)
		next.Agents = make(map[string]Agent, len(old.Agents)+len(v.Agents))
		maps.Copy(next.Agents, old.Agents)
		maps.Copy(next.Agents, v.Agents)
		if next.Presets == nil {
			next.Presets = old.Presets
		}
		entry := obj(m[k])
		// Also clear an explicitly stored default when this layer is saved.
		hasSystem := obj(entry["coordinator"])["system"] != nil
		if exists && old.Equal(next) && (v.Presets == nil || samePresets(v.Presets, old.Presets)) &&
			(!hasSystem || next.CoordinatorSystem != "") {
			continue
		}
		putCoordinator(entry, next.CoordinatorSystem, 3)
		putAgents(entry, v.Agents, 3)
		if v.Presets != nil && !samePresets(old.Presets, v.Presets) {
			presets := mergePresetEntries(obj(opened[k])["presets"], v.Presets, 4)
			entry["presets"] = rawArray(presets, 3)
		}
		putArray(entry, "quick", v.Quick)
		sub := obj(entry["subagents"])
		putVisibility(sub, "visibility", v.Visibility, 4)
		putVisibility(sub, "visibilityKept", v.VisibilityKept, 4)
		putObject(entry, "subagents", sub, 3)
		// An empty entry stays: the server was given the defaults.
		m[k] = rawObject(entry, 2)
		changed = true
	}
	if changed {
		fields["servers"] = rawObject(m, 1)
	}
}
