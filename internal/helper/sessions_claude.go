package helper

import (
	"bytes"
	"encoding/json"
	"path"
	"strings"
	"time"

	"phroura/internal/proto"
)

type claudeSessionLine struct {
	Type        string `json:"type"`
	Entrypoint  string `json:"entrypoint"`
	CWD         string `json:"cwd"`
	Timestamp   string `json:"timestamp"`
	AITitle     string `json:"aiTitle"`
	Summary     string `json:"summary"`
	IsMeta      bool   `json:"isMeta"`
	IsSidechain bool   `json:"isSidechain"`
	Message     struct {
		Content json.RawMessage `json:"content"`
	} `json:"message"`
}

func claudeSession(name string, head, tail []byte, mtime time.Time) sessionRecord {
	id := strings.TrimSuffix(path.Base(name), ".jsonl")
	if !proto.ValidAgentSessionID(id) {
		return sessionRecord{}
	}
	var cwd, prompt, summary, aiTitle string
	var started, updated time.Time
	// A conversation only claude -p or the SDK wrote: what asked for them holds it.
	// Listed, each delegated task would be a row (codexSession's "exec"). One the
	// user had or came back to stays, even if a script resumed it too.
	headless, interactive := false, false
	entrypoint := func(row claudeSessionLine) {
		if strings.HasPrefix(row.Entrypoint, "sdk-") {
			headless = true
		} else if row.Entrypoint != "" {
			interactive = true
		}
	}
	for line := range bytes.SplitSeq(head, []byte{'\n'}) {
		var row claudeSessionLine
		if json.Unmarshal(line, &row) != nil {
			continue
		}
		entrypoint(row)
		if cwd == "" {
			cwd = row.CWD
		}
		if started.IsZero() {
			started = sessionTime(row.Timestamp)
		}
		if row.Type == "summary" {
			summary = row.Summary
		}
		if prompt == "" && row.Type == "user" && !row.IsMeta && !row.IsSidechain {
			text := claudeUserText(row.Message.Content)
			if !strings.HasPrefix(strings.TrimSpace(text), "<") {
				prompt = proto.SessionTitle(text)
			}
		}
	}
	if !path.IsAbs(cwd) {
		return sessionRecord{}
	}
	for line := range bytes.SplitSeq(tail, []byte{'\n'}) {
		var row claudeSessionLine
		if json.Unmarshal(line, &row) != nil {
			continue
		}
		entrypoint(row)
		if timestamp := sessionTime(row.Timestamp); !timestamp.IsZero() {
			updated = timestamp
		}
		switch row.Type {
		case "ai-title":
			aiTitle = row.AITitle
		case "summary":
			summary = row.Summary
		}
	}
	if headless && !interactive {
		return sessionRecord{}
	}
	if started.IsZero() {
		started = mtime
	}
	if updated.IsZero() {
		updated = mtime
	}
	title := proto.SessionTitle(aiTitle)
	if title == "" {
		title = proto.SessionTitle(summary)
	}
	if title == "" {
		title = prompt
	}
	return sessionRecord{value: proto.AgentSession{
		ID: id, CWD: cwd, Title: title,
		StartedAt: sessionStamp(started), UpdatedAt: sessionStamp(updated),
	}, updated: updated}
}

func claudeUserText(content json.RawMessage) string {
	var text string
	if json.Unmarshal(content, &text) == nil {
		return text
	}
	var blocks []struct {
		Type string `json:"type"`
		Text string `json:"text"`
	}
	if json.Unmarshal(content, &blocks) == nil {
		for _, block := range blocks {
			if block.Type == "text" {
				return block.Text
			}
		}
	}
	return ""
}
