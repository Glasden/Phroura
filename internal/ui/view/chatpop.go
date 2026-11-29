package view

import (
	"cmp"
	"path"
	"slices"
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
	"phroura/internal/ui/widget"
)

// The box's popup of commands, skills and files (ADR-0131, DESIGN §9.20): the box's
// own completion, which only ever inserts. The agent's TUI never sees it.

// chatPopKind is what the word at the caret asks the popup for.
type chatPopKind int

const (
	chatPopNone chatPopKind = iota
	// chatPopCommand: a / that begins the box, for its commands (Claude's and agy's
	// skills too).
	chatPopCommand
	// chatPopSkill: a $ that begins a word, for Codex's skills.
	chatPopSkill
	// chatPopFile: an @ that begins a word, for the files under the agent's directory.
	chatPopFile
)

const (
	// chatPopMost is the most commands the popup lists, its rows scrolling.
	chatPopMost = 200
	// chatPopNoteFor is how long the status line says that a command chosen is for
	// the terminal, as a refusal shows (chatRefusedFor).
	chatPopNoteFor = 8 * time.Second
	// chatPopDirMost is the most runes of a file's directory a row shows, its middle
	// giving way.
	chatPopDirMost = 80
)

// chatPopToken is the word at the caret that the popup answers: from its trigger at
// start to its end, in runes of the box's text, and the query between the trigger
// and the caret.
type chatPopToken struct {
	kind       chatPopKind
	start, end int
	query      string
}

// same says that t is the word u is, whatever was typed in it since.
func (t chatPopToken) same(u chatPopToken) bool {
	return t.kind != chatPopNone && t.kind == u.kind && t.start == u.start
}

// chatPopTokenAt finds the word at caret, in runes, in text that opens the agent's
// popup: a / that begins the box, a $ that begins a word where skills go by it, an @
// that begins a word where the server lists files. None while the caret is before the
// trigger or past the word.
func chatPopTokenAt(spec proto.AgentSpec, text string, caret int) chatPopToken {
	r := []rune(text)
	if caret <= 0 || caret > len(r) {
		return chatPopToken{}
	}
	start := caret
	for start > 0 && !unicode.IsSpace(r[start-1]) {
		start--
	}
	if start == caret {
		return chatPopToken{}
	}
	end := caret
	for end < len(r) && !unicode.IsSpace(r[end]) {
		end++
	}
	tok := chatPopToken{start: start, end: end, query: string(r[start+1 : caret])}
	switch r[start] {
	case '/':
		// The box's first word only, and not a path typed at its start.
		first := 0
		for first < len(r) && unicode.IsSpace(r[first]) {
			first++
		}
		if spec.ChatCommands == nil || first != start || strings.ContainsRune(tok.query, '/') {
			return chatPopToken{}
		}
		tok.kind = chatPopCommand
	case '$':
		if spec.ChatCommands == nil || spec.ChatCommands.SkillPrefix != proto.ChatSkillPrefix || strings.ContainsRune(tok.query, '$') {
			return chatPopToken{}
		}
		tok.kind = chatPopSkill
	case '@':
		// Claude's @"…" quotes a path with a space: the query is past the quote.
		tok.query = strings.TrimPrefix(tok.query, "\"")
		if !spec.ChatFiles || len(tok.query) > proto.MaxChatFilesQueryBytes || strings.ContainsFunc(tok.query, unicode.IsControl) {
			return chatPopToken{}
		}
		tok.kind = chatPopFile
	default:
		return chatPopToken{}
	}
	return tok
}

// chatPopCont is a directory the popup put in for an agent that reads bare paths
// (ADR-0131 §4): the word that begins at start with prefix, the directory, goes on
// asking for files with no @, the popup listing what is under it.
type chatPopCont struct {
	start  int
	prefix string
}

// chatPopContAt finds the word at caret, in runes, in text that goes on from the
// directory cont put in: a file query, the whole word to the caret.
func chatPopContAt(text string, caret int, cont chatPopCont) chatPopToken {
	r := []rune(text)
	if cont.prefix == "" || cont.start < 0 || caret <= cont.start || caret > len(r) ||
		cont.start > 0 && !unicode.IsSpace(r[cont.start-1]) {
		return chatPopToken{}
	}
	if slices.ContainsFunc(r[cont.start:caret], unicode.IsSpace) {
		return chatPopToken{}
	}
	word := string(r[cont.start:caret])
	if !strings.HasPrefix(word, cont.prefix) || len(word) > proto.MaxChatFilesQueryBytes || strings.ContainsFunc(word, unicode.IsControl) {
		return chatPopToken{}
	}
	end := caret
	for end < len(r) && !unicode.IsSpace(r[end]) {
		end++
	}
	return chatPopToken{kind: chatPopFile, start: cont.start, end: end, query: word}
}

// chatPopEntry is a command or skill the popup lists, and the runes of its name that
// the query matched, to show bold.
type chatPopEntry struct {
	cmd   proto.ChatCommand
	match []int
}

// chatPopCommands lists the commands of list that kind asks for and query matches,
// best first: the name as typed, its start, an alias's start, the start of a part of it
// (a plugin's skill after its colon), anywhere in it, its runes in order. Equals keep
// the list's order, which is the agent's.
func chatPopCommands(list []proto.ChatCommand, kind chatPopKind, query string) []chatPopEntry {
	prefix := ""
	if kind == chatPopSkill {
		prefix = proto.ChatSkillPrefix
	}
	q := []rune(strings.Map(unicode.ToLower, query))
	type ranked struct {
		e    chatPopEntry
		rank int
	}
	var out []ranked
	for _, cmd := range list {
		if cmd.Prefix != prefix || !proto.ValidChatCommandName(cmd.Name) {
			continue
		}
		if rank, match := chatPopRank(cmd, q); rank >= 0 {
			out = append(out, ranked{chatPopEntry{cmd, match}, rank})
		}
	}
	slices.SortStableFunc(out, func(a, b ranked) int { return cmp.Compare(a.rank, b.rank) })
	entries := make([]chatPopEntry, 0, min(len(out), chatPopMost))
	for _, r := range out[:min(len(out), chatPopMost)] {
		entries = append(entries, r.e)
	}
	return entries
}

// chatPopRank ranks cmd for q, lower is better, -1 for no match; and the runes of its
// name that q matched.
func chatPopRank(cmd proto.ChatCommand, q []rune) (int, []int) {
	if len(q) == 0 {
		return 0, nil
	}
	name := []rune(strings.Map(unicode.ToLower, cmd.Name))
	run := func(from int) []int {
		m := make([]int, len(q))
		for i := range m {
			m[i] = from + i
		}
		return m
	}
	at := func(from int) bool { return len(name)-from >= len(q) && slices.Equal(name[from:from+len(q)], q) }
	if at(0) {
		if len(name) == len(q) {
			return 0, run(0)
		}
		return 1, run(0)
	}
	for _, alias := range cmd.Aliases {
		if strings.HasPrefix(strings.Map(unicode.ToLower, alias), string(q)) {
			return 2, nil
		}
	}
	for i := 1; i < len(name); i++ {
		if strings.ContainsRune(":-_.", name[i-1]) && at(i) {
			return 3, run(i)
		}
	}
	for i := 1; i < len(name); i++ {
		if at(i) {
			return 4, run(i)
		}
	}
	var m []int
	for i, r := range name {
		if len(m) < len(q) && r == q[len(m)] {
			m = append(m, i)
		}
	}
	if len(m) == len(q) {
		return 5, m
	}
	return -1, nil
}

// chatPopRow is a row the popup lets the user choose: a command or skill, a file, or
// for Claude without Phroura's plugin, the way to its settings.
type chatPopRow struct {
	cmd    chatPopEntry
	file   *proto.ChatFile
	plugin bool
}

// chatPopState is what the popup keeps from frame to frame. The keys it takes go by
// what it showed as the box was last built: they can come between frames.
type chatPopState struct {
	// tok is the word it answered, text the box's text then, open whether it showed,
	// and rows what it listed; sel is the row chosen.
	tok  chatPopToken
	text string
	open bool
	rows []chatPopRow
	sel  int
	// key is the word and query sel was chosen for: another starts at the top. moved
	// says that the keys moved sel, which scrolls into view.
	key   chatPopToken
	moved bool
	// shut is the word Esc closed, which stays closed while the caret stays in it.
	shut chatPopToken
	// cont is the directory chosen for an agent that reads bare paths, which the
	// popup goes on into while the word holds it.
	cont chatPopCont
	// ptr and over are where the pointer was on the rows, and seen that they were
	// measured.
	ptr        [2]float32
	over, seen bool
	// asked is the word the command list was asked for, askAt when it was last asked;
	// fileAsked the query the files were last asked for, fileQuery the one typed last
	// and fileAt when, for the wait before asking.
	asked     chatPopToken
	askAt     time.Time
	fileAsked string
	fileQuery string
	fileAt    time.Time
	// caret is where the caret goes as the box is next built, after an insert:
	// caretSet says that it waits.
	caret    int
	caretSet bool
	// note is the command chosen that belongs in the terminal, which the status line
	// names till noteAt plus chatPopNoteFor, noteView that only its output does;
	// noteNew that it came since the line was last built, which takes the time.
	note              string
	noteView, noteNew bool
	noteAt            time.Time
}

// chatPopNoting says what the status line says of a command chosen for the terminal,
// "" for nothing.
func chatPopNoting(c *ui.Context, tx locales.Messages, p *ChatPane) string {
	pop := &p.pop
	if pop.note == "" {
		return ""
	}
	now := c.Now()
	if pop.noteNew {
		pop.noteAt, pop.noteNew = now, false
	}
	left := chatPopNoteFor - now.Sub(pop.noteAt)
	if left <= 0 {
		pop.note = ""
		return ""
	}
	c.After(left)
	if pop.noteView {
		return tx.ChatPopForTerminalView(pop.note)
	}
	return tx.ChatPopForTerminal(pop.note)
}

// chatPopInsertable says whether choosing cmd writes it in the box: a class Chat
// sends, bare or with arguments. A picker's opens the picker instead.
func chatPopInsertable(cmd proto.ChatCommand) bool {
	if chatPopSendable(cmd.Kind) {
		return true
	}
	return cmd.Args != proto.ChatArgsNone && chatPopSendable(cmd.ArgKind)
}

func chatPopSendable(kind string) bool {
	return kind == proto.ChatCommandRun || kind == proto.ChatCommandPrompt
}

// chatPopImage says that a candidate is an image by its name, as attachments go
// (ADR-0025).
func chatPopImage(p string) bool {
	switch strings.ToLower(path.Ext(p)) {
	case ".png", ".jpg", ".jpeg", ".gif", ".webp":
		return true
	}
	return false
}

// chatPopAttaches says that choosing f attaches it: an image, to an agent that takes
// attachments, with room for one more.
func chatPopAttaches(p *ChatPane, f proto.ChatFile) bool {
	return !f.Dir && chatPopImage(f.Path) && p.chatSpec().ChatAttachments && p.Files.Root != "" &&
		len(p.Attachments) < ChatAttachMost
}

// chatPopLine is the popup's line with no rows, and its footer's word on the list.
type chatPopLine int

const (
	chatPopLineNone chatPopLine = iota
	chatPopLineLoading
	chatPopLineNoMatch
	chatPopLineFailed
	chatPopLinePartial
	chatPopLineNoSkills
)

// chatPopList is what the popup lists for tok: its rows, else the line saying why it
// has none, and its footer's word on the list.
func chatPopList(p *ChatPane, tok chatPopToken) (rows []chatPopRow, empty, foot chatPopLine) {
	if tok.kind == chatPopFile {
		f := p.Files
		current := f.Read && f.Query == tok.query
		if f.Read && !f.Failed {
			for i := range f.Files {
				rows = append(rows, chatPopRow{file: &f.Files[i]})
			}
		}
		switch {
		case f.Loading || !current:
			empty, foot = chatPopLineLoading, chatPopLineLoading
		case f.Failed:
			empty = chatPopLineFailed
		default:
			empty = chatPopLineNoMatch
			if !f.Complete {
				foot = chatPopLinePartial
			}
		}
		return rows, empty, foot
	}
	l := p.Commands
	switch {
	case l.Read && !l.Failed && l.Result.Missing == proto.ChatCommandsMissingPlugin && len(l.Result.Commands) == 0:
		return []chatPopRow{{plugin: true}}, chatPopLineNone, chatPopLineNone
	case l.Read && !l.Failed:
		for _, e := range chatPopCommands(l.Result.Commands, tok.kind, tok.query) {
			rows = append(rows, chatPopRow{cmd: e})
		}
		empty = chatPopLineNoMatch
	case l.Loading || !l.Read:
		empty = chatPopLineLoading
	default:
		empty = chatPopLineFailed
	}
	switch {
	case l.Loading || l.Result.Refreshing || l.Result.Missing == proto.ChatCommandsMissingPending:
		foot = chatPopLineLoading
	case l.Result.Missing == proto.ChatCommandsMissingTruncated:
		foot = chatPopLinePartial
	case l.Result.Missing != "" && l.Result.Missing != proto.ChatCommandsMissingPlugin:
		foot = chatPopLineNoSkills
	}
	return rows, empty, foot
}

// chatPopAsk asks the app for what the popup lists for tok: the command list as the
// popup opens on a word, again while the server says it refreshes; the files for a
// query once it has stood a moment (protocol §6.39, §6.40).
func chatPopAsk(c *ui.Context, m *Model, p *ChatPane, name string, tok chatPopToken, now time.Time) {
	pop := &p.pop
	ask := func(a Action) { m.later(func() { m.do(a) }) }
	// Again, no sooner than this after the last ask: the server refreshing, or what
	// was asked for gone (the app forgets the lists as the pane's agent changes).
	again := time.Duration(proto.ChatCommandsRefreshMs) * time.Millisecond
	later := func(at time.Time) bool {
		if wait := at.Sub(now); wait > 0 {
			c.After(wait)
			return true
		}
		return false
	}
	if tok.kind != chatPopFile {
		l := p.Commands
		switch {
		case l.Loading:
			return
		case !pop.asked.same(tok):
			pop.asked = tok
		case !l.Read:
			if later(pop.askAt.Add(again)) {
				return
			}
		case l.Result.Refreshing:
			due := l.At.Add(again)
			if a := pop.askAt.Add(again); a.After(due) {
				due = a
			}
			if later(due) {
				return
			}
		default:
			return
		}
		pop.askAt = now
		ask(Action{Kind: DoChatCommands, Session: name})
		return
	}
	f := p.Files
	q := tok.query
	if f.Loading && f.Want == q || f.Read && f.Query == q && !f.Loading {
		return
	}
	if pop.fileQuery != q || !pop.asked.same(tok) {
		pop.fileQuery, pop.fileAt, pop.asked, pop.fileAsked = q, now, tok, ""
	}
	due := pop.fileAt.Add(time.Duration(proto.ChatFilesDebounceMs) * time.Millisecond)
	if pop.fileAsked == q {
		due = pop.askAt.Add(again)
	}
	if later(due) {
		return
	}
	pop.fileAsked, pop.askAt = q, now
	ask(Action{Kind: DoChatFiles, Session: name, Name: q})
}

// chatPopKey keys the popup's overlay while it shows (widget's keyOverlay): it never
// takes the place of another's.
type chatPopKey struct{ p *ChatPane }

// chatPop builds the box's popup over box, for the word at the caret as the box was
// just built (DESIGN §9.20). It never takes the keyboard, not even as a row is
// clicked: the box keeps it, and its keys reach the popup through chatPopTakeKey.
func chatPop(c *ui.Context, t *theme.Tokens, m *Model, p *ChatPane, name string, box ui.Element) {
	pop := &p.pop
	spec := p.chatSpec()
	var tok chatPopToken
	if !p.Sending && !p.pickerOpen && !p.ReadOnly() {
		tok = chatPopTokenAt(spec, p.Draft, p.caret)
		if tok.kind == chatPopNone && spec.ChatFiles {
			tok = chatPopContAt(p.Draft, p.caret, pop.cont)
		}
	}
	if tok.kind != chatPopFile || tok.start != pop.cont.start {
		pop.cont = chatPopCont{}
	}
	if !tok.same(pop.shut) {
		pop.shut = chatPopToken{}
	}
	want := tok.kind != chatPopNone && !tok.same(pop.shut) && p.caretIn
	if want {
		chatPopAsk(c, m, p, name, tok, c.Now())
	}
	rows, empty, foot := chatPopList(p, tok)
	// A $ with nothing to offer is a dollar: $HOME goes on being written.
	open := want && !(tok.kind == chatPopSkill && len(rows) == 0)
	if tok.kind != pop.key.kind || tok.start != pop.key.start || tok.query != pop.key.query {
		pop.sel, pop.key = 0, tok
	}
	pop.sel = max(min(pop.sel, len(rows)-1), 0)
	pop.tok, pop.text, pop.rows, pop.open = tok, p.Draft, rows, open
	if !open {
		pop.seen = false
		return
	}
	tx := locales.In(c.Locale())
	ui.Overlay(c.Key(chatPopKey{p}), func() {
		panel := ui.Column(c.Key("chat-pop")).AttachTo(box, ui.AnchorTopLeft, ui.AnchorBottomLeft).
			Margin(0, 0, t.Space(2), 0).Width(box.Bounds().W).Radius(t.Radius.Lg).
			Background(t.Color.Overlay).Label(tx.ChatPop()).Transition(t.Motion.Pop()).KeepFocus()
		t.Elevation.Pop.Apply(panel)
		panel.Children(func() {
			chosen, hover := -1, -1
			list := ui.Scroll(c.Key("chat-pop-rows")).Padding(t.Space(1)).
				MaxHeight(t.Height.MenuRow*float32(t.Chat.PopRows) + t.Space(2))
			list.Children(func() {
				if len(rows) == 0 {
					chatPopEmpty(c, t, tx, tok.kind, empty)
					return
				}
				for i, row := range rows {
					r := chatPopRowView(c.Key(i), t, tx, p, row, i == pop.sel)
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
			// As the palette's: the pointer moves the choice as it moves over a row,
			// not as rows scroll or the popup shows under it.
			x, y, over := list.PointerPosition()
			ptr := [2]float32{x, y}
			if pop.seen && (over != pop.over || over && ptr != pop.ptr) && hover >= 0 && hover != pop.sel {
				pop.sel = hover
				c.Invalidate()
			}
			pop.ptr, pop.over, pop.seen = ptr, over, true
			chatPopFoot(c, t, tx, p, tok.kind, foot)
			if chosen >= 0 {
				pop.sel = chosen
				chatPopChoose(m, p, name, rows[chosen], p.Draft, func(s string) { p.Draft = s })
			}
		})
	})
}

// chatPopEmpty is the popup's one line with no rows to choose.
func chatPopEmpty(c *ui.Context, t *theme.Tokens, tx locales.Messages, kind chatPopKind, why chatPopLine) {
	ui.Row(c.Key("chat-pop-empty")).Height(t.Height.MenuRow).Padding(0, t.Space(2.5)).Gap(t.Space(2)).
		AlignItems(ui.Center).Children(func() {
		switch why {
		case chatPopLineLoading:
			widget.Spinner(c, t.Icon.Small, t.Color.TextMuted, time.Time{}, false)
			text(c, tx.ChatPopLoading(), t.Type.Small, t.Color.TextMuted)
		case chatPopLineFailed:
			text(c, tx.ChatPopFailed(), t.Type.Small, t.Color.TextMuted)
		default:
			if kind == chatPopFile {
				text(c, tx.ChatPopNoFiles(), t.Type.Small, t.Color.TextMuted)
				return
			}
			text(c, tx.ChatPopNoCommands(), t.Type.Small, t.Color.TextMuted)
		}
	})
}

// chatPopRowView builds one row the user can choose, sel on StateHover, where muted
// words take TextSecondary (§5.2).
func chatPopRowView(c *ui.Context, t *theme.Tokens, tx locales.Messages, p *ChatPane, row chatPopRow, sel bool) ui.Element {
	muted := t.Color.TextMuted
	if sel {
		muted = t.Color.TextSecondary
	}
	r := ui.Row(c).Height(t.Height.MenuRow).Padding(0, t.Space(2.5)).Gap(t.Space(2.5)).Radius(t.Radius.Md).
		AlignItems(ui.Center).Cursor(ui.CursorPointer)
	if sel {
		r.Background(t.Color.StateHover)
	}
	switch {
	case row.plugin:
		r.Label(tx.ChatPopNeedPlugin()).Children(func() {
			icon(c, icons.Plug, t.Icon.Small, muted)
			text(c, tx.ChatPopNeedPlugin(), t.Type.Body, t.Color.TextSecondary).Shrink(1).MinWidth(0)
		})
	case row.file != nil:
		chatPopFileRow(c, t, tx, p, r, *row.file, muted)
	default:
		chatPopCommandRow(c, t, tx, r, row.cmd, muted)
	}
	return r
}

// chatPopCommandRow fills a command's row: its name, the hint of its arguments, what
// it does, and at the end where it comes from, or why choosing it writes nothing.
func chatPopCommandRow(c *ui.Context, t *theme.Tokens, tx locales.Messages, r ui.Element, e chatPopEntry, muted ui.Color) {
	cmd := e.cmd
	prefix := "/"
	if cmd.Prefix != "" {
		prefix = cmd.Prefix
	}
	insertable := cmd.Picker != "" || chatPopInsertable(cmd)
	name, desc := t.Color.Text, t.Color.TextSecondary
	if !insertable {
		name, desc = muted, muted
	}
	word := chatPopSource(tx, cmd)
	switch {
	case cmd.Picker != "":
		word = tx.ChatPopPicker()
	case !insertable && cmd.Kind == proto.ChatCommandView:
		word = tx.ChatPopTerminalView()
	case !insertable:
		word = tx.ChatPopTerminal()
	}
	hint := textsafe.Line(cmd.Hint, proto.MaxChatCommandHintBytes)
	about := textsafe.Line(cmd.Description, 400)
	r.Label(prefix + cmd.Name).Description(about).Children(func() {
		chatPopName(c, t, prefix, cmd.Name, e.match, name, muted).Shrink(0).MaxWidth(t.Space(64))
		if hint != "" {
			mono(c, t, hint, t.Type.Small, muted).Shrink(0).MaxWidth(t.Space(40))
		}
		if about != "" {
			text(c, about, t.Type.Small, desc).Grow(1).Shrink(1).MinWidth(0)
		} else {
			grow(c)
		}
		if !insertable && cmd.Picker == "" {
			icon(c, icons.SquareTerminal, t.Icon.Small, muted)
		}
		text(c, word, t.Type.Caption, muted).Shrink(0).MaxWidth(t.Space(36))
	})
}

// chatPopSource says where a command comes from: a plugin by its name.
func chatPopSource(tx locales.Messages, cmd proto.ChatCommand) string {
	switch cmd.Source {
	case proto.ChatSourceBuiltin:
		return tx.ChatPopBuiltin()
	case proto.ChatSourceProject:
		return tx.ChatPopProject()
	case proto.ChatSourceUser:
		return tx.ChatPopUser()
	case proto.ChatSourcePlugin:
		if cmd.Plugin != "" {
			return textsafe.Line(cmd.Plugin, proto.MaxChatCommandPluginBytes)
		}
		return tx.ChatPopPlugin()
	case proto.ChatSourceMCP:
		return "MCP"
	case proto.ChatSourceSystem:
		return tx.ChatPopSystem()
	case proto.ChatSourceAdmin:
		return tx.ChatPopAdmin()
	}
	return ""
}

// chatPopName is a command's name after its prefix, the runes the query matched bold.
func chatPopName(c *ui.Context, t *theme.Tokens, prefix, name string, match []int, col, muted ui.Color) ui.Element {
	spans := []ui.Span{{Text: prefix, Color: muted}}
	spans = append(spans, chatPopSpans(name, 0, match, t.Type.Body.Weight, col)...)
	return ui.RichText(c, spans...).SingleLine().FontSize(t.Type.Body.Size).TextColor(col)
}

// chatPopSpans cuts s into runs, those at the positions of match, less from, in
// Semibold: shaping sees a run whole.
func chatPopSpans(s string, from int, match []int, weight int, col ui.Color) []ui.Span {
	runes := []rune(s)
	hit := make([]bool, len(runes))
	for _, m := range match {
		if i := m - from; i >= 0 && i < len(runes) {
			hit[i] = true
		}
	}
	var spans []ui.Span
	for i := 0; i < len(runes); {
		j := i + 1
		for j < len(runes) && hit[j] == hit[i] {
			j++
		}
		w := weight
		if hit[i] {
			w = theme.Semibold
		}
		spans = append(spans, ui.Span{Text: string(runes[i:j]), Weight: w, Color: col})
		i = j
	}
	return spans
}

// chatPopFileRow fills a file's row: its icon and name, the directory it is in, and
// for an image that would be attached, so.
func chatPopFileRow(c *ui.Context, t *theme.Tokens, tx locales.Messages, p *ChatPane, r ui.Element, f proto.ChatFile, muted ui.Color) {
	full := strings.TrimSuffix(f.Path, "/")
	dir, base := "", full
	if i := strings.LastIndexByte(full, '/'); i >= 0 {
		dir, base = full[:i], full[i+1:]
	}
	if f.Dir {
		base += "/"
	}
	baseAt := utf8.RuneCountInString(full) - utf8.RuneCountInString(strings.TrimSuffix(base, "/"))
	shown := textsafe.MiddlePath(dir, chatPopDirMost)
	ic := icons.File
	if f.Dir {
		ic = icons.Folder
	}
	r.Label(f.Path).Children(func() {
		icon(c, ic, t.Icon.Small, muted)
		ui.RichText(c, chatPopSpans(textsafe.Line(base, 400), baseAt, f.Match, t.Type.Body.Weight, t.Color.Text)...).
			SingleLine().FontSize(t.Type.Body.Size).TextColor(t.Color.Text).Shrink(0).MaxWidth(t.Space(80))
		if shown != "" {
			match := f.Match
			if shown != dir {
				// Its middle gave way: the positions are of what is not shown.
				match = nil
			}
			ui.RichText(c, chatPopSpans(textsafe.Line(shown, 400), 0, match, t.Type.Small.Weight, muted)...).
				SingleLine().FontSize(t.Type.Small.Size).TextColor(muted).Shrink(1).MinWidth(0)
		}
		grow(c)
		if chatPopAttaches(p, f) {
			text(c, tx.ChatPopAttach(), t.Type.Caption, muted).Shrink(0)
		}
	})
}

// chatPopFoot is the popup's bottom line: the keys, and what it can say of the list.
func chatPopFoot(c *ui.Context, t *theme.Tokens, tx locales.Messages, p *ChatPane, kind chatPopKind, foot chatPopLine) {
	ui.Box(c).Height(1).Shrink(0).Background(t.Color.Hairline)
	ui.Row(c.Key("chat-pop-foot")).Height(t.Height.Compact).Padding(0, t.Space(3.5)).Gap(t.Space(1.5)).
		AlignItems(ui.Center).Children(func() {
		key := func(k, word string) {
			kbd(c, t, k)
			text(c, word, t.Type.Caption, t.Color.TextMuted).Shrink(0).Margin(0, t.Space(2), 0, 0)
		}
		key("↑↓", tx.ChatPopMove())
		key("Tab", tx.ChatPopInsert())
		key("Esc", tx.ChatPopClose())
		grow(c)
		switch foot {
		case chatPopLineLoading:
			widget.Spinner(c, t.Icon.Small, t.Color.TextMuted, time.Time{}, false)
			text(c, tx.ChatPopLoading(), t.Type.Caption, t.Color.TextMuted).Shrink(0)
		case chatPopLinePartial:
			text(c, tx.ChatPopPartial(), t.Type.Caption, t.Color.TextMuted).Shrink(0)
		case chatPopLineNoSkills:
			text(c, tx.ChatPopNoSkills(), t.Type.Caption, t.Color.TextMuted).Shrink(0).
				Tooltip(chatPopNoSkillsWhy(tx, p))
		default:
			if kind == chatPopFile && p.Files.Root != "" {
				root := tilde(p.Home, p.Files.Root)
				text(c, textsafe.MiddlePath(root, chatPopDirMost), t.Type.Caption, t.Color.TextMuted).
					Shrink(1).MinWidth(0).Tooltip(tx.ChatPopFilesUnder(textsafe.MiddlePath(root, 200)))
			}
		}
	})
}

// chatPopNoSkillsWhy says why the agent's skills are not in the list.
func chatPopNoSkillsWhy(tx locales.Messages, p *ChatPane) string {
	agent := AgentInfoOf(p.Agent).Name
	switch p.Commands.Result.Missing {
	case proto.ChatCommandsMissingBinary:
		return tx.ChatPopNoSkillsBinary(agent)
	case proto.ChatCommandsMissingUnsupported:
		return tx.ChatPopNoSkillsOld(agent)
	}
	return tx.ChatPopNoSkillsFailed()
}

// chatPopTakeKey takes a key of the box while the popup shows, as the box was last built:
// the arrows move the choice, Tab and Enter take it, Escape closes the popup. Enter
// never sends while a row can be chosen (ADR-0131 §1). It runs between frames, with k.
func chatPopTakeKey(m *Model, p *ChatPane, name string, k ui.TextKey) bool {
	pop := &p.pop
	if !pop.open || k.Mods != 0 {
		return false
	}
	n := len(pop.rows)
	switch k.Key {
	case ui.KeyUp, ui.KeyDown:
		if n > 0 {
			step := 1
			if k.Key == ui.KeyUp {
				step = n - 1
			}
			pop.sel, pop.moved = (pop.sel+step)%n, true
		}
		return true
	case ui.KeyEscape:
		pop.shut, pop.open = pop.tok, false
		return true
	case ui.KeyEnter, ui.KeyTab:
		if n == 0 {
			// Nothing to choose: Enter sends what was typed, as with no popup.
			return k.Key == ui.KeyTab
		}
		if text := k.Text(); text == pop.text && pop.sel < n {
			chatPopChoose(m, p, name, pop.rows[pop.sel], text, func(s string) { chatShellSet(p, k, s) })
		}
		// Typed past what the popup showed: the next frame shows it anew, and this key
		// neither sends nor takes a row the user didn't see.
		return true
	}
	return false
}

// chatPopChoose does what choosing row does with text, the box's: set writes the box,
// as the key that chose it does (TextKey.SetText) or a click (Draft). The caret goes
// after what went in as the box is next built.
func chatPopChoose(m *Model, p *ChatPane, name string, row chatPopRow, text string, set func(string)) {
	pop := &p.pop
	tok := pop.tok
	r := []rune(text)
	if tok.kind == chatPopNone || tok.start > tok.end || tok.end > len(r) {
		return
	}
	before, after := string(r[:tok.start]), string(r[tok.end:])
	put := func(in string, space bool) {
		caret := tok.start + utf8.RuneCountInString(in)
		if space {
			if a, _ := utf8.DecodeRuneInString(after); after == "" || !unicode.IsSpace(a) {
				in += " "
			}
			caret++
		}
		set(before + in + after)
		pop.caret, pop.caretSet = caret, true
	}
	// drop takes the word out, and a space it leaves doubled.
	drop := func() {
		if strings.HasSuffix(before, " ") && strings.HasPrefix(after, " ") || before == "" {
			after = strings.TrimPrefix(after, " ")
		}
		set(before + after)
		pop.caret, pop.caretSet = utf8.RuneCountInString(before), true
	}
	spec := p.chatSpec()
	switch {
	case row.plugin:
		pop.shut = tok
		agent := p.Agent
		m.later(func() {
			m.Page = PageSettings
			m.openAgent(agent)
		})
	case row.file != nil:
		f := *row.file
		switch {
		case chatPopAttaches(p, f):
			drop()
			m.do(Action{Kind: DoChatAttachServer, Session: name, Path: path.Join(p.Files.Root, f.Path)})
		case f.Dir:
			// The popup goes on into it: Claude's @ stays, which it answers; for the
			// others, which read bare paths, it remembers the word.
			dir := f.Path
			if !strings.HasSuffix(dir, "/") {
				dir += "/"
			}
			in := spec.ChatFileText(dir)
			put(in, false)
			if spec.ChatFileInsert != proto.ChatFileInsertMention && in == dir {
				pop.cont = chatPopCont{start: tok.start, prefix: dir}
			}
		default:
			put(spec.ChatFileText(f.Path), true)
		}
	default:
		cmd := row.cmd.cmd
		prefix := "/"
		if cmd.Prefix != "" {
			prefix = cmd.Prefix
		}
		switch {
		case cmd.Picker != "":
			// As /model typed and sent: the Chat's picker, not the agent's (ADR-0024).
			drop()
			pop.shut = tok
			chatOpenPicker(m, p, name)
		case !chatPopInsertable(cmd):
			pop.shut = tok
			pop.note, pop.noteView, pop.noteNew = prefix+cmd.Name, cmd.Kind == proto.ChatCommandView, true
		default:
			put(prefix+cmd.Name, true)
		}
	}
}
