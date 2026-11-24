package proto

import (
	"regexp"
	"slices"
)

// MethodAgentModels lists the models a kind offers on this server, for the
// preset editor (§6.27, ADR-0073).
const MethodAgentModels = "agent.models"

// Limits of agent.models (§6.27).
const (
	MaxAgentModels       = 64
	MaxAgentModelEfforts = 16
	MaxAgentModelTiers   = 8
)

var agentModelTier = regexp.MustCompile(`^[a-z_]{1,32}$`)

// ValidAgentModelTier is a service tier as a catalog names it (§6.27).
func ValidAgentModelTier(s string) bool { return agentModelTier.MatchString(s) }

func validAgentModelTiers(tiers []string) bool {
	if len(tiers) > MaxAgentModelTiers {
		return false
	}
	for i, tier := range tiers {
		if !ValidAgentModelTier(tier) || slices.Contains(tiers[:i], tier) {
			return false
		}
	}
	return true
}

type AgentModelsParams struct {
	Agent string `json:"agent"`
}

// Validate rejects a kind that is not registered; a registered kind without
// ModelCatalog is the handler's unsupported.
func (p *AgentModelsParams) Validate() *Error {
	if _, ok := LookupAgent(p.Agent); !ok {
		return Errorf(CodeInvalidParams, "agent is not a registered kind")
	}
	return nil
}

type AgentModelsResult struct {
	Models []AgentModelOption `json:"models"`
}

// AgentModelOption is one model of a catalog: an ID a preset's model can be,
// its untrusted display name, and the efforts it takes and the service tiers
// beyond the standard one it offers, where the agent says (ADR-0102).
type AgentModelOption struct {
	ID            string   `json:"id"`
	Name          string   `json:"name,omitempty"`
	Efforts       []string `json:"efforts,omitempty"`
	DefaultEffort string   `json:"defaultEffort,omitempty"`
	Tiers         []string `json:"tiers,omitempty"`
}

func (m AgentModelOption) Valid() bool {
	if !ValidPresetModel(m.ID) || !ValidChatModelName(m.Name) || m.Name == m.ID ||
		len(m.Efforts) > MaxAgentModelEfforts || !validAgentModelTiers(m.Tiers) {
		return false
	}
	for i, effort := range m.Efforts {
		if !ValidPresetEffort(effort) || slices.Contains(m.Efforts[:i], effort) {
			return false
		}
	}
	return m.DefaultEffort == "" || slices.Contains(m.Efforts, m.DefaultEffort)
}

func (r AgentModelsResult) Valid() bool {
	if r.Models == nil || len(r.Models) > MaxAgentModels {
		return false
	}
	seen := make(map[string]bool, len(r.Models))
	for _, model := range r.Models {
		if !model.Valid() || seen[model.ID] {
			return false
		}
		seen[model.ID] = true
	}
	return true
}

// claudeModelAliases are the aliases a Claude preset offers before what its
// cache adds (§6.27). Not "default": that is the account's model, which would
// override the user's own settings, and leaving the model out follows them.
var claudeModelAliases = []AgentModelOption{
	{ID: "opus", Name: "Opus"}, {ID: "fable", Name: "Fable"}, {ID: "sonnet", Name: "Sonnet"}, {ID: "haiku", Name: "Haiku"},
}

// ClaudeModelAliases returns the fixed aliases of Claude's catalog (§6.27).
func ClaudeModelAliases() []AgentModelOption { return slices.Clone(claudeModelAliases) }
