package helper

import (
	"errors"
	"fmt"
	"strings"
)

// span is a range of a side's lines as mygo's diff viewer numbers them:
// from 0, end exclusive, the text split at every "\n" (viewerLines), so
// that a text ending in "\n" has an empty last line.
type span struct{ Start, End int }

// hunkPatch returns a unified diff that turns from, the raw text of the side
// the patch is applied to, into from with the lines fromLines replaced by the
// lines toLines of to. Both texts are raw: the bytes git has, before the
// viewer's cleaning (textsafe.Code) and its \r\n folding, which keep every
// "\n" and so every line number. The patch carries context lines of from
// around the change, at most context on each side, and marks the last line
// of either side that has no "\n".
//
// Staging a hunk of the unstaged view applies it to the index with from the
// index and to the worktree; unstaging one of the staged view applies it to
// the index with from the index and to HEAD; discarding one of the unstaged
// view applies it to the worktree with from the worktree and to the index.
// Every patch is applied forwards, so that its context is always the target's.
func hunkPatch(name, from, to string, fromLines, toLines span, context int) (string, error) {
	fl, tl := viewerLines(from), viewerLines(to)
	if fromLines.Start < 0 || fromLines.Start > fromLines.End || fromLines.End > len(fl) ||
		toLines.Start < 0 || toLines.Start > toLines.End || toLines.End > len(tl) {
		return "", fmt.Errorf("hunk %v -> %v outside the texts (%d, %d lines)", fromLines, toLines, len(fl), len(tl))
	}
	desired := make([]string, 0, len(fl)-(fromLines.End-fromLines.Start)+(toLines.End-toLines.Start))
	desired = append(desired, fl[:fromLines.Start]...)
	desired = append(desired, tl[toLines.Start:toLines.End]...)
	desired = append(desired, fl[fromLines.End:]...)
	want := strings.Join(desired, "\n")

	// In lines that keep their "\n", the last one of a text without a final
	// newline differs from the same line with one, as git sees them.
	a, b := keepLines(from), keepLines(want)
	p := 0
	for p < len(a) && p < len(b) && a[p] == b[p] {
		p++
	}
	s := 0
	for s < len(a)-p && s < len(b)-p && a[len(a)-1-s] == b[len(b)-1-s] {
		s++
	}
	if p == len(a) && p == len(b) {
		return "", errors.New("the hunk changes nothing")
	}
	before, after := min(context, p), min(context, s)
	oldFirst := p - before
	oldLen := len(a) - s - p + before + after
	newLen := len(b) - s - p + before + after

	var out strings.Builder
	q := quotePath("a/"+name) + " " + quotePath("b/"+name)
	fmt.Fprintf(&out, "diff --git %s\n--- %s\n+++ %s\n", q, quotePath("a/"+name), quotePath("b/"+name))
	fmt.Fprintf(&out, "@@ -%s +%s @@\n", rangeOf(oldFirst, oldLen), rangeOf(oldFirst, newLen))
	line := func(mark byte, l string) {
		out.WriteByte(mark)
		if strings.HasSuffix(l, "\n") {
			out.WriteString(l)
			return
		}
		out.WriteString(l)
		out.WriteString("\n\\ No newline at end of file\n")
	}
	for _, l := range a[oldFirst:p] {
		line(' ', l)
	}
	for _, l := range a[p : len(a)-s] {
		line('-', l)
	}
	for _, l := range b[p : len(b)-s] {
		line('+', l)
	}
	for _, l := range a[len(a)-s : len(a)-s+after] {
		line(' ', l)
	}
	return out.String(), nil
}

// viewerLines splits text into lines as mygo's diff model does: at every
// "\n", and an empty text into no lines at all, not one empty line.
func viewerLines(text string) []string {
	if text == "" {
		return nil
	}
	return strings.Split(text, "\n")
}

// keepLines splits text after every "\n"; a last line without one is kept
// as it is. An empty text has no lines.
func keepLines(text string) []string {
	var out []string
	for text != "" {
		i := strings.IndexByte(text, '\n')
		if i < 0 {
			out = append(out, text)
			break
		}
		out = append(out, text[:i+1])
		text = text[i+1:]
	}
	return out
}

// rangeOf writes a hunk header's range: its first line from 1, or the line
// before it when it has none, as git writes them.
func rangeOf(first0, n int) string {
	if n == 0 {
		return fmt.Sprintf("%d,0", first0)
	}
	return fmt.Sprintf("%d,%d", first0+1, n)
}

// quotePath quotes a path of a patch as git does (quote_c_style), always:
// git apply unquotes names in double quotes whatever they hold.
func quotePath(p string) string {
	var b strings.Builder
	b.WriteByte('"')
	for i := 0; i < len(p); i++ {
		c := p[i]
		switch c {
		case '"', '\\':
			b.WriteByte('\\')
			b.WriteByte(c)
		case '\a':
			b.WriteString(`\a`)
		case '\b':
			b.WriteString(`\b`)
		case '\t':
			b.WriteString(`\t`)
		case '\n':
			b.WriteString(`\n`)
		case '\v':
			b.WriteString(`\v`)
		case '\f':
			b.WriteString(`\f`)
		case '\r':
			b.WriteString(`\r`)
		default:
			if c < 0x20 || c >= 0x7f {
				fmt.Fprintf(&b, `\%03o`, c)
			} else {
				b.WriteByte(c)
			}
		}
	}
	b.WriteByte('"')
	return b.String()
}
