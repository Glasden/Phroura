package helper

import (
	"encoding/json"
	"os"
	"path"
	"strings"
	"time"
)

func (claudeAgent) NormalizeStatsOTelSpeed(speed string) string {
	return statsClaudeOTelSpeed(speed)
}

// Version 1 reads the account and delegation.
func (claudeAgent) StatsExtractVersion() int { return 1 }

func (a claudeAgent) FindStatsTitleCandidates(scan *sessionScan, root string, ids map[string]bool) {
	base := path.Join(root, "projects")
	scan.readDir(base, func(dir os.DirEntry) {
		if !dir.IsDir() {
			return
		}
		project := path.Join(base, dir.Name())
		scan.readDir(project, func(entry os.DirEntry) {
			if id, ok := strings.CutSuffix(entry.Name(), ".jsonl"); ok && ids[id] {
				scan.addCandidate(path.Join(project, entry.Name()), root, a.Kind(), entry, time.Time{})
			}
		})
	})
}

// Both delegation readers validate the same envelope before classifying a line.
type statsDelegatedPromptRow struct {
	Type, RequestID                      string
	IsMeta, IsVirtual, IsAPIErrorMessage bool
	Message                              struct {
		Model          string
		Content, Usage json.RawMessage
	}
	Payload json.RawMessage
}

func (r statsDelegatedPromptRow) isClaudeRequest() bool {
	// Older records have only the assistant entry. An API failure can also
	// be recorded with model <synthetic> and no request ID.
	return !r.IsVirtual && (r.Type == "api-request" || r.Type == "assistant" &&
		(r.IsAPIErrorMessage || r.RequestID != "" && r.Message.Model != "<synthetic>" &&
			len(r.Message.Usage) > 0 && r.Message.Usage[0] == '{'))
}

func (claudeAgent) StatsDelegatedPrompt(line []byte) (prompt string, request bool) {
	var row statsDelegatedPromptRow
	if json.Unmarshal(line, &row) != nil || row.IsVirtual {
		return "", false
	}
	if row.Type == "user" && !row.IsMeta {
		return claudeUserText(row.Message.Content), false
	}
	return "", row.isClaudeRequest()
}
