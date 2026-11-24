package helper

import (
	"encoding/json"
	"io"

	"phroura/internal/proto"
)

// Version 1 reads speed and the first session_meta's subagent. Version 2
// also reads delegation.
func (codexAgent) StatsExtractVersion() int { return 2 }

func (codexAgent) ReadStatsTitleRecord(scan *sessionScan, candidate sessionCandidate, ids map[string]bool) (sessionRecord, bool) {
	if id := statsCodexTranscript(candidate.name).Session; id != "" && !ids[id] {
		return sessionRecord{}, false
	}
	record := statsSummaryCodexRecord(scan, candidate)
	if ids[record.value.ID] {
		scan.describe(candidate, &record.value)
	}
	return record, true
}

// Codex titles are indexed separately. Use the sessions.list metadata decoder
// to identify the rollout, including exec and subagent records in the ledger.
func statsSummaryCodexRecord(scan *sessionScan, candidate sessionCandidate) sessionRecord {
	if entry, ok := scan.cached(candidate.name, candidate.info); ok && entry.kind == candidate.agent {
		return entry.record
	}
	f, err := openRegularFile(candidate.name)
	if err != nil {
		return sessionRecord{}
	}
	defer f.Close()
	if scan.cache.onRead != nil {
		scan.cache.onRead(candidate.name)
	}
	head, err := io.ReadAll(io.LimitReader(f, sessionWindow))
	if err != nil || scan.ctx.Err() != nil {
		return sessionRecord{}
	}
	kind, meta, ok := codexMetaLine(head)
	var record sessionRecord
	if ok && kind == "session_meta" && proto.ValidAgentSessionID(meta.ID) {
		record.value.ID, record.updated = meta.ID, candidate.info.ModTime()
	}
	scan.store(candidate.name, candidate.info, sessionCacheEntry{kind: candidate.agent, record: record})
	return record
}

func (codexAgent) StatsDelegatedPrompt(line []byte) (prompt string, request bool) {
	var row statsDelegatedPromptRow
	if json.Unmarshal(line, &row) != nil {
		return "", false
	}
	switch row.Type {
	case "token_usage_record":
		return "", true
	case "response_item":
		return statsSummaryCodexUserText(row.Payload), false
	}
	return "", false
}

func statsSummaryCodexUserText(payload json.RawMessage) string {
	var message struct {
		Type, Role string
		Content    json.RawMessage
	}
	if json.Unmarshal(payload, &message) != nil || message.Type != "message" || message.Role != "user" {
		return ""
	}
	var text string
	if json.Unmarshal(message.Content, &text) == nil {
		return text
	}
	var blocks []struct{ Type, Text string }
	if json.Unmarshal(message.Content, &blocks) == nil {
		for _, block := range blocks {
			if block.Type == "input_text" {
				return block.Text
			}
		}
	}
	return ""
}
