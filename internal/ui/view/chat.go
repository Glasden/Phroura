package view

import (
	"math"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/egoist/mygo/ui"
	"github.com/egoist/mygo/ui/markdown/parser"

	"phroura/internal/proto"
	"phroura/internal/textsafe"
	"phroura/internal/textsafe/urltext"
	"phroura/internal/ui/icons"
	"phroura/internal/ui/locales"
	"phroura/internal/ui/theme"
	"phroura/internal/ui/widget"
)

const (
	// chatHistoryRoom is how close to the first row loaded the list gets before the
	// rows before it are asked for.
	chatHistoryRoom = 30
	// chatMarkdownMost is the longest reply shown as Markdown: every frame builds
	// all of a document's blocks, and at 200 KB that took 39 ms a frame (S9). Past it
	// a reply shows as its text, which took 0.5 ms a frame there, after 98 ms for the
	// first, when it is laid out: a hitch once for a reply that long, not a slow list.
	chatMarkdownMost = 64 << 10
	// chatCopiedFor is how long a copy button says that it copied.
	chatCopiedFor = 1200 * time.Millisecond
)

// ChatOn says that a session shows its Chat in place of its terminal.
func (m *Model) ChatOn(name string) bool {
	p := m.Chats[name]
	return p != nil && p.On && !m.NoTmux
}

// chatEntry says that the bar offers a choice of Chat for a session: its agent told
// its record, or it shows Chat already, which the same control has to lead back
// from (ADR-0023: the terminal is always one step away).
func (m *Model) chatEntry(name string) bool {
	p := m.Chats[name]
	return name != "" && p != nil && (p.Available || p.On) && !m.NoTmux && !m.Ended[name] && !m.NoSlot[name]
}

// setChat shows a session's Chat or its terminal, as the user chose: only that moves
// them (AGENTS.md invariant 4).
func (m *Model) setChat(name string, on bool) {
	m.do(Action{Kind: DoChatShow, Session: name, On: on})
}

// chatLinkAsking says that a link of some Chat waits for the user's word.
func (m *Model) chatLinkAsking() bool {
	for _, p := range m.Chats {
		if p.linkOpen || p.Sub != nil && p.Sub.Pane.linkOpen {
			return true
		}
	}
	return false
}

// chatSwitch is the control on a stack's bar choosing between the terminal and the
// Chat of the member it shows.
func chatSwitch(c *ui.Context, t *theme.Tokens, m *Model, s stackPane, row ui.Element) {
	tx := locales.In(c.Locale())
	name, _ := m.win().own(m, s.active)
	now := ui.Local(row, "chat", func() int { return 0 })
	*now = 0
	if m.ChatOn(name) {
		*now = 1
	}
	segs := []widget.IconSegment{
		{Icon: icons.SquareTerminal, Label: tx.ChatViewTerminal()},
		{Icon: icons.MessageSquareText, Label: tx.ChatViewChat()},
	}
	track := widget.IconSegmented(c, now, segs).Label(tx.ChatView()).Margin(0, 0, 0, t.Space(1.5))
	if track.Changed() {
		on := *now == 1
		m.later(func() {
			m.FocusStack(s.id)
			m.setChat(name, on)
		})
	}
}

// chatView builds a session's Chat where its terminal would be. The terminal stays
// attached and is not built, as a hidden member's is not. The box under the list takes
// the keyboard as the terminal would (§8 rule 6): what the user types goes there.
func chatView(c *ui.Context, wt *theme.Tokens, m *Model, s stackPane, name string, own bool) {
	tx := locales.In(c.Locale())
	p := m.Chats[name]
	readOnly := p.ReadOnly()
	if name == m.Shown && m.ShowLinkToasts != nil {
		m.ShowLinkToasts(c)
	}
	// The Chat draws with tokens of its own font and zoom, the window's zoom taken
	// back out of them (ADR-0029): what it opens takes them too, but the dialog to
	// open a link, which is the window's, built after it.
	t := m.chatTokens(wt)
	root := ui.Themed(c.Key("chat-"+m.win().key(m, name)), &t.UI).Background(ui.Transparent).Grow(1).Shrink(1).MinHeight(0).
		HandleInput(m.zoomGesture(ZoomChat))
	if root.FocusWithin() {
		m.zoomFocus = ZoomChat
	}
	quiet := *ui.Local(root, "quiet", func() bool { return m.win().key(m, name) == m.win().focus.quiet })
	// box says that the box to write in has been there since the user showed the Chat,
	// as AutoFocus gives it the keyboard only in the frame it comes. It can come later
	// in a Chat already there, as a hook names a record that couldn't be read: that is
	// the agent's doing, and the box takes nothing then (AGENTS.md invariant 4), not even
	// from the Chat's own way back to the terminal, which goes with the keyboard in it.
	box := ui.Local(root, "box", func() bool { return p.Phase != ChatGone })
	if p.Phase == ChatGone {
		*box = false
	}
	keyboard := own && s.focus && !quiet && *box
	root.Children(func() {
		if p.Phase == ChatGone {
			m.standIn(s, own, empty(c, t, icons.MessageSquareText, tx.ChatGoneTitle(), tx.ChatGoneDesc(), tx.ChatBackToTerminal(), func() {
				m.setChat(name, false)
			}))
			return
		}
		p.SetCards(m.Settings.ChatChanges)
		p.SetCardLevels(m.Settings.AgentCards(), m.Settings.DelegationCards())
		p.laidOut()
		p.settle()
		loading := p.Phase == ChatLoading || p.More || p.Paging
		// A Chat with nothing in it yet, as a new session's, holds the agent's mark and the
		// box in the middle; the first send takes the box down to its place, the mark fading
		// as it goes, over Motion.Slow (§9.20). A send that didn't reach the agent leaves it
		// there. What the record held as it loaded puts the box where it goes at once.
		was := p.begun
		p.begun = p.begun || len(p.items) > 0 || p.Sent != p.sentFrom || p.promptOpen()
		if p.begun && !was && p.reset && p.Sent == p.sentFrom && !p.promptOpen() {
			p.lifted = false
		}
		p.reset = false
		middle := p.Phase == ChatLive && !loading && !p.begun
		lift := float32(0)
		if middle || p.lifted {
			p.lifted = true
			lift = root.AnimateTo(chatLift(p.liftKey), chatB2F(middle), ui.Animation{Duration: t.Motion.Slow.Duration, Ease: t.Motion.Slow.Ease})
		}
		p.list.Key = func(i int) any { return p.entryKey(i) }
		// Not while a fold the user opened or closed moves, its line under the pointer:
		// following, the list would push it up as the fold grows (S14).
		p.list.FollowEnd = !c.Now().Before(p.followAt)
		// From the top: the first message stands at the top of the Chat, not over the box.
		list := ui.List(c, &p.list, len(p.entries), func(i int) { chatRow(c, t, m, p, name, i) }).
			Grow(1).Shrink(1).MinHeight(0).Padding(t.Space(3), 0).Focusable().FocusRing(false).Label(tx.ChatList())
		if readOnly && own {
			list.Bind(m.termHandle(s.id))
			if keyboard {
				list.AutoFocus()
			}
		}
		list.Children(func() {
			if len(p.items) == 0 && loading {
				ui.Column(c).Fill().Center().Children(func() { text(c, tx.ChatLoading(), t.Type.Small, t.Color.TextMuted) })
			}
		})
		chatKeys(list, p)
		p.view = list.LayoutBounds().H
		// Nothing laid out says nothing of where it is; nothing to lay out asks anyway, as
		// a page can have held nothing to show.
		first, last := p.list.Visible()
		if p.More && !p.Paging && (len(p.items) == 0 || last >= 0 && first <= chatHistoryRoom) {
			m.do(Action{Kind: DoChatHistory, Session: name})
		}
		if lift > 0 {
			chatMark(c, t, p, lift)
		}
		height := float32(0)
		native := p.Prompt.Native()
		if p.promptOpen() && (native || m.Terminal != nil) {
			carry := false
			if p.promptIn && !p.promptAt.Equal(p.Prompt.Since) {
				switch {
				case native && p.promptNative:
					// Another prompt in the panel the user is in: the keyboard stays, and
					// the 500 ms keep what it was pressing from the new one (ADR-0124 §4).
					p.promptAt = p.Prompt.Since
				case native && p.promptFocus:
					// The panel in place of the terminal's rows the user was in: as above.
					p.promptAt, carry = p.Prompt.Since, true
				default:
					// Another prompt in place of the one the user went into, with no frame
					// between them, as while the window is hidden: this one is gone into as
					// any, by the user, and not before it is armed (§3.2 rule 8).
					p.promptIn = false
					if p.promptFocus && own {
						list.Focus()
					}
				}
			}
			if native {
				room := float32(0)
				if h := root.LayoutBounds().H; h > 0 {
					room = (h - p.dockH) * chatPanelRoom
				}
				height = chatPanel(c, t, m, p, name, list, room, carry)
			} else {
				height = chatPrompt(c, t, m, p, name)
			}
			if p.promptLeave {
				// Esc in the panel: back to the list, where typing goes nowhere; nothing
				// goes to the terminal (ADR-0124 §3).
				p.promptIn, p.promptLeave = false, false
				if own {
					list.Focus()
				}
			}
		} else {
			if p.promptFocus && own {
				// The prompt went with the keyboard in it, answered or taken back:
				// never to the terminal it came from (§8 rule 6). An empty box has
				// it, to go on writing in: an Enter still on its way finds nothing
				// to send there (ADR-0034). A box that holds a draft doesn't, as
				// that Enter would send it (ADR-0023): the list has it, where
				// typing goes nowhere.
				if p.ReadOnly() || strings.TrimSpace(p.Draft) != "" || len(p.Attachments) != 0 {
					list.Focus()
				} else {
					p.promptBack = true
				}
			}
			p.promptFocus, p.promptIn, p.promptLeave = false, false, false
		}
		p.promptNative = native && p.promptOpen()
		p.promptEnter = false
		if !readOnly {
			// The quick shell's panel over the box (ADR-0134 §3): what the box and the
			// prompt leave, the list keeping its share.
			room := float32(0)
			if h := root.LayoutBounds().H; h > 0 {
				room = (h - p.dockH - height) * t.Chat.ShellMost
			}
			height += chatShellPanel(c, t, m, p, name, room, func() {
				if own {
					m.termHandle(s.id).Focus(c)
				}
			})
		}
		height += chatDock(c, t, m, s, p, name, own, keyboard)
		if lift > 0 {
			// The room under the box, growing as the list does: in the middle the two share
			// what the mark and the box leave, and the room under the box goes as lift does
			// (lift/2 of it, as g/(1+g) = lift/2). Its padding is the list's, which flex
			// leaves out of what the two share, so the box stands right in the middle.
			ui.Box(c.Key("chat-lift")).Grow(lift/(2-lift)).Shrink(1).MinHeight(0).Padding(t.Space(3)*lift, 0)
		}
		if len(p.entries) > 0 && last >= 0 && !p.list.AtEnd() {
			chatToLatest(c, t, p, height, p.lastRuns() && m.chatRuns(name))
		}
		if p.chatSpec().ChatAttachments && !p.shell.on {
			// No attachments go with a command (ADR-0134 §1).
			chatAttachDropLayer(c, t, m, root, name)
		}
	})
	if p.linkOpen {
		chatLinkDialog(c, m, p, name)
	}
}

// chatLift tells apart the animations of a Chat's box going down from the middle, one
// for each time it started empty (ChatPane.liftKey).
type chatLift int

// chatMark builds the agent's mark over the box of a Chat with nothing in it yet: the
// agent's own shape, Claude Code's or Codex's, in silhouette, and its name to the
// right. As the first send takes the box down, lift goes to 0 and the mark fades and
// gives up its room with it.
func chatMark(c *ui.Context, t *theme.Tokens, p *ChatPane, lift float32) {
	clip := ui.Column(c.Key("chat-mark")).Shrink(0).AlignItems(ui.Center).Justify(ui.End).Opacity(lift)
	var inner ui.Element
	clip.Children(func() {
		info := AgentInfoOf(p.Agent)
		inner = ui.Row(c).Shrink(0).AlignItems(ui.Center).Gap(t.Chat.MarkNameGap).Padding(0, 0, t.Chat.MarkGap, 0).Children(func() {
			icons.Icon(c, info.Icon, t.Chat.Mark).TextColor(t.Chat.MarkColor)
			text(c, info.Name, t.Chat.MarkName, t.Chat.MarkNameColor)
		})
	})
	if lift < 1 {
		// The height it had in the last frame, as the folds do (S14).
		clip.ClipY().Height(lift * inner.LayoutBounds().H)
	}
}

// chatKeys scrolls by what the list shows: it has no choosing of rows, so nothing else
// takes these keys.
func chatKeys(list ui.Element, p *ChatPane) {
	first, last := p.list.Visible()
	switch {
	case list.Shortcut(0, ui.KeyPageDown):
		p.list.ScrollTo(max(last, 0), ui.Start)
	case list.Shortcut(0, ui.KeyPageUp):
		p.list.ScrollTo(max(first, 0), ui.End)
	case list.Shortcut(0, ui.KeyHome):
		p.list.ScrollTo(0, ui.Start)
	case list.Shortcut(0, ui.KeyEnd):
		p.list.ScrollToEnd()
	case list.Shortcut(0, ui.KeyEnter):
		// Nothing else in the list takes it, as a row's fold handles its own.
		p.promptEnter = p.promptOpen()
	}
}

// chatPromptArm is how long a prompt takes no click and no Enter as it comes: one
// coming under the pointer would take a double click as its answer (S10; DESIGN §3.2
// rule 8).
const chatPromptArm = 500 * time.Millisecond

// chatPrompt shows the rows of the screen the agent's prompt takes, between the list and
// the box (ADR-0023). They are the terminal's own view, at its pane's size, moved
// up and clipped: the agent sees no resize, and colors and keys are the terminal's. A
// prompt taller than there is room for shows its end, where the choices are.
//
// It takes nothing until the user goes into it, by a click or by Enter in the list or in
// the empty box, once it is armed. Till then a guard lies over it: the pointer neither answers it nor scrolls
// tmux into copy-mode, which would move what shows from under the rows. It returns the
// height it takes.
func chatPrompt(c *ui.Context, t *theme.Tokens, m *Model, p *ChatPane, name string) float32 {
	tx := locales.In(c.Locale())
	pm := m.win().paneMetrics
	cols, rows, ok := m.GridOf(name)
	if !ok || pm.Scale <= 0 || pm.CellH <= 0 {
		return 0
	}
	first, last := max(p.Prompt.First, 0), min(p.Prompt.Last, rows-1)
	if last < first {
		return 0
	}
	cell := float32(pm.CellH) / pm.Scale
	pad := float32(pm.PadY) / pm.Scale
	// The terminal's rows less those the box under it and the rule above take: the
	// pane is that tall, give or take less than a row. The box is as tall as it was
	// in the last frame, which is all there is to go by before it is built.
	below := p.dockH
	if below <= 0 {
		below = t.Height.TabBar
	}
	most := max(rows-int(math.Ceil(float64((below+1)/cell))), 1)
	first = max(first, last-most+1)
	shown := float32(last-first+1) * cell
	since := c.Now().Sub(p.Prompt.Since)
	armed := since >= chatPromptArm
	if !armed {
		c.After(chatPromptArm - since)
	}
	ui.Box(c).Height(1).Shrink(0).Background(t.Color.Hairline)
	band := ui.Box(c.Key("chat-prompt-" + name)).Height(shown + 2*pad).Shrink(0).Clip().
		Background(t.Terminal.Theme.Background).Label(tx.ChatPrompt())
	in := band.FocusWithin()
	if p.promptIn && p.promptFocus && !in {
		// The user went out of it, to the list or anywhere: it takes nothing again.
		p.promptIn = false
	}
	p.promptFocus = in
	band.Children(func() {
		var term ui.Element
		screen := ui.Box(c).Absolute().Left(0).Right(0).Top(pad).Height(shown).Clip()
		screen.Children(func() {
			// Sized from the cells as the terminal sizes itself (GridOf), so it lays
			// out the grid it has: a pane's size from layout would differ by a part
			// of a cell, and the agent would see that as a resize.
			slot := ui.Box(c.Key("chat-prompt-term")).Absolute().Left(0).
				Top(-float32(pm.PadY+first*pm.CellH) / pm.Scale).
				Width(float32(cols*pm.CellW+2*pm.PadX) / pm.Scale).
				Height(float32(rows*pm.CellH+2*pm.PadY) / pm.Scale)
			term = m.Terminal(c, slot, name)
		})
		held := p.Prompt.Hold
		enter := !held && p.promptEnter && armed
		if in {
			ui.Box(c).Absolute().Fill().PassThrough().BorderWidth(t.Focus.Width).BorderColor(t.Color.FocusRing)
		}
		if !p.promptIn || held {
			guard := ui.Box(c.Key("chat-prompt-guard")).Absolute().Fill().Label(tx.ChatPromptEnter()).Tooltip(tx.ChatPromptEnter())
			enter = enter || !held && guard.Clicked() && armed
		}
		if enter {
			p.EnterPrompt()
		}
		// Till the user goes in, the terminal takes no input: Tab passes it by, and
		// nothing that asks it to take the focus gives it, as the guard keeps the pointer
		// from it (§3.2 rule 8, AGENTS.md invariant 4). Set once the guard is built, as
		// a click on it goes in: mygo works out what takes input after the build. While
		// held, after Enter or Escape, the guard is back over it and the app drops the
		// keys; the focus stays, as ignoring input would take it.
		screen.IgnoreInput(!p.promptIn)
		if enter {
			term.Focus()
		}
	})
	return 1 + shown + 2*pad
}

// chatTokens are the tokens the Chat draws with (ADR-0029): the window's t in the
// Chat's font, sized by the Chat's zoom over the window's, which zooms it already.
func (m *Model) chatTokens(t *theme.Tokens) *theme.Tokens {
	return t.Derive(m.Settings.ChatFont, m.zoomScale(ZoomChat))
}

// chatWidth is the most the column of text takes, as wide on the screen at any zoom
// of the window's or the Chat's (ADR-0026, ADR-0029): zoomed in, a line holds fewer
// words.
func chatWidth(c *ui.Context, t *theme.Tokens) float32 {
	return t.Chat.Width / max(c.Zoom(), .25)
}

// starts says that row e is what started its turn: the user's message, or a task's.
func (p *ChatPane) starts(e *chatEntry) bool {
	return e.kind == chatEntryItem && e.turn >= 0 && p.turns[e.turn].start == e.item
}

// copies says that row e has the row for a copy button under it: a message of the
// user's, or a reply.
func (p *ChatPane) copies(e *chatEntry) bool {
	if e.kind != chatEntryItem {
		return false
	}
	k := p.items[e.item].Kind
	return k == proto.ChatKindUser || k == proto.ChatKindText
}

// chatGap is the room above a row: turns stand apart, and what one holds runs on
// under its message, which has its own room under it for its copy button. That room,
// mostly empty around the button, stands for most of the room between turns: the
// button keeps nearer to its message than to the next turn.
func chatGap(t *theme.Tokens, p *ChatPane, prev, cur *chatEntry) float32 {
	switch {
	case prev == nil:
		return 0
	case p.starts(cur) && p.copies(prev):
		return t.Space(2)
	case p.starts(cur):
		return t.Space(5)
	case p.starts(prev):
		return t.Space(1)
	case cur.kind == chatEntryItem && prev.kind == chatEntryWork:
		return t.Space(3)
	}
	return t.Space(2.5)
}

// chatRow builds row i of the list, in the column of text in the middle of it.
func chatRow(c *ui.Context, t *theme.Tokens, m *Model, p *ChatPane, name string, i int) {
	e := &p.entries[i]
	var prev *chatEntry
	if i > 0 {
		prev = &p.entries[i-1]
	}
	row := ui.Row(c).Justify(ui.Center).Padding(chatGap(t, p, prev, e), t.Chat.Inset, 0, t.Chat.Inset)
	hover := row.Hovered()
	// Every row is as wide: the room inside its margins, as of a frame before, where a
	// reply's tables lay out (ADR-0137).
	if b := row.LayoutBounds(); b.W > 0 {
		p.room, p.roomX = max(b.W-2*t.Chat.Inset, 0), b.X+t.Chat.Inset
	}
	row.Children(func() {
		ui.Column(c).Grow(1).Shrink(1).MinWidth(0).MaxWidth(chatWidth(c, t)).Children(func() {
			switch e.kind {
			case chatEntryWork:
				chatWork(c, t, m, p, name, e.turn)
				return
			case chatEntryStarted:
				chatStarted(c, t, m, p, name, e.turn)
				return
			case chatEntryChanges:
				chatTurnCards(c, t, m, p, name, e.turn)
				return
			case chatEntryRecap:
				chatRecapCard(c, t, p, p.Recap.Text, p.Recap.Next, p.RecapAt)
				return
			}
			it := &p.items[e.item]
			switch it.Kind {
			case proto.ChatKindUser:
				chatUser(c, t, m, p, name, it)
				chatActions(c, t, m, p, it, hover, ui.End)
			case proto.ChatKindText:
				chatReply(c, t, m, p, name, it, p.room)
				if e.card {
					ui.Column(c).Shrink(0).Padding(t.Space(3), 0, 0, 0).Children(func() { chatTurnCards(c, t, m, p, name, e.turn) })
				}
				chatActions(c, t, m, p, it, hover, ui.Start)
			case proto.ChatKindThinking:
				chatThinking(c, t, p, it)
			case proto.ChatKindToolUse, proto.ChatKindToolResult:
				chatTool(c, t, m, p, it)
			case proto.ChatKindNotice:
				chatNotice(c, t, m, p, name, it)
			}
		})
	})
}

// chatActions is the row under a message for its copy button, at the message's side:
// there whether or not it shows, which it does while the pointer is on the message,
// so that nothing moves as the pointer comes (ADR-0026).
func chatActions(c *ui.Context, t *theme.Tokens, m *Model, p *ChatPane, it *ChatItem, hover bool, side ui.Align) {
	ui.Row(c).Height(t.Height.Compact).Shrink(0).Justify(side).AlignItems(ui.Center).Margin(t.Space(.5), 0, 0, 0).Children(func() {
		if hover && it.Text != "" {
			// The copy button at the message's side, the one between its preview and
			// its source (ADR-0107 §3) next to it.
			why := mdWhy(locales.In(c.Locale()), p.reply(it).blocked(it.Text))
			if side == ui.End {
				mdFlip(c, &p.reply(it).mdText, why, widget.Compact())
			}
			chatCopy(c, t, m, p, it.Key(), 0, it.Text, widget.Compact())
			if side != ui.End {
				mdFlip(c, &p.reply(it).mdText, why, widget.Compact())
			}
		}
	})
}

// chatPlain builds text that reads as it was written: all of what the user and tools
// wrote, which the record holds as they gave it.
func chatPlain(c *ui.Context, t *theme.Tokens, s string, col ui.Color) ui.Element {
	return para(c, s, t.Type.Reading, col).LineHeight(t.Chat.Markdown.LineHeight).Selectable()
}

// chatUser builds a message of the user's: on the right, on Raised, its images in a
// line of tiles under its text (ADR-0041).
func chatUser(c *ui.Context, t *theme.Tokens, m *Model, p *ChatPane, name string, it *ChatItem) {
	pad := t.Space(3)
	row := ui.Row(c).Justify(ui.End)
	room := float32(0)
	if it.Images > 0 {
		// The tiles fill a line of the widest the bubble can be, as wide as such a row
		// was in a frame before: a frame more follows as that changes, to fit them
		// again. Every row is as wide, and one just built has no width yet.
		if w := row.LayoutBounds().W; w > 0 && w != p.userRow {
			p.userRow = w
			c.Invalidate()
		}
		// Till one was, the column as wide as it gets.
		w := p.userRow
		if w <= 0 {
			w = chatWidth(c, t)
		}
		room = w*t.Chat.UserWidth/100 - 2*pad
	}
	row.Children(func() {
		ui.Column(c).Shrink(1).MinWidth(0).MaxWidthPercent(t.Chat.UserWidth).Background(t.Color.Raised).
			Radius(t.Radius.Lg).Padding(t.Space(2), pad).Gap(t.Space(2)).Children(func() {
			if it.Text != "" {
				// Markdown, as the agent's reply is (ADR-0107 §1), in the bubble's own
				// theme: its code blocks lie on Stage, not on the bubble's Raised.
				r, s := p.reply(it), it.Text
				if r.blocked(s) != mdOK {
					chatPlain(c, t, s, t.Color.Text)
				} else {
					mdView(c, t, &r.mdText, s, r.Source, t.Chat.UserMarkdown, t.Color.Text, func(url string) { m.chatLink(p, name, s, url) })
				}
			}
			if it.Images > 0 {
				chatUserShots(c, t, m, p, name, it, room)
			}
			chatCut(c, t, it.Truncated)
		})
	})
}

// chatReply builds what the agent said: Markdown (§3.2 rule 7, ADR-0107), or its
// source as the user chose; as its text when it is too long for Markdown or holds
// what Markdown would make invisible.
//
// Its tables lay out to room DIPs, the Chat's width inside its margins, past the
// column of its text (ADR-0137); 0 keeps them in the column.
func chatReply(c *ui.Context, t *theme.Tokens, m *Model, p *ChatPane, name string, it *ChatItem, room float32) {
	r, reply := p.reply(it), it.Text
	if r.blocked(reply) != mdOK {
		chatPlain(c, t, reply, t.Color.Text)
	} else {
		link := func(url string) { m.chatLink(p, name, reply, url) }
		o := r.opts()
		o.Block = nil
		if !r.Source && r.hasTables(reply) {
			key := it.Key()
			o.Block = func(c *ui.Context, d *parser.Document, i int) bool {
				b := d.Block(i)
				if b.Kind != parser.Table {
					return false
				}
				tv := r.table(b.Start)
				tv.read(d, i)
				chatTable(c, t, m, p, key, 1+b.Start, tv, link, room)
				return true
			}
		}
		mdView(c, t, &r.mdText, reply, r.Source, t.Chat.Markdown, t.Color.Text, link)
	}
	chatCut(c, t, it.Truncated)
}

// chatReplyView is what the list keeps of a reply, or of a message of the user's, it
// has shown. Options of its own let a click on a link tell whose it was: chatLinkAsks
// reads that text, and no other can answer for it.
type chatReplyView struct {
	mdText
	// tables: what it keeps of its tables, by where their source starts (ADR-0137);
	// tablesMay says whether the text it last looked at, tablesFor, may hold one.
	tables                  map[int]*chatTableView
	tablesFor               string
	tablesLooked, tablesMay bool
}

// reply is what the list keeps of a reply or a message of the user's.
func (p *ChatPane) reply(it *ChatItem) *chatReplyView {
	key := it.Key()
	r := p.replies[key]
	if r == nil {
		r = &chatReplyView{}
		if p.replies == nil {
			p.replies = map[ChatKey]*chatReplyView{}
		}
		p.replies[key] = r
	}
	return r
}

// chatHidesInMarkdown says that reading s as Markdown gives what textsafe.Reading took
// out of it: only character references can, as &#x202E; is text until then. It asks
// the parser that the view uses rather than a list of references, and what it finds
// shows as written, reference and all.
func chatHidesInMarkdown(s string) bool {
	if !strings.Contains(s, "&") {
		return false
	}
	hides := func(x string) bool { return textsafe.Reading(x) != x }
	d := parser.Parse(s)
	for b := range d.Len() {
		if hides(d.Block(b).Info()) {
			return true
		}
		for _, in := range d.Inlines(b) {
			if hides(in.Text) || hides(in.Dest) || hides(in.Title) {
				return true
			}
		}
	}
	return false
}

// chatCut says that text ends here because it was cut.
func chatCut(c *ui.Context, t *theme.Tokens, cut bool) {
	if cut {
		para(c, locales.In(c.Locale()).ChatTruncated(), t.Type.Small, t.Color.TextMuted).Margin(t.Space(1), 0, 0, 0)
	}
}

// chatCopy builds a copy button: it goes through the app, as the clipboard can block
// (AGENTS.md invariant 8), and says for a moment that it did.
func chatCopy(c *ui.Context, t *theme.Tokens, m *Model, p *ChatPane, key ChatKey, part int, s string, o ...widget.Opt) {
	tx := locales.In(c.Locale())
	glyph := icons.Copy
	if left := chatCopiedFor - c.Now().Sub(p.copiedAt); p.copied == key && p.copiedPart == part && left > 0 {
		glyph = icons.Check
		c.After(left)
	}
	if widget.IconButton(c, glyph, tx.ChatCopy(), o...).Clicked() {
		p.copied, p.copiedPart, p.copiedAt = key, part, c.Now()
		m.do(Action{Kind: DoChatCopy, Name: s})
	}
}

// chatFold builds a row that opens on a click (ADR-0023: tool calls and thinking are
// folded): a line saying what it is, and under it what it holds while open.
func chatFold(c *ui.Context, t *theme.Tokens, p *ChatPane, key ChatKey, label string, head, body func()) {
	open := p.open[key]
	ui.Column(c).Children(func() {
		h := ui.Row(c).Height(t.Height.Control).Margin(0, 0, 0, -t.Space(1.5)).Padding(0, t.Space(1.5)).Gap(t.Space(1.5)).AlignItems(ui.Center).
			Radius(t.Radius.Sm).Focusable().Label(label)
		if h.Hovered() || h.Focused() {
			h.Background(t.Color.StateHover)
		}
		mark := icons.ChevronRight
		if open {
			mark = icons.ChevronDown
		}
		h.Children(func() {
			icon(c, mark, t.Icon.Small, t.Color.TextMuted)
			head()
		})
		if h.Clicked() || h.Shortcut(0, ui.KeyEnter) {
			if p.open == nil {
				p.open = map[ChatKey]bool{}
			}
			if open {
				delete(p.open, key)
			} else {
				p.open[key] = true
			}
		}
		if open {
			ui.Column(c).Padding(t.Space(1), 0, t.Space(2), t.Space(6)).Gap(t.Space(2)).Children(body)
		}
	})
}

// chatBlock builds a text a program wrote, as it is, on Raised, with a copy button on
// its caption.
func chatBlock(c *ui.Context, t *theme.Tokens, m *Model, p *ChatPane, key ChatKey, part int, caption, s string, col ui.Color, cut bool) {
	block := ui.Column(c).Gap(t.Space(1))
	hover := block.Hovered()
	block.Children(func() {
		ui.Row(c).Height(t.Button.Height).AlignItems(ui.Center).Children(func() {
			text(c, caption, t.Type.Caption, t.Color.TextMuted)
			grow(c)
			if hover && s != "" {
				chatCopy(c, t, m, p, key, part, s)
			}
		})
		ui.Column(c).Background(t.Color.Raised).Radius(t.Radius.Md).Padding(t.Space(2), t.Space(2.5)).Children(func() {
			monoBlock(c, t, s, col).Selectable()
			chatCut(c, t, cut)
		})
	})
}

// chatToolInput builds what a tool call was given: a plan (ExitPlanMode) and what a
// subagent is asked (Agent, Task) as Markdown (ADR-0107 §1), the rest as it is.
func chatToolInput(c *ui.Context, t *theme.Tokens, m *Model, p *ChatPane, it *ChatItem) {
	tx := locales.In(c.Locale())
	name := m.chatName(p)
	switch it.Tool {
	case "ExitPlanMode":
		chatMdBlock(c, t, m, p, name, it.Key(), 0, tx.ChatPlan(), it.Text, it.Truncated)
		return
	case "Agent", "Task":
		if prompt, rest, ok := chatAgentPrompt(it.Text); ok {
			chatMdBlock(c, t, m, p, name, it.Key(), 0, tx.ChatAgentPrompt(), prompt, it.Truncated && rest == "")
			if rest != "" {
				chatBlock(c, t, m, p, it.Key(), 2, tx.ChatInput(), rest, t.Color.TextSecondary, it.Truncated)
			}
			return
		}
	}
	chatBlock(c, t, m, p, it.Key(), 0, tx.ChatInput(), it.Text, t.Color.TextSecondary, it.Truncated)
}

// chatName is the session whose Chat p is, "" for none of this server's: a link in
// what it shows opens from there.
func (m *Model) chatName(p *ChatPane) string {
	for name, q := range m.Chats {
		if q == p || q.Sub != nil && q.Sub.Pane == p {
			return name
		}
	}
	return ""
}

// chatAgentFields are the fields of an Agent or Task call's input other than its
// prompt, as the server writes them, one "key: value" a line (protocol §6.13).
var chatAgentFields = []string{"description", "subagent_type", "model", "run_in_background", "isolation", "name",
	"team_name", "mode", "cwd", "resume"}

// chatAgentPrompt takes what a subagent is asked out of an Agent or Task call's
// input as the server writes it, one "key: value" a line in the call's order
// (protocol §6.13): its prompt, which runs over lines up to the fields that end the
// input, and the rest of its fields; ok is false with no prompt. A line of the
// prompt's that reads as a field does not end it unless all after it do too.
func chatAgentPrompt(s string) (prompt, rest string, ok bool) {
	lines := strings.Split(s, "\n")
	field := func(line string) bool {
		k, _, found := strings.Cut(line, ": ")
		return found && slices.Contains(chatAgentFields, k)
	}
	at := slices.IndexFunc(lines, func(line string) bool { return strings.HasPrefix(line, "prompt: ") })
	if at < 0 {
		return "", s, false
	}
	end := len(lines)
	for end > at+1 && field(lines[end-1]) {
		end--
	}
	in := append([]string{strings.TrimPrefix(lines[at], "prompt: ")}, lines[at+1:end]...)
	out := append(slices.Clone(lines[:at]), lines[end:]...)
	prompt = strings.TrimSpace(strings.Join(in, "\n"))
	return prompt, strings.Join(out, "\n"), prompt != ""
}

// chatMdKey is what keeps the view of a part of an item's that shows as Markdown.
func chatMdKey(key ChatKey, part int) string {
	return strconv.FormatInt(key.Offset, 10) + ":" + strconv.Itoa(key.Index) + ":" + strconv.Itoa(part)
}

// mdText is what the list keeps of a text of its that shows as Markdown, by key.
func (p *ChatPane) mdText(key string) *mdText {
	d := p.mdTexts[key]
	if d == nil {
		if p.mdTexts == nil {
			p.mdTexts = map[string]*mdText{}
		}
		d = &mdText{}
		p.mdTexts[key] = d
	}
	return d
}

// chatMdBlock builds a text an agent wrote for the tool it called, as chatBlock
// does, but as Markdown (ADR-0107): on Raised, with the buttons choosing between
// its preview and its source and copying it on its caption.
func chatMdBlock(c *ui.Context, t *theme.Tokens, m *Model, p *ChatPane, name string, key ChatKey, part int, caption, s string, cut bool) {
	tx := locales.In(c.Locale())
	d := p.mdText(chatMdKey(key, part))
	why := mdWhy(tx, d.blocked(s))
	block := ui.Column(c).Gap(t.Space(1))
	hover := block.Hovered()
	block.Children(func() {
		ui.Row(c).Height(t.Button.Height).AlignItems(ui.Center).Children(func() {
			text(c, caption, t.Type.Caption, t.Color.TextMuted)
			grow(c)
			if hover && s != "" {
				mdFlip(c, d, why)
				chatCopy(c, t, m, p, key, part, s)
			}
		})
		ui.Column(c).Background(t.Color.Raised).Radius(t.Radius.Md).Padding(t.Space(2), t.Space(2.5)).Children(func() {
			mdView(c, t, d, s, d.Source || why != "", t.Chat.BlockMarkdown, t.Color.TextSecondary, func(url string) { m.chatLink(p, name, s, url) })
			chatCut(c, t, cut)
		})
	})
}

// chatThinking builds what the agent reasoned, folded: plain text, as what it says
// isn't its reply and may be a rewrite of what it thought (ADR-0023).
func chatThinking(c *ui.Context, t *theme.Tokens, p *ChatPane, it *ChatItem) {
	tx := locales.In(c.Locale())
	title := tx.ChatThinking()
	if it.DurationMs != nil {
		title = tx.ChatThoughtFor(chatSpan(tx, time.Duration(*it.DurationMs)*time.Millisecond))
	}
	chatFold(c, t, p, it.Key(), title, func() {
		text(c, title, t.Type.Small, t.Color.TextMuted)
	}, func() {
		para(c, it.Text, t.Type.Small, t.Color.TextSecondary).Selectable()
		chatCut(c, t, it.Truncated)
	})
}

// chatTool builds a tool call with its result, folded to what it did. A result whose
// call is not loaded yet stands alone until the call comes (protocol §6.13).
func chatTool(c *ui.Context, t *theme.Tokens, m *Model, p *ChatPane, it *ChatItem) {
	tx := locales.In(c.Locale())
	res := it.Result
	if it.Kind == proto.ChatKindToolResult {
		res = &it.ChatRow
	}
	failed := res != nil && res.Error
	name := it.Tool
	if it.Kind == proto.ChatKindToolResult {
		name = tx.ChatOutput()
	}
	chatFold(c, t, p, it.Key(), name+" "+it.Summary, func() {
		col := t.Color.TextSecondary
		if failed {
			col = t.Color.Danger
		}
		text(c, name, t.Type.Label, col).Shrink(0).MaxWidthPercent(40)
		mono(c, t, it.Summary, t.Type.Small, t.Color.TextMuted).Shrink(1).MinWidth(0)
		if failed {
			grow(c)
			icon(c, icons.CircleX, t.Icon.Small, t.Color.Danger)
		}
	}, func() {
		if it.Kind == proto.ChatKindToolUse {
			chatToolInput(c, t, m, p, it)
		}
		if res != nil {
			col := t.Color.TextSecondary
			if failed {
				col = t.Color.Danger
			}
			chatBlock(c, t, m, p, it.Key(), 1, tx.ChatOutput(), res.Text, col, res.Truncated)
		}
	})
}

// chatNotice builds what happened around the conversation: quiet, as none of it was
// said by anyone, and what failed in Danger. A background task's notice that says
// what came back shows that instead (ADR-0045).
func chatNotice(c *ui.Context, t *theme.Tokens, m *Model, p *ChatPane, name string, it *ChatItem) {
	tx := locales.In(c.Locale())
	line := func(n icons.Name, col ui.Color, s string) {
		ui.Row(c).Gap(t.Space(1.5)).AlignItems(ui.Start).Children(func() {
			icon(c, n, t.Icon.Small, col).Margin(t.Space(.5), 0, 0, 0)
			para(c, s, t.Type.Small, col).Shrink(1).MinWidth(0).Selectable()
		})
	}
	switch it.Notice {
	case proto.ChatNoticeInterrupted:
		line(icons.CircleX, t.Color.TextMuted, tx.ChatInterrupted())
	case proto.ChatNoticeAPIError:
		line(icons.TriangleAlert, t.Color.Danger, it.Text)
	case proto.ChatNoticeCompacted:
		ui.Row(c).Gap(t.Space(2)).AlignItems(ui.Center).Children(func() {
			ui.Box(c).Height(1).Grow(1).Background(t.Color.Hairline)
			text(c, tx.ChatCompacted(), t.Type.Caption, t.Color.TextMuted)
			ui.Box(c).Height(1).Grow(1).Background(t.Color.Hairline)
		})
	case proto.ChatNoticeCommand:
		chatBlock(c, t, m, p, it.Key(), 0, tx.ChatOutput(), it.Text, t.Color.TextSecondary, it.Truncated)
	case proto.ChatNoticeTask:
		if !chatTaskNotice(c, t, m, p, name, it) {
			line(icons.Activity, t.Color.TextSecondary, it.Text)
		}
	case proto.ChatNoticeInfo:
		line(icons.Info, t.Color.TextMuted, it.Text)
	case proto.ChatNoticeWake:
		line(icons.Activity, t.Color.TextSecondary, tx.ChatWake())
	case proto.ChatNoticeRecap:
		chatRecapCard(c, t, p, it.Text, "", chatAt(it))
	case proto.ChatNoticeSkipped:
		line(icons.TriangleAlert, t.Color.TextMuted, tx.ChatSkipped())
	case proto.ChatNoticeToPlanner, proto.ChatNoticeToExecutor:
		chatHandoff(c, t, m, p, name, -1, it)
	}
}

// chatHandsOver says that an item is a handoff between agy Orchestrator's two models
// (ADR-0112).
func chatHandsOver(it *ChatItem) bool {
	return it.Kind == proto.ChatKindNotice && (it.Notice == proto.ChatNoticeToPlanner || it.Notice == proto.ChatNoticeToExecutor)
}

// chatHandoff builds a handoff between agy Orchestrator's two models (ADR-0112): a
// hairline with who takes over in its middle, as a compaction's. With the report or
// the plan, those words are a fold's line, which opens to it under the rule as
// Markdown, as ExitPlanMode's plan. ti is the turn whose work holds it, -1 for none.
func chatHandoff(c *ui.Context, t *theme.Tokens, m *Model, p *ChatPane, name string, ti int, it *ChatItem) {
	tx := locales.In(c.Locale())
	label, caption := tx.ChatToPlanner(), tx.ChatReport()
	if it.Notice == proto.ChatNoticeToExecutor {
		label, caption = tx.ChatToExecutor(), tx.ChatPlan()
	}
	rule := func() { ui.Box(c).Height(1).Grow(1).Background(t.Color.Hairline) }
	if it.Text == "" {
		// Laid out as a fold's line, for its words to stand where a fold's do.
		ui.Row(c).Height(t.Chat.Line).Margin(0, 0, 0, -t.Space(1.5)).Padding(0, t.Space(1.5)).Gap(t.Space(1.5)).AlignItems(ui.Center).Children(func() {
			rule()
			text(c, label, t.Type.Caption, t.Color.TextMuted).Shrink(0)
			rule()
		})
		return
	}
	key := it.Key()
	if chatDisclose(c, t, chatDisclosure{
		label: label,
		open:  p.open[key],
		head: func(progress float32, near bool) {
			rule()
			ui.Row(c).Shrink(0).Gap(t.Space(1)).AlignItems(ui.Center).Children(func() {
				text(c, label, t.Type.Caption, t.Color.TextMuted)
				chatChevron(c, t, progress, true)
			})
			rule()
		},
		body: func() { chatMdBlock(c, t, m, p, name, key, 0, caption, it.Text, it.Truncated) },
	}) {
		if p.open == nil {
			p.open = map[ChatKey]bool{}
		}
		if p.open[key] {
			delete(p.open, key)
		} else {
			p.open[key] = true
		}
		if ti >= 0 {
			p.chatToggle(c, t, ti)
		}
	}
}

// chatSpan says a length of time, as far as it matters.
func chatSpan(tx locales.Messages, d time.Duration) string {
	s := int(d.Round(time.Second) / time.Second)
	switch {
	case s < 60:
		return tx.ChatSeconds(strconv.Itoa(max(s, 0)))
	case s < 3600:
		return tx.ChatMinutes(strconv.Itoa(s/60), strconv.Itoa(s%60))
	}
	return tx.ChatHours(strconv.Itoa(s/3600), strconv.Itoa(s/60%60))
}

// chatToLatest is the button back to the end of the conversation, over the list while
// it shows something else: following stops as the user scrolls away (ui.ListState).
// A round button with an arrow and no words; while the agent works at what lies below,
// a spinner goes round its edge, standing in for the turn's own, out of sight.
func chatToLatest(c *ui.Context, t *theme.Tokens, p *ChatPane, above float32, working bool) {
	tx := locales.In(c.Locale())
	side := t.Height.Field
	ui.Row(c.Key("chat-latest")).Absolute().Left(0).Right(0).Bottom(above + t.Space(3)).Justify(ui.Center).PassThrough().Children(func() {
		b := ui.Row(c).Size(side, side).Shrink(0).Justify(ui.Center).AlignItems(ui.Center).
			Radius(t.Radius.Pill).Background(t.Color.Overlay).Focusable().Label(tx.ChatToLatest()).Tooltip(tx.ChatToLatest())
		t.Elevation.Pop.Apply(b)
		// StateHover is a tint, which in place of Overlay would let the text under the
		// button show through it: it lies over Overlay instead.
		hover := ui.Transparent
		if b.Hovered() || b.Focused() {
			hover = t.Color.StateHover
		}
		b.Children(func() {
			ui.Box(c).Absolute().Fill().Radius(t.Radius.Pill).Background(hover).PassThrough()
			icon(c, icons.ArrowDown, t.Icon.Medium, t.Color.TextSecondary)
			if working {
				widget.Spinner(c, side, t.Color.TextSecondary, time.Time{}, false).Absolute().Left(0).Top(0).PassThrough()
			}
		})
		if b.Clicked() || b.Shortcut(0, ui.KeyEnter) {
			p.list.ScrollToEnd()
		}
	})
}

// chatLink takes a click on a link in a reply: the text of a Markdown link can be
// anything at all, so one that doesn't show where it goes asks first (ADR-0023).
func (m *Model) chatLink(p *ChatPane, name, reply, url string) {
	if host, asks := chatLinkAsks(reply, url); asks {
		p.linkURL, p.linkHost, p.linkOpen = url, host, true
		return
	}
	m.do(Action{Kind: DoChatLink, Session: name, Path: url})
}

// chatLinkDialog asks about the link the pane holds, in the app's opening of links
// where the answer is yes: it is parsed again there, and only what it makes of it opens.
func chatLinkDialog(c *ui.Context, m *Model, p *ChatPane, name string) {
	tx := locales.In(c.Locale())
	if widget.ConfirmDialog(c, &p.linkOpen, widget.Confirm{
		Title:  tx.ChatLinkTitle(),
		Body:   tx.ChatLinkBody(p.linkHost),
		Action: tx.ChatLinkOpen(),
	}) {
		m.do(Action{Kind: DoChatLink, Session: name, Path: p.linkURL})
	}
}

// chatLinkAsks says whether a click on url in the reply given has to ask first, and the
// host to tell then. What isn't a web address has no host to mislead about: the app
// decides what it is (a path of the server's, or nothing). A web address opens at once
// only if every link to it in that reply shows that host as its text, as one written
// as its address does. A link written otherwise, or not found, asks.
func chatLinkAsks(reply, url string) (host string, asks bool) {
	u, err := urltext.Parse(url)
	if err != nil {
		return "", false
	}
	host = textsafe.Line(u.Host, 256)
	found := false
	d := parser.Parse(reply)
	for b := range d.Len() {
		inl := d.Inlines(b)
		for j := range inl {
			if inl[j].Kind != parser.Link || inl[j].Dest != url {
				continue
			}
			found = true
			if label, ok := chatLinkText(inl, j); !ok || chatLinkHost(label) != u.Host {
				return host, true
			}
		}
	}
	return host, !found
}

// chatLinkText is the text of the link at inl[j] as it reads on screen, and whether it
// can be compared to a host as it is: plain text in printable ASCII. A break or another
// style inside shows something other than the text joined up, and a host that
// urltext.Parse brings to the same ASCII from other letters only reads like it.
func chatLinkText(inl []parser.Inline, j int) (string, bool) {
	var b strings.Builder
	for k := j + 1; k < inl[j].Next && k < len(inl); k++ {
		if inl[k].Kind != parser.Text {
			return "", false
		}
		b.WriteString(inl[k].Text)
	}
	s := b.String()
	for i := range len(s) {
		if s[i] <= ' ' || s[i] >= 0x7f {
			return "", false
		}
	}
	return s, s != ""
}

// chatLinkHost is the host that a link's text reads as, "" for text that reads as
// something other than an address.
func chatLinkHost(s string) string {
	if !strings.Contains(s, "://") {
		s = "https://" + s
	}
	u, err := urltext.Parse(s)
	if err != nil {
		return ""
	}
	return u.Host
}
