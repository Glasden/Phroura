package helper

import (
	"strings"

	"phroura/internal/proto"
)

const turnsKeep = 5

func turnsCut(s string, limit int) string {
	for i := range s {
		if limit == 0 {
			return s[:i]
		}
		limit--
	}
	return s
}

// Keep this predicate in sync with view.chatStartsTurn in chatturns.go.
func turnsStarts(r proto.ChatRow) bool {
	return r.Kind == proto.ChatKindUser || r.Kind == proto.ChatKindNotice && (r.Notice == proto.ChatNoticeTask || r.Notice == proto.ChatNoticeWake)
}

func turnsSegment(r proto.ChatRow) bool {
	return r.Kind == proto.ChatKindThinking || r.Kind == proto.ChatKindToolUse || r.Kind == proto.ChatKindToolResult ||
		r.Kind == proto.ChatKindNotice && (r.Notice == proto.ChatNoticeTurnEnd || r.Notice == proto.ChatNoticeInterrupted)
}

type turnsItem struct {
	proto.ChatRow
	result   *proto.ChatRow
	rowIndex int
}

// Pair results as view.ChatPane.add does, before deciding segment boundaries and
// the last non-turnEnd item. Results stay on their call rather than splitting a
// segment or hiding a terminal API error.
func turnsItems(rows []proto.ChatRow) []turnsItem {
	items := make([]turnsItem, 0, len(rows))
	tools := map[string]int{}
	for i := range rows {
		r := &rows[i]
		if r.Kind == proto.ChatKindToolResult && r.ToolID != "" {
			if k, ok := tools[r.ToolID]; ok && items[k].result == nil {
				items[k].result = r
				continue
			}
		}
		if r.Kind == proto.ChatKindToolUse && r.ToolID != "" {
			tools[r.ToolID] = len(items)
		}
		items = append(items, turnsItem{ChatRow: *r, rowIndex: i})
	}
	return items
}

// Match view.completedScript: REPL/Poll complete on any non-error result;
// Codex wrappers must explicitly say Script completed on their first line.
func (it turnsItem) completedScript() bool {
	if !it.Script || it.result == nil || it.result.Error {
		return false
	}
	first, _, _ := strings.Cut(it.result.Text, "\n")
	return it.Tool == "REPL" || it.Tool == "Poll" || first == "Script completed"
}

// turnsSummarize follows view.chatStartsTurn, addTurn, changesIn and segmentSum
// in internal/ui/view/chatturns.go. Keep their grouping, pairing and wrapper
// rules in sync. §6.22 deliberately takes duration only from ending markers,
// without the view's timestamp fallback; idle also completes an unmarked turn.
func turnsSummarize(rows []proto.ChatRow, partial, idle bool) []proto.Turn {
	out := []proto.Turn{}
	all := turnsItems(rows)
	for i := 0; i < len(all); {
		j := i + 1
		for j < len(all) && !turnsStarts(all[j].ChatRow) {
			j++
		}
		t := proto.Turn{Partial: !turnsStarts(all[i].ChatRow) && partial}
		items := all[i:j]
		if turnsStarts(all[i].ChatRow) {
			r := all[i].ChatRow
			t.StartedAt, t.Origin = r.At, r.Kind
			if r.Kind == proto.ChatKindNotice {
				t.Origin = r.Notice
			}
			if t.Origin == proto.ChatKindUser {
				t.Prompt = turnsCut(strings.Join(strings.Fields(r.Text), " "), 200)
				t.Images = r.Images
			}
			items = all[i+1 : j]
		}
		lastAt := ""
		rawEnd := len(rows)
		if j < len(all) {
			rawEnd = all[j].rowIndex
		}
		for _, r := range rows[all[i].rowIndex:rawEnd] {
			if r.At != "" {
				lastAt = r.At
			}
		}
		last := -1
		var doneDuration, interruptedDuration *float64
		for k, it := range items {
			if it.Kind == proto.ChatKindText {
				t.Reply = turnsCut(it.Text, 600)
			}
			if it.Kind == proto.ChatKindNotice && it.Notice == proto.ChatNoticeTurnEnd {
				if t.End != "interrupted" {
					t.End = "done"
				}
				doneDuration = it.DurationMs
				continue
			}
			last = k
			if it.Kind == proto.ChatKindNotice && it.Notice == proto.ChatNoticeInterrupted {
				t.End = "interrupted"
				if it.DurationMs != nil {
					interruptedDuration = it.DurationMs
				}
			}
		}
		if last >= 0 && items[last].Kind == proto.ChatKindNotice && items[last].Notice == proto.ChatNoticeAPIError && t.End != "interrupted" {
			t.End, t.Error = "error", turnsCut(items[last].Text, 300)
			t.DurationMs = items[last].DurationMs
		} else if t.End == "interrupted" {
			t.DurationMs = interruptedDuration
		} else if t.End == "done" {
			t.DurationMs = doneDuration
		}
		if t.End == "" && (j < len(all) || idle) {
			t.End = "done"
		}
		if t.End == "done" && turnsParked(items) {
			t.End = "parked"
		}
		if t.End != "" {
			t.EndedAt = lastAt
		}
		if t.DurationMs != nil && *t.DurationMs < 0 {
			t.DurationMs = nil
		}

		files := map[string]bool{}
		// Claude's Code Mode Poll waits for the code before it, and the calls the
		// code made come only after it returns: the step is that code's own words.
		var code *proto.TurnStep
		for k := 0; k < len(items); {
			// view.segmentSum hides a completed script only when this same
			// segment contains the command/nested calls it made.
			end, hide := k+1, false
			if turnsSegment(items[k].ChatRow) {
				for end < len(items) && turnsSegment(items[end].ChatRow) {
					end++
				}
				for _, it := range items[k:end] {
					hide = hide || it.Command || it.Nested
				}
			}
			for _, it := range items[k:end] {
				if it.Kind != proto.ChatKindToolUse {
					continue
				}
				step := &proto.TurnStep{Tool: it.Tool, Summary: it.Summary, Title: it.Title, At: it.At}
				switch {
				case it.Script && it.Tool == "REPL" && it.Title != "":
					code = step
				case it.Script && it.Tool == "Poll" && code != nil:
					step = &proto.TurnStep{Tool: code.Tool, Summary: code.Summary, Title: code.Title, At: it.At}
				}
				if !(hide && it.completedScript()) {
					t.Steps++
					t.Step = step
				}
				switch it.Tool {
				case "Write", "Edit", "MultiEdit", "NotebookEdit", "apply_patch", "write_file", "write_to_file", "edit_file", "replace_file_content", "multi_replace_file_content":
					if it.Script || it.AgentDir || it.Summary == "" || it.result == nil || it.result.Error {
						continue
					}
					files[it.Summary] = true
					if it.result.Added != nil && it.result.Removed != nil {
						t.Added += *it.result.Added
						t.Removed += *it.result.Removed
					}
				}
			}
			k = end
		}
		t.Files = len(files)
		if t.End != "" {
			t.Step = nil
		}
		out = append(out, t)
		i = j
	}
	if len(rows) == 0 && partial {
		t := proto.Turn{Partial: true}
		if idle {
			t.End = "done"
		}
		out = append(out, t)
	}
	if len(out) > turnsKeep {
		out = out[len(out)-turnsKeep:]
	}
	return out
}

// turnsParked reports whether a turn ended parked on agy's swarm_wait (§6.22,
// ADR-0127): among the run of tool calls the turn ends with, one is swarm_wait
// and its result came back without an error. swarm_wait ends a turn as soon as
// it is called, so only its own batch comes after it.
func turnsParked(items []turnsItem) bool {
	for k := len(items) - 1; k >= 0 && items[k].Kind == proto.ChatKindToolUse; k-- {
		if it := items[k]; it.Tool == "swarm_wait" && it.result != nil && !it.result.Error {
			return true
		}
	}
	return false
}

func turnsProject(turns []proto.Turn, steps bool) []proto.Turn {
	out := make([]proto.Turn, len(turns))
	for i, t := range turns {
		if !steps && t.End == "" {
			t = proto.Turn{StartedAt: t.StartedAt, Origin: t.Origin, Prompt: t.Prompt, Images: t.Images, Partial: t.Partial}
		}
		out[i] = t
	}
	return out
}
