package proto

import "strings"

const (
	MethodChatSearch     = "chat.search"
	MethodSessionsSearch = "sessions.search"

	ChatSearchConversation     = "conversation"
	ChatSearchAll              = "all"
	DefaultChatSearchHits      = 50
	MaxChatSearchHits          = 200
	DefaultSessionsSearchLimit = 20
	MaxSessionsSearchLimit     = 100
)

// ChatSearchParams searches complete records of an open Chat subscription (§6.28).
type ChatSearchParams struct {
	SubscriptionID string `json:"subscriptionId"`
	Text           string `json:"text"`
	Scope          string `json:"scope,omitempty"`
	Before         *int64 `json:"before,omitempty"`
	MaxHits        int    `json:"maxHits,omitempty"`
}

func (p *ChatSearchParams) Validate() *Error {
	if !chatID.MatchString(p.SubscriptionID) || p.Before != nil && *p.Before < 0 ||
		p.MaxHits < 0 || p.MaxHits > MaxChatSearchHits {
		return Errorf(CodeInvalidParams, "invalid chat search parameters")
	}
	return validateChatSearch(p.Text, p.Scope)
}

func (p ChatSearchParams) HitLimit() int {
	if p.MaxHits == 0 {
		return DefaultChatSearchHits
	}
	return p.MaxHits
}

type ChatSearchHit struct {
	Offset int64  `json:"offset"`
	Index  int    `json:"index"`
	At     string `json:"at,omitempty"`
	Kind   string `json:"kind"`
	Tool   string `json:"tool,omitempty"`
	Before string `json:"before"`
	Match  string `json:"match"`
	After  string `json:"after"`
}

type ChatSearchResult struct {
	Hits  []ChatSearchHit `json:"hits"`
	Start int64           `json:"start"`
	End   int64           `json:"end"`
}

// SessionsSearchParams searches transcripts of the supported session agents (§6.28).
type SessionsSearchParams struct {
	Text   string              `json:"text"`
	Scope  string              `json:"scope,omitempty"`
	Since  string              `json:"since,omitempty"`
	Before string              `json:"before,omitempty"`
	Limit  int                 `json:"limit,omitempty"`
	Roots  map[string][]string `json:"roots,omitempty"`
	Agents []string            `json:"agents,omitempty"`
	Cursor string              `json:"cursor,omitempty"`
}

func (p *SessionsSearchParams) Validate() *Error {
	if err := validateChatSearch(p.Text, p.Scope); err != nil {
		return err
	}
	if p.Before != "" && !validRFC3339(p.Before) || p.Limit < 0 || p.Limit > MaxSessionsSearchLimit {
		return Errorf(CodeInvalidParams, "invalid sessions search parameters")
	}
	for _, agent := range p.Agents {
		if !sessionSearchAgent(agent) {
			return Errorf(CodeInvalidParams, "unknown search agent")
		}
	}
	for agent := range p.Roots {
		if !sessionSearchAgent(agent) {
			return Errorf(CodeInvalidParams, "invalid roots")
		}
	}
	return (&SessionsListParams{Since: p.Since, Roots: p.Roots}).Validate()
}

func (p SessionsSearchParams) ListLimit() int {
	if p.Limit == 0 {
		return DefaultSessionsSearchLimit
	}
	return p.Limit
}

type SessionsSearchConversation struct {
	AgentSession
	Hits []ChatSearchHit `json:"hits"`
	More bool            `json:"more"`
}

type SessionsSearchResult struct {
	Conversations []SessionsSearchConversation `json:"conversations"`
	Next          string                       `json:"next,omitempty"`
	// Reached comes with Next: the modification time of the last record the
	// page searched, so the client can say how far back it got.
	Reached string `json:"reached,omitempty"`
}

func sessionSearchAgent(agent string) bool {
	spec, ok := LookupAgent(agent)
	return ok && spec.ChatSearch
}

func validateChatSearch(text, scope string) *Error {
	if !validSearchText(text) || strings.TrimSpace(text) == "" {
		return Errorf(CodeInvalidParams, "invalid search text")
	}
	if scope != "" && scope != ChatSearchConversation && scope != ChatSearchAll {
		return Errorf(CodeInvalidParams, "invalid search scope")
	}
	return nil
}
