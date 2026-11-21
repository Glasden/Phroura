package helper

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"reflect"
	"strconv"
	"strings"
	"unicode"
	"unicode/utf8"

	"phroura/internal/proto"
)

// parseChatScreen discards all terminal controls except the supported SGR state.
// State carries across rows, just as it does in the captured terminal.
func parseChatScreen(rows []string) ([][]proto.ChatSpan, []string) {
	return parseChatScreenRecordingReverse(rows, nil)
}

type chatScreenReverse struct {
	present  bool
	trailing bool
	clipped  bool
}

// The fake cursor is often a reversed space. Record it before canonical screen
// trimming so chat.fill sees it without changing the chat.prompt token or spans.
func parseChatScreenRecordingReverse(rows []string, reverse []chatScreenReverse) ([][]proto.ChatSpan, []string) {
	lines := make([][]proto.ChatSpan, len(rows))
	plain := make([]string, len(rows))
	var style proto.ChatSpan
	for i, row := range rows {
		line := []proto.ChatSpan{}
		var text strings.Builder
		flush := func() {
			if text.Len() == 0 {
				return
			}
			span := style
			span.Text = text.String()
			text.Reset()
			if len(line) > 0 && chatSameStyle(line[len(line)-1], span) {
				line[len(line)-1].Text += span.Text
			} else {
				line = append(line, span)
			}
		}
		for len(row) > 0 {
			r, n := utf8.DecodeRuneInString(row)
			if r == 0x1b || r == 0x9b || r == 0x9d || r == 0x90 || r == 0x98 || r == 0x9e || r == 0x9f {
				flush()
				var kind byte
				row = row[n:]
				if r == 0x1b {
					if row == "" {
						break
					}
					kind = row[0]
					row = row[1:]
				} else {
					switch r {
					case 0x9b:
						kind = '['
					case 0x9d:
						kind = ']'
					default:
						kind = 'P'
					}
				}
				switch kind {
				case '[':
					end := strings.IndexFunc(row, func(r rune) bool { return r >= 0x40 && r <= 0x7e })
					if end < 0 {
						row = ""
						break
					}
					if row[end] == 'm' {
						style = applyChatSGR(style, row[:end])
					}
					row = row[end+1:]
				case ']', 'P', 'X', '^', '_':
					// OSC and control strings end at ST; OSC also accepts BEL.
					found := false
					for len(row) > 0 {
						rr, nn := utf8.DecodeRuneInString(row)
						if strings.HasPrefix(row, "\x1b\\") {
							row = row[2:]
							found = true
							break
						}
						row = row[nn:]
						if rr == 0x9c || kind == ']' && rr == 7 {
							found = true
							break
						}
					}
					if !found {
						row = ""
					}
				default:
					// ESC intermediate bytes are followed by one final byte.
					if kind >= 0x20 && kind <= 0x2f {
						for len(row) > 0 && row[0] >= 0x20 && row[0] <= 0x2f {
							row = row[1:]
						}
						if len(row) > 0 {
							row = row[1:]
						}
					}
				}
				continue
			}
			row = row[n:]
			if !unicode.IsControl(r) {
				text.WriteRune(r)
			}
		}
		flush()
		if reverse != nil {
			// A capture ending at a wide glyph can retain the SGR for the
			// cursor cell without printing a character for that cell (S31 q-emoji).
			reverse[i].clipped = style.Reverse && len(line) > 0 && !line[len(line)-1].Reverse
			for j := len(line) - 1; j >= 0; j-- {
				span := line[j]
				blank := strings.TrimSpace(span.Text) == ""
				if span.Reverse {
					reverse[i].present = true
					reverse[i].trailing = blank
					break
				}
				if !blank {
					break
				}
			}
			for _, span := range line {
				reverse[i].present = reverse[i].present || span.Reverse
			}
		}
		for len(line) > 0 && line[len(line)-1].BG == nil {
			last := &line[len(line)-1]
			last.Text = strings.TrimRightFunc(last.Text, unicode.IsSpace)
			if last.Text != "" {
				break
			}
			line = line[:len(line)-1]
		}
		lines[i] = line
		var b strings.Builder
		for _, span := range line {
			b.WriteString(span.Text)
		}
		plain[i] = b.String()
	}
	return lines, plain
}

func chatSameStyle(a, b proto.ChatSpan) bool {
	a.Text = ""
	b.Text = ""
	return reflect.DeepEqual(a, b)
}

func applyChatSGR(style proto.ChatSpan, params string) proto.ChatSpan {
	fields := strings.Split(params, ";")
	for i := 0; i < len(fields); i++ {
		parts := strings.Split(fields[i], ":")
		n, _ := strconv.Atoi(parts[0])
		if parts[0] != "" {
			if _, err := strconv.Atoi(parts[0]); err != nil {
				continue
			}
		}
		color := func(index int) *proto.ChatColor { return &proto.ChatColor{Index: index} }
		switch {
		case n == 0:
			style = proto.ChatSpan{}
		case n == 1:
			style.Bold = true
		case n == 2:
			style.Dim = true
		case n == 3:
			style.Italic = true
		case n == 4:
			style.Underline = len(parts) < 2 || parts[1] != "0"
		case n == 7:
			style.Reverse = true
		case n == 22:
			style.Bold = false
			style.Dim = false
		case n == 23:
			style.Italic = false
		case n == 24:
			style.Underline = false
		case n == 27:
			style.Reverse = false
		case n >= 30 && n <= 37:
			style.FG = color(n - 30)
		case n >= 90 && n <= 97:
			style.FG = color(n - 90 + 8)
		case n == 39:
			style.FG = nil
		case n >= 40 && n <= 47:
			style.BG = color(n - 40)
		case n >= 100 && n <= 107:
			style.BG = color(n - 100 + 8)
		case n == 49:
			style.BG = nil
		case n == 38 || n == 48 || n == 58:
			values := parts[1:]
			if len(parts) == 1 {
				if i+1 >= len(fields) {
					continue
				}
				count := 0
				switch fields[i+1] {
				case "5":
					count = 2
				case "2":
					count = 4
				}
				if count == 0 {
					continue
				}
				end := min(i+count+1, len(fields))
				values = fields[i+1 : end]
				i = end - 1
			}
			if len(values) > 0 && values[0] == "2" && len(values) == 5 {
				values = append([]string{values[0]}, values[2:]...)
			}
			var c *proto.ChatColor
			numbers := make([]int, len(values))
			valid := true
			for k, v := range values {
				value, err := strconv.Atoi(v)
				if err != nil || value < 0 || value > 255 {
					valid = false
				}
				numbers[k] = value
			}
			if valid && len(numbers) == 2 && numbers[0] == 5 {
				c = color(numbers[1])
			}
			if valid && len(numbers) == 4 && numbers[0] == 2 {
				c = &proto.ChatColor{RGB: fmt.Sprintf("#%02x%02x%02x", numbers[1], numbers[2], numbers[3])}
			}
			if c != nil {
				if n == 38 {
					style.FG = c
				}
				if n == 48 {
					style.BG = c
				}
			}
		}
	}
	return style
}

// chatScreenToken hashes a canonical value, never the terminal's escape spelling.
func chatScreenToken(paneID string, panePID, agentPID, cols, rows, first int, lines [][]proto.ChatSpan) string {
	value := struct {
		Pane                                 string
		PanePID, AgentPID, Cols, Rows, First int
		Lines                                [][]proto.ChatSpan
	}{paneID, panePID, agentPID, cols, rows, first, lines}
	encoded, _ := json.Marshal(value)
	sum := sha256.Sum256(encoded)
	return hex.EncodeToString(sum[:])
}

// promptHeaderLines are the rows above a prompt's choices, for its id: with the
// spaces they start with, and the blank and ruled rows between them, which can be part
// of what is asked (a command's text).
func promptHeaderLines(lines []string) []string {
	var header []string
	blank := 0
	for _, line := range lines {
		switch text := strings.TrimSpace(line); {
		case text == "":
			if len(header) > 0 {
				blank++
			}
		default:
			for ; blank > 0; blank-- {
				header = append(header, "")
			}
			header = append(header, strings.TrimRightFunc(line, unicode.IsSpace))
		}
	}
	return header
}

// claudeTabTicks reads the questions' tabs over Claude's form alike whether answered:
// on their row only, the box's first, as a command's text below can have the same
// marks.
var claudeTabTicks = strings.NewReplacer("☒", "☐", "☑", "☐", "✔", "☐")

func claudeTabRow(header []string) int {
	for i, line := range header {
		text := strings.TrimSpace(line)
		if text == "" || claudeFormRule(text) {
			continue
		}
		if strings.HasPrefix(text, "←") && strings.HasSuffix(text, "→") {
			return i
		}
		break
	}
	return -1
}

func claudePromptSkeleton(lines []string, cols int) ([]string, bool) {
	rows := parseClaudeForm(lines, cols)
	if rows == nil {
		return nil, false
	}
	inputIdx, kind := rows.input(lines, cols)
	canAmendPerm := rows.editing() || strings.Contains(rows.footer, "Tab to amend")
	out := promptHeaderLines(lines[:rows.options[0].row])
	if i := claudeTabRow(out); i >= 0 {
		out[i] = claudeTabTicks.Replace(out[i])
	}
	out = append(out, "q:"+rows.question, "m:"+strconv.FormatBool(rows.multi))
	for i, opt := range rows.options {
		norm := strings.Join(strings.Fields(opt.label+" "+opt.detail), " ")
		switch {
		case i == inputIdx && kind != proto.ChatFormInputDeny:
			norm = claudeInputPlaceholder(kind, rows.multi)
		case canAmendPerm && i == 0 && (opt.label == "Yes" || strings.HasPrefix(opt.label, "Yes, ")):
			norm = "Yes"
		case canAmendPerm && i == len(rows.options)-1 && (opt.label == "No" || strings.HasPrefix(opt.label, "No, ")):
			norm = "No"
		}
		out = append(out, "o:"+norm)
	}
	return out, true
}

// chatPromptID hashes a prompt's identity without exposing screen text, staying constant
// across cursor moves, checkbox toggles, dialog search edits, and inline input edits.
func chatPromptID(panePID int, agent *proto.PaneAgent, rawLines []string, cols, first, last int, adapter agentAdapter) string {
	_, pLines := parseChatScreen(rawLines[first : last+1])
	var skeleton []string
	var ok bool
	switch _, isAgy := adapter.(agyAgent); {
	case agent != nil && agent.Waiting == proto.AgentWaitingDialog:
		// The agent's own dialogs (/resume, /model, /config) redraw what is typed in
		// their search and what it finds, which can read as numbered choices: the
		// dialog is its title row.
		for _, line := range pLines {
			text := strings.TrimSpace(line)
			if text == "" || claudeFormRule(text) || strings.HasSuffix(text, "▔") {
				continue
			}
			skeleton, ok = []string{"dialog:" + text}, true
			break
		}
	case isAgy:
		skeleton, ok = agyPromptSkeleton(pLines, cols)
	default:
		if _, isClaude := adapter.(claudeAgent); isClaude {
			skeleton, ok = claudePromptSkeleton(pLines, cols)
		}
	}
	if !ok {
		// Every row as drawn, from the first to the last that is not blank: what a
		// row means (a footer, a hint, the cursor) is the adapter's to tell, and none
		// did. Spaces they start with, blank and ruled rows inside, the cursor's mark:
		// on rows alone no mark tells the cursor from a row like a choice in what is
		// asked, so the cursor moving makes it another prompt (§6.14).
		blank := 0
		for _, raw := range pLines {
			line := strings.TrimRightFunc(raw, unicode.IsSpace)
			if line == "" {
				if len(skeleton) > 0 {
					blank++
				}
				continue
			}
			for ; blank > 0; blank-- {
				skeleton = append(skeleton, "")
			}
			skeleton = append(skeleton, line)
		}
	}
	var kind, waiting string
	agentPID := 0
	if agent != nil {
		kind, agentPID, waiting = agent.Kind, agent.PID, agent.Waiting
	}
	value := struct {
		PanePID, AgentPID int
		Kind, Waiting     string
		Skeleton          []string
	}{panePID, agentPID, kind, waiting, skeleton}
	encoded, _ := json.Marshal(value)
	sum := sha256.Sum256(encoded)
	return hex.EncodeToString(sum[:])
}

func makeChatScreen(paneID string, panePID int, result proto.ChatPromptResult, styled [][]proto.ChatSpan, plain []string, adapter agentAdapter) *proto.ChatScreen {
	first := *result.First
	lines := styled[first : result.Last+1]
	agentPID := 0
	if result.Agent != nil {
		agentPID = result.Agent.PID
	}
	screen := &proto.ChatScreen{Token: chatScreenToken(paneID, panePID, agentPID, result.Cols, result.Rows, first, lines), Lines: lines}
	if reader, ok := adapter.(promptFormReader); ok {
		screen.Form = reader.ChatPromptForm(plain[first:result.Last+1], result.Cols)
	}
	for {
		encoded, _ := json.Marshal(screen)
		if len(encoded) <= proto.MaxChatScreenBytes {
			break
		}
		if len(screen.Lines) == 0 {
			screen.Form = nil
			break
		}
		screen.Lines = screen.Lines[1:]
		screen.Cut++
	}
	return screen
}
