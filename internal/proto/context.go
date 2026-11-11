package proto

import (
	"encoding/json"
	"slices"
	"strings"
)

const MethodAgentContext = "agent.context"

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
	Window        int  `json:"window"`
	CompactWindow int  `json:"compactWindow"`
	AutoCompact   bool `json:"autoCompact"`
	Threshold     *int `json:"threshold,omitempty"`
}

func (c *AgentContext) UnmarshalJSON(b []byte) error {
	if err := requireFields(b, "window", "compactWindow", "autoCompact"); err != nil {
		return err
	}
	type plain AgentContext
	var v plain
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
	*c = AgentContext(v)
	return nil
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
