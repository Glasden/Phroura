package helper

import (
	"context"
	"fmt"
	"strconv"
	"strings"
	"unicode"

	"phroura/internal/proto"
)

// maxTmuxSearchMatches bounds what one find remembers, against a pane
// whose whole history matches.
const maxTmuxSearchMatches = 200000

// tmuxSearchMatch is where one match lies: its row counted from the pane's
// last, and its cells in that row.
type tmuxSearchMatch struct {
	fromBottom, startCell, endCell int
}

// tmuxSearchCache is what serve remembers of a session's search: the pane it
// is in, the matches of the last find, newest first, and the way it last went.
type tmuxSearchCache struct {
	pane      string
	matches   []tmuxSearchMatch
	direction string
}

// tmuxSearchPosition is where copy-mode's cursor is.
type tmuxSearchPosition struct {
	active, found bool
	fromBottom, x int
}

// tmuxSearchError keeps tmux's words out of the protocol's error: they may
// quote the text searched or the pane's content (invariant 3).
func tmuxSearchError(err error) error {
	if e, ok := proto.AsError(err); ok && e.Code == proto.CodeUnsupported {
		return e
	}
	return proto.Errorf(proto.CodeInternalError, "tmux search failed")
}

// tmuxSearch does one action of protocol §6.5's tmux.search.
func (s *serveState) tmuxSearch(ctx context.Context, p proto.TmuxSearchParams) (proto.TmuxSearchResult, error) {
	// One lock for the commands and the cache together: a search is one
	// user's typing, so sessions do not compete for it.
	s.searchMu.Lock()
	defer s.searchMu.Unlock()
	var zero proto.TmuxSearchResult
	out, err := s.tmux.run(ctx, "-V")
	if err != nil {
		return zero, tmuxSearchError(err)
	}
	version := parseToolVersion(string(out), "tmux ")
	if version != "master" {
		var major, minor int
		if _, err := fmt.Sscanf(strings.TrimPrefix(version, "next-"), "%d.%d", &major, &minor); err != nil {
			return zero, tmuxSearchError(err)
		}
		// An unknown -X command does not fail, so trying refresh-from-pane
		// would not tell.
		if major < 3 || major == 3 && minor < 2 {
			return zero, proto.Errorf(proto.CodeUnsupported, "tmux search requires tmux 3.2 or newer")
		}
	}
	exists, err := s.tmux.exists(ctx, p.Session)
	if err != nil {
		return zero, tmuxSearchError(err)
	}
	if !exists {
		delete(s.searches, p.Session)
		return zero, proto.Errorf(proto.CodeNotFound, "session does not exist")
	}
	session := "=" + p.Session + ":"
	command := func(args ...string) error {
		_, err := s.tmux.run(ctx, args...)
		return err
	}
	cache := s.searches[p.Session]
	// The search stays in its pane: the user may have clicked into another,
	// which a session's name alone would then name.
	target := session
	if cache.pane != "" {
		target = cache.pane
	}
	move := func(name string, args ...string) error {
		return command(append([]string{"send-keys", "-t", target, "-X", name}, args...)...)
	}
	var active string
	if p.Action != proto.TmuxSearchEnd {
		active = s.tmux.activePane(ctx, session)
	}
	if cache.pane != "" && active != "" && cache.pane != active {
		// Best effort: the pane may be closed, which is why it is not active.
		if position, err := s.tmux.searchPosition(ctx, target); err == nil && position.active {
			_ = move("cancel")
		}
		if p.Action != proto.TmuxSearchFind {
			delete(s.searches, p.Session)
			return zero, nil
		}
	}
	var position tmuxSearchPosition
	if p.Action == proto.TmuxSearchFind {
		delete(s.searches, p.Session)
		target = session
		if active != "" {
			target = active
		}
		if err := command("copy-mode", "-t", target); err != nil {
			return zero, tmuxSearchError(err)
		}
		for _, name := range []string{"refresh-from-pane", "history-bottom", "end-of-line"} {
			if err := move(name); err != nil {
				return zero, tmuxSearchError(err)
			}
		}
		out, err := s.tmux.run(ctx, "capture-pane", "-p", "-S", "-", "-E", "-", "-t", target)
		if err != nil {
			return zero, tmuxSearchError(err)
		}
		cache = tmuxSearchCache{pane: active, matches: tmuxSearchMatches(string(out), p.Text), direction: proto.TmuxSearchNext}
		search := func(args ...string) (tmuxSearchPosition, error) {
			if err := move("search-backward-text", args...); err != nil {
				return tmuxSearchPosition{}, err
			}
			return s.tmux.searchPosition(ctx, target)
		}
		position, err = search(p.Text)
		// tmux 3.6 and later read a text starting with "-" as flags, and earlier
		// ones "--" as a second argument. The wrong one quietly does nothing, so
		// this needs no version, which would be the client's and not the server's.
		if err == nil && position.active && !position.found && strings.HasPrefix(p.Text, "-") {
			position, err = search("--", p.Text)
		}
		if err != nil {
			return zero, tmuxSearchError(err)
		}
	} else {
		position, err = s.tmux.searchPosition(ctx, target)
		if err != nil {
			if cache.pane != "" && p.Action == proto.TmuxSearchEnd {
				// Its pane was closed: nothing is left to end.
				delete(s.searches, p.Session)
				return zero, nil
			}
			return zero, tmuxSearchError(err)
		}
		if p.Action == proto.TmuxSearchEnd {
			delete(s.searches, p.Session)
			if position.active {
				if err := move("cancel"); err != nil {
					return zero, tmuxSearchError(err)
				}
			}
			return zero, nil
		}
		if !position.active {
			delete(s.searches, p.Session)
			return zero, nil
		}
		before := position
		name := "search-again"
		if p.Action == proto.TmuxSearchPrevious {
			name = "search-reverse"
		}
		if err := move(name); err != nil {
			return zero, tmuxSearchError(err)
		}
		position, err = s.tmux.searchPosition(ctx, target)
		if err != nil {
			return zero, tmuxSearchError(err)
		}
		oldSelected, selected := tmuxSearchSelected(cache.matches, before), tmuxSearchSelected(cache.matches, position)
		same := oldSelected == selected
		if oldSelected == 0 || selected == 0 {
			same = before.fromBottom == position.fromBottom
		}
		// Turning around, tmux first goes from the match's start to its end,
		// or back: that is not the hop the user asked for.
		if cache.direction != "" && cache.direction != p.Action && len(cache.matches) > 1 && position.active && same {
			if err := move(name); err != nil {
				return zero, tmuxSearchError(err)
			}
			position, err = s.tmux.searchPosition(ctx, target)
			if err != nil {
				return zero, tmuxSearchError(err)
			}
		}
		cache.direction = p.Action
	}
	if !position.active {
		delete(s.searches, p.Session)
		return zero, nil
	}
	if s.searches == nil {
		s.searches = make(map[string]tmuxSearchCache)
	}
	s.searches[p.Session] = cache
	total := len(cache.matches)
	switch {
	case p.Action == proto.TmuxSearchFind && !position.found:
		total = 0
	case position.found && total == 0:
		// tmux stands on a match the count cannot see: one across a wrapped
		// line, or a serve restarted since the find.
		total = 1
	}
	return proto.TmuxSearchResult{
		Active: true, Found: position.found, Total: total,
		Selected: tmuxSearchSelected(cache.matches, position),
	}, nil
}

// activePane is the id of the pane target names now, "" when that cannot be
// told.
func (t tmuxRunner) activePane(ctx context.Context, target string) string {
	out, err := t.run(ctx, "display-message", "-p", "-t", target, "#{pane_id}")
	if id := strings.TrimSpace(string(out)); err == nil && strings.HasPrefix(id, "%") {
		return id
	}
	return ""
}

// searchPosition reads where copy-mode's cursor is in target.
func (t tmuxRunner) searchPosition(ctx context.Context, target string) (tmuxSearchPosition, error) {
	const format = "#{pane_in_mode}|#{pane_mode}|#{search_present}|#{scroll_position}|#{pane_height}|#{copy_cursor_y}|#{copy_cursor_x}"
	out, err := t.run(ctx, "display-message", "-p", "-t", target, format)
	if err != nil {
		return tmuxSearchPosition{}, err
	}
	f := strings.Split(strings.TrimSuffix(string(out), "\n"), "|")
	if len(f) != 7 {
		return tmuxSearchPosition{}, tmuxSearchError(nil)
	}
	if f[0] == "0" || f[1] != "copy-mode" {
		return tmuxSearchPosition{}, nil
	}
	var n [4]int
	for i := range n {
		n[i], err = strconv.Atoi(f[i+3])
		if err != nil || n[i] < 0 {
			return tmuxSearchPosition{}, tmuxSearchError(nil)
		}
	}
	if n[1] == 0 || n[2] >= n[1] {
		return tmuxSearchPosition{}, tmuxSearchError(nil)
	}
	return tmuxSearchPosition{active: true, found: f[2] == "1", fromBottom: n[0] + n[1] - 1 - n[2], x: n[3]}, nil
}

// tmuxSearchMatches counts text in a capture of the pane, screen row by
// screen row, in the order search-again goes: newest first.
func tmuxSearchMatches(capture, text string) []tmuxSearchMatch {
	if text == "" {
		return nil
	}
	// tmux's rule: no ASCII capital in text folds ASCII case only.
	if !strings.ContainsAny(text, "ABCDEFGHIJKLMNOPQRSTUVWXYZ") {
		capture, text = tmuxSearchLower(capture), tmuxSearchLower(text)
	}
	lines := strings.Split(strings.TrimSuffix(capture, "\n"), "\n")
	var matches []tmuxSearchMatch
	width := tmuxSearchWidth(text)
	for row := len(lines) - 1; row >= 0; row-- {
		line := lines[row]
		first, offset, cell := len(matches), 0, 0
		for len(matches) < maxTmuxSearchMatches {
			i := strings.Index(line[offset:], text)
			if i < 0 {
				break
			}
			cell += tmuxSearchWidth(line[offset : offset+i])
			matches = append(matches, tmuxSearchMatch{len(lines) - 1 - row, cell, cell + width})
			offset += i + len(text)
			cell += width
		}
		// Found left to right, gone through right to left.
		for left, right := first, len(matches)-1; left < right; left, right = left+1, right-1 {
			matches[left], matches[right] = matches[right], matches[left]
		}
		if len(matches) == maxTmuxSearchMatches {
			break
		}
	}
	return matches
}

// tmuxSearchSelected is the match the cursor stands on, 1 the newest, 0
// when it cannot be told. The cursor is at a match's start going older, at
// its end going newer; a start wins over another match's end.
func tmuxSearchSelected(matches []tmuxSearchMatch, p tmuxSearchPosition) int {
	if !p.active || !p.found {
		return 0
	}
	end, inside := 0, 0
	for i, m := range matches {
		if m.fromBottom != p.fromBottom {
			continue
		}
		if m.startCell == p.x {
			return i + 1
		}
		if m.endCell == p.x && end == 0 {
			end = i + 1
		}
		if m.startCell <= p.x && p.x <= m.endCell && inside == 0 {
			inside = i + 1
		}
	}
	if end != 0 {
		return end
	}
	return inside
}

// tmuxSearchLower lowers A-Z alone, which keeps every byte's offset.
func tmuxSearchLower(text string) string {
	b := []byte(text)
	for i, c := range b {
		if c >= 'A' && c <= 'Z' {
			b[i] += 'a' - 'A'
		}
	}
	return string(b)
}

// tmuxSearchWidth is about how many cells text takes, with the standard
// library alone (invariant 7): it only places the match among the count, so
// it need not be exact.
func tmuxSearchWidth(text string) int {
	width := 0
	for _, r := range text {
		switch {
		case unicode.Is(unicode.Mn, r), unicode.Is(unicode.Me, r), unicode.Is(unicode.Cf, r):
		case r >= 0x1100 && r <= 0x115F, r >= 0x2E80 && r <= 0xA4CF,
			r >= 0xAC00 && r <= 0xD7A3, r >= 0xF900 && r <= 0xFAFF,
			r >= 0xFE30 && r <= 0xFE6F, r >= 0xFF00 && r <= 0xFF60,
			r >= 0xFFE0 && r <= 0xFFE6, r >= 0x1F300 && r <= 0x1F64F,
			r >= 0x1F900 && r <= 0x1F9FF, r >= 0x20000 && r <= 0x3FFFD:
			width += 2
		default:
			width++
		}
	}
	return width
}
