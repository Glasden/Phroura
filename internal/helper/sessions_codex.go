package helper

import (
	"bytes"
	"encoding/json"
	"os"
	"path"
	"time"

	"phroura/internal/proto"
)

type codexSessionMeta struct {
	ID             string          `json:"id"`
	CWD            string          `json:"cwd"`
	Timestamp      string          `json:"timestamp"`
	Source         json.RawMessage `json:"source"`
	ParentThreadID json.RawMessage `json:"parent_thread_id"`
	// The account and user the conversation was begun by (usage.read,
	// ADR-0099), raw: a field of another type must not cost the session.
	CreatorAccountID json.RawMessage `json:"creator_account_id"`
	CreatorUserID    json.RawMessage `json:"creator_user_id"`
}

func codexSession(head []byte, mtime time.Time) sessionRecord {
	kind, m, ok := codexMetaLine(head)
	if !ok || kind != "session_meta" || !proto.ValidAgentSessionID(m.ID) || !path.IsAbs(m.CWD) {
		return sessionRecord{}
	}
	var source, parent string
	json.Unmarshal(m.Source, &source)
	json.Unmarshal(m.ParentThreadID, &parent)
	if bytes.HasPrefix(bytes.TrimSpace(m.Source), []byte{'{'}) || source == "exec" || source == "mcp" || parent != "" {
		return sessionRecord{}
	}
	started := sessionTime(m.Timestamp)
	if started.IsZero() {
		started = mtime
	}
	return sessionRecord{value: proto.AgentSession{
		ID: m.ID, CWD: m.CWD, StartedAt: sessionStamp(started), UpdatedAt: sessionStamp(mtime),
	}, updated: mtime}
}

// codexMetaLine reads the first line of head, the first sessionWindow bytes
// of a record or fewer: its type and, where it is the record's
// session_meta, its payload. A line the window cuts gives what
// codexMetaPrefix finds; a shorter one that is not JSON, nothing.
func codexMetaLine(head []byte) (string, codexSessionMeta, bool) {
	if end := bytes.IndexByte(head, '\n'); end >= 0 {
		head = head[:end]
	}
	var row struct {
		Type    string           `json:"type"`
		Payload codexSessionMeta `json:"payload"`
	}
	if len(head) > sessionWindow {
		row.Type, row.Payload = codexMetaPrefix(head[:min(len(head), sessionWindow)])
	} else if json.Unmarshal(head, &row) != nil {
		if len(head) < sessionWindow {
			return "", codexSessionMeta{}, false
		}
		row.Type, row.Payload = codexMetaPrefix(head)
	}
	return row.Type, row.Payload, true
}

// session_meta can begin with a line larger than our read window. Walk the
// envelope and payload tokens, keeping only complete fields before the large
// base_instructions value. A missing suffix must not lose preceding metadata.
func codexMetaPrefix(prefix []byte) (kind string, m codexSessionMeta) {
	d := json.NewDecoder(bytes.NewReader(prefix))
	if token, err := d.Token(); err != nil || token != json.Delim('{') {
		return
	}
	for d.More() {
		key, err := d.Token()
		if err != nil {
			return
		}
		switch key {
		case "type":
			if d.Decode(&kind) != nil {
				return
			}
		case "payload":
			if token, err := d.Token(); err != nil || token != json.Delim('{') {
				return
			}
			for d.More() {
				key, err := d.Token()
				if err != nil || key == "base_instructions" {
					return
				}
				var target any
				switch key {
				case "id":
					target = &m.ID
				case "cwd":
					target = &m.CWD
				case "timestamp":
					target = &m.Timestamp
				case "source":
					target = &m.Source
				case "parent_thread_id":
					target = &m.ParentThreadID
				case "creator_account_id":
					target = &m.CreatorAccountID
				case "creator_user_id":
					target = &m.CreatorUserID
				default:
					target = new(json.RawMessage)
				}
				if d.Decode(target) != nil {
					return
				}
			}
			if _, err := d.Token(); err != nil {
				return
			}
		default:
			var ignored json.RawMessage
			if d.Decode(&ignored) != nil {
				return
			}
		}
	}
	return
}

func (s *sessionScan) codexTitles(root string) map[string]string {
	titles := make(map[string]string)
	for id, title := range s.codexIndex(path.Join(root, "history.jsonl"), false) {
		titles[id] = title
	}
	for id, title := range s.codexIndex(path.Join(root, "session_index.jsonl"), true) {
		if title != "" {
			titles[id] = title
		}
	}
	return titles
}

func (s *sessionScan) codexIndex(name string, threadNames bool) map[string]string {
	if s.ctx.Err() != nil {
		return nil
	}
	info, err := os.Lstat(name)
	if err != nil || !info.Mode().IsRegular() {
		return nil
	}
	if entry, ok := s.cached(name, info); ok && entry.kind == path.Base(name) {
		return entry.titles
	}
	_, data, ok := s.readWindows(name, info.Size(), sessionIndexWindow, false)
	if !ok {
		return nil
	}
	titles := make(map[string]string)
	for line := range bytes.SplitSeq(data, []byte{'\n'}) {
		if s.ctx.Err() != nil {
			return titles // partial reads are never cached
		}
		var row struct {
			ID         string  `json:"id"`
			ThreadName *string `json:"thread_name"`
			SessionID  string  `json:"session_id"`
			Text       *string `json:"text"`
		}
		if json.Unmarshal(line, &row) != nil {
			continue
		}
		if threadNames {
			if proto.ValidAgentSessionID(row.ID) && row.ThreadName != nil {
				titles[row.ID] = proto.SessionTitle(*row.ThreadName)
			}
		} else if _, exists := titles[row.SessionID]; !exists && proto.ValidAgentSessionID(row.SessionID) && row.Text != nil {
			titles[row.SessionID] = proto.SessionTitle(*row.Text)
		}
	}
	s.store(name, info, sessionCacheEntry{kind: path.Base(name), titles: titles})
	return titles
}
