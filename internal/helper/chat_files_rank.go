package helper

import (
	"cmp"
	"slices"
	"strings"
	"unicode"

	"phroura/internal/proto"
)

type rankedChatFile struct {
	file  proto.ChatFile
	score int
}

func compareRankedChatFiles(a, b rankedChatFile) int {
	if order := cmp.Compare(b.score, a.score); order != 0 {
		return order
	}
	return cmp.Compare(a.file.Path, b.file.Path)
}

func rankChatFiles(files []proto.ChatFile, query string, limit int) []proto.ChatFile {
	matcher := newChatFileMatcher(query)
	best := make([]rankedChatFile, 0, limit)
	for _, file := range files {
		candidate := rankedChatFile{file: file}
		if query == "" {
			candidate.score = -strings.Count(strings.TrimSuffix(file.Path, "/"), "/")
		} else {
			score, ok := matcher.score(file)
			if !ok {
				continue
			}
			candidate.score = score
		}
		if len(best) == limit && compareRankedChatFiles(candidate, best[limit-1]) >= 0 {
			continue
		}
		if query != "" {
			candidate.file.Match = matcher.match()
		}
		i, _ := slices.BinarySearchFunc(best, candidate, compareRankedChatFiles)
		if len(best) == limit {
			best = best[:limit-1]
		}
		best = slices.Insert(best, i, candidate)
	}
	result := make([]proto.ChatFile, len(best))
	for i, candidate := range best {
		result[i] = candidate.file
	}
	return result
}

type chatFileMatchEnd struct {
	score int
	index int
}

type chatFileMatcher struct {
	positions map[rune][]int
	best      []chatFileMatchEnd
	latest    []chatFileMatchEnd
	// Predecessor rune positions, stored plus one. The path limit fits uint16.
	previous []uint16
	stride   int
}

func newChatFileMatcher(query string) chatFileMatcher {
	runes := []rune(query)
	matcher := chatFileMatcher{
		positions: make(map[rune][]int),
		best:      make([]chatFileMatchEnd, len(runes)),
		latest:    make([]chatFileMatchEnd, len(runes)),
	}
	for i := len(runes) - 1; i >= 0; i-- {
		r := foldChatFileRune(runes[i])
		matcher.positions[r] = append(matcher.positions[r], i)
	}
	return matcher
}

func foldChatFileRune(r rune) rune {
	if r <= unicode.MaxASCII {
		if 'a' <= r && r <= 'z' {
			return r - ('a' - 'A')
		}
		return r
	}
	first := r
	for folded := unicode.SimpleFold(r); folded != r; folded = unicode.SimpleFold(folded) {
		first = min(first, folded)
	}
	return first
}

func (m *chatFileMatcher) score(file proto.ChatFile) (int, bool) {
	if len(file.Path) < len(m.best) {
		return 0, false
	}
	clear(m.best)
	clear(m.latest)
	m.stride = len(file.Path)
	size := m.stride * len(m.best)
	m.previous = slices.Grow(m.previous[:0], size)[:size]
	lastSegment := strings.LastIndexByte(strings.TrimSuffix(file.Path, "/"), '/') + 1
	runeIndex := 0
	prevRune := '/'
	for byteIndex, r := range file.Path {
		points := 1
		if byteIndex >= lastSegment && r != '/' {
			points += 8
		}
		if prevRune == '/' || prevRune == '_' || prevRune == '-' || prevRune == '.' {
			points += 3
		}
		// Query indices are descending so their prefixes still end at an
		// earlier rune. Keep both the best and latest prefix for adjacency.
		for _, i := range m.positions[foldChatFileRune(r)] {
			score, from := points, -1
			if i > 0 {
				prefix := m.best[i-1]
				if prefix.score == 0 {
					continue
				}
				adjacent := m.latest[i-1]
				if adjacent.index == runeIndex-1 && adjacent.score+4 >= prefix.score {
					prefix = adjacent
					prefix.score += 4
				}
				score += prefix.score
				from = prefix.index
			}
			m.latest[i] = chatFileMatchEnd{score, runeIndex}
			if score > m.best[i].score {
				m.best[i] = m.latest[i]
			}
			m.previous[i*m.stride+runeIndex] = uint16(from + 1)
		}
		runeIndex++
		prevRune = r
	}
	best := m.best[len(m.best)-1].score
	// A trailing directory marker gets a small penalty so a matching file
	// such as src/app.go can precede src/app/ as in the protocol example.
	if file.Dir && best > 0 {
		return best - runeIndex - 3, true
	}
	return best - runeIndex, best > 0
}

func (m *chatFileMatcher) match() []int {
	last := len(m.best) - 1
	match := make([]int, len(m.best))
	index := m.best[last].index
	for i := last; i >= 0; i-- {
		match[i] = index
		index = int(m.previous[i*m.stride+index]) - 1
	}
	return match
}
