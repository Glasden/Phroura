package proto

import (
	"regexp"
	"slices"
)

const MaxChatModels = 64

type ChatModelsParams struct {
	SubscriptionID string `json:"subscriptionId"`
	Session        string `json:"session"`
}

func (p *ChatModelsParams) Validate() *Error {
	if !chatID.MatchString(p.SubscriptionID) || !validTarget(p.Session) {
		return Errorf(CodeInvalidParams, "invalid chat model catalog parameters")
	}
	return nil
}

type ChatModelsResult struct {
	Models []ChatModelOption `json:"models"`
}

type ChatModelOption struct {
	ID            string   `json:"id"`
	Name          string   `json:"name,omitempty"`
	Efforts       []string `json:"efforts"`
	DefaultEffort string   `json:"defaultEffort,omitempty"`
}

var codexChatModelID = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9._:/-]*$`)

// ValidCodexChatModelID reports whether id can be a single /model argument.
func ValidCodexChatModelID(id string) bool {
	return len(id) <= MaxChatModelIDBytes && codexChatModelID.MatchString(id)
}

// ValidChatModelName validates the optional display name in a model catalog.
func ValidChatModelName(name string) bool {
	return len(name) <= MaxChatModelNameBytes && !hasControl(name)
}

func (m ChatModelOption) Valid() bool {
	if !ValidCodexChatModelID(m.ID) || !ValidChatModelName(m.Name) || len(m.Efforts) == 0 {
		return false
	}
	for i, effort := range m.Efforts {
		if !ValidCodexChatEffort(effort) || slices.Contains(m.Efforts[:i], effort) {
			return false
		}
	}
	return m.DefaultEffort == "" || slices.Contains(m.Efforts, m.DefaultEffort)
}

func (r ChatModelsResult) Valid() bool {
	if r.Models == nil || len(r.Models) > MaxChatModels {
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
