package view

import (
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/egoist/mygo/ui"

	"phroura/internal/proto"
	"phroura/internal/textsafe"
	"phroura/internal/ui/icons"
	"phroura/internal/ui/locales"
	"phroura/internal/ui/theme"
	"phroura/internal/ui/widget"
)

// The blocks "Open settings" on the first setup card scrolls to (§9.13).
const (
	revealPath  = "path"
	revealTmux  = "tmux"
	revealAgent = "agent"
	// revealOTel is an agent's OTel block, which the data tab's source chip asks for
	// (ADR-0101).
	revealOTel = "otel"
	// revealStatusline and revealPlugin are an agent's status line and plugin
	// blocks, which the usage page's "Enable" and the info bar's plugin button
	// ask for.
	revealStatusline = "statusline"
	revealPlugin     = "plugin"
)

// reveal scrolls e into view in the frame the card asked for it.
func reveal(m *Model, e ui.Element, what string) {
	if m.Settings.Reveal == what {
		e.ScrollIntoView()
		m.Settings.Reveal = ""
	}
}

// setupLines splits a change's text into its lines: line-based text ends
// each line with "\n", a JSON value has none after its last (protocol §7.6).
func setupLines(s string) []string {
	return strings.Split(strings.TrimSuffix(s, "\n"), "\n")
}

// wholeFile reports whether ch is about the whole file: creating it,
// replacing all of it, or deleting it.
func wholeFile(ch SetupChange) bool {
	return ch.Op == proto.SetupOpCreate || ch.Op == proto.SetupOpRemove || ch.Op == proto.SetupOpReplace && ch.Line == 0
}

// setupPart is the changes of a file shown together: one change, or the
// same JSON value inserted or deleted in several events (§11.4).
type setupPart struct {
	SetupChange
	events []string // the events, for the same value in several
}

// hooksEvent is the event a JSON Pointer into hooks lands in, as
// "/hooks/Stop/2" in "Stop"; "" for none.
func hooksEvent(pointer string) string {
	seg := strings.Split(pointer, "/")
	if len(seg) >= 3 && seg[0] == "" && seg[1] == "hooks" {
		return strings.NewReplacer("~1", "/", "~0", "~").Replace(seg[2])
	}
	return ""
}

// setupParts groups the changes of one direction: the same value at the
// end of several events' arrays reads as one part.
func setupParts(changes []SetupChange) []setupPart {
	var parts []setupPart
	for _, ch := range changes {
		ev := hooksEvent(ch.Pointer)
		element := ev != "" && strings.Count(ch.Pointer, "/") == 3 && ch.Text != ""
		if element {
			if i := slices.IndexFunc(parts, func(p setupPart) bool {
				return p.events != nil && p.Op == ch.Op && p.Text == ch.Text
			}); i >= 0 {
				parts[i].events = append(parts[i].events, ev)
				continue
			}
		}
		p := setupPart{SetupChange: ch}
		if element {
			p.events = []string{ev}
		}
		parts = append(parts, p)
	}
	return parts
}

// fileChanges sorts what a file shows: the direction shown (writing when it
// has anything to write, else undoing), and apart from its body the
// commands for the running tmux, the folders made or deleted with it, and
// what undoing leaves alone.
type fileChanges struct {
	add            bool
	body, run      []SetupChange
	mkdirs, rmdirs []string
	keep           []SetupChange
}

func changesOf(f SetupFile) fileChanges {
	var fc fileChanges
	fc.add = len(f.Add) > 0
	shown := f.Remove
	if fc.add {
		shown = f.Add
	}
	for _, ch := range shown {
		switch ch.Op {
		case proto.SetupOpRun:
			fc.run = append(fc.run, ch)
		case proto.SetupOpMkdir:
			fc.mkdirs = append(fc.mkdirs, ch.Path)
		case proto.SetupOpRmdir:
			fc.rmdirs = append(fc.rmdirs, ch.Path)
		case proto.SetupOpKeep:
		default:
			fc.body = append(fc.body, ch)
		}
	}
	for _, ch := range f.Remove {
		if ch.Op == proto.SetupOpKeep {
			fc.keep = append(fc.keep, ch)
		}
	}
	return fc
}

// setupWhere says where a file's changes go, at its path's right.
func setupWhere(tx locales.Messages, f SetupFile, fc fileChanges) string {
	if f.State == SetupSkipped {
		return tx.SetupWhereMissing()
	}
	parts := setupParts(fc.body)
	if len(parts) == 0 {
		switch {
		case fc.add:
			return tx.SetupWhereFileDone()
		case f.State == SetupComplete || f.State == SetupUntrusted:
			return tx.SetupWhereNothing()
		}
		return ""
	}
	if len(parts) > 1 || len(parts[0].events) > 1 {
		n := 0
		for _, p := range parts {
			n += max(1, len(p.events))
		}
		if fc.add {
			return tx.SetupWhereMany(n)
		}
		return tx.SetupWhereDeleteMany(n)
	}
	ch := parts[0].SetupChange
	n := len(setupLines(ch.Text))
	switch {
	case ch.Op == proto.SetupOpWrap:
		return tx.SetupWhereWrap(ch.Line)
	case ch.Op == proto.SetupOpUnwrap:
		return tx.SetupWhereUnwrap(ch.Line)
	case ch.Op == proto.SetupOpInsert:
		return tx.SetupWhereInsert(ch.Line, n)
	case ch.Op == proto.SetupOpCreate:
		return tx.SetupWhereCreate(n)
	case ch.Op == proto.SetupOpReplace && ch.Line > 0:
		return tx.SetupWhereReplace(ch.Line, ch.Line+max(1, ch.Lines)-1, n)
	case ch.Op == proto.SetupOpReplace:
		return tx.SetupWhereReplaceFile(n)
	case ch.Op == proto.SetupOpRemove:
		return tx.SetupWhereRemove()
	case ch.Lines > 1:
		return tx.SetupWhereDeleteLines(ch.Line, ch.Line+ch.Lines-1)
	}
	return tx.SetupWhereDeleteLine(ch.Line)
}

// serverPath is a server path as a file's head shows it.
func serverPath(p string, limit int) string {
	return textsafe.MiddlePath(textsafe.Line(p, 512), limit)
}

// setupFileView is one file of a block (§11.3): its path, a symbolic
// link's target and where the changes go, then the changes in a box.
// item is the block's name on the agent page, where the boxes fold to the
// file's head until "View" (ADR-0064) and it names that button; "" shows
// them. The folders made or deleted and what undoing keeps are not folded.
func setupFileView(c *ui.Context, t *theme.Tokens, f SetupFile, item string) {
	tx := locales.In(c.Locale())
	fc := changesOf(f)
	parts := setupParts(fc.body)
	folds := item != "" && (len(parts) > 0 || len(fc.run) > 0)
	col := ui.Column(c).Gap(theme.Space(1.5))
	open := ui.Local(col, setupFoldKey{}, func() bool { return false })
	col.Children(func() {
		name := serverPath(f.Path, 56)
		if f.Resolved != "" {
			name += " → " + serverPath(f.Resolved, 40)
		}
		ui.Row(c).Gap(theme.Space(3)).AlignItems(ui.Center).Children(func() {
			ui.Row(c).GapX(theme.Space(3)).GapY(theme.Space(.5)).AlignItems(ui.Baseline).Wrap().
				Grow(1).Shrink(1).MinWidth(0).Children(func() {
				mono(c, t, name, t.Type.Caption, t.Color.TextSecondary).Shrink(1).MinWidth(0)
				if w := setupWhere(tx, f, fc); w != "" {
					text(c, w, t.Type.Caption, t.Color.TextMuted).Shrink(0)
				}
			})
			if folds {
				label := tx.SetupView()
				if *open {
					label = tx.SetupHide()
				}
				if widget.Button(c, widget.Ghost, label, widget.Compact()).
					Label(tx.SetupButtonFor(label, item+" · "+name)).Shrink(0).Clicked() {
					*open = !*open
				}
			}
		})
		if len(fc.mkdirs) > 0 {
			para(c, tx.SetupMkdirs(dirList(tx, fc.mkdirs)), t.Type.Caption, t.Color.TextMuted)
		}
		if len(fc.rmdirs) > 0 {
			para(c, tx.SetupRmdirs(dirList(tx, fc.rmdirs)), t.Type.Caption, t.Color.TextMuted)
		}
		if !folds || *open {
			setupBody(c, t, fc, parts)
		}
		for i, k := range fc.keep {
			keepLine(c.Key(keepKey(i)), t, f, k)
		}
	})
}

// setupBody is what a file's head folds: its parts, then the commands for
// the running tmux.
func setupBody(c *ui.Context, t *theme.Tokens, fc fileChanges, parts []setupPart) {
	tx := locales.In(c.Locale())
	for i, p := range parts {
		setupPartView(c.Key(partKey(i)), t, p, fc.add, len(parts) > 1)
	}
	if len(fc.run) > 0 {
		text(c, tx.SetupRunHeading(), t.Type.Caption, t.Color.TextMuted).FontWeight(theme.Medium).
			Margin(theme.Space(1), 0, 0, 0)
		changeBox(c, t, func() {
			for i, ch := range fc.run {
				changeLine(c.Key(i), t, "", "$", t.Color.TextMuted, ch.Text, t.Color.Text)
			}
		})
	}
}

// dirList writes folders as "~/.claude/skills/phroura/, ~/.claude/skills/".
func dirList(tx locales.Messages, dirs []string) string {
	out := make([]string, len(dirs))
	for i, d := range dirs {
		out[i] = serverPath(d, 48) + "/"
	}
	return strings.Join(out, tx.ListSeparator())
}

// setupPartView is a part of a file's changes. Several parts each get a
// line saying where they go (one has it in the file's head); the value put
// in several events says which.
func setupPartView(c *ui.Context, t *theme.Tokens, p setupPart, add, many bool) {
	tx := locales.In(c.Locale())
	ui.Column(c).Gap(theme.Space(1)).Children(func() {
		head := ""
		switch {
		case len(p.events) > 1 && add:
			head = tx.SetupEachEvent(len(p.events))
		case len(p.events) > 1:
			head = tx.SetupEachEventRemove(len(p.events))
		case many && p.Line > 0 && p.Pointer != "":
			head = tx.SetupAtLine(p.Line)
		}
		if head != "" || p.Pointer != "" {
			ui.Row(c).Gap(theme.Space(2)).AlignItems(ui.Center).Children(func() {
				if head != "" {
					text(c, head, t.Type.Caption, t.Color.TextSecondary).Shrink(0)
				}
				switch {
				case len(p.events) > 1:
					mono(c, t, strings.Join(p.events, " · "), t.Type.Caption, t.Color.TextMuted).Shrink(1).MinWidth(0)
				case p.Pointer != "":
					mono(c, t, textsafe.Line(p.Pointer, 256), t.Type.Caption, t.Color.TextMuted).Shrink(1).MinWidth(0)
				}
			})
		}
		if p.Op == proto.SetupOpWrap || p.Op == proto.SetupOpUnwrap {
			wrapBox(c, t, p.SetupChange, add)
			return
		}
		changeBox(c, t, func() {
			if p.Text == "" {
				para(c, tx.SetupOldContent(), t.Type.Caption, t.Color.TextMuted)
				return
			}
			first := p.Line
			if wholeFile(p.SetupChange) {
				first = 1
			}
			mark, markCol := "", t.Color.TextMuted
			if add {
				mark, markCol = "+", t.Color.Success
			}
			for i, line := range setupLines(p.Text) {
				num := ""
				// A JSON value's lines are not the file's: only the first
				// has its number.
				if first > 0 && len(p.events) <= 1 && (p.Pointer == "" || i == 0) {
					num = strconv.Itoa(first + i)
				}
				changeLine(c.Key(i), t, num, mark, markCol, line, t.Color.Text)
			}
		})
	})
}

type setupFoldKey struct{}

// wrapBox is what goes around a value (wrap, unwrap): Phroura's text
// before and after it, and in its place a line saying it stays. The value
// is the user's own and never shown (ADR-0037). It is a string in the
// file: only its first line has a number.
func wrapBox(c *ui.Context, t *theme.Tokens, ch SetupChange, add bool) {
	tx := locales.In(c.Locale())
	mark, markCol := "", t.Color.TextMuted
	if add {
		mark, markCol = "+", t.Color.Success
	}
	changeBox(c, t, func() {
		for i, line := range setupLines(ch.Text) {
			num := ""
			if i == 0 && ch.Line > 0 {
				num = strconv.Itoa(ch.Line)
			}
			changeLine(c.Key(i), t, num, mark, markCol, line, t.Color.Text)
		}
		// No suffix: the value was empty, and nothing of the user's stays inside.
		if ch.Suffix == "" {
			return
		}
		changeLine(c.Key(wrapValueKey{}), t, "", "", markCol, "    "+tx.SetupWrapOriginal(), t.Color.TextMuted)
		for i, line := range setupLines(strings.TrimPrefix(ch.Suffix, "\n")) {
			changeLine(c.Key(wrapAfterKey(i)), t, "", mark, markCol, line, t.Color.Text)
		}
	})
}

type (
	wrapValueKey struct{}
	wrapAfterKey int
)

// Keys of a file's parts and of what undoing keeps, apart in one column.
type (
	partKey int
	keepKey int
)

// changeBox is the box changes are shown in (§11.3).
func changeBox(c *ui.Context, t *theme.Tokens, fn func()) {
	ui.Column(c).Padding(theme.Space(2), theme.Space(3), theme.Space(2), theme.Space(2)).Gap(theme.Space(.5)).
		Radius(t.Radius.Md).Background(t.Card.Params).Children(fn)
}

// changeLine is one line in a change box: its number in the file, its
// mark, and the line. The line keeps its indentation, as code does: what
// would hide or reorder text shows as its code point (textsafe.Code).
func changeLine(c *ui.Context, t *theme.Tokens, num, mark string, markCol ui.Color, line string, col ui.Color) {
	shown, _ := textsafe.Code(strings.ReplaceAll(line, "\t", "    "))
	ui.Row(c).Gap(theme.Space(2)).AlignItems(ui.Start).Children(func() {
		mono(c, t, num, t.Type.Caption, t.Color.TextMuted).Width(theme.Space(8)).Shrink(0).TextAlign(ui.End)
		mono(c, t, mark, t.Type.Caption, markCol).Width(theme.Space(2.5)).Shrink(0)
		para(c, shown, t.Type.Caption, col).Font(t.Font.Mono).FontFeatures(monoFeatures(t)...).
			Shrink(1).MinWidth(0)
	})
}

// keepLine is what undoing leaves alone, with why: a Warning dot, the
// reason and where it is, never its content.
func keepLine(c *ui.Context, t *theme.Tokens, f SetupFile, k SetupChange) {
	tx := locales.In(c.Locale())
	ev := hooksEvent(k.Pointer)
	var why string
	switch k.Reason {
	case proto.SetupKeepPosition:
		why = tx.SetupKeepPosition(ev)
	case proto.SetupKeepShared:
		why = tx.SetupKeepShared(ev)
	case proto.SetupKeepModified:
		// Without a pointer it is Codex's notify line in TOML, kept for its comments.
		why = tx.SetupKeepModified()
		if k.Pointer != "" {
			why = tx.SetupKeepChanged()
		}
	case proto.SetupKeepSymlink:
		why = tx.SetupKeepSymlink()
	default:
		why = tx.SetupKeepOther()
	}
	where := ""
	switch {
	case k.Line > 0 && k.Lines > 1:
		where = tx.SetupLines(k.Line, k.Line+k.Lines-1)
	case k.Line > 0:
		where = tx.SetupAtLine(k.Line)
	}
	ui.Row(c).Gap(theme.Space(2)).AlignItems(ui.Start).Children(func() {
		ui.Box(c).Height(t.Type.Small.Size * 1.5).Shrink(0).Center().Children(func() { dot(c, 6, t.Color.Warning) })
		para(c, why, t.Type.Small, t.Color.TextSecondary).Grow(1).Shrink(1).MinWidth(0)
		if where != "" {
			text(c, where, t.Type.Caption, t.Color.TextMuted).Shrink(0)
		}
	})
}

// setupBlock lays out a block of §11.3 and §11.4: its state's mark, its
// title and the state in words at the right; what it is under them; the
// files; the buttons at the bottom right.
func setupBlock(c *ui.Context, t *theme.Tokens, state SetupState, title func(), status string, notes []string, body, buttons func()) ui.Element {
	return ui.Column(c).Padding(theme.Space(4)).Gap(theme.Space(3)).Radius(t.Radius.Lg).
		Background(t.Color.Stage).Border(1, t.Color.Hairline).Children(func() {
		setupBlockHead(c, t, state, title, status, notes)
		if body != nil {
			body()
		}
		if buttons != nil {
			ui.Row(c).Gap(theme.Space(2)).AlignItems(ui.Center).Wrap().Children(func() {
				grow(c)
				buttons()
			})
		}
	})
}

// setupBlockHead is a block's head: its state's mark, its title and the
// state in words at the right, and what it is under them.
func setupBlockHead(c *ui.Context, t *theme.Tokens, state SetupState, title func(), status string, notes []string) {
	ui.Column(c).Gap(theme.Space(1)).Children(func() {
		ui.Row(c).Gap(theme.Space(2.5)).AlignItems(ui.Center).Children(func() {
			setupMark(c, t, state)
			title()
			grow(c)
			if status != "" {
				text(c, status, t.Type.Caption, t.Color.TextMuted).Shrink(0)
			}
		})
		for _, n := range notes {
			para(c, n, t.Type.Small, t.Color.TextMuted)
		}
	})
}

// blockFoldKey keys an integration block's "View changes" (ADR-0105).
type blockFoldKey struct{}

// foldedBlock is one of an agent's integration blocks (ADR-0105): setupBlock's
// layout, with its files folded behind "View changes" and summary in their
// place; asks, what it asks of the user, stay out either way. Like the files'
// folds (ADR-0064) it starts folded each time the page is built anew, and
// nothing waits on unfolding it.
func foldedBlock(c *ui.Context, t *theme.Tokens, item string, state SetupState, title func(), status string,
	notes, asks []string, summary, body, buttons func()) ui.Element {
	tx := locales.In(c.Locale())
	e := ui.Column(c).Padding(theme.Space(4)).Gap(theme.Space(3)).Radius(t.Radius.Lg).
		Background(t.Color.Stage).Border(1, t.Color.Hairline)
	open := ui.Local(e, blockFoldKey{}, func() bool { return false })
	return e.Children(func() {
		setupBlockHead(c, t, state, title, status, notes)
		for _, n := range asks {
			para(c, n, t.Type.Small, t.Color.TextSecondary)
		}
		switch {
		case *open && body != nil:
			body()
		case summary != nil:
			summary()
		}
		ui.Row(c).Gap(theme.Space(2)).AlignItems(ui.Center).Wrap().Children(func() {
			if body != nil {
				label, chevron := tx.SettingsViewChanges(), icons.ChevronDown
				if *open {
					label, chevron = tx.SettingsHideChanges(), icons.ChevronUp
				}
				if widget.Button(c, widget.Ghost, label, widget.Compact(), widget.Icon(chevron)).
					Margin(0, 0, 0, -theme.Space(2)).Label(tx.SetupButtonFor(label, item)).Shrink(0).Clicked() {
					*open = !*open
				}
			}
			grow(c)
			if buttons != nil {
				buttons()
			}
		})
	})
}

// setupButtons are a block's buttons: undo, then the main one. While
// one of the block's actions runs, it shows working in their place; while
// anything else of the setup runs, they are disabled.
type setupButtons struct {
	item           string // the block's name, for the buttons' accessible names
	write, undo    ActionKind
	writeLabel     string // "" for no main button
	undoable       bool
	undoNote       string // beside undo
	agent          string
	recheckInstead bool // the main button checks again: only an approval is left
}

func (b setupButtons) build(c *ui.Context, t *theme.Tokens, m *Model) {
	tx := locales.In(c.Locale())
	s := &m.Setup
	if s.Run.Kind != 0 && (s.Run.Kind == b.write || s.Run.Kind == b.undo) && s.Run.Agent == b.agent {
		label := tx.SetupWriting()
		if s.Run.Kind == b.undo {
			label = tx.SetupUndoing()
		}
		ui.Row(c).Height(t.Height.Compact).Gap(theme.Space(2)).AlignItems(ui.Center).Children(func() {
			widget.Spinner(c, t.Icon.Small, t.Color.TextMuted, time.Time{}, false)
			text(c, label, t.Type.Small, t.Color.TextSecondary)
		})
		return
	}
	if b.undoable {
		if b.undoNote != "" {
			para(c, b.undoNote, t.Type.Caption, t.Color.TextMuted).Shrink(1).MinWidth(0).MaxWidth(360)
		}
		if widget.Button(c, widget.Secondary, tx.SetupUndo(), widget.Compact(), widget.Disabled(s.Busy)).
			Label(tx.SetupButtonFor(tx.SetupUndo(), b.item)).Shrink(0).Clicked() {
			m.do(Action{Kind: b.undo, Agent: b.agent})
		}
	}
	switch {
	case b.recheckInstead:
		setupRecheck(c, m, s)
	case b.writeLabel != "":
		if widget.Button(c, widget.Primary, b.writeLabel, widget.Compact(), widget.Disabled(s.Busy)).
			Label(tx.SetupButtonFor(b.writeLabel, b.item)).Shrink(0).Clicked() {
			m.do(Action{Kind: b.write, Agent: b.agent})
		}
	}
}

// anyRemovable reports whether undoing would change any of files.
func anyRemovable(files []SetupFile) bool {
	return slices.ContainsFunc(files, SetupFile.Removable)
}

// onlyUpdates reports whether every file with something to write already
// has Phroura's content there to replace: the main button says "Update".
func onlyUpdates(files []SetupFile) bool {
	n := 0
	for _, f := range files {
		if len(f.Add) > 0 {
			if !f.Removable() {
				return false
			}
			n++
		}
	}
	return n > 0
}

// working is the state a block shows while checking, or while its own
// write or undo runs.
func working(s *Setup, item SetupItem, kinds ...ActionKind) (SetupState, bool) {
	if item.State == SetupChecking {
		return SetupChecking, true
	}
	if s.Run.Kind != 0 && slices.Contains(kinds, s.Run.Kind) {
		return SetupApplying, true
	}
	return item.State, false
}

// pathBlock is PATH on the Terminal page (§11.3).
func pathBlock(c *ui.Context, t *theme.Tokens, m *Model) {
	tx := locales.In(c.Locale())
	s := &m.Setup
	p := s.Path
	state, busy := working(s, p.SetupItem, DoSetupPath, DoSetupPathRemove)
	notes := []string{tx.SetupPathAbout()}
	status := ""
	switch {
	case busy:
		status = setupWorking(tx, s, state)
	case p.State == SetupFailed || p.State == SetupConflict:
		status, notes = tx.SetupDirFailed(), append(notes, setupFailure(tx, p.Failure))
	case p.State == SetupPending && onlyUpdates(p.Files):
		status = tx.SetupDirUpdate()
	case p.State == SetupPending:
		status = tx.SetupPathNotAdded()
	case p.State == SetupComplete:
		status = tx.SetupPathAdded()
	case p.State == SetupNoRC:
		notes = append(notes, tx.SetupPathNoRC())
	}
	if p.Added {
		notes = append(notes, tx.SetupPathReopen())
	}
	b := setupButtons{item: tx.SetupPathTitle(), write: DoSetupPath, undo: DoSetupPathRemove, undoable: anyRemovable(p.Files)}
	if p.State == SetupPending || busy {
		b.writeLabel = tx.SetupPathAdd()
		if onlyUpdates(p.Files) {
			b.writeLabel = tx.SetupUpdate()
		}
	}
	e := setupBlock(c.Key("path"), t, state, func() {
		text(c, tx.SetupPathTitle(), t.Type.Heading, t.Color.Text)
	}, status, notes, func() {
		for i, f := range p.Files {
			setupFileView(c.Key(i), t, f, "")
		}
	}, func() {
		if p.State == SetupFailed && !busy {
			setupRecheck(c, m, s)
			return
		}
		b.build(c, t, m)
	})
	reveal(m, e, revealPath)
}

// tmuxBlock is the recommended tmux configuration on the Terminal page
// (§11.3, ADR-0007).
func tmuxBlock(c *ui.Context, t *theme.Tokens, m *Model) {
	tx := locales.In(c.Locale())
	s := &m.Setup
	x := s.Tmux
	state, busy := working(s, x.SetupItem, DoSetupTmux, DoSetupTmuxRemove)
	notes := []string{tx.SetupTmuxAbout()}
	status := ""
	unavailable := x.State == SetupUnavailable || x.State == SetupSkipped
	switch {
	case busy:
		status = setupWorking(tx, s, state)
	case x.State == SetupConflict:
		status = tx.SetupTmuxConflict()
		notes = append(notes, tx.SetupTmuxConflictNote(strings.Join(x.options(), tx.ListSeparator())))
	case x.State == SetupFailed:
		status, notes = tx.SetupDirFailed(), append(notes, setupFailure(tx, x.Failure))
	case unavailable && len(x.Files) > 0 && x.Files[0].Note == SetupNoteTmuxOld:
		notes = append(notes, tx.SetupTmuxOld())
	case unavailable:
		notes = append(notes, tx.SetupTmuxMissing())
	case x.State == SetupPending && onlyUpdates(x.Files):
		status = tx.SetupDirUpdate()
	case x.State == SetupPending:
		status = tx.SetupTmuxNotYet()
	case x.State == SetupComplete:
		status = tx.SetupTmuxDone()
	}
	if !unavailable && !x.Running && x.State == SetupPending {
		notes = append(notes, tx.SetupTmuxStopped())
	}
	if x.Written {
		notes = append(notes, tx.SetupTmuxReopen())
	}
	b := setupButtons{item: tx.SetupTmuxTitle(), write: DoSetupTmux, undo: DoSetupTmuxRemove, undoable: anyRemovable(x.Files)}
	if b.undoable && x.Running {
		b.undoNote = tx.SetupTmuxUndoRunning()
	}
	if x.State == SetupPending || busy {
		b.writeLabel = tx.SetupTmuxWrite()
		if onlyUpdates(x.Files) {
			b.writeLabel = tx.SetupUpdate()
		}
	}
	e := setupBlock(c.Key("tmux"), t, state, func() {
		text(c, tx.SetupTmuxTitle(), t.Type.Heading, t.Color.Text)
	}, status, notes, func() {
		if x.State == SetupConflict {
			tmuxLines(c, t, s)
		}
		for i, f := range x.Files {
			if x.State == SetupConflict && len(f.Remove) == 0 {
				continue
			}
			if i > 0 {
				para(c.Key(-i), tx.SetupTmuxOtherFile(), t.Type.Caption, t.Color.TextMuted)
			}
			setupFileView(c.Key(i), t, f, "")
		}
	}, func() {
		if x.State == SetupFailed && !busy {
			setupRecheck(c, m, s)
			return
		}
		b.build(c, t, m)
	})
	reveal(m, e, revealTmux)
}

// tmuxLines is the recommended configuration in a conflict: its five
// lines, a Warning dot on those set otherwise, and copying.
func tmuxLines(c *ui.Context, t *theme.Tokens, s *Setup) {
	tx := locales.In(c.Locale())
	ui.Row(c).Padding(theme.Space(2), theme.Space(1), theme.Space(2), theme.Space(2.5)).Gap(theme.Space(2)).
		AlignItems(ui.Start).Radius(t.Radius.Md).Background(t.Card.Params).Children(func() {
		ui.Column(c).Grow(1).Shrink(1).MinWidth(0).Gap(theme.Space(.5)).Children(func() {
			for i, line := range strings.Split(s.TmuxConfig, "\n") {
				setupTmuxLine(c.Key(i), t, s.Tmux, line)
			}
		})
		if widget.IconButton(c, icons.Copy, tx.SetupCopy(), widget.Compact()).Shrink(0).Clicked() {
			c.WriteClipboard(s.TmuxConfig + "\n")
		}
	})
}

// agentSetup is one agent's part of the setup (§11.4): its worst state,
// its configuration directories with their files, and what its buttons do.
type agentSetup struct {
	SetupItem
	Dirs               []agentSetupDir
	Pending, Removable bool
	Updates            bool // what there is to write all replaces Phroura's own
	Untrusted          bool
	files              []SetupFile
}

type agentSetupDir struct {
	Dir     string
	State   SetupState
	Missing bool // the directory does not exist: the agent is not installed there
	Files   []SetupFile
}

// setupRank orders states, the worst first: a directory and an agent show
// their worst.
var setupRank = map[SetupState]int{SetupFailed: 0, SetupConflict: 1, SetupPending: 2, SetupUntrusted: 3, SetupSkipped: 4, SetupComplete: 5}

func worse(a, b SetupState) bool {
	ra, oka := setupRank[a]
	rb, okb := setupRank[b]
	return oka && (!okb || ra < rb)
}

// agentSetupOf gathers kind's part of the agent item. Before a report, or
// when the check failed as a whole, its directories stand alone in the
// item's state.
func agentSetupOf(a SetupAgent, kind string) agentSetup {
	var out agentSetup
	out.State = SetupUnavailable
	for _, tg := range a.Targets {
		if tg.Agent != kind {
			continue
		}
		i := slices.IndexFunc(out.Dirs, func(d agentSetupDir) bool { return d.Dir == tg.Directory })
		if i < 0 {
			i = len(out.Dirs)
			out.Dirs = append(out.Dirs, agentSetupDir{Dir: tg.Directory, State: tg.State})
		} else if worse(tg.State, out.Dirs[i].State) {
			out.Dirs[i].State = tg.State
		}
		if tg.Kind == proto.SetupDirectory && tg.State == SetupSkipped {
			out.Dirs[i].Missing = true
			continue
		}
		if out.State == SetupUnavailable || worse(tg.State, out.State) {
			out.SetupItem = tg.SetupItem
		}
		if tg.Kind == proto.SetupDirectory {
			continue
		}
		out.Dirs[i].Files = append(out.Dirs[i].Files, tg.SetupFile)
		out.files = append(out.files, tg.SetupFile)
		out.Pending = out.Pending || len(tg.Add) > 0
		out.Removable = out.Removable || tg.Removable()
		out.Untrusted = out.Untrusted || tg.State == SetupUntrusted
	}
	if len(out.Dirs) > 0 && out.State == SetupUnavailable {
		// Only directories that do not exist.
		out.State = SetupSkipped
	}
	out.Updates = onlyUpdates(out.files)
	if len(out.Dirs) == 0 || a.State == SetupChecking || a.State == SetupFailed && len(a.Targets) == 0 {
		out.Dirs = out.Dirs[:0]
		for _, d := range a.Dirs {
			if d.Agent == kind {
				out.Dirs = append(out.Dirs, agentSetupDir{Dir: d.Dir, State: a.State})
			}
		}
		out.SetupItem = a.SetupItem
	}
	return out
}

// agentStateLabel is an agent's or a directory's state in words.
func agentStateLabel(tx locales.Messages, state SetupState, updates bool) string {
	switch state {
	case SetupComplete:
		return tx.SetupDirEnabled()
	case SetupPending:
		if updates {
			return tx.SetupDirUpdate()
		}
		return tx.SetupDirOff()
	case SetupUntrusted:
		return tx.SetupDirApprove()
	case SetupSkipped:
		return tx.SetupDirMissing()
	case SetupConflict:
		return tx.SetupDirConflict()
	case SetupFailed:
		return tx.SetupDirFailed()
	case SetupChecking:
		return tx.SetupChecking()
	}
	return ""
}

// agentEnable is "Enable Phroura for <agent>" on the agent's page (§11.4,
// ADR-0105): one block over all its configuration directories on this server,
// folded to a line of their states; unfolded, each directory with its files.
func agentEnable(c *ui.Context, t *theme.Tokens, m *Model, a *Agent) {
	tx := locales.In(c.Locale())
	s := &m.Setup
	connected := s.Path.State != SetupUnavailable || s.Agent.State != SetupUnavailable
	item := tx.SettingsAgentEnable(a.Name)
	title := func() { text(c, item, t.Type.Heading, t.Color.Text).Shrink(1).MinWidth(0) }
	about := tx.SettingsAgentEnableHooks()
	if spec, _ := proto.LookupAgent(a.Kind); slices.ContainsFunc(spec.SetupFiles, func(f proto.SetupFile) bool { return f.Kind == proto.SetupKeys }) {
		about = tx.SettingsAgentEnableHooksKeys()
	}
	if a.Kind == proto.AgentCodex {
		about = tx.SettingsAgentEnableCodex()
	}
	var e ui.Element
	defer func() { reveal(m, e, revealAgent) }()
	if !connected {
		e = setupBlock(c, t, SetupUnknown, title, "", []string{tx.SettingsAgentOffline(a.Name)}, nil, nil)
		return
	}
	g := agentSetupOf(s.Agent, a.Kind)
	if len(g.Dirs) == 0 {
		e = setupBlock(c, t, SetupUnknown, title, "", []string{about, tx.SettingsAgentNoSetup(a.Name)}, nil, nil)
		return
	}
	running := s.Run.Agent == a.Kind && (s.Run.Kind == DoSetupAgent || s.Run.Kind == DoSetupAgentRemove)
	state := g.State
	status := agentStateLabel(tx, g.State, g.Updates)
	if running {
		state, status = SetupApplying, setupWorking(tx, s, SetupApplying)
	}
	b := setupButtons{item: item, write: DoSetupAgent, undo: DoSetupAgentRemove, agent: a.Kind, undoable: g.Removable}
	switch {
	case g.Pending || running:
		b.writeLabel = tx.SetupAgentEnable()
		if g.Updates {
			b.writeLabel = tx.SetupUpdate()
		}
	case g.Untrusted || g.State == SetupFailed:
		b.recheckInstead = true
	}
	if a.Kind == proto.AgentCodex && b.undoable {
		b.undoNote = tx.SetupCodexUndoNote()
	}
	summary := func() {
		ui.Row(c).GapX(theme.Space(4)).GapY(theme.Space(1.5)).Wrap().Children(func() {
			for i, d := range g.Dirs {
				ui.Row(c.Key(i)).Gap(theme.Space(2)).AlignItems(ui.Center).Children(func() {
					setupMark(c, t, d.State)
					mono(c, t, serverPath(d.Dir, 40), t.Type.Caption, t.Color.TextSecondary)
					text(c, agentStateLabel(tx, d.State, onlyUpdates(d.Files)), t.Type.Caption, t.Color.TextMuted)
				})
			}
		})
	}
	body := func() {
		for i, d := range g.Dirs {
			if i > 0 {
				ui.Box(c.Key(-1 - i)).Height(1).Shrink(0).Background(t.Color.Hairline)
			}
			ui.Column(c.Key(i)).Gap(theme.Space(2)).Children(func() {
				ui.Row(c).Gap(theme.Space(2.5)).AlignItems(ui.Center).Children(func() {
					setupMark(c, t, d.State)
					mono(c, t, serverPath(d.Dir, 56), t.Type.Small, t.Color.Text).Shrink(1).MinWidth(0)
					grow(c)
					text(c, agentStateLabel(tx, d.State, onlyUpdates(d.Files)), t.Type.Caption, t.Color.TextMuted).Shrink(0)
				})
				if d.State == SetupFailed && len(d.Files) == 0 {
					para(c, setupFailure(tx, g.Failure), t.Type.Small, t.Color.TextMuted)
				}
				for j, f := range d.Files {
					setupFileView(c.Key(j), t, f, item)
				}
			})
		}
	}
	e = foldedBlock(c, t, item, state, title, status, []string{about}, setupAgentNotes(tx, s.Agent, a.Kind),
		summary, body, func() { b.build(c, t, m) })
}

// agentStatusline is the optional status line block under "Enable
// Phroura for <agent>" (ADR-0037), and agentPlugin the plugin's (ADR-0038).
func agentStatusline(c *ui.Context, t *theme.Tokens, m *Model, a *Agent) {
	info := AgentInfoOf(a.Kind)
	if info.Statusline == nil {
		return
	}
	agentOptional(c, t, m, a, optionalTarget{
		kind: proto.SetupStatusline, item: m.Setup.Statusline, write: DoSetupStatusline, undo: DoSetupStatuslineRemove,
		title: info.Statusline.Title, about: info.Statusline.About,
		notes:  map[SetupNote]func(locales.Messages) string{SetupNoteStatuslineConflict: locales.Messages.SetupStatuslineConflict},
		reveal: revealStatusline,
	})
}

func agentPlugin(c *ui.Context, t *theme.Tokens, m *Model, a *Agent) {
	agentOptional(c, t, m, a, optionalTarget{
		kind: proto.SetupPlugin, item: m.Setup.Plugin, write: DoSetupPlugin, undo: DoSetupPluginRemove,
		title: locales.Messages.SettingsPluginTitle, about: locales.Messages.SettingsPluginAbout,
		notes: map[SetupNote]func(locales.Messages) string{
			SetupNotePluginTaken: locales.Messages.SetupPluginTaken,
			SetupNotePluginOff:   locales.Messages.SetupPluginOff,
		},
		reveal: revealPlugin,
	})
}

// agentOTel is the block that points the agent's OTel logs at the stats process
// (ADR-0101): Claude Code's and Codex's.
func agentOTel(c *ui.Context, t *theme.Tokens, m *Model, a *Agent) {
	agentOptional(c, t, m, a, optionalTarget{
		kind: proto.SetupOTel, item: m.Setup.OTel, write: DoSetupOTel, undo: DoSetupOTelRemove,
		title: locales.Messages.SettingsOTelTitle, about: locales.Messages.SettingsOTelAbout,
		notes: map[SetupNote]func(locales.Messages) string{
			SetupNoteClaudeOTel: locales.Messages.SetupClaudeOTelConflict,
			SetupNoteCodexOTel:  locales.Messages.SetupCodexOTelConflict,
		},
		reveal: revealOTel,
	})
}

// optionalTarget is one of an agent's optional setup targets: its kind in
// protocol §7.6, what the check said of it, its actions and words, and what
// its conflicts say by the helper's message.
type optionalTarget struct {
	kind         string
	item         SetupAgent
	write, undo  ActionKind
	title, about func(locales.Messages) string
	notes        map[SetupNote]func(locales.Messages) string
	reveal       string // what Settings.Reveal names it by, "" nothing
}

// agentOptional is an optional target's block, for an agent that has it:
// like PATH's block, its files in all the agent's directories, written and
// undone together. Nothing when not connected, or when no directory has the
// file.
func agentOptional(c *ui.Context, t *theme.Tokens, m *Model, a *Agent, o optionalTarget) {
	tx := locales.In(c.Locale())
	s := &m.Setup
	spec, _ := proto.LookupAgent(a.Kind)
	if !slices.ContainsFunc(spec.SetupFiles, func(f proto.SetupFile) bool { return f.Kind == o.kind }) ||
		s.Path.State == SetupUnavailable && s.Agent.State == SetupUnavailable {
		return
	}
	g := agentSetupOf(o.item, a.Kind)
	if len(g.files) == 0 {
		return
	}
	state := g.State
	busy := state == SetupChecking
	if s.Run.Agent == a.Kind && (s.Run.Kind == o.write || s.Run.Kind == o.undo) {
		state, busy = SetupApplying, true
	}
	notes := []string{o.about(tx)}
	status := agentStateLabel(tx, g.State, g.Updates)
	if busy {
		status = setupWorking(tx, s, state)
	} else if g.State == SetupConflict || g.State == SetupFailed {
		note := setupFailure(tx, g.Failure)
		for _, f := range g.files {
			if say, ok := o.notes[f.Note]; ok && g.State == SetupConflict {
				note = say(tx)
				break
			}
		}
		notes = append(notes, note)
	}
	b := setupButtons{item: o.title(tx), write: o.write, undo: o.undo, agent: a.Kind, undoable: g.Removable}
	if g.Pending || busy && state == SetupApplying {
		b.writeLabel = tx.SetupAgentEnable()
		if g.Updates {
			b.writeLabel = tx.SetupUpdate()
		}
	}
	e := foldedBlock(c, t, o.title(tx), state, func() {
		text(c, o.title(tx), t.Type.Heading, t.Color.Text).Shrink(1).MinWidth(0)
	}, status, notes, nil, nil, func() {
		for i, f := range g.files {
			setupFileView(c.Key(i), t, f, o.title(tx))
		}
	}, func() {
		if g.State == SetupFailed && !busy {
			setupRecheck(c, m, s)
			return
		}
		b.build(c, t, m)
	})
	if o.reveal != "" {
		reveal(m, e, o.reveal)
	}
}

// setupConflicts say what holds a file the user has to sort out, by the
// helper's fixed message (protocol §7.6); other conflicts get the generic
// note.
var setupConflicts = map[SetupNote]func(locales.Messages) string{
	SetupNoteCodexNotify:        locales.Messages.SetupConflictCodexNotify,
	SetupNoteCodexHooksOff:      locales.Messages.SetupConflictCodexHooks,
	SetupNoteCodexHooksUnknown:  locales.Messages.SetupConflictCodexHooks,
	SetupNotePiExtension:        locales.Messages.SetupConflictPiExtension,
	SetupNoteNamedHooksConflict: locales.Messages.SetupConflictNamedHooks,
	SetupNoteCodexRules:         locales.Messages.SetupConflictCodexRules,
	SetupNoteKeysTaken:          locales.Messages.SetupConflictKeysTaken,
	SetupNoteKeysPrefix:         locales.Messages.SetupConflictKeysPrefix,
	SetupNoteKeysPlace:          locales.Messages.SetupConflictKeysPlace,
}

// setupAgentNotes are what kind's targets ask of the user, once each, in
// the targets' order: conflicts first, then approvals.
func setupAgentNotes(tx locales.Messages, a SetupAgent, kind string) []string {
	var conflicts, approvals []string
	add := func(list *[]string, note string) {
		if !slices.Contains(*list, note) {
			*list = append(*list, note)
		}
	}
	for _, tg := range a.Targets {
		if tg.Agent != kind {
			continue
		}
		switch tg.State {
		case SetupSkipped:
			if tg.Note == SetupNoteAgentNotRun {
				add(&approvals, tx.SetupAgentNotRun())
			}
		case SetupConflict:
			note := tx.SetupFailConflict()
			if f, ok := setupConflicts[tg.Note]; ok {
				note = f(tx)
			}
			add(&conflicts, note)
		case SetupUntrusted:
			switch {
			case tg.Note == SetupNoteTurnedOffCodex:
				add(&approvals, tx.SetupTurnedOffCodex())
			case tg.Note == SetupNoteUnconfirmedCodex:
				add(&approvals, tx.SetupUnconfirmedCodex())
			case tg.Agent == proto.AgentCodex:
				add(&approvals, tx.SetupApproveCodex())
			default:
				add(&approvals, tx.SetupApproveAgent(AgentInfoOf(tg.Agent).Name))
			}
		}
	}
	return append(conflicts, approvals...)
}

// terminalServer is the Terminal page's "This server" (§11.3): PATH and
// tmux from the last check, written and undone here.
func terminalServer(c *ui.Context, t *theme.Tokens, m *Model) {
	tx := locales.In(c.Locale())
	s := &m.Setup
	connected := s.Path.State != SetupUnavailable || s.Agent.State != SetupUnavailable
	ui.Column(c).Gap(theme.Space(4)).Children(func() {
		sectionTitle(c, t, tx.SettingsEnvConfig(), "", nil)
		if !connected {
			para(c, tx.SettingsSetupOffline(), t.Type.Small, t.Color.TextMuted)
			return
		}
		if s.Stale {
			ui.Row(c).Padding(theme.Space(2), theme.Space(3)).Gap(theme.Space(2)).AlignItems(ui.Center).
				Radius(t.Radius.Md).Background(t.Card.Params).Children(func() {
				icon(c, icons.RotateCw, t.Icon.Small, t.Color.TextMuted)
				para(c, tx.SetupStale(), t.Type.Small, t.Color.TextSecondary).Grow(1).Shrink(1).MinWidth(0)
			})
		}
		pathBlock(c, t, m)
		tmuxBlock(c, t, m)
		ui.Row(c).Gap(theme.Space(2)).AlignItems(ui.Center).Children(func() {
			if s.Memory.Dismissed {
				text(c, tx.SettingsSetupDismissed(), t.Type.Small, t.Color.TextMuted).Shrink(1).MinWidth(0)
				if widget.Button(c, widget.Ghost, tx.SettingsSetupRestore(), widget.Compact()).Shrink(0).Clicked() {
					m.do(Action{Kind: DoSetupRestore})
				}
			}
			grow(c)
			if widget.Button(c, widget.Secondary, tx.SetupRecheck(), widget.Compact(), widget.Disabled(s.Busy)).Shrink(0).Clicked() {
				m.do(Action{Kind: DoSetupRecheck})
			}
		})
	})
}
