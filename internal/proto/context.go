package proto

import (
	"encoding/json"
	"slices"
	"strings"
	"unicode/utf8"
)

const MethodAgentContext = "agent.context"

const (
	MaxContextCategories        = 24
	MaxContextCategoryNameBytes = 64
	ContextCategoryUsed         = "used"
	ContextCategoryFree         = "free"
	ContextCategoryBuffer       = "buffer"
	ContextCategoryDeferred     = "deferred"
)

// AgentContextParams reports Claude's own compaction settings (protocol §5.5).
type AgentContextParams struct {
	Agent   ContextAgent `json:"agent"`
	Context AgentContext `json:"context"`
}

type ContextAgent struct {
	Kind      string `json:"kind"`
	SessionID string `json:"sessionId"`
}

type AgentContext struct {
	Window        int               `json:"window"`
	CompactWindow int               `json:"compactWindow"`
	AutoCompact   bool              `json:"autoCompact"`
	Threshold     *int              `json:"threshold,omitempty"`
	Categories    []ContextCategory `json:"categories,omitempty"`
}

// ContextCategory is one part of Claude's context breakdown, in Claude's order.
type ContextCategory struct {
	Name   string `json:"name"`
	Tokens int    `json:"tokens"`
	Kind   string `json:"kind"`
}

func (c *AgentContext) UnmarshalJSON(b []byte) error {
	if err := requireFields(b, "window", "compactWindow", "autoCompact"); err != nil {
		return err
	}
	type plain AgentContext
	var v struct {
		plain
		Categories json.RawMessage `json:"categories"`
	}
	if err := json.Unmarshal(b, &v); err != nil {
		return err
	}
	var fields map[string]json.RawMessage
	if err := json.Unmarshal(b, &fields); err != nil {
		return err
	}
	for key := range fields {
		if strings.EqualFold(key, "threshold") && (!v.AutoCompact || v.Threshold == nil) {
			return Errorf(CodeInvalidParams, "threshold requires autoCompact")
		}
	}
	*c = AgentContext(v.plain)
	c.Categories = decodeContextCategories(v.Categories)
	return nil
}

func decodeContextCategories(raw json.RawMessage) []ContextCategory {
	var items []struct {
		Name   string `json:"name"`
		Tokens *int   `json:"tokens"`
		Kind   string `json:"kind"`
	}
	if !utf8.Valid(raw) || json.Unmarshal(raw, &items) != nil || len(items) > MaxContextCategories {
		return nil
	}
	var categories []ContextCategory
	for _, item := range items {
		if len(item.Name) == 0 || len(item.Name) > MaxContextCategoryNameBytes ||
			item.Tokens == nil || *item.Tokens < 0 || *item.Tokens > MaxChatContextTokens || item.Kind == "" {
			return nil
		}
		switch item.Kind {
		case ContextCategoryUsed, ContextCategoryFree, ContextCategoryBuffer, ContextCategoryDeferred:
			categories = append(categories, ContextCategory{Name: item.Name, Tokens: *item.Tokens, Kind: item.Kind})
		}
	}
	return categories
}

func (p *AgentContextParams) Validate() *Error {
	// Only an agent with Phroura's plugin among its setup targets reports this.
	spec, ok := LookupAgent(p.Agent.Kind)
	if !ok || !slices.ContainsFunc(spec.SetupFiles, func(f SetupFile) bool { return f.Kind == SetupPlugin }) || !ValidAgentSessionID(p.Agent.SessionID) {
		return Errorf(CodeInvalidParams, "context needs a Claude session ID")
	}
	c := p.Context
	valid := func(n int) bool { return n >= 1 && n <= MaxChatContextTokens }
	if !valid(c.Window) || !valid(c.CompactWindow) || c.AutoCompact != (c.Threshold != nil) || c.Threshold != nil && !valid(*c.Threshold) {
		return Errorf(CodeInvalidParams, "invalid context settings")
	}
	return nil
}
