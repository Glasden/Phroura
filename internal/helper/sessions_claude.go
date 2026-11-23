package helper

import (
	"bufio"
	"bytes"
	"cmp"
	"encoding/json"
	"io"
	"path"
	"strings"
	"time"

	"phroura/internal/proto"
)

// claudeHeadLimit bounds how far into a transcript claudeHead looks. Claude writes its
// first title after the first prompt and what came with it; on a real server that was
// within 1.7 MiB of the start in every transcript (2026-11-23).
const claudeHeadLimit = 2 << 20

type claudeSessionLine struct {
	Type        string `json:"type"`
	Entrypoint  string `json:"entrypoint"`
	CWD         string `json:"cwd"`
	Timestamp   string `json:"timestamp"`
	CustomTitle string `json:"customTitle"`
	AITitle     string `json:"aiTitle"`
	Summary     string `json:"summary"`
	IsMeta      bool   `json:"isMeta"`
	IsSidechain bool   `json:"isSidechain"`
	Message     struct {
		Content json.RawMessage `json:"content"`
	} `json:"message"`
}

// claudeTitles are what can name a Claude conversation, in Claude Code's own order:
// the name the user gave it (/rename), the title Claude wrote, a summary, the first
// prompt.
type claudeTitles struct {
	custom, ai, summary, prompt string
}

// named is the name the user or Claude gave the conversation, "" for none.
func (t claudeTitles) named() string {
	return cmp.Or(proto.SessionTitle(t.custom), proto.SessionTitle(t.ai))
}

func (t claudeTitles) title() string {
	return cmp.Or(t.named(), proto.SessionTitle(t.summary), t.prompt)
}

// claudePrompt is row's prompt as a title, when row is the user's own prompt.
func claudePrompt(row claudeSessionLine) string {
	if row.Type != "user" || row.IsMeta || row.IsSidechain {
		return ""
	}
	text := claudeUserText(row.Message.Content)
	if strings.HasPrefix(strings.TrimSpace(text), "<") {
		return ""
	}
	return proto.SessionTitle(text)
}

// claudeStart is what the start of a transcript says, as claudeHead reads it.
type claudeStart struct {
	cwd        string
	started    time.Time
	prompt     string
	custom, ai string
}

// claudeSession reads a transcript's head and tail. Claude writes its title again as
// turns end, but within a long turn what the turn writes pushes it out of the tail: then
// the name kept is the one an earlier read of the transcript found, as it only grows.
// Of a transcript larger than the head and tail, more reads its start further for what
// they lack: the cwd, which only the first prompt may carry, and the name, with
// needTitle, when none was kept (claudeHead).
func claudeSession(name string, head, tail []byte, mtime time.Time, kept string, more func(needTitle bool) claudeStart) sessionRecord {
	id := strings.TrimSuffix(path.Base(name), ".jsonl")
	if !proto.ValidAgentSessionID(id) {
		return sessionRecord{}
	}
	var cwd string
	var titles claudeTitles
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
			titles.summary = row.Summary
		}
		if titles.prompt == "" {
			titles.prompt = claudePrompt(row)
		}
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
		case "custom-title":
			titles.custom = row.CustomTitle
		case "ai-title":
			titles.ai = row.AITitle
		case "summary":
			titles.summary = row.Summary
		}
	}
	needTitle := titles.named() == ""
	if needTitle && kept != "" {
		titles.ai, needTitle = kept, false
	}
	if more != nil && (cwd == "" || needTitle) {
		start := more(needTitle)
		cwd = cmp.Or(cwd, start.cwd)
		if started.IsZero() {
			started = start.started
		}
		titles.prompt = cmp.Or(titles.prompt, start.prompt)
		if needTitle {
			titles.custom, titles.ai = start.custom, start.ai
		}
	}
	if !path.IsAbs(cwd) || headless && !interactive {
		return sessionRecord{}
	}
	if started.IsZero() {
		started = mtime
	}
	if updated.IsZero() {
		updated = mtime
	}
	return sessionRecord{value: proto.AgentSession{
		ID: id, CWD: cwd, Title: titles.title(),
		StartedAt: sessionStamp(started), UpdatedAt: sessionStamp(updated),
	}, updated: updated, named: titles.named()}
}

// claudeHead reads name from its start, up to limit bytes, for what the head and tail
// can miss. The first prompt with a pasted image in it is a line longer than the head,
// and it may be the first line with a cwd. With needTitle it reads all of the limit for
// the titles, the last of each standing as in the tail; without, it stops once it has
// the rest.
func (s *sessionScan) claudeHead(name string, limit int64, needTitle bool) claudeStart {
	var start claudeStart
	f, err := openRegularFile(name)
	if err != nil {
		return start
	}
	defer f.Close()
	r := bufio.NewReaderSize(io.LimitReader(f, limit), sessionWindow)
	for s.ctx.Err() == nil {
		if !needTitle && start.cwd != "" && !start.started.IsZero() && start.prompt != "" {
			break
		}
		line, err := r.ReadBytes('\n')
		if err != nil {
			break // the last line is cut off, or there is no more
		}
		// Most lines are of no use here: only those that may be are decoded.
		if !(start.cwd == "" && bytes.Contains(line, []byte(`"cwd"`)) ||
			start.started.IsZero() && bytes.Contains(line, []byte(`"timestamp"`)) ||
			start.prompt == "" && bytes.Contains(line, []byte(`"user"`)) ||
			needTitle && (bytes.Contains(line, []byte(`"custom-title"`)) || bytes.Contains(line, []byte(`"ai-title"`)))) {
			continue
		}
		var row claudeSessionLine
		if json.Unmarshal(line, &row) != nil {
			continue
		}
		start.cwd = cmp.Or(start.cwd, row.CWD)
		if start.started.IsZero() {
			start.started = sessionTime(row.Timestamp)
		}
		if start.prompt == "" {
			start.prompt = claudePrompt(row)
		}
		if needTitle {
			switch row.Type {
			case "custom-title":
				start.custom = row.CustomTitle
			case "ai-title":
				start.ai = row.AITitle
			}
		}
	}
	return start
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
