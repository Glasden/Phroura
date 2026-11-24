package proto

import (
	"path"
	"regexp"
	"unicode"
	"unicode/utf8"
)

// The swarm message board (§6.38, ADR-0110): read-only, agy's /swarm.
const (
	MethodSwarmSubscribe   = "swarm.subscribe"
	MethodSwarmUnsubscribe = "swarm.unsubscribe"
	MethodSwarmHistory     = "swarm.history"
	NotifySwarmPosts       = "swarm.posts"

	// MaxSwarmSubscriptions is the most a serve holds at once.
	MaxSwarmSubscriptions = 8
	// MaxSwarmResetPosts is the most a reset carries; more new posts at once are
	// sent as a reset too.
	MaxSwarmResetPosts       = 300
	MaxSwarmHistoryLimit     = 200
	DefaultSwarmHistoryLimit = 100
	MaxSwarmPostAgentBytes   = 64
	MaxSwarmPostTextBytes    = 16 << 10
	// MaxSwarmPostsBytes bounds the encoded posts of one event or history result.
	MaxSwarmPostsBytes = 768 << 10
	// MaxSwarmLineBytes: a longer line of board.jsonl is skipped.
	MaxSwarmLineBytes = 64 << 10
)

var (
	swarmID       = regexp.MustCompile(`^sw_[0-9A-Za-z_-]{1,64}$`)
	swarmPostKind = regexp.MustCompile(`^[a-z_]{1,32}$`)
)

// ValidSwarmID reports whether s can name a swarm board subscription.
func ValidSwarmID(s string) bool { return swarmID.MatchString(s) }

// SwarmPost is one post of a swarm's board. Last of ChatSwarm is one too,
// without Kind and with the first line of the text only.
type SwarmPost struct {
	Seq       int64  `json:"seq"`
	Agent     string `json:"agent"`
	Kind      string `json:"kind,omitempty"`
	Time      string `json:"time,omitempty"`
	Text      string `json:"text"`
	Truncated bool   `json:"truncated,omitempty"`
}

// Valid is what a receiver holds a post to (§6.38).
func (p SwarmPost) Valid() bool {
	return p.Seq > 0 && p.Agent != "" && validChatText(p.Agent, MaxSwarmPostAgentBytes) &&
		(p.Kind == "" || swarmPostKind.MatchString(p.Kind)) && (p.Time == "" || validChatAgentTime(p.Time)) && ValidSwarmText(p.Text, MaxSwarmPostTextBytes)
}

// ValidSwarmText: valid UTF-8 within limit, without control characters other
// than newline and tab.
func ValidSwarmText(s string, limit int) bool {
	if len(s) > limit || !utf8.ValidString(s) {
		return false
	}
	for _, r := range s {
		if unicode.IsControl(r) && r != '\n' && r != '\t' {
			return false
		}
	}
	return true
}

// SwarmSubscribeParams name the coordinator's main record, as subagents.subscribe's do.
type SwarmSubscribeParams struct {
	SubscriptionID string `json:"subscriptionId"`
	Agent          string `json:"agent"`
	Path           string `json:"path"`
}

func (p *SwarmSubscribeParams) Validate() *Error {
	if !ValidSwarmID(p.SubscriptionID) || !ValidAgentKind(p.Agent) || !validAbsolutePath(p.Path) || path.Clean(p.Path) != p.Path {
		return Errorf(CodeInvalidParams, "invalid swarm subscription parameters")
	}
	return nil
}

type SwarmUnsubscribeParams struct {
	SubscriptionID string `json:"subscriptionId"`
}

func (p *SwarmUnsubscribeParams) Validate() *Error {
	if !ValidSwarmID(p.SubscriptionID) {
		return Errorf(CodeInvalidParams, "invalid swarm subscription ID")
	}
	return nil
}

// SwarmHistoryParams ask for the posts before seq Before; Limit 0 is the default.
type SwarmHistoryParams struct {
	SubscriptionID string `json:"subscriptionId"`
	Before         int64  `json:"before"`
	Limit          int    `json:"limit,omitempty"`
}

func (p *SwarmHistoryParams) Validate() *Error {
	if !ValidSwarmID(p.SubscriptionID) || p.Before <= 0 || p.Limit < 0 || p.Limit > MaxSwarmHistoryLimit {
		return Errorf(CodeInvalidParams, "invalid swarm history parameters")
	}
	return nil
}

// SwarmHistoryResult: the posts in the board's order, and how many older ones
// are left.
type SwarmHistoryResult struct {
	Posts []SwarmPost `json:"posts"`
	More  int         `json:"more"`
}

func (r *SwarmHistoryResult) Validate() *Error {
	if r.Posts == nil || r.More < 0 || !validSwarmPosts(r.Posts) {
		return Errorf(CodeInvalidParams, "invalid swarm history result")
	}
	return nil
}

// SwarmPostsParams: a reset replaces what the terminal had and says how many
// older posts it left out; otherwise the posts follow what came before.
type SwarmPostsParams struct {
	SubscriptionID string      `json:"subscriptionId"`
	Reset          bool        `json:"reset,omitempty"`
	More           *int        `json:"more,omitempty"`
	Posts          []SwarmPost `json:"posts"`
}

func (p *SwarmPostsParams) Validate() *Error {
	if !ValidSwarmID(p.SubscriptionID) || p.Posts == nil || p.Reset != (p.More != nil) || p.More != nil && *p.More < 0 ||
		!p.Reset && len(p.Posts) == 0 || !validSwarmPosts(p.Posts) {
		return Errorf(CodeInvalidParams, "invalid swarm posts event")
	}
	return nil
}

func validSwarmPosts(posts []SwarmPost) bool {
	for _, post := range posts {
		if !post.Valid() {
			return false
		}
	}
	return true
}
