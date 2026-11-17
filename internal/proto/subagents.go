package proto

import (
	"path"
	"regexp"
)

// subagents.subscribe (§6.25, ADR-0067): what a conversation's subagents,
// workflows and delegation rounds are doing now, read as chat.rows reads its
// agents and delegations, without the record's lines.
const (
	MethodSubagentsSubscribe   = "subagents.subscribe"
	MethodSubagentsUnsubscribe = "subagents.unsubscribe"
	NotifySubagentsChanged     = "subagents.changed"
	// MaxSubagentsSubscriptions is the most a serve holds at once, apart from
	// Chat's.
	MaxSubagentsSubscriptions = 16
)

var subagentsID = regexp.MustCompile(`^sa_[0-9A-Za-z_-]{1,64}$`)

// ValidSubagentsID reports whether s can name a subagents subscription.
func ValidSubagentsID(s string) bool { return subagentsID.MatchString(s) }

// SubagentsSubscribeParams name a conversation's record, as chat.subscribe's
// first subscription does.
type SubagentsSubscribeParams struct {
	SubscriptionID string `json:"subscriptionId"`
	Agent          string `json:"agent"`
	Path           string `json:"path"`
}

func (p *SubagentsSubscribeParams) Validate() *Error {
	if !ValidSubagentsID(p.SubscriptionID) || !ValidAgentKind(p.Agent) || !validAbsolutePath(p.Path) || path.Clean(p.Path) != p.Path {
		return Errorf(CodeInvalidParams, "invalid subagents subscription parameters")
	}
	return nil
}

type SubagentsUnsubscribeParams struct {
	SubscriptionID string `json:"subscriptionId"`
}

func (p *SubagentsUnsubscribeParams) Validate() *Error {
	if !ValidSubagentsID(p.SubscriptionID) {
		return Errorf(CodeInvalidParams, "invalid subagents subscription ID")
	}
	return nil
}

// SubagentsChangedParams is the whole of both at once: one left out is none,
// not unchanged (§6.25).
type SubagentsChangedParams struct {
	SubscriptionID string           `json:"subscriptionId"`
	Agents         *ChatAgents      `json:"agents,omitempty"`
	Delegations    *ChatDelegations `json:"delegations,omitempty"`
}

func (p *SubagentsChangedParams) Validate() *Error {
	if !ValidSubagentsID(p.SubscriptionID) || p.Agents != nil && !p.Agents.Valid() || p.Delegations != nil && !p.Delegations.Valid() {
		return Errorf(CodeInvalidParams, "invalid subagents event")
	}
	return nil
}
