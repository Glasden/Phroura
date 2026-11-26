package app

import (
	"errors"
	"path"
	"strings"
	"unicode"
	"unicode/utf8"

	"phroura/internal/proto"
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

// insertRel is abs as an insert writes it (§9.16): from base when it lies under
// it, "." for base itself, else whole.
func insertRel(abs, base string) (string, error) {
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
	return p, nil
}

// pathInput makes one shell argument, always single-quoted by shellQuote.
// Spaces on both sides separate it from adjacent input; no Enter is sent.
func pathInput(abs, base string) (string, error) {
	p, err := insertRel(abs, base)
	if err != nil {
		return "", err
	}
	if strings.HasPrefix(p, "-") {
		p = "./" + p
	}
	return " " + shellQuote(p) + " ", nil
}

// chatPathText is abs as text for an agent to read in a message (§9.16): from
// base as pathInput has it, but not quoted for a shell, which never reads it;
// in backticks when a space or a backtick in it would blur where it ends.
func chatPathText(abs, base string) (string, error) {
	p, err := insertRel(abs, base)
	if err != nil {
		return "", err
	}
	if !strings.ContainsFunc(p, func(r rune) bool { return unicode.IsSpace(r) || r == '`' }) {
		return p, nil
	}
	return codeSpan(p), nil
}

// codeSpan is s as a Markdown code span: fenced by a run of backticks longer
// than any in s, with a space inside each end when s begins or ends with one.
func codeSpan(s string) string {
	longest, run := 0, 0
	for _, r := range s {
		if r == '`' {
			run++
			longest = max(longest, run)
		} else {
			run = 0
		}
	}
	fence := strings.Repeat("`", longest+1)
	if strings.HasPrefix(s, "`") || strings.HasSuffix(s, "`") {
		s = " " + s + " "
	}
	return fence + s + fence
}

// insertPath types abs where the user writes to the shown session's agent, from
// the directory its pane is in (insertInput).
func (a *App) insertPath(abs string) {
	name := a.m.Shown
	if name == "" || name == unownedOwner {
		return
	}
	base := a.sessionDir(name)
	if a.tmux != nil {
		for _, session := range a.tmux.Sessions {
			if session.Name == name {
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
	if err != nil {
		return
	}
	chat, err := chatPathText(abs, base)
	if err != nil {
		return
	}
	a.insertInput(name, chat, input)
}

// insertCommit types the commit hash where insertPath types a path (§9.8): hex,
// which neither a shell nor a message reads as anything else.
func (a *App) insertCommit(hash string) {
	name := a.m.Shown
	if name == "" || name == unownedOwner || !proto.ValidGitCommitHash(hash) {
		return
	}
	a.insertInput(name, hash, " "+hash+" ")
}

// insertInput puts text where the user writes to the agent of session name,
// without changing focus (§9.16): chat into the box of its Chat while that
// shows, at the box's caret, else term into its terminal's input line, never
// with Enter. Send queues input; the terminal's own goroutine performs the
// potentially blocking write.
func (a *App) insertInput(name, chat, term string) {
	if a.m.ChatOn(name) {
		// Not the terminal behind it: what goes there doesn't show, and
		// lands in the agent's box the Chat doesn't hold.
		if p := a.m.Chats[name]; p != nil {
			p.Insert(chat)
		}
		return
	}
	tab := a.terminals[name]
	if tab == nil || tab.term == nil {
		return
	}
	tab.term.Send([]byte(term))
}
