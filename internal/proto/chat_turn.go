package proto

import (
	"path"
	"regexp"
)

// chat.turnChanges and chat.turnFile (§6.18, ADR-0040): a turn's files from
// before the turn to now, the earlier side worked out from the record.
const (
	MethodChatTurnChanges = "chat.turnChanges"
	MethodChatTurnFile    = "chat.turnFile"
)

// Limits of §6.18: files a chat.turnChanges asks about, and changes given
// for one file.
const (
	MaxChatTurnFiles   = 200
	MaxChatTurnChanges = 256
)

// The statuses of a turn's file (§6.18).
const (
	ChatTurnAdded     = "added"
	ChatTurnDeleted   = "deleted"
	ChatTurnModified  = "modified"
	ChatTurnUnchanged = "unchanged"
	ChatTurnUnknown   = "unknown"
)

// chatFileIdentity is the record's identity as chat.rows gives it: device
// and inode.
var chatFileIdentity = regexp.MustCompile(`^[0-9]{1,20}:[0-9]{1,20}$`)

// ChatTurnChange is a call that changed a file: its toolResult row's offset
// and toolId.
type ChatTurnChange struct {
	Offset int64  `json:"offset"`
	ToolID string `json:"toolId"`
}

// ChatTurnFileSpec is a file a turn changed and the calls that did, in the
// record's order.
type ChatTurnFileSpec struct {
	Path    string           `json:"path"`
	Changes []ChatTurnChange `json:"changes"`
}

// ChatTurnChangesParams ask for the lines a turn's files gained and lost
// since before the turn, the record named as chat.subscribe names it.
type ChatTurnChangesParams struct {
	Agent  string             `json:"agent"`
	Record string             `json:"record"`
	File   string             `json:"file"`
	Files  []ChatTurnFileSpec `json:"files"`
}

func (p *ChatTurnChangesParams) Validate() *Error {
	if !validChatTurnRecord(p.Agent, p.Record, p.File) || len(p.Files) == 0 || len(p.Files) > MaxChatTurnFiles {
		return Errorf(CodeInvalidParams, "invalid chat turn parameters")
	}
	seen := make(map[string]bool, len(p.Files))
	for _, f := range p.Files {
		if seen[f.Path] || !validChatTurnFile(f.Path, f.Changes) {
			return Errorf(CodeInvalidParams, "invalid chat turn parameters")
		}
		seen[f.Path] = true
	}
	return nil
}

// ChatTurnChangesResult has a file for each one asked about, in their order.
type ChatTurnChangesResult struct {
	Files []ChatTurnFileChange `json:"files"`
}

// ChatTurnFileChange is how a turn's file stands now against before the
// turn. Additions and Deletions come together, where they can be counted.
type ChatTurnFileChange struct {
	Path      string `json:"path"`
	Status    string `json:"status"`
	Additions *int   `json:"additions,omitempty"`
	Deletions *int   `json:"deletions,omitempty"`
	Binary    bool   `json:"binary,omitempty"`
}

// ChatTurnFileParams ask for one of a turn's files, before the turn and now.
type ChatTurnFileParams struct {
	Agent   string           `json:"agent"`
	Record  string           `json:"record"`
	File    string           `json:"file"`
	Path    string           `json:"path"`
	Changes []ChatTurnChange `json:"changes"`
}

func (p *ChatTurnFileParams) Validate() *Error {
	if !validChatTurnRecord(p.Agent, p.Record, p.File) || !validChatTurnFile(p.Path, p.Changes) {
		return Errorf(CodeInvalidParams, "invalid chat turn parameters")
	}
	return nil
}

// ChatTurnFileResult is a turn's file before the turn (Old) and now (New),
// nil where it did not exist, as git.fileVersions gives two versions.
// Unknown says the earlier side could not be worked out; Old is nil then.
type ChatTurnFileResult struct {
	Old       *string `json:"old"`
	New       *string `json:"new"`
	Binary    bool    `json:"binary"`
	Truncated bool    `json:"truncated"`
	Unknown   bool    `json:"unknown,omitempty"`
}

func validChatTurnRecord(agent, record, file string) bool {
	return ValidAgentKind(agent) && validAbsolutePath(record) && path.Clean(record) == record && chatFileIdentity.MatchString(file)
}

func validChatTurnFile(name string, changes []ChatTurnChange) bool {
	if !validAbsolutePath(name) || path.Clean(name) != name || len(changes) == 0 || len(changes) > MaxChatTurnChanges {
		return false
	}
	for _, c := range changes {
		if c.Offset < 0 || c.ToolID == "" || len(c.ToolID) > MaxChatToolBytes {
			return false
		}
	}
	return true
}
