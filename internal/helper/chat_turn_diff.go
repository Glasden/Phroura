package helper

import (
	"context"
	"strings"
)

// Keep the line terminator as part of a line, as git numstat does.
func chatTurnLines(text string) []string {
	if text == "" {
		return nil
	}
	lines := strings.SplitAfter(text, "\n")
	if lines[len(lines)-1] == "" {
		lines = lines[:len(lines)-1]
	}
	return lines
}

const maxChatTurnDistance = 4096

// Myers' furthest-reaching paths need O(D) storage when only counts, rather
// than the actual script, are needed. Each edit inserts or deletes one line.
func chatTurnCounts(ctx context.Context, old, now *string) (int, int, bool) {
	var a, b []string
	if old != nil {
		a = chatTurnLines(*old)
	}
	if now != nil {
		b = chatTurnLines(*now)
	}
	for len(a) > 0 && len(b) > 0 && a[0] == b[0] {
		a, b = a[1:], b[1:]
	}
	for len(a) > 0 && len(b) > 0 && a[len(a)-1] == b[len(b)-1] {
		a, b = a[:len(a)-1], b[:len(b)-1]
	}
	n, m := len(a), len(b)
	if abs(n-m) > maxChatTurnDistance {
		return 0, 0, false
	}
	if n == 0 || m == 0 {
		return m, n, n+m <= maxChatTurnDistance
	}
	offset := maxChatTurnDistance + 1
	v := make([]int, 2*maxChatTurnDistance+3)
	for d := 0; d <= maxChatTurnDistance; d++ {
		if ctx.Err() != nil {
			return 0, 0, false
		}
		for k := -d; k <= d; k += 2 {
			x := 0
			if k == -d || k != d && v[offset+k-1] < v[offset+k+1] {
				x = v[offset+k+1]
			} else {
				x = v[offset+k-1] + 1
			}
			y := x - k
			for x < n && y < m && a[x] == b[y] {
				x++
				y++
			}
			v[offset+k] = x
			if x >= n && y >= m {
				return (d + m - n) / 2, (d + n - m) / 2, true
			}
		}
	}
	return 0, 0, false
}

func abs(n int) int {
	if n < 0 {
		return -n
	}
	return n
}
