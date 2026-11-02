package app

import (
	"errors"
	"path"
	"strings"
	"unicode"
	"unicode/utf8"
)

// validPathText rejects terminal controls before cleaning or quoting input.
func validPathText(s string) bool {
	return s != "" && utf8.ValidString(s) && !strings.ContainsFunc(s, unicode.IsControl)
}

// resolveTypedPath preserves spaces and treats input as a path, without shell
// expansion beyond ~ and ~/. Relative paths require an absolute project base.
func resolveTypedPath(text, home, base string) (string, error) {
	if !validPathText(text) {
		return "", errors.New("invalid path")
	}
	if text == "~" || strings.HasPrefix(text, "~/") {
		if !validPathText(home) || !path.IsAbs(home) {
			return "", errors.New("server home is unavailable")
		}
		if text == "~" {
			return path.Clean(home), nil
		}
		return path.Join(home, text[2:]), nil
	}
	if path.IsAbs(text) {
		return path.Clean(text), nil
	}
	// A project created before the first snapshot can still be named ~.
	if base == "~" || strings.HasPrefix(base, "~/") {
		var err error
		base, err = resolveTypedPath(base, home, "")
		if err != nil {
			return "", err
		}
	}
	if !validPathText(base) || !path.IsAbs(base) {
		return "", errors.New("project directory is unavailable")
	}
	return path.Join(base, text), nil
}

// pathInput makes one shell argument, always single-quoted by shellQuote.
// Spaces on both sides separate it from adjacent input; no Enter is sent.
func pathInput(abs, base string) (string, error) {
	if !validPathText(abs) || !path.IsAbs(abs) {
		return "", errors.New("invalid absolute path")
	}
	p := path.Clean(abs)
	if validPathText(base) && path.IsAbs(base) {
		base = path.Clean(base)
		switch {
		case p == base:
			p = "."
		case strings.HasPrefix(p, strings.TrimSuffix(base, "/")+"/"):
			p = strings.TrimPrefix(p, strings.TrimSuffix(base, "/")+"/")
		}
	}
	if strings.HasPrefix(p, "-") {
		p = "./" + p
	}
	return " " + shellQuote(p) + " ", nil
}

// insertPath types into the shown session without changing focus. Send queues
// input; the terminal's own goroutine performs the potentially blocking write.
func (a *App) insertPath(abs string) {
	tab := a.terminals[a.m.Shown]
	if a.m.Shown == "" || a.m.Shown == unownedOwner || tab == nil || tab.term == nil {
		return
	}
	_, base := a.groupOf(a.m.Shown)
	if a.tmux != nil {
		for _, session := range a.tmux.Sessions {
			if session.Name == a.m.Shown {
				pane, _ := sessionPanes(session)
				if pane != nil && validPathText(pane.CWD) && path.IsAbs(pane.CWD) {
					base = pane.CWD
				}
				break
			}
		}
	}
	if resolved, err := resolveTypedPath(base, a.serverHome, ""); err == nil {
		base = resolved
	}
	input, err := pathInput(abs, base)
	if err == nil {
		tab.term.Send([]byte(input))
	}
}
