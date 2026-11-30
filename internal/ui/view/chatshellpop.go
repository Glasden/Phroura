package view

import (
	"strings"
	"time"
	"unicode"
	"unicode/utf8"

	"github.com/egoist/mygo/ui"

	"phroura/internal/proto"
	"phroura/internal/textsafe"
	"phroura/internal/ui/icons"
	"phroura/internal/ui/locales"
	"phroura/internal/ui/theme"
)

// The completion of the box's command mode (ADR-0134 §5, DESIGN §9.20): ADR-0131's popup,
// its look and keys, for a shell. In the first word, or an empty box, it lists the commands
// run in this directory before and the names on PATH; in a word past it, the commands run
// before and the files under the agent's directory. Choosing only inserts. Unlike the
// popup of messages, no row is chosen till the arrows choose one: Enter runs what the user
// typed, never a row the user didn't choose (Tab takes the first).

// chatShellRowKind is what a row of the completion's popup is.
type chatShellRowKind int

const (
	// chatShellRowHead: a group's heading, which no key chooses.
	chatShellRowHead chatShellRowKind = iota
	chatShellRowHistory
	chatShellRowCommand
	chatShellRowFile
)

// chatShellRow is a row of the completion's popup.
type chatShellRow struct {
	kind    chatShellRowKind
	head    string
	history ShellHistory
	command string
	file    *proto.ChatFile
}

// chatShellPop is what the completion's popup keeps from frame to frame. The keys it takes
// go by what it showed as the box was last built: they come between frames.
type chatShellPop struct {
	// text is the box's text as it was last built, word the word at its caret then, open
	// whether the popup showed and rows what it listed; sel is the row chosen, -1 for none.
	text string
	word chatShellWord
	open bool
	rows []chatShellRow
	sel  int
	// key is the text before the caret sel was chosen for: other text chooses none again.
	// moved says that the keys moved sel, which scrolls into view.
	key   string
	moved bool
	// shut is the text Escape closed the popup at, or a command taken whole put in the
	// box: it stays closed while the box holds it. shutOn says that it does.
	shut   string
	shutOn bool
	// ptr and over are where the pointer was on the rows, and seen that they were
	// measured.
	ptr        [2]float32
	over, seen bool
	// want is the text before the caret typed last, at wantAt, for the wait before asking
	// what completes it; asked is the text last asked for, at askAt.
	want, asked   string
	wantAt, askAt time.Time
	// caret is where the caret goes as the box is next built, after an insert: caretSet
	// says that it waits.
	caret    int
	caretSet bool
}

// chatShellWord is a word of the box's text in command mode, as a shell splits it: runes
// start to end of the text, its place among the words, and its value with its quotes and
// escapes taken out.
type chatShellWord struct {
	start, end, index int
	value             string
}

// chatShellOperators end a word as a space does: a pipe, a list, a redirection.
const chatShellOperators = "|&;<>()"

// chatShellBreak says that r ends a word outside quotes.
func chatShellBreak(r rune) bool {
	return unicode.IsSpace(r) || strings.ContainsRune(chatShellOperators, r)
}

// chatShellWordAt finds the word at caret, in runes, in text: the one the caret is in or at
// the end of, else an empty one where the caret is.
func chatShellWordAt(text string, caret int) chatShellWord {
	r := []rune(text)
	caret = min(max(caret, 0), len(r))
	index := 0
	for i := 0; i < len(r); {
		if chatShellBreak(r[i]) {
			if i >= caret {
				break
			}
			i++
			continue
		}
		if i > caret {
			break
		}
		start := i
		var value strings.Builder
		quote := rune(0)
	word:
		for ; i < len(r); i++ {
			ch := r[i]
			switch {
			case quote == '\'':
				if ch == '\'' {
					quote = 0
				} else {
					value.WriteRune(ch)
				}
			case quote == '"':
				switch {
				case ch == '"':
					quote = 0
				case ch == '\\' && i+1 < len(r):
					i++
					value.WriteRune(r[i])
				default:
					value.WriteRune(ch)
				}
			case ch == '\'' || ch == '"':
				quote = ch
			case ch == '\\' && i+1 < len(r):
				i++
				value.WriteRune(r[i])
			case chatShellBreak(ch):
				break word
			default:
				value.WriteRune(ch)
			}
		}
		if caret >= start && caret <= i {
			return chatShellWord{start: start, end: i, index: index, value: value.String()}
		}
		index++
	}
	return chatShellWord{start: caret, end: caret, index: index}
}

// chatShellQuote writes a path as a shell reads it back as it is: bare while nothing in it
// means anything to the shell, else as a quoted word. One that begins with a dash goes after ./, not
// to be read as an option.
func chatShellQuote(p string) string {
	if strings.HasPrefix(p, "-") {
		p = "./" + p
	}
	return chatShellQuoteWord(p)
}

func chatShellQuoteWord(p string) string {
	plain := p != "" && !strings.ContainsFunc(p, func(r rune) bool {
		return unicode.IsSpace(r) || unicode.IsControl(r) || strings.ContainsRune("'\"\x60$&;|<>()*?[]{}!#~\\=%^", r)
	})
	if plain {
		return p
	}
	return "'" + chatShellWordEscapes.Replace(p) + "'"
}

func chatShellQuoteCommand(name string) string {
	switch name {
	case "case", "esac", "if", "then", "elif", "else", "fi", "for", "while", "until", "in", "do", "done",
		"select", "function", "time", "coproc", "foreach", "repeat", "nocorrect", "noglob",
		"and", "or", "not", "begin", "end", "switch", "break", "continue", "return", "command", "builtin", "exec":
		return "'" + name + "'"
	default:
		return chatShellQuoteWord(name)
	}
}

// Escape quotes and backslashes outside the quoted pieces. A backslash
// inside single quotes is treated differently by fish and POSIX shells.
var chatShellWordEscapes = strings.NewReplacer("'", "'\\''", "\\", "'\\\\'")

// chatShellFilesFor says whether the popup lists files for word: a word past the first,
// something typed of it, not an option, for an agent whose server lists files.
func chatShellFilesFor(p *ChatPane, word chatShellWord) bool {
	v := word.value
	return word.index > 0 && v != "" && !strings.HasPrefix(v, "-") && p.chatSpec().ChatFiles &&
		len(v) <= proto.MaxChatFilesQueryBytes && !strings.ContainsFunc(v, unicode.IsControl)
}

// chatShellRows is what the popup lists for word in text: the commands run before, but the
// one the box holds; the names on PATH, in the first word; the files, past it. Each group
// under its heading. What came for other text shows till what comes for this.
func chatShellRows(tx locales.Messages, p *ChatPane, text string, word chatShellWord) []chatShellRow {
	var rows []chatShellRow
	co := p.Shell.Complete
	if co.Read && !co.Failed {
		var hist []chatShellRow
		for _, h := range co.History {
			if h.Command != text && strings.TrimSpace(h.Command) != "" {
				hist = append(hist, chatShellRow{kind: chatShellRowHistory, history: h})
			}
		}
		if len(hist) > 0 {
			rows = append(rows, chatShellRow{kind: chatShellRowHead, head: tx.ChatShellPopHistory()})
			rows = append(rows, hist...)
		}
		if word.index == 0 && len(co.Commands) > 0 {
			rows = append(rows, chatShellRow{kind: chatShellRowHead, head: tx.ChatShellPopCommands()})
			for _, name := range co.Commands {
				rows = append(rows, chatShellRow{kind: chatShellRowCommand, command: name})
			}
		}
	}
	if f := p.Files; chatShellFilesFor(p, word) && f.Read && !f.Failed && len(f.Files) > 0 {
		rows = append(rows, chatShellRow{kind: chatShellRowHead, head: tx.ChatShellPopFiles()})
		for i := range f.Files {
			rows = append(rows, chatShellRow{kind: chatShellRowFile, file: &f.Files[i]})
		}
	}
	return rows
}

// chatShellPopAsk asks the app for what completes the text before the caret, once it has
// stood a moment (the first at once), and for the files the word names, as the @ popup
// does (protocol §6.41, §6.40).
func chatShellPopAsk(c *ui.Context, m *Model, p *ChatPane, name, before string, word chatShellWord, now time.Time) {
	pop := &p.shell.pop
	co := p.Shell.Complete
	have := co.Loading && co.Want == before || co.Read && co.Text == before && !co.Loading
	// Once for each text, from when command mode begins: what was run here then, and what
	// completes each text typed since.
	asked := pop.asked == before && !pop.askAt.IsZero()
	if !asked && (!have || pop.askAt.IsZero()) {
		if pop.want != before {
			pop.want, pop.wantAt = before, now
		}
		due := pop.wantAt.Add(time.Duration(proto.ChatFilesDebounceMs) * time.Millisecond)
		if pop.askAt.IsZero() {
			// As command mode begins: what was run here before shows at once.
			due = now
		}
		if wait := due.Sub(now); wait > 0 {
			c.After(wait)
		} else {
			pop.asked, pop.askAt = before, now
			m.later(func() { m.do(Action{Kind: DoShellComplete, Session: name, Name: before}) })
		}
	}
	if chatShellFilesFor(p, word) {
		chatPopAsk(c, m, p, name, chatPopToken{kind: chatPopFile, start: word.start, end: word.end, query: word.value}, now)
	}
}

// ResetShellCompletion clears the results and allows the same query to be sent
// again when the Chat's agent or serve changes.
func (p *ChatPane) ResetShellCompletion() {
	p.Shell.Complete = ShellCompletion{}
	pop := &p.shell.pop
	pop.want, pop.asked = "", ""
	pop.wantAt, pop.askAt = time.Time{}, time.Time{}
	pop.open, pop.rows, pop.sel = false, nil, -1
	if p.shell.on && p.pop.asked.kind == chatPopFile {
		p.pop.asked = chatPopToken{}
	}
}

// chatShellPopKey keys the completion's overlay while it shows (widget's keyOverlay).
type chatShellPopKey struct{ p *ChatPane }

// chatShellPopView builds the completion's popup over box, for the box in command mode as
// it was just built. Like the @ popup it never takes the keyboard (chatShellPopTakeKey).
func chatShellPopView(c *ui.Context, t *theme.Tokens, m *Model, p *ChatPane, name string, box ui.Element) {
	pop := &p.shell.pop
	tx := locales.In(c.Locale())
	draft := p.Draft
	before := chatShellRunes(draft, p.caret)
	word := chatShellWordAt(draft, p.caret)
	if pop.shutOn && pop.shut != draft {
		pop.shutOn = false
	}
	want := p.shell.on && p.caretIn && !p.Sending && !pop.shutOn
	if want {
		chatShellPopAsk(c, m, p, name, before, word, c.Now())
	}
	rows := chatShellRows(tx, p, draft, word)
	if before != pop.key {
		pop.sel, pop.key = -1, before
	}
	if pop.sel >= len(rows) || pop.sel >= 0 && rows[pop.sel].kind == chatShellRowHead {
		pop.sel = -1
	}
	open := want && len(rows) > 0
	pop.text, pop.word, pop.rows, pop.open = draft, word, rows, open
	if !open {
		pop.seen = false
		return
	}
	ui.Overlay(c.Key(chatShellPopKey{p}), func() {
		panel := ui.Column(c.Key("chat-shell-pop")).AttachTo(box, ui.AnchorTopLeft, ui.AnchorBottomLeft).
			Margin(0, 0, t.Space(2), 0).Width(box.Bounds().W).Radius(t.Radius.Lg).
			Background(t.Color.Overlay).Label(tx.ChatShellPop()).Transition(t.Motion.Pop()).KeepFocus()
		t.Elevation.Pop.Apply(panel)
		panel.Children(func() {
			chosen, hover := -1, -1
			list := ui.Scroll(c.Key("chat-shell-pop-rows")).Padding(t.Space(1)).
				MaxHeight(t.Height.MenuRow*float32(t.Chat.PopRows) + t.Space(2))
			list.Children(func() {
				for i, row := range rows {
					if row.kind == chatShellRowHead {
						ui.Row(c.Key(i)).Height(t.Height.Compact).Padding(t.Space(1), t.Space(2.5), 0, t.Space(2.5)).
							AlignItems(ui.Center).Children(func() {
							text(c, row.head, t.Type.Caption, t.Color.TextMuted)
						})
						continue
					}
					r := chatShellRowView(c.Key(i), t, tx, p, row, i == pop.sel)
					if r.Hovered() {
						hover = i
					}
					if r.Clicked() {
						chosen = i
					}
					if i == pop.sel && pop.moved {
						r.ScrollIntoView()
					}
				}
			})
			pop.moved = false
			x, y, over := list.PointerPosition()
			ptr := [2]float32{x, y}
			if pop.seen && (over != pop.over || over && ptr != pop.ptr) && hover >= 0 && hover != pop.sel {
				pop.sel = hover
				c.Invalidate()
			}
			pop.ptr, pop.over, pop.seen = ptr, over, true
			chatShellPopFoot(c, t, tx, p)
			if chosen >= 0 {
				pop.sel = chosen
				// Command mode's own text, of the user's choosing: the box stays in it,
				// unless something else comes in the box before it is built again.
				chatShellPopChoose(p, rows[chosen], p.Draft, p.writeComposerDraft)
			}
		})
	})
}

// chatShellRowView builds a row the user can choose, sel on StateHover, where muted words
// take TextSecondary (§5.2).
func chatShellRowView(c *ui.Context, t *theme.Tokens, tx locales.Messages, p *ChatPane, row chatShellRow, sel bool) ui.Element {
	muted := t.Color.TextMuted
	if sel {
		muted = t.Color.TextSecondary
	}
	r := ui.Row(c).Height(t.Height.MenuRow).Padding(0, t.Space(2.5)).Gap(t.Space(2.5)).Radius(t.Radius.Md).
		AlignItems(ui.Center).Cursor(ui.CursorPointer)
	if sel {
		r.Background(t.Color.StateHover)
	}
	monoSpans := func(s string, match []int) ui.Element {
		return ui.RichText(c, chatPopSpans(s, 0, match, t.Type.Body.Weight, t.Color.Text)...).SingleLine().
			FontSize(t.Type.Small.Size).TextColor(t.Color.Text).Font(t.Font.Mono).FontFeatures(monoFeatures(t)...)
	}
	switch row.kind {
	case chatShellRowHistory:
		cmd := textsafe.Line(row.history.Command, 400)
		match := row.history.Match
		if cmd != row.history.Command {
			// Made safe, it is not the text the positions are of.
			match = nil
		}
		r.Label(cmd).Children(func() {
			icon(c, icons.History, t.Icon.Small, muted)
			monoSpans(cmd, match).Shrink(1).MinWidth(0)
		})
	case chatShellRowCommand:
		name := textsafe.Line(row.command, 200)
		typed := utf8.RuneCountInString(p.shell.pop.word.value)
		match := make([]int, 0, typed)
		for i := range min(typed, utf8.RuneCountInString(name)) {
			match = append(match, i)
		}
		r.Label(name).Children(func() {
			icon(c, icons.SquareTerminal, t.Icon.Small, muted)
			monoSpans(name, match).Shrink(1).MinWidth(0)
		})
	default:
		chatPopFileRow(c, t, tx, p, r, *row.file, muted)
	}
	return r
}

// chatShellPopFoot is the popup's bottom line: the keys, and where the commands run.
func chatShellPopFoot(c *ui.Context, t *theme.Tokens, tx locales.Messages, p *ChatPane) {
	ui.Box(c).Height(1).Shrink(0).Background(t.Color.Hairline)
	ui.Row(c.Key("chat-shell-pop-foot")).Height(t.Height.Compact).Padding(0, t.Space(3.5)).Gap(t.Space(1.5)).
		AlignItems(ui.Center).Children(func() {
		key := func(k, word string) {
			kbd(c, t, k)
			text(c, word, t.Type.Caption, t.Color.TextMuted).Shrink(0).Margin(0, t.Space(2), 0, 0)
		}
		key("↑↓", tx.ChatPopMove())
		key("Tab", tx.ChatPopInsert())
		key("Esc", tx.ChatPopClose())
		grow(c)
		if p.Shell.Complete.Env == chatShellEnvServe {
			text(c, tx.ChatShellPopEnvServe(), t.Type.Caption, t.Color.TextMuted).Shrink(1).MinWidth(0).
				Tooltip(tx.ChatShellEnvServeTip())
		} else if dir := p.Shell.Dir; dir != "" {
			root := tilde(p.Home, dir)
			text(c, textsafe.MiddlePath(root, chatPopDirMost), t.Type.Caption, t.Color.TextMuted).Shrink(1).MinWidth(0).
				Tooltip(tx.ChatShellPlaceholder(textsafe.MiddlePath(root, 200)))
		}
	})
}

// chatShellPopNext is the row the arrows choose next from sel, by step, past the headings:
// the first for none.
func chatShellPopNext(rows []chatShellRow, sel, step int) int {
	n := len(rows)
	if n == 0 {
		return -1
	}
	if sel < 0 {
		step, sel = 1, -1
	}
	for range n {
		sel = ((sel+step)%n + n) % n
		if rows[sel].kind != chatShellRowHead {
			return sel
		}
	}
	return -1
}

// chatShellPopTakeKey takes a key of the box in command mode while the popup shows, as the
// box was last built: the arrows choose a row, Tab takes the one chosen or the first, Enter
// the one chosen; with none chosen, Enter runs the command. Escape closes the popup. It runs
// between frames, with k.
func chatShellPopTakeKey(m *Model, p *ChatPane, name string, k ui.TextKey) bool {
	pop := &p.shell.pop
	if !pop.open || k.Mods != 0 {
		return false
	}
	switch k.Key {
	case ui.KeyUp, ui.KeyDown:
		step := 1
		if k.Key == ui.KeyUp {
			step = -1
		}
		pop.sel, pop.moved = chatShellPopNext(pop.rows, pop.sel, step), true
		return true
	case ui.KeyEscape:
		pop.shut, pop.shutOn, pop.open = pop.text, true, false
		return true
	case ui.KeyTab, ui.KeyEnter:
		sel := pop.sel
		if sel < 0 {
			if k.Key == ui.KeyEnter {
				return false
			}
			sel = chatShellPopNext(pop.rows, -1, 1)
		}
		if text := k.Text(); text == pop.text && sel >= 0 && sel < len(pop.rows) {
			// Command mode's own text, of the user's choosing: the box stays in it (not
			// chatShellSet, which takes it out).
			chatShellPopChoose(p, pop.rows[sel], text, func(s string) { chatShellSet(p, k, s) })
		}
		// Typed past what the popup showed: this key neither runs nor takes a row the user
		// didn't see.
		return true
	}
	return false
}

// chatShellPopChoose does what choosing row does with text, the box's: set writes the box.
// A command run before takes the box's place whole, the popup closing on it; a name on PATH
// the first word, a space after it; a file the word, quoted as the shell needs it, a space
// after it, and a directory the word with no space, the popup going on into it.
func chatShellPopChoose(p *ChatPane, row chatShellRow, text string, set func(string)) {
	pop := &p.shell.pop
	w := pop.word
	r := []rune(text)
	if w.start > w.end || w.end > len(r) {
		return
	}
	before, after := string(r[:w.start]), string(r[w.end:])
	put := func(in string, space bool) {
		caret := w.start + utf8.RuneCountInString(in)
		if space {
			if a, _ := utf8.DecodeRuneInString(after); after == "" || !unicode.IsSpace(a) {
				in += " "
			}
			caret++
		}
		set(before + in + after)
		pop.caret, pop.caretSet = caret, true
	}
	switch row.kind {
	case chatShellRowHistory:
		set(row.history.Command)
		pop.caret, pop.caretSet = utf8.RuneCountInString(row.history.Command), true
		pop.shut, pop.shutOn = row.history.Command, true
	case chatShellRowCommand:
		put(chatShellQuoteCommand(row.command), true)
	case chatShellRowFile:
		f := *row.file
		if f.Dir {
			dir := f.Path
			if !strings.HasSuffix(dir, "/") {
				dir += "/"
			}
			put(chatShellQuote(dir), false)
			return
		}
		put(chatShellQuote(f.Path), true)
	}
}
