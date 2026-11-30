package view

import (
	"slices"
	"strconv"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/egoist/mygo/i18n"
	"github.com/egoist/mygo/ui"

	"phroura/internal/textsafe"
	"phroura/internal/ui/icons"
	"phroura/internal/ui/locales"
	"phroura/internal/ui/theme"
	"phroura/internal/ui/widget"
)

// The Chat's quick shell (ADR-0134, DESIGN §9.20): the box's command mode, the panel of
// what the commands did over the box, the chip of a command still running, and their
// completion (chatshellpop.go). The commands run on the server in the agent's directory,
// never through the agent (protocol §6.41).
//
// Only the user's typing and pasting take the box into command mode: text a program puts
// in the box (the agent's suggestion, the TUI's queue pulled back, a path inserted, the
// words of a prompt, a forwarded result) is plain text, whatever it begins with, and takes
// the box out of command mode. Such text can come from the agent, and in command mode
// Enter runs it on the server.

// ChatShellKept is how many runs a Chat keeps for its panel to page through (ADR-0134 §3).
const ChatShellKept = 5

// ShellState says where a run of the quick shell stands.
type ShellState int

const (
	// ShellStarting: the user ran it and shell.run has not answered yet.
	ShellStarting ShellState = iota
	// ShellRunning: shell.run took it (ShellJob.ID); its shell.job events come.
	ShellRunning
	// ShellDone: the shell exited (shell.job's done), with ShellJob.Exit, or killed
	// by ShellJob.Signal.
	ShellDone
	// ShellTimeout: killed at the ten minutes (failed, reason timeout).
	ShellTimeout
	// ShellStartFailed: the shell couldn't start (failed, reason start).
	ShellStartFailed
	// ShellCanceled: stopped by shell.cancel (canceled).
	ShellCanceled
	// ShellRefused: shell.run took no job, ShellJob.Refused says why. Nothing ran.
	ShellRefused
	// ShellLost: the connection, or its serve, went while it ran: serve kills its jobs as
	// it exits, with no event (protocol §6.41), and the app ends them so.
	ShellLost
)

// ShellRefusal says why shell.run took no job.
type ShellRefusal int

const (
	// ShellRefusedFailed: the call failed, or what came back made no sense.
	ShellRefusedFailed ShellRefusal = iota
	// ShellRefusedOffline: no connection, or no serve on it.
	ShellRefusedOffline
	// ShellRefusedBusy: busy, as four commands run already.
	ShellRefusedBusy
	// ShellRefusedNoAgent: the reason noAgent, no agent in the pane's processes.
	ShellRefusedNoAgent
	// ShellRefusedNoDir: not_found, the agent's directory gone.
	ShellRefusedNoDir
)

// ShellForward is what came of the last DoShellForward of a run.
type ShellForward int

const (
	ShellForwardNone ShellForward = iota
	// ShellForwarding: shell.forward is on its way.
	ShellForwarding
	// ShellForwardGone: not_found, the server keeps the run no more (its last eight,
	// and none from before the connection).
	ShellForwardGone
	// ShellForwardFailed: anything else.
	ShellForwardFailed
)

// ChatShell is what a Chat holds of its quick shell (ADR-0134).
type ChatShell struct {
	// Dir is where a command runs now, as the server last said: shell.run's or
	// shell.complete's cwd, or chat.files' root, which is the same directory
	// (protocol §6.41). "" while not known. The box's placeholder names it. The app
	// sets it as those answer and empties it as the pane's agent goes.
	Dir string
	// Jobs are the runs, oldest first: at most ChatShellKept, but for those not ended.
	// The view adds one as the user runs a command (DoShellRun gives its Key as Item),
	// and the app fills it from then on.
	Jobs []ShellJob
	// Complete is what shell.complete gave for the box's completion (DoShellComplete).
	Complete ShellCompletion
	// next is the Key of the last run added.
	next int
}

// ShellJob is a run of a command of the quick shell (protocol §6.41).
type ShellJob struct {
	// Key tells the run apart in its Chat: DoShellRun, DoShellCancel and DoShellForward
	// give it as Item. The view sets it, and Command, what the user ran.
	Key     int
	Command string
	// ID is the server's job ("sj_1"), "" till shell.run answers, and Dir where it
	// runs, shell.run's cwd.
	ID, Dir string
	State   ShellState
	// Refused says why shell.run took no job, with ShellRefused.
	Refused ShellRefusal
	// Exit is the shell's exit code, with ShellDone, unless Signal names the signal
	// that killed it ("KILL", "TERM": shell.job's signal, without SIG).
	Exit   int
	Signal string
	// Env is the environment it ran in: "login" or "serve" (shell.job's env), "" till
	// it ends.
	Env string
	// Started is when it started, by this machine's clock: the view sets it as the user
	// runs it, and the app may set it again as shell.run answers. Took is how long it
	// ran, shell.job's elapsedMs, once it ended.
	Started time.Time
	Took    time.Duration
	// Head is the output as it came, its first 256 KiB: the app appends each event's
	// output. Tail is the last snapshot of its end past them (each event's tail takes the
	// place of the one before) and Omitted how many bytes lie between Head and Tail;
	// Bytes is how many it wrote in all, once it ended. All of it is the command's,
	// untrusted: the view makes it safe as it shows it (textsafe.Reading).
	Head, Tail     string
	Omitted, Bytes int64
	// Forward is what came of the last DoShellForward of it: the app sets it.
	Forward ShellForward
}

// Ended says that the run is over: it ran and stopped, or never ran.
func (j *ShellJob) Ended() bool { return j.State != ShellStarting && j.State != ShellRunning }

// forwardable says that the server can make a message of the run: it ran, and ended.
func (j *ShellJob) forwardable() bool {
	switch j.State {
	case ShellDone, ShellTimeout, ShellCanceled:
		return true
	}
	return false
}

// ShellCompletion is what shell.complete gave for the box in command mode (ADR-0134 §5):
// as ChatFileList is for the @ popup.
type ShellCompletion struct {
	// Want is the text of the read on its way, while Loading.
	Want    string
	Loading bool
	// Text is the text the rest is of, once Read; Failed says that the read failed: the
	// call, an invalid result, or no agent in the pane (History and Commands empty).
	Text         string
	Read, Failed bool
	// Env is where the PATH of Commands came from, "login" or "serve".
	Env string
	// History are the commands run in this directory's workspace, the latest first,
	// and Commands the names on PATH the first word begins, as the server lists them.
	History  []ShellHistory
	Commands []string
}

// ShellHistory is a command of the history shell.complete lists, and the runes of it the
// text matched, for the popup to show bold.
type ShellHistory struct {
	Command string
	Match   []int
}

// CommandMode says that the box is in command mode (ADR-0134 §1).
func (p *ChatPane) CommandMode() bool { return p.shell.on }

// ShellJob is the run of key, nil once it went past ChatShellKept.
func (p *ChatPane) ShellJob(key int) *ShellJob {
	for i := range p.Shell.Jobs {
		if p.Shell.Jobs[i].Key == key {
			return &p.Shell.Jobs[i]
		}
	}
	return nil
}

// ShellJobByID is the run the server numbered id, nil for none.
func (p *ChatPane) ShellJobByID(id string) *ShellJob {
	if id == "" {
		return nil
	}
	for i := range p.Shell.Jobs {
		if p.Shell.Jobs[i].ID == id {
			return &p.Shell.Jobs[i]
		}
	}
	return nil
}

// ShellForwarded puts text, what shell.forward made of the run key, into the box
// (ADR-0134 §4): after what the box holds, a blank line between, as plain text, the box out
// of command mode and its caret at the end. Nothing goes: the user sends it as any text.
// The panel closes, its result now in the box. The app calls it as shell.forward answers.
func (p *ChatPane) ShellForwarded(key int, text string) {
	if j := p.ShellJob(key); j != nil {
		j.Forward = ShellForwardNone
	}
	if text == "" {
		return
	}
	draft := p.ComposerDraft()
	if strings.TrimSpace(draft) == "" {
		draft = ""
	} else {
		draft = strings.TrimRight(draft, " \t\n") + "\n\n"
	}
	p.SetPlainDraft(draft + text)
	p.shell.open, p.fillEnd = false, true
}

// SetPlainDraft applies an app edit. Even replacing a command with identical
// text exits command mode and invalidates keys against the previous editor.
func (p *ChatPane) SetPlainDraft(draft string) {
	p.writeComposerDraft(draft)
	p.shell.plainWrite = true
	if p.shell.on {
		chatShellLeave(p)
	}
}

// ComposerDraft includes native edits the editor has committed since the last
// frame, while honoring any direct write to Draft by the app or view.
func (p *ChatPane) ComposerDraft() string {
	if p.shell.input != nil && p.Draft == p.shell.built {
		return p.shell.input.String()
	}
	return p.Draft
}

func (p *ChatPane) writeComposerDraft(draft string) {
	sh := &p.shell
	sh.typing = false
	if sh.input != nil && sh.input.String() != draft {
		sh.input.Set(draft)
		sh.resetTyping(draft)
	}
	p.Draft, sh.built = draft, draft
}

// shellStart adds a run of command that the user ran at now, and returns its key. The
// oldest that ended go past ChatShellKept.
func (p *ChatPane) shellStart(command string, now time.Time) int {
	sh := &p.Shell
	// Past any key the app gave a run of its own too.
	for _, j := range sh.Jobs {
		sh.next = max(sh.next, j.Key)
	}
	sh.next++
	sh.Jobs = append(sh.Jobs, ShellJob{Key: sh.next, Command: command, State: ShellStarting, Started: now})
	p.TrimShellJobs()
	return sh.next
}

// TrimShellJobs keeps at most five jobs unless more are still active.
func (p *ChatPane) TrimShellJobs() {
	sh := &p.Shell
	for len(sh.Jobs) > ChatShellKept {
		i := slices.IndexFunc(sh.Jobs, func(j ShellJob) bool { return j.Ended() })
		if i < 0 {
			return
		}
		delete(p.shell.seen, sh.Jobs[i].Key)
		sh.Jobs = slices.Delete(sh.Jobs, i, i+1)
	}
}

// chatShellState is what the view keeps of the quick shell from frame to frame.
type chatShellState struct {
	// input publishes edits between frames. built is the last draft synchronized
	// with it, so a caller assigning Draft directly still replaces the editor text.
	input *ui.TextBuffer
	on    bool
	built string
	// editorMode is the mode of the text area mounted in the last build.
	editorMode bool
	// plainWrite is an app edit still waiting to reach the editor.
	plainWrite bool
	// A character key can authorize the next single buffer change. Mygo's
	// menu Undo and Redo can publish without a key callback, so a bare bang
	// that may already be in the editor's history is ambiguous.
	typing        bool
	typingKey     ui.Key
	typingVersion uint64
	bareBangUndo  bool
	// caretEnd puts the caret at the end of the box's text as it is next built: what the
	// user typed after the ! is all there is.
	caretEnd bool
	// runs are the commands Enter ran since the panel was last built, which adds them.
	runs []string
	// open says that the panel shows; it shows the run at, or the latest while follow.
	// seen holds the runs it showed ended, which the chip no longer offers.
	open, follow bool
	at           int
	seen         map[int]bool
	// out is the list of the output's lines, which follows its end till the user scrolls
	// up; end has it go to the end, as another run shows.
	out ui.ListState
	end bool
	// clean is the output of the run shown, made safe.
	clean chatShellClean
	// copyMenu says that the copy button's menu is open; copied is the run whose output
	// went to the clipboard at copiedAt.
	copyMenu bool
	copied   int
	copiedAt time.Time
	// h is how tall the panel was in the last frame, and w how wide its card was: a
	// narrow one says less in its lines.
	h, w float32
	// pop is the completion's popup (chatshellpop.go).
	pop chatShellPop
}

// chatShellClean is the output of a run made safe to show (textsafe.Reading), worked out
// again as more comes; shown is it as the panel lays it out, its tabs spaces.
type chatShellClean struct {
	headRaw, tailRaw     string
	gap                  bool
	head, tail           string
	headShown, tailShown []string
}

// shellOutput is the output of j made safe: its head, and its tail past what was omitted.
func (p *ChatPane) shellOutput(j *ShellJob) (head, tail string) {
	cl := &p.shell.clean
	gap := j.Omitted > 0
	if cl.gap != gap || cl.headRaw != j.Head || !gap && cl.tailRaw != j.Tail {
		raw := j.Head
		if !gap {
			raw += j.Tail
		}
		cl.head = textsafe.Reading(raw)
		cl.headShown = chatShellSplit(chatShellTabs(cl.head))
	}
	if !gap {
		cl.tail, cl.tailShown = "", nil
	} else if !cl.gap || cl.tailRaw != j.Tail {
		cl.tail = textsafe.Reading(j.Tail)
		cl.tailShown = chatShellSplit(chatShellTabs(cl.tail))
	}
	cl.headRaw, cl.tailRaw, cl.gap = j.Head, j.Tail, gap
	return cl.head, cl.tail
}

// shellLines is shellOutput as the panel lays it out: its rows.
func (p *ChatPane) shellLines(j *ShellJob) (head, tail []string) {
	p.shellOutput(j)
	return p.shell.clean.headShown, p.shell.clean.tailShown
}

// chatShellTabStop is how many columns a tab in a command's output goes to the next
// multiple of, as a terminal has it.
const chatShellTabStop = 8

// chatShellTabs writes the tabs in s as the spaces to the next tab stop, which text lays
// out as nothing: "ok\tatlas" lines up as the terminal shows it.
func chatShellTabs(s string) string {
	if !strings.Contains(s, "\t") {
		return s
	}
	var b strings.Builder
	b.Grow(len(s) + len(s)/8)
	col := 0
	for _, r := range s {
		switch r {
		case '\t':
			n := chatShellTabStop - col%chatShellTabStop
			b.WriteString(strings.Repeat(" ", n))
			col += n
		case '\n':
			b.WriteRune(r)
			col = 0
		default:
			b.WriteRune(r)
			col++
		}
	}
	return b.String()
}

// shellCopyText is what the copy button puts on the clipboard of j: its output made safe,
// as the server writes the file it forwards, the bytes omitted said between the head and
// the tail; with the command, a line of it first, as a shell's prompt shows it.
func (p *ChatPane) shellCopyText(j *ShellJob, command bool) string {
	head, tail := p.shellOutput(j)
	out := head
	if j.Omitted > 0 {
		if out != "" && !strings.HasSuffix(out, "\n") {
			out += "\n"
		}
		out += "[… " + strconv.FormatInt(j.Omitted, 10) + " bytes omitted …]\n" + tail
	}
	if command {
		return "$ " + j.Command + "\n" + out
	}
	return out
}

// shellShown is the run the panel shows, nil for none.
func (p *ChatPane) shellShown() *ShellJob {
	jobs := p.Shell.Jobs
	if len(jobs) == 0 {
		return nil
	}
	if !p.shell.follow {
		if j := p.ShellJob(p.shell.at); j != nil {
			return j
		}
	}
	return &jobs[len(jobs)-1]
}

// chatShellOpen shows the panel on the run key, the latest for 0, as the user asks.
func chatShellOpen(p *ChatPane, key int) {
	p.shell.open = true
	p.shell.follow = key == 0
	p.shell.at = key
}

// chatShellSet writes through the active editor and synchronizes the model.
func chatShellSet(p *ChatPane, k ui.TextKey, s string) {
	k.SetText(s)
	p.shell.resetTyping(s)
	p.Draft, p.shell.built, p.shell.plainWrite = s, s, false
}

// resetTyping follows a replacement that resets mygo's native undo history.
func (sh *chatShellState) resetTyping(draft string) {
	sh.typing = false
	sh.typingVersion = sh.input.Version()
	sh.bareBangUndo = draft == "!"
}

func (p *ChatPane) canEnterShell() bool {
	return !p.shell.on && !p.ReadOnly() && !p.Sending && len(p.Attachments) == 0 && len(p.Inserts) == 0 &&
		p.shell.input != nil && p.Draft == p.shell.built
}

// chatShellTyped consumes the first published edit after the key. A jump in
// version means the editor changed more than once before we could examine it.
func chatShellTyped(p *ChatPane) bool {
	sh := &p.shell
	if sh.input == nil {
		return false
	}
	snap := sh.input.Snapshot()
	if snap.Version() == sh.typingVersion {
		return false
	}
	single := snap.Version() == sh.typingVersion+1
	bang := snap.ByteLen() == 1 && snap.String() == "!"
	enter := sh.typing && single && bang && !sh.bareBangUndo && p.canEnterShell()
	sh.typing, sh.typingVersion = false, snap.Version()
	if enter {
		chatShellEnter(p, "")
		return true
	}
	sh.bareBangUndo = sh.bareBangUndo || bang || !single
	return false
}

func chatShellInput(p *ChatPane, ev ui.InputEvent) bool {
	sh := &p.shell
	switch ev.Kind {
	case ui.InputKeyDown:
		chatShellTyped(p)
		// Non-character keys also reach OnTextKey, which clears the pair
		// before those keys can edit the buffer. The layout chooses the glyph.
		sh.typing = ev.Mods&^ui.Shift == 0 && p.canEnterShell() && sh.input.Len() == 0
		sh.typingKey = ev.Key
	case ui.InputKeyUp:
		if sh.typing && ev.Key == sh.typingKey {
			entered := chatShellTyped(p)
			sh.typing = false
			return entered
		}
	case ui.InputPointerDown:
		sh.typing = false
	}
	return false
}

// chatShellPaste takes a leading bang in an actual paste into the empty editor.
// The buffer exposes committed edits even when a frame has not run yet.
func chatShellPaste(p *ChatPane, text string) bool {
	sh := &p.shell
	sh.typing = false
	if !p.canEnterShell() || sh.input.Len() != 0 || !strings.HasPrefix(text, "!") {
		return false
	}
	chatShellEnter(p, strings.ReplaceAll(text[1:], "\r\n", "\n"))
	return true
}

func chatShellEnter(p *ChatPane, draft string) {
	sh := &p.shell
	// Reset the editor's undo history even when entering with a bare bang, so
	// history actions before the next frame cannot restore a plain draft.
	sh.input.Set(draft)
	sh.resetTyping(draft)
	p.Draft, sh.built = draft, draft
	sh.on, sh.caretEnd, sh.plainWrite = true, true, false
	sh.pop = chatShellPop{sel: -1}
}

// chatShellLeave takes the box out of command mode, leaving what it holds as plain text.
func chatShellLeave(p *ChatPane) {
	p.shell.on = false
	p.shell.typing = false
	p.shell.pop = chatShellPop{sel: -1}
}

// chatShellRun runs cmd, as the user asked in the Chat of name: a run added, the panel
// showing it, and the app asked to run it.
func chatShellRun(c *ui.Context, m *Model, p *ChatPane, name, cmd string) {
	if strings.TrimSpace(cmd) == "" {
		return
	}
	key := p.shellStart(cmd, c.Now())
	p.ResetShellCompletion()
	chatShellOpen(p, 0)
	p.shell.end = true
	m.do(Action{Kind: DoShellRun, Session: name, Name: cmd, Item: key})
}

// chatShellKey takes the keys of the box in command mode that type nothing, between
// frames. Enter runs what the box holds, unless the popup takes it to insert a row the
// user chose; Shift+Enter breaks the line; Backspace in the empty box goes back to plain
// text. Escape closes the popup, else the panel.
func chatShellKey(m *Model, p *ChatPane, name string, k ui.TextKey) bool {
	if chatShellPopTakeKey(m, p, name, k) {
		return true
	}
	switch {
	case k.Key == ui.KeyEnter && k.Mods == 0:
		text := k.Text()
		if strings.TrimSpace(text) == "" {
			return true
		}
		// The box empties and goes back to plain text at once: the run keeps the
		// command, which the panel runs again. A message written next goes to the agent,
		// not to the shell.
		p.shell.runs = append(p.shell.runs, text)
		chatShellSet(p, k, "")
		chatShellLeave(p)
		return true
	case k.Key == ui.KeyBackspace && k.Mods == 0 && k.Text() == "":
		chatShellLeave(p)
		return true
	case k.Key == ui.KeyEscape && k.Mods == 0 && p.shell.open:
		p.shell.open = false
		return true
	case k.Key == ui.KeyPageUp && k.Mods == 0:
		first, _ := p.list.Visible()
		p.list.ScrollTo(max(first, 0), ui.End)
		return true
	case k.Key == ui.KeyPageDown && k.Mods == 0:
		_, last := p.list.Visible()
		p.list.ScrollTo(max(last, 0), ui.Start)
		return true
	}
	return false
}

// chatShellMark is the mark at the start of the box in command mode, where the ! went: a
// click on it goes back to plain text, the box keeping the keyboard. back puts the
// keyboard in the box.
func chatShellMark(c *ui.Context, t *theme.Tokens, p *ChatPane, back func()) {
	tx := locales.In(c.Locale())
	side := t.Type.Reading.Size * t.Chat.Markdown.LineHeight
	b := ui.ButtonBase(c.Key("chat-shell-mark")).Size(side, side).Shrink(0).Radius(t.Radius.Sm).Justify(ui.Center).
		AlignItems(ui.Center).Background(t.Color.Inverse).Label(tx.ChatShellMark()).Tooltip(tx.ChatShellMarkTip())
	b.Children(func() { icon(c, icons.SquareTerminal, t.Icon.Small, t.Color.OnInverse) })
	if b.Clicked() {
		chatShellLeave(p)
		back()
	}
}

// chatShellPlaceholder is what the empty box says in command mode: where the command runs,
// and how to go back.
func chatShellPlaceholder(tx locales.Messages, p *ChatPane) string {
	if p.Shell.Dir != "" {
		return tx.ChatShellPlaceholder(textsafe.MiddlePath(tilde(p.Home, p.Shell.Dir), chatDirMost))
	}
	return tx.ChatShellPlaceholderAgent()
}

// chatShellToolbar is the line under the box's text in command mode: the way back to the
// results while the panel is closed, and the button that runs the command in place of
// send. back puts the keyboard in the box.
func chatShellToolbar(c *ui.Context, t *theme.Tokens, m *Model, p *ChatPane, name string, back func()) {
	tx := locales.In(c.Locale())
	ui.Row(c).Height(t.Height.Field).AlignItems(ui.Center).Gap(t.Space(1.5)).Children(func() {
		text(c, tx.ChatShellKeys(), t.Type.Caption, t.Color.TextMuted).Shrink(1).MinWidth(0).Margin(0, 0, 0, t.Space(1))
		grow(c)
		if n := len(p.Shell.Jobs); n > 0 && !p.shell.open {
			if widget.Button(c, widget.Ghost, tx.ChatShellResults(), widget.Icon(icons.History), widget.Compact()).
				Shrink(0).Tooltip(tx.ChatShellResultsTip(n)).Clicked() {
				chatShellOpen(p, 0)
				back()
			}
		}
		if widget.RoundIconButton(c, widget.Primary, icons.ChevronRight, tx.ChatShellRun(),
			widget.Disabled(strings.TrimSpace(p.Draft) == "")).Shrink(0).Clicked() {
			cmd := p.Draft
			p.SetPlainDraft("")
			chatShellRun(c, m, p, name, cmd)
			back()
		}
	})
}

// chatShellTakeRuns runs what Enter ran since the last frame.
func chatShellTakeRuns(c *ui.Context, m *Model, p *ChatPane, name string) {
	runs := p.shell.runs
	p.shell.runs = nil
	for _, cmd := range runs {
		chatShellRun(c, m, p, name, cmd)
	}
}

// chatShellPanel builds the panel of the runs over the box (ADR-0134 §3, DESIGN §9.20)
// while it is open, and returns how tall it is: the command and where it ran, where it
// stands, its output made safe, following its end; to copy it, hand it to the agent, run it
// again or stop it. Closing it stops nothing. room is the most it takes of the Chat's
// height. back puts the keyboard in the box.
func chatShellPanel(c *ui.Context, t *theme.Tokens, m *Model, p *ChatPane, name string, room float32, back func()) float32 {
	chatShellTakeRuns(c, m, p, name)
	j := p.shellShown()
	if !p.shell.open || j == nil || p.ReadOnly() {
		p.shell.open = p.shell.open && j != nil
		p.shell.h = 0
		return 0
	}
	if j.Ended() {
		if p.shell.seen == nil {
			p.shell.seen = map[int]bool{}
		}
		p.shell.seen[j.Key] = true
	}
	tx := locales.In(c.Locale())
	row := ui.Row(c.Key("chat-shell")).Shrink(0).Justify(ui.Center).Padding(t.Space(1), t.Chat.Inset, 0, t.Chat.Inset)
	row.Children(func() {
		card := ui.Column(c.Key("chat-shell-card")).Grow(1).Shrink(1).MinWidth(0).MaxWidth(chatWidth(c, t)).
			Radius(t.Radius.Lg).Background(t.Color.Overlay).Label(tx.ChatShellPanel()).Transition(t.Motion.Pop())
		t.Elevation.Pop.Apply(card)
		if card.Shortcut(0, ui.KeyEscape) {
			p.shell.open = false
			back()
		}
		p.shell.w = card.Bounds().W
		card.Children(func() {
			chatShellHead(c, t, p, j, back)
			ui.Box(c).Height(1).Shrink(0).Background(t.Color.Hairline)
			chrome := t.Height.Field*2 + t.Space(4) + 2
			chatShellBody(c, t, p, j, max(room-chrome, t.Type.Small.Size*t.Chat.ShellLeading*3))
			ui.Box(c).Height(1).Shrink(0).Background(t.Color.Hairline)
			chatShellFoot(c, t, m, p, name, j, back)
		})
	})
	p.shell.h = row.Bounds().H
	if p.shell.h <= 0 {
		p.shell.h = room
	}
	return p.shell.h
}

// chatShellNarrow says that the panel's card is too narrow for its lines to say all: it
// leaves out the directory, and its buttons their words but the hand-over's.
func chatShellNarrow(t *theme.Tokens, p *ChatPane) bool {
	return p.shell.w > 0 && p.shell.w < t.Space(140)
}

// chatShellHead is the panel's top line: where the command ran and the command, as a
// shell's prompt shows them, where it stands, the way to the runs before and after it, and
// the panel's close button.
func chatShellHead(c *ui.Context, t *theme.Tokens, p *ChatPane, j *ShellJob, back func()) {
	tx := locales.In(c.Locale())
	ui.Row(c.Key("chat-shell-head")).Height(t.Height.Field).AlignItems(ui.Center).Gap(t.Space(1.5)).
		Padding(0, t.Space(1.5), 0, t.Space(3.5)).Children(func() {
		if j.State == ShellStarting || j.State == ShellRunning {
			widget.Spinner(c, t.Icon.Small, t.Color.TextMuted, time.Time{}, false)
		}
		if dir := chatShellDir(p, j); dir != "" && !chatShellNarrow(t, p) {
			full := tilde(p.Home, dir)
			mono(c, t, textsafe.MiddlePath(full, 40), t.Type.Small, t.Color.TextMuted).Shrink(2).MinWidth(0).
				Tooltip(textsafe.MiddlePath(full, 200))
		}
		mono(c, t, "$", t.Type.Small, t.Color.TextMuted).Shrink(0)
		cmd := textsafe.Line(j.Command, 400)
		mono(c, t, cmd, t.Type.Small, t.Color.Text).Shrink(1).MinWidth(0).Tooltip(textsafe.Line(j.Command, 2000))
		grow(c)
		if !chatShellNarrow(t, p) {
			// Narrow, the bottom line says it: the command takes the room.
			text(c, chatShellStatus(c, tx, j), t.Type.Small, t.Color.TextSecondary).FontFeatures(t.Type.Tabular...).Shrink(0)
		}
		if n := len(p.Shell.Jobs); n > 1 {
			i := slices.IndexFunc(p.Shell.Jobs, func(o ShellJob) bool { return o.Key == j.Key })
			if widget.IconButton(c, icons.ChevronLeft, tx.ChatShellEarlier(), widget.Disabled(i <= 0)).Shrink(0).Clicked() && i > 0 {
				chatShellOpen(p, p.Shell.Jobs[i-1].Key)
				p.shell.end = true
			}
			text(c, tx.ChatShellPage(strconv.Itoa(i+1), strconv.Itoa(n)), t.Type.Caption, t.Color.TextMuted).
				FontFeatures(t.Type.Tabular...).Shrink(0)
			if widget.IconButton(c, icons.ChevronRight, tx.ChatShellLater(), widget.Disabled(i >= n-1)).Shrink(0).Clicked() && i < n-1 {
				chatShellOpen(p, p.Shell.Jobs[i+1].Key)
				if i+1 == n-1 {
					chatShellOpen(p, 0)
				}
				p.shell.end = true
			}
		}
		if widget.IconButton(c, icons.X, tx.ChatShellClose()).Shrink(0).Tooltip(tx.ChatShellCloseTip()).Clicked() {
			p.shell.open = false
			back()
		}
	})
}

// chatShellDir is where j runs, as shell.run said, else where commands run now.
func chatShellDir(p *ChatPane, j *ShellJob) string {
	if j.Dir != "" {
		return j.Dir
	}
	if j.State == ShellStarting {
		return p.Shell.Dir
	}
	return ""
}

// chatShellBody is the panel's output, at most most tall, following its end as more comes
// unless the user scrolled up from it: the head, what was omitted between, the tail. A run
// that never ran says why. Its lines are the rows of a list, which lays out only those in
// view: the head alone is up to 256 KiB.
func chatShellBody(c *ui.Context, t *theme.Tokens, p *ChatPane, j *ShellJob, most float32) {
	tx := locales.In(c.Locale())
	line := t.Type.Small.Size * t.Chat.ShellLeading
	most = min(most, line*float32(t.Chat.ShellLines)+t.Space(5))
	note := func(s string) {
		ui.Row(c.Key("chat-shell-note")).Padding(t.Space(2.5), t.Space(3.5)).Children(func() {
			para(c, s, t.Type.Small, t.Color.TextMuted).Shrink(1).MinWidth(0)
		})
	}
	switch j.State {
	case ShellRefused:
		note(chatShellRefusedWhy(tx, j.Refused))
		return
	case ShellStartFailed:
		note(tx.ChatShellStartFailedWhy())
		return
	}
	head, tail := p.shellLines(j)
	omitted := j.Omitted > 0
	if len(head) == 0 && len(tail) == 0 && !omitted {
		if j.Ended() {
			note(tx.ChatShellNoOutput())
		} else {
			note(tx.ChatShellNoOutputYet())
		}
		return
	}
	n := len(head) + len(tail)
	if omitted {
		n++
	}
	st := &p.shell.out
	key := j.Key
	st.Key = func(i int) any { return [2]int{key, i} }
	st.FollowEnd = true
	if p.shell.end {
		st.ScrollToEnd()
		p.shell.end = false
	}
	ui.List(c.Key("chat-shell-out"), st, n, func(i int) {
		if i < len(head) {
			chatShellLine(c, t, head[i])
			return
		}
		if i -= len(head); omitted && i == 0 {
			ui.Row(c).Gap(t.Space(2)).AlignItems(ui.Center).Padding(t.Space(1.5), 0).Children(func() {
				ui.Box(c).Height(1).Grow(1).Background(t.Color.Hairline)
				text(c, tx.ChatShellOmitted(size(c.Locale(), j.Omitted)), t.Type.Caption, t.Color.TextMuted).
					FontFeatures(t.Type.Tabular...).Shrink(0)
				ui.Box(c).Height(1).Grow(1).Background(t.Color.Hairline)
			})
			return
		} else if omitted {
			i--
		}
		chatShellLine(c, t, tail[i])
	}).MaxHeight(most).Shrink(1).MinHeight(0).Padding(t.Space(2.5), t.Space(3.5)).Selectable()
}

// chatShellLine is a line of a command's output, in the panel's list.
func chatShellLine(c *ui.Context, t *theme.Tokens, s string) {
	if s == "" {
		// An empty line keeps its height.
		s = " "
	}
	para(c, s, t.Type.Small, t.Color.Text).Font(t.Font.Mono).FontFeatures(monoFeatures(t)...).LineHeight(t.Chat.ShellLeading)
}

// chatShellRowBytes is the most of a line of output a row of the panel lays out: a longer
// one, as minified JSON, goes on in the rows after it.
const chatShellRowBytes = 1024

// chatShellSplit is s as the panel's rows: its lines, each cut at chatShellRowBytes, at
// a character's start.
func chatShellSplit(s string) []string {
	s = strings.TrimSuffix(s, "\n")
	if s == "" {
		return nil
	}
	var rows []string
	for _, l := range strings.Split(s, "\n") {
		for len(l) > chatShellRowBytes {
			cut := chatShellRowBytes
			for cut > 0 && !utf8.RuneStart(l[cut]) {
				cut--
			}
			if cut == 0 {
				cut = chatShellRowBytes
			}
			rows = append(rows, l[:cut])
			l = l[cut:]
		}
		rows = append(rows, l)
	}
	return rows
}

// chatShellFoot is the panel's bottom line: what to say of the run, and what to do with it.
func chatShellFoot(c *ui.Context, t *theme.Tokens, m *Model, p *ChatPane, name string, j *ShellJob, back func()) {
	tx := locales.In(c.Locale())
	narrow := chatShellNarrow(t, p)
	ui.Row(c.Key("chat-shell-foot")).Height(t.Height.Field).AlignItems(ui.Center).Gap(t.Space(1)).
		Padding(0, t.Space(1.5), 0, t.Space(3.5)).Children(func() {
		if narrow {
			text(c, chatShellStatus(c, tx, j), t.Type.Small, t.Color.TextSecondary).FontFeatures(t.Type.Tabular...).
				Shrink(0).Margin(0, t.Space(1), 0, 0)
		}
		switch {
		case j.Forward == ShellForwardGone:
			text(c, tx.ChatShellForwardGone(), t.Type.Caption, t.Color.TextMuted).Shrink(1).MinWidth(0).Tooltip(tx.ChatShellForwardGoneTip())
		case j.Forward == ShellForwardFailed:
			text(c, tx.ChatShellForwardFailed(), t.Type.Caption, t.Color.TextMuted).Shrink(1).MinWidth(0)
		case j.Env == chatShellEnvServe:
			ui.Row(c).Gap(t.Space(1.5)).AlignItems(ui.Center).Shrink(1).MinWidth(0).Tooltip(tx.ChatShellEnvServeTip()).
				Label(tx.ChatShellEnvServe()).Children(func() {
				icon(c, icons.Info, t.Icon.Small, t.Color.TextMuted)
				if !narrow {
					text(c, tx.ChatShellEnvServe(), t.Type.Caption, t.Color.TextMuted).Shrink(1).MinWidth(0)
				}
			})
		}
		grow(c)
		if j.State != ShellRefused && j.State != ShellStartFailed && (j.Head != "" || j.Tail != "") {
			chatShellCopy(c, t, m, p, j, narrow)
		}
		if j.forwardable() {
			agent := AgentInfoOf(p.Agent).Name
			if j.Forward == ShellForwarding {
				widget.Spinner(c, t.Icon.Small, t.Color.TextMuted, time.Time{}, false)
			}
			word := tx.ChatShellForward(agent)
			if narrow {
				word = tx.ChatShellForwardShort()
			}
			if widget.Button(c, widget.Ghost, word, widget.Icon(icons.MessageSquareText), widget.Compact(),
				widget.Disabled(j.Forward == ShellForwarding)).Shrink(1).MinWidth(0).Tooltip(tx.ChatShellForwardTip(agent)).Clicked() {
				j.Forward = ShellForwarding
				m.do(Action{Kind: DoShellForward, Session: name, Item: j.Key})
				// The text comes into the box, the caret at its end: the keyboard waits there.
				back()
			}
		}
		if j.Ended() {
			var again ui.Element
			if narrow {
				again = widget.IconButton(c, icons.RotateCw, tx.ChatShellRerun()).Tooltip(tx.ChatShellRerun())
			} else {
				again = widget.Button(c, widget.Ghost, tx.ChatShellRerun(), widget.Icon(icons.RotateCw), widget.Compact())
			}
			if again.Shrink(0).Clicked() {
				chatShellRun(c, m, p, name, j.Command)
				back()
			}
			return
		}
		if widget.Button(c, widget.Secondary, tx.ChatShellStop(), widget.Icon(icons.Square), widget.Compact(),
			widget.Disabled(j.State == ShellStarting)).Shrink(0).Clicked() {
			m.do(Action{Kind: DoShellCancel, Session: name, Item: j.Key})
			back()
		}
	})
}

// chatShellEnvServe is shell.job's env for a run in serve's own environment, the login
// shell's not had.
const chatShellEnvServe = "serve"

// chatShellCopiedFor is how long the copy button says that it copied.
const chatShellCopiedFor = 2 * time.Second

// chatShellCopy is the copy button, with its menu: the output, or the command and it.
func chatShellCopy(c *ui.Context, t *theme.Tokens, m *Model, p *ChatPane, j *ShellJob, narrow bool) {
	tx := locales.In(c.Locale())
	glyph, word := icons.Copy, tx.ChatShellCopy()
	if left := chatShellCopiedFor - c.Now().Sub(p.shell.copiedAt); p.shell.copied == j.Key && left > 0 {
		glyph, word = icons.Check, tx.ChatShellCopied()
		c.After(left)
	}
	var b ui.Element
	if narrow {
		b = widget.IconButton(c, glyph, word)
	} else {
		b = widget.Button(c, widget.Ghost, word, widget.Icon(glyph), widget.Compact())
	}
	b.Shrink(0).Tooltip(tx.ChatShellCopyTip())
	if b.Clicked() {
		p.shell.copyMenu = !p.shell.copyMenu
	}
	items := []widget.MenuItem{{Icon: icons.Copy, Label: tx.ChatShellCopyOutput()}, {Icon: icons.SquareTerminal, Label: tx.ChatShellCopyAll()}}
	if i := widget.Menu(c, b, &p.shell.copyMenu, items); i >= 0 {
		p.shell.copied, p.shell.copiedAt = j.Key, c.Now()
		m.do(Action{Kind: DoCopyText, Name: p.shellCopyText(j, i == 1)})
	}
}

// chatShellStatus says where j stands, for the panel's top line.
func chatShellStatus(c *ui.Context, tx locales.Messages, j *ShellJob) string {
	took := chatShellSpan(c.Locale(), tx, j.Took)
	switch j.State {
	case ShellStarting:
		return tx.ChatShellStarting()
	case ShellRunning:
		since := c.Now().Sub(j.Started)
		c.After(time.Second - since%time.Second)
		return tx.ChatShellRunningFor(chatSpan(tx, since))
	case ShellDone:
		if j.Signal != "" {
			return tx.ChatShellSignal(textsafe.Line("SIG"+j.Signal, 16), took)
		}
		return tx.ChatShellExit(strconv.Itoa(j.Exit), took)
	case ShellTimeout:
		return tx.ChatShellTimeout(took)
	case ShellCanceled:
		return tx.ChatShellCanceled(took)
	case ShellStartFailed:
		return tx.ChatShellStartFailed()
	case ShellLost:
		return tx.ChatShellLost()
	}
	return tx.ChatShellRefused()
}

// chatShellSpan says how long a run took: to a tenth of a second under ten seconds, as a
// quick command's time matters there.
func chatShellSpan(locale string, tx locales.Messages, d time.Duration) string {
	if d < 10*time.Second {
		return tx.ChatSeconds(i18n.FormatNumber(locale, max(d.Seconds(), 0), i18n.NumberOptions{MaxFractionDigits: 1, MinFractionDigits: 1}))
	}
	return chatSpan(tx, d)
}

// chatShellRefusedWhy says why a run never ran.
func chatShellRefusedWhy(tx locales.Messages, r ShellRefusal) string {
	switch r {
	case ShellRefusedOffline:
		return tx.ChatShellRefusedOffline()
	case ShellRefusedBusy:
		return tx.ChatShellRefusedBusy()
	case ShellRefusedNoAgent:
		return tx.ChatShellRefusedNoAgent()
	case ShellRefusedNoDir:
		return tx.ChatShellRefusedNoDir()
	}
	return tx.ChatShellRefusedFailed()
}

// chatShellChipJob is the run the chip over the box offers while the panel is closed: the
// latest that runs, else the latest that ended since the panel last showed it ended. nil
// for none, and how many others run.
func chatShellChipJob(p *ChatPane) (*ShellJob, int) {
	if p.shell.open {
		return nil, 0
	}
	var chip *ShellJob
	running := 0
	for i := len(p.Shell.Jobs) - 1; i >= 0; i-- {
		j := &p.Shell.Jobs[i]
		if !j.Ended() {
			running++
			if chip == nil || chip.Ended() {
				chip = j
			}
			continue
		}
		if chip == nil && !p.shell.seen[j.Key] {
			chip = j
		}
	}
	if chip != nil && !chip.Ended() {
		running--
	}
	return chip, running
}

// chatShellChip builds the chip over the box that the panel leaves as it closes on a run
// still going (ADR-0134 §3), or one that ended since: a click shows the panel on it. One
// that ended goes once seen, or as its x takes it away. back puts the keyboard in the box.
func chatShellChip(c *ui.Context, t *theme.Tokens, p *ChatPane, back func()) {
	j, more := chatShellChipJob(p)
	if j == nil {
		return
	}
	tx := locales.In(c.Locale())
	cmd := textsafe.Line(j.Command, 80)
	ui.Row(c.Key("chat-shell-chip")).Shrink(0).Gap(t.Space(1)).AlignItems(ui.Center).Children(func() {
		b := ui.ButtonBase(c.Key("chat-shell-chip-open")).Height(t.Height.Compact).Shrink(1).MinWidth(0).
			Padding(0, t.Space(3), 0, t.Space(2.5)).Gap(t.Space(1.5)).AlignItems(ui.Center).Radius(t.Radius.Pill).
			Background(t.Color.Raised).Border(1, t.Color.Hairline).Tooltip(tx.ChatShellChipTip())
		if b.Hovered() {
			b.Background(t.Color.StateHover)
		}
		word := tx.ChatShellChipRunning()
		if j.Ended() {
			word = tx.ChatShellChipDone()
		}
		b.Label(word + " · " + cmd).Children(func() {
			if j.Ended() {
				icon(c, icons.SquareTerminal, t.Icon.Small, t.Color.TextMuted)
			} else {
				widget.Spinner(c, t.Icon.Small, t.Color.TextMuted, time.Time{}, false)
			}
			text(c, word, t.Type.Small, t.Color.TextSecondary).Shrink(0)
			text(c, "·", t.Type.Small, t.Color.TextMuted).Shrink(0)
			mono(c, t, cmd, t.Type.Small, t.Color.Text).Shrink(1).MinWidth(0)
			if j.Ended() {
				text(c, chatShellStatus(c, tx, j), t.Type.Caption, t.Color.TextMuted).FontFeatures(t.Type.Tabular...).Shrink(0)
			}
			if more > 0 {
				text(c, tx.ChatShellChipMore(more), t.Type.Caption, t.Color.TextMuted).FontFeatures(t.Type.Tabular...).Shrink(0)
			}
		})
		if b.Clicked() {
			chatShellOpen(p, j.Key)
			if j.Key == p.Shell.Jobs[len(p.Shell.Jobs)-1].Key {
				chatShellOpen(p, 0)
			}
			p.shell.end = true
			back()
		}
		if j.Ended() && widget.IconButton(c, icons.X, tx.ChatShellChipDismiss(), widget.Compact()).Shrink(0).Clicked() {
			if p.shell.seen == nil {
				p.shell.seen = map[int]bool{}
			}
			p.shell.seen[j.Key] = true
			back()
		}
	})
}

// chatShellRunes is s cut at caret runes, for the text before the box's caret.
func chatShellRunes(s string, caret int) string {
	if caret <= 0 {
		return ""
	}
	if caret >= utf8.RuneCountInString(s) {
		return s
	}
	return string([]rune(s)[:caret])
}
