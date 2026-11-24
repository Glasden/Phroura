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

func (claudeAgent) StatsDelegatedPrompt(line []byte) (prompt string, request bool) {
	var row statsDelegatedPromptRow
	if json.Unmarshal(line, &row) != nil {
		return "", false
	}
	switch row.Type {
	case "api-request":
		return "", !row.IsVirtual
	case "assistant":
		// Older records have only the assistant entry for a request.
		return "", !row.IsVirtual && (row.IsAPIErrorMessage || row.RequestID != "" && row.Message.Model != "<synthetic>" &&
			len(row.Message.Usage) > 0 && row.Message.Usage[0] == '{')
	case "user":
		if !row.IsMeta {
			return claudeUserText(row.Message.Content), false
		}
	}
	return "", false
}
