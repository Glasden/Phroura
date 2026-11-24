package helper

import (
	"bytes"
	"context"
	"encoding/json"
	"net/url"
	"os"
	"path"
	"regexp"
	"sort"
	"strings"
	"time"

	"phroura/internal/proto"
)

const agyMetadataLimit = 4 << 20

var agyUserPrefix = regexp.MustCompile(`^\{"step_index":[0-9]+,"source":"USER_EXPLICIT","type":"USER_INPUT"`)
var agyIndexFiles = [...]string{"cache/conversation_metadata.json", "cache/last_conversations.json", "history.jsonl"}

func (a agyAgent) FindTranscripts(s *sessionScan, root string, since time.Time) {
	// A transcript cache hit still keeps its index dependencies alive in the cache.
	for _, relative := range agyIndexFiles {
		s.seen[path.Join(root, "antigravity-cli", relative)] = true
	}
	s.readDir(path.Join(root, "antigravity-cli/brain"), func(dir os.DirEntry) {
		if !dir.IsDir() {
			return
		}
		name := agyTranscript(root, dir.Name())
		if name == "" {
			return
		}
		s.readDir(path.Dir(name), func(entry os.DirEntry) {
			if entry.Name() == path.Base(name) {
				s.addCandidate(name, root, a.Kind(), entry, since)
			}
		})
	})
}

func (agyAgent) ReadTranscript(s *sessionScan, c sessionCandidate) (sessionRecord, bool) {
	head, _, ok := s.readWindows(c.name, c.info.Size(), sessionWindow, true)
	if !ok {
		return sessionRecord{}, false
	}
	if !agyUserPrefix.Match(head) {
		return sessionRecord{}, true
	}
	first, _, complete := bytes.Cut(head, []byte{'\n'})
	if (complete || len(head) < sessionWindow) && !json.Valid(first) {
		return sessionRecord{}, true
	}
	at, content := agyFirstInput(head, first)
	// A workflow's agent, not a conversation of the user's (ADR-0110).
	if agyWorkflowAgentRequest(content) {
		return sessionRecord{}, true
	}
	id := path.Base(path.Dir(path.Dir(path.Dir(c.name))))
	meta := s.agySessionIndexes(c.root)[id]
	if !path.IsAbs(meta.CWD) {
		return sessionRecord{}, false
	}
	return agySessionRecord(id, meta, at, content, c.info.ModTime()), true
}

// agyWorkflowAgentSuffix is what agy 1.5.16 ends the request of a workflow's
// agent with (§6.7, ADR-0110).
const agyWorkflowAgentSuffix = "\n\nWhen you are done, call the finish tool with your result."

// agyWorkflowAgentRequest: the first user request ends with the workflow agent's
// sentence. A request cut by the read window does not, and is listed.
func agyWorkflowAgentRequest(content string) bool {
	return strings.HasSuffix(agyEnvelope(content, "USER_REQUEST"), agyWorkflowAgentSuffix)
}

// agyFirstInput decodes only the complete fields of the first line before the
// potentially huge user content.
func agyFirstInput(head, first []byte) (at, content string) {
	d := json.NewDecoder(bytes.NewReader(first))
	_, _ = d.Token()
	for d.More() {
		key, err := d.Token()
		if err != nil {
			break
		}
		switch key {
		case "created_at":
			if d.Decode(&at) != nil {
				break
			}
		case "content":
			offset := d.InputOffset()
			if d.Decode(&content) != nil {
				// Recover a complete JSON string prefix from a window ending inside a
				// long prompt. At most six bytes can be an unfinished JSON escape.
				raw := bytes.TrimLeft(head[offset:], ": \t\r\n")
				for trim := 0; trim <= 6 && trim < len(raw); trim++ {
					prefix := append(bytes.Clone(raw[:len(raw)-trim]), '"')
					if json.Unmarshal(prefix, &content) == nil {
						break
					}
				}
			}
		default:
			var ignored json.RawMessage
			if d.Decode(&ignored) != nil {
				return at, content
			}
		}
	}
	return at, content
}

func agySessionRecord(id string, meta proto.AgentSession, at, content string, mtime time.Time) sessionRecord {
	started := sessionTime(at)
	if started.IsZero() {
		started = mtime
	}
	if meta.Title == "" {
		text := agyEnvelope(content, "USER_REQUEST")
		if text == "" {
			// A long user request may end beyond the prefix window.
			if _, tail, ok := strings.Cut(content, "<USER_REQUEST>"); ok {
				text = tail
			}
		}
		meta.Title = proto.SessionTitle(text)
	}
	meta.ID = id
	meta.StartedAt = sessionStamp(started)
	meta.UpdatedAt = sessionStamp(mtime)
	return sessionRecord{value: meta, updated: mtime}
}

func (s *sessionScan) agySessionIndexes(root string) map[string]proto.AgentSession {
	key := path.Join(root, "antigravity-cli")
	if merged, ok := s.indexes[key]; ok {
		return merged
	}
	merged := make(map[string]proto.AgentSession)
	for _, relative := range agyIndexFiles {
		name := path.Join(key, relative)
		for id, value := range s.agySessionIndex(name) {
			current := merged[id]
			if current.CWD == "" {
				current.CWD = value.CWD
			}
			if current.Title == "" {
				current.Title = value.Title
			}
			merged[id] = current
		}
	}
	s.indexes[key] = merged
	return merged
}

// Chat owns a separate cache because its subscription worker can read the
// indexes concurrently with sessions.list.
func agySessionWorkspace(ctx context.Context, root, id string, cache *sessionCache) string {
	scan := sessionScan{ctx: ctx, cache: cache, seen: make(map[string]bool)}
	return scan.agySessionIndexes(root)[id].CWD
}

func (s *sessionScan) agySessionIndex(name string) map[string]proto.AgentSession {
	if s.indexes == nil {
		s.indexes = make(map[string]map[string]proto.AgentSession)
	}
	if values, ok := s.indexes[name]; ok {
		return values
	}
	// Remember absent and unreadable indexes for this scan too.
	s.indexes[name] = nil
	if s.ctx.Err() != nil {
		return nil
	}
	info, err := os.Lstat(name)
	if err != nil || !info.Mode().IsRegular() {
		return nil
	}
	if entry, ok := s.cached(name, info); ok && entry.kind == "conversation-index" {
		s.indexes[name] = entry.sessions
		return entry.sessions
	}
	values := make(map[string]proto.AgentSession)
	tail := path.Base(name) == "history.jsonl"
	if tail || info.Size() <= agyMetadataLimit {
		window := agyMetadataLimit
		if tail {
			window = sessionIndexWindow
		}
		head, data, ok := s.readWindows(name, info.Size(), window, !tail)
		if !ok {
			return nil
		}
		if !tail {
			data = head
		}
		switch path.Base(name) {
		case "conversation_metadata.json":
			var index struct {
				Conversations map[string]json.RawMessage `json:"conversations"`
			}
			if json.Unmarshal(data, &index) == nil {
				for id, raw := range index.Conversations {
					if s.ctx.Err() != nil {
						return nil
					}
					var row struct {
						Summary struct {
							WorkspaceURIs []string
							Title         string
							Preview       string
						} `json:"summary"`
					}
					if !agyUUID.MatchString(id) || json.Unmarshal(raw, &row) != nil {
						continue
					}
					value := proto.AgentSession{Title: proto.SessionTitle(row.Summary.Title)}
					if value.Title == "" {
						value.Title = proto.SessionTitle(row.Summary.Preview)
					}
					if len(row.Summary.WorkspaceURIs) > 0 {
						if uri, ok := strings.CutPrefix(row.Summary.WorkspaceURIs[0], "file://"); ok {
							if cwd, err := url.PathUnescape(uri); err == nil && path.IsAbs(cwd) {
								value.CWD = cwd
							}
						}
					}
					values[id] = value
				}
			}
		case "last_conversations.json":
			var index map[string]string
			if json.Unmarshal(data, &index) == nil {
				// Stable selection if the same conversation occurs in several workspaces.
				workspaces := make([]string, 0, len(index))
				for cwd := range index {
					workspaces = append(workspaces, cwd)
				}
				sort.Strings(workspaces)
				for _, cwd := range workspaces {
					if s.ctx.Err() != nil {
						return nil
					}
					id := index[cwd]
					if agyUUID.MatchString(id) && path.IsAbs(cwd) && values[id].CWD == "" {
						values[id] = proto.AgentSession{CWD: cwd}
					}
				}
			}
		case "history.jsonl":
			for line := range bytes.SplitSeq(data, []byte{'\n'}) {
				if s.ctx.Err() != nil {
					return nil
				}
				var row struct {
					ID        string `json:"conversationId"`
					Workspace string `json:"workspace"`
				}
				if json.Unmarshal(line, &row) == nil && agyUUID.MatchString(row.ID) {
					value := proto.AgentSession{}
					if path.IsAbs(row.Workspace) {
						value.CWD = row.Workspace
					}
					values[row.ID] = value
				}
			}
		}
	}
	s.indexes[name] = values
	if s.ctx.Err() == nil {
		s.store(name, info, sessionCacheEntry{kind: "conversation-index", sessions: values})
	}
	return values
}
