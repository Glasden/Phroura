package proto

import (
	"path"
	"strconv"
	"strings"
)

// SessionName returns ph-<project>-<n> (ADR-0002, protocol §6.5) for a
// session in project, n the smallest from 1 that taken does not report.
// The project's characters that may not stand in a new session's name
// (ValidNewSessionName) become "_", as do "~", "/" and "#", and it is cut so
// that the name fits: tmux stores a backslash twice and, before 3.5, a "$" as
// `\$`, and then nothing finds the name it was asked for. Bytes that are not
// UTF-8 read as U+FFFD, which becomes "_" too.
func SessionName(project string, taken func(name string) bool) string {
	var b strings.Builder
	for _, r := range project {
		if !sessionNameRune(r) || strings.ContainsRune("~/#$\\", r) {
			r = '_'
		}
		b.WriteRune(r)
	}
	p := strings.Trim(b.String(), "_")
	switch {
	case p != "":
	case project == "/":
		p = "root"
	default:
		p = "home"
	}
	for n := 1; ; n++ {
		suffix := "-" + strconv.Itoa(n)
		room := MaxSessionNameLen - len([]rune(SessionPrefix)) - len(suffix)
		if r := []rune(p); len(r) > room {
			p = string(r[:room])
		}
		if name := SessionPrefix + p + suffix; !taken(name) {
			return name
		}
	}
}

// SessionFolder is the display folder for a server path, with home shown as "~".
func SessionFolder(cwd, home string) string {
	if home != "" && cwd == path.Clean(home) {
		return "~"
	}
	return path.Base(cwd)
}
