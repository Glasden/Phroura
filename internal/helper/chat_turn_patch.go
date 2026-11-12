package helper

import (
	"context"
	"regexp"
	"slices"
	"strconv"
	"strings"
)

type chatTurnHunk struct {
	start    int // insertion index on the new side; zero-count ranges start after it
	old, new []string
}

var chatTurnHunkHeader = regexp.MustCompile(`^@@ -([0-9]+)(?:,([0-9]+))? \+([0-9]+)(?:,([0-9]+))? @@(?:.*)$`)

func chatTurnHunks(ctx context.Context, diff string) ([]chatTurnHunk, bool) {
	var hunks []chatTurnHunk
	lines := chatTurnLines(diff)
	for i := 0; i < len(lines); {
		if ctx.Err() != nil {
			return nil, false
		}
		line := strings.TrimSuffix(lines[i], "\n")
		// File headers are optional in Codex records, and are outside hunks.
		if len(hunks) == 0 && (strings.HasPrefix(line, "--- ") || strings.HasPrefix(line, "+++ ") || strings.HasPrefix(line, "diff ") || strings.HasPrefix(line, "index ")) {
			i++
			continue
		}
		header := chatTurnHunkHeader.FindStringSubmatch(line)
		if header == nil {
			return nil, false
		}
		numbers := [4]int{0, 1, 0, 1}
		for j := 0; j < 4; j++ {
			if header[j+1] == "" {
				continue
			}
			n, err := strconv.Atoi(header[j+1])
			if err != nil {
				return nil, false
			}
			numbers[j] = n
		}
		if numbers[0] == 0 && numbers[1] != 0 || numbers[2] == 0 && numbers[3] != 0 {
			return nil, false
		}
		h := chatTurnHunk{start: numbers[2]}
		if numbers[3] > 0 {
			h.start--
		}
		i++
		oldCount, newCount := 0, 0
		for oldCount < numbers[1] || newCount < numbers[3] {
			if i >= len(lines) || ctx.Err() != nil {
				return nil, false
			}
			body := lines[i]
			if len(body) == 0 || !strings.HasSuffix(body, "\n") {
				return nil, false
			}
			kind := body[0]
			if kind != ' ' && kind != '+' && kind != '-' {
				return nil, false
			}
			text := body[1:]
			i++
			if i < len(lines) && strings.TrimSuffix(lines[i], "\n") == `\ No newline at end of file` {
				text = strings.TrimSuffix(text, "\n")
				i++
			}
			if kind != '+' {
				h.old = append(h.old, text)
				oldCount++
			}
			if kind != '-' {
				h.new = append(h.new, text)
				newCount++
			}
			if oldCount > numbers[1] || newCount > numbers[3] {
				return nil, false
			}
		}
		hunks = append(hunks, h)
	}
	return hunks, len(hunks) > 0
}

// KMP scans the whole text in linear time even for repeated context lines.
func chatTurnPatchPosition(ctx context.Context, lines, pattern []string, target int) (int, bool) {
	if target >= 0 && target <= len(lines)-len(pattern) && slices.Equal(lines[target:target+len(pattern)], pattern) {
		return target, true
	}
	if len(pattern) == 0 {
		return max(0, min(target, len(lines))), ctx.Err() == nil
	}
	prefix := make([]int, len(pattern))
	for i, j := 1, 0; i < len(pattern); i++ {
		if i%1024 == 0 && ctx.Err() != nil {
			return 0, false
		}
		for j > 0 && pattern[i] != pattern[j] {
			j = prefix[j-1]
		}
		if pattern[i] == pattern[j] {
			j++
		}
		prefix[i] = j
	}
	best, distance, tied := -1, int(^uint(0)>>1), false
	for i, j := 0, 0; i < len(lines); i++ {
		if i%1024 == 0 && ctx.Err() != nil {
			return 0, false
		}
		for j > 0 && lines[i] != pattern[j] {
			j = prefix[j-1]
		}
		if lines[i] == pattern[j] {
			j++
		}
		if j == len(pattern) {
			at := i - j + 1
			d := abs(at - target)
			if best < 0 || d < distance {
				best, distance, tied = at, d, false
			} else if d == distance {
				tied = true
			}
			j = prefix[j-1]
		}
	}
	return best, best >= 0 && !tied
}

func chatTurnReversePatch(ctx context.Context, after, diff string) (string, bool) {
	if diff == "" {
		return after, ctx.Err() == nil
	}
	hunks, ok := chatTurnHunks(ctx, diff)
	if !ok {
		return "", false
	}
	lines := chatTurnLines(after)
	for i := len(hunks) - 1; i >= 0; i-- {
		if ctx.Err() != nil {
			return "", false
		}
		h := hunks[i]
		at, ok := chatTurnPatchPosition(ctx, lines, h.new, h.start)
		if !ok {
			return "", false
		}
		replaced := make([]string, 0, len(lines)-len(h.new)+len(h.old))
		replaced = append(replaced, lines[:at]...)
		replaced = append(replaced, h.old...)
		replaced = append(replaced, lines[at+len(h.new):]...)
		for j, line := range replaced {
			if j < len(replaced)-1 && !strings.HasSuffix(line, "\n") {
				return "", false
			}
		}
		lines = replaced
	}
	// A bounded input and record can produce at most their combined byte size.
	// Finish every hunk before limiting the resulting comparison side.
	text := strings.Join(lines, "")
	if len(text) > maxChatTurnContent {
		text = text[:maxChatTurnContent+1]
	}
	return text, true
}
