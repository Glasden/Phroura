package view

import (
	"math"
	"strconv"
	"strings"
	"time"

	"github.com/egoist/mygo/ui"
	"github.com/egoist/mygo/ui/markdown"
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

// chatOn says that a session shows its Chat in place of its terminal.
func (m *Model) chatOn(name string) bool {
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
		if p.linkOpen {
			return true
		}
	}
	return false
}

// chatSwitch is the control on a stack's bar choosing between the terminal and the
// Chat of the member it shows.
func chatSwitch(c *ui.Context, t *theme.Tokens, m *Model, s stackPane, row ui.Element) {
	tx := locales.In(c.Locale())
	name := s.active
	now := ui.Local(row, "chat", func() int { return 0 })
	*now = 0
	if m.chatOn(name) {
		*now = 1
	}
	segs := []widget.IconSegment{
		{Icon: icons.SquareTerminal, Label: tx.ChatViewTerminal()},
		{Icon: icons.MessageSquareText, Label: tx.ChatViewChat()},
	}
	track := widget.IconSegmented(c, now, segs).Label(tx.ChatView()).Margin(0, 0, 0, theme.Space(1.5))
	if track.Changed() {
		on := *now == 1
		m.later(func() {
			m.FocusStack(s.id)
			m.setChat(name, on)
		})
	}
}

// chatView builds a session's Chat where its terminal would be. The terminal stays
// attached and is not built, as a hidden member's is not. The list takes the keyboard
// as the terminal would (§8 rule 6), to scroll with the keys; it has nothing to type in.
func chatView(c *ui.Context, t *theme.Tokens, m *Model, s stackPane, name string, own bool) {
	tx := locales.In(c.Locale())
	p := m.Chats[name]
	if name == m.Shown && m.ShowLinkToasts != nil {
		m.ShowLinkToasts(c)
	}
	root := ui.Column(c.Key("chat-" + name)).Grow(1).Shrink(1).MinHeight(0)
	quiet := *ui.Local(root, "quiet", func() bool { return name == m.focus.quiet })
	root.Children(func() {
		if p.Phase == ChatGone {
			m.standIn(s, own, empty(c, t, icons.MessageSquareText, tx.ChatGoneTitle(), tx.ChatGoneDesc(), tx.ChatBackToTerminal(), func() {
				m.setChat(name, false)
			}))
			return
		}
		p.list.Key = func(i int) any { return p.items[i].Key() }
		p.list.FollowEnd = true
		list := ui.List(c, &p.list, len(p.items), func(i int) { chatRow(c, t, m, p, name, i) }).
			Grow(1).Shrink(1).MinHeight(0).Padding(theme.Space(3), 0).Justify(ui.End).Focusable().FocusRing(false).Label(tx.ChatList())
		list.Children(func() {
			if len(p.items) == 0 {
				word := tx.ChatEmpty()
				if p.Phase == ChatLoading || p.More || p.Paging {
					word = tx.ChatLoading()
				}
				ui.Column(c).Fill().Center().Children(func() { text(c, word, t.Type.Small, t.Color.TextMuted) })
			}
		})
		chatKeys(list, p)
		if own {
			list.Bind(m.termHandle(s.id))
			if s.focus && (!quiet || root.FocusWithin()) {
				list.AutoFocus()
			}
		}
		// Nothing laid out says nothing of where it is; nothing to lay out asks anyway, as
		// a page can have held nothing to show.
		first, last := p.list.Visible()
		if p.More && !p.Paging && (len(p.items) == 0 || last >= 0 && first <= chatHistoryRoom) {
			m.do(Action{Kind: DoChatHistory, Session: name})
		}
		height := float32(0)
		if p.Prompt.Open && m.Terminal != nil {
			if p.promptIn && !p.promptAt.Equal(p.Prompt.Since) {
				// Another prompt in place of the one the user went into, with no frame
				// between them, as while the window is hidden: this one is gone into as
				// any, by the user, and not before it is armed (§3.2 rule 8).
				p.promptIn = false
				if p.promptFocus && own {
					list.Focus()
				}
			}
			height = chatPrompt(c, t, m, p, name)
		} else {
			if p.promptFocus && own {
				// The prompt went with the keyboard in it, answered or taken back:
				// the list has it, where typing goes nowhere (ADR-0023), never the
				// terminal it came from (§8 rule 6).
				list.Focus()
			}
			p.promptFocus, p.promptIn = false, false
		}
		p.promptEnter = false
		height += chatStatus(c, t, m, p, name)
		if len(p.items) > 0 && last >= 0 && !p.list.AtEnd() {
			chatToLatest(c, t, p, height)
		}
	})
	if p.linkOpen {
		chatLinkDialog(c, m, p, name)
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
		p.promptEnter = p.Prompt.Open
	}
}

// chatPromptArm is how long a prompt takes no click and no Enter as it comes: one
// coming under the pointer would take a double click as its answer (S10; DESIGN §3.2
// rule 8).
const chatPromptArm = 500 * time.Millisecond

// chatPrompt shows the rows of the screen the agent's prompt takes, between the list and
// the status line (ADR-0023). They are the terminal's own view, at its pane's size, moved
// up and clipped: the agent sees no resize, and colors and keys are the terminal's. A
// prompt taller than there is room for shows its end, where the choices are.
//
// It takes nothing until the user goes into it, by a click or by Enter in the list, once
// it is armed. Till then a guard lies over it: the pointer neither answers it nor scrolls
// tmux into copy-mode, which would move what shows from under the rows. It returns the
// height it takes.
func chatPrompt(c *ui.Context, t *theme.Tokens, m *Model, p *ChatPane, name string) float32 {
	tx := locales.In(c.Locale())
	pm := m.paneMetrics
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
	// The terminal's rows less those the status line and the rule above take: the
	// pane is that tall, give or take less than a row.
	most := max(rows-int(math.Ceil(float64((t.Height.TabBar+1)/cell))), 1)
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
		enter := p.promptEnter && armed
		if in {
			ui.Box(c).Absolute().Fill().PassThrough().BorderWidth(t.Focus.Width).BorderColor(t.Color.FocusRing)
		}
		if !p.promptIn {
			guard := ui.Box(c.Key("chat-prompt-guard")).Absolute().Fill().Label(tx.ChatPromptEnter())
			enter = enter || guard.Clicked() && armed
		}
		if enter {
			p.promptIn, p.promptAt = true, p.Prompt.Since
		}
		// Till the user goes in, the terminal takes no input: Tab passes it by, and
		// nothing that asks it to take the focus gives it, as the guard keeps the pointer
		// from it (§3.2 rule 8, AGENTS.md invariant 4). Set once the guard is built, as
		// a click on it goes in: mygo works out what takes input after the build.
		screen.IgnoreInput(!p.promptIn)
		if enter {
			term.Focus()
		}
	})
	return 1 + shown + 2*pad
}

// chatGap is the room above a row: messages stand apart, and tool calls and thinking
// run on, so that a long turn reads as a list of what happened between what was said.
func chatGap(prev, cur *ChatItem) float32 {
	if prev == nil {
		return 0
	}
	fold := func(i *ChatItem) bool {
		return i.Kind == proto.ChatKindToolUse || i.Kind == proto.ChatKindThinking || i.Kind == proto.ChatKindToolResult
	}
	switch {
	case cur.Kind == proto.ChatKindUser:
		return theme.Space(6)
	case fold(prev) && fold(cur):
		return theme.Space(.5)
	case prev.Kind == proto.ChatKindUser:
		return theme.Space(4)
	}
	return theme.Space(2.5)
}

// chatRow builds row i of the list, in the column of text in the middle of it.
func chatRow(c *ui.Context, t *theme.Tokens, m *Model, p *ChatPane, name string, i int) {
	it := &p.items[i]
	var prev *ChatItem
	if i > 0 {
		prev = &p.items[i-1]
	}
	row := ui.Row(c).Justify(ui.Center).Padding(chatGap(prev, it), t.Chat.Inset, 0, t.Chat.Inset)
	hover := row.Hovered()
	row.Children(func() {
		ui.Row(c).Grow(1).Shrink(1).MinWidth(0).MaxWidth(t.Chat.Width).Gap(theme.Space(1)).AlignItems(ui.Start).Children(func() {
			ui.Column(c).Grow(1).Shrink(1).MinWidth(0).Children(func() {
				switch it.Kind {
				case proto.ChatKindUser:
					chatUser(c, t, it)
				case proto.ChatKindText:
					chatReply(c, t, m, p, name, it)
				case proto.ChatKindThinking:
					chatThinking(c, t, p, it)
				case proto.ChatKindToolUse, proto.ChatKindToolResult:
					chatTool(c, t, m, p, it)
				case proto.ChatKindNotice:
					chatNotice(c, t, m, p, it)
				}
			})
			// A column of its own beside the text, for all rows to end at one edge:
			// the button lies over no text, and nothing moves as the pointer comes.
			ui.Box(c).Width(t.Button.Height).Shrink(0).Children(func() {
				if hover && chatRowCopies(p, it) {
					// Taller than a line of text: it takes no room from the row.
					ui.Box(c).Absolute().Top(0).Left(0).Children(func() {
						chatCopy(c, t, m, p, it.Key(), 0, it.Text)
					})
				}
			})
		})
	})
}

// chatRowCopies says that a row's text is what shows of it, for the button beside it:
// a tool's are in the blocks of its fold, each with one of its own.
func chatRowCopies(p *ChatPane, it *ChatItem) bool {
	switch it.Kind {
	case proto.ChatKindUser, proto.ChatKindText:
		return it.Text != ""
	case proto.ChatKindThinking:
		return it.Text != "" && p.open[it.Key()]
	}
	return false
}

// chatPlain builds text that reads as it was written: all of what the user and tools
// wrote, which the record holds as they gave it.
func chatPlain(c *ui.Context, t *theme.Tokens, s string, col ui.Color) ui.Element {
	return para(c, s, t.Type.Reading, col).LineHeight(t.Chat.Markdown.LineHeight).Selectable()
}

// chatUser builds a message of the user's: on the right, on Raised.
func chatUser(c *ui.Context, t *theme.Tokens, it *ChatItem) {
	tx := locales.In(c.Locale())
	ui.Row(c).Justify(ui.End).Children(func() {
		ui.Column(c).Shrink(1).MinWidth(0).MaxWidthPercent(t.Chat.UserWidth).Background(t.Color.Raised).
			Radius(t.Radius.Lg).Padding(theme.Space(2), theme.Space(3)).Gap(theme.Space(1)).Children(func() {
			if it.Text != "" {
				chatPlain(c, t, it.Text, t.Color.Text)
			}
			if it.Images > 0 {
				ui.Row(c).Gap(theme.Space(1)).AlignItems(ui.Center).Children(func() {
					icon(c, icons.Image, t.Icon.Small, t.Color.TextMuted)
					text(c, tx.ChatImages(it.Images), t.Type.Small, t.Color.TextMuted)
				})
			}
			chatCut(c, t, it.Truncated)
		})
	})
}

// chatReply builds what the agent said: Markdown, the one place outside of plain text
// (§3.2 rule 7).
func chatReply(c *ui.Context, t *theme.Tokens, m *Model, p *ChatPane, name string, it *ChatItem) {
	r := p.reply(it)
	if r.plain {
		chatPlain(c, t, it.Text, t.Color.Text)
	} else {
		reply := it.Text
		r.md.Theme = t.Chat.Markdown
		r.md.OnLink = func(url string) { m.chatLink(p, name, reply, url) }
		markdown.View(c, reply, &r.md)
	}
	chatCut(c, t, it.Truncated)
}

// chatReplyView is what the list keeps of a reply it has shown. Options of its own
// let a click on a link tell whose it was: chatLinkAsks reads that reply, and no other
// can answer for it.
type chatReplyView struct {
	md markdown.Options
	// plain: it shows as its text, being too long for Markdown or holding what
	// Markdown would make invisible.
	plain bool
}

// reply is what the list keeps of a reply, worked out as it first shows.
func (p *ChatPane) reply(it *ChatItem) *chatReplyView {
	key := it.Key()
	r := p.replies[key]
	if r == nil {
		r = &chatReplyView{plain: len(it.Text) > chatMarkdownMost || chatHidesInMarkdown(it.Text)}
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
		para(c, locales.In(c.Locale()).ChatTruncated(), t.Type.Small, t.Color.TextMuted).Margin(theme.Space(1), 0, 0, 0)
	}
}

// chatCopy builds a copy button: it goes through the app, as the clipboard can block
// (AGENTS.md invariant 8), and says for a moment that it did.
func chatCopy(c *ui.Context, t *theme.Tokens, m *Model, p *ChatPane, key ChatKey, part int, s string) {
	tx := locales.In(c.Locale())
	glyph := icons.Copy
	if left := chatCopiedFor - c.Now().Sub(p.copiedAt); p.copied == key && p.copiedPart == part && left > 0 {
		glyph = icons.Check
		c.After(left)
	}
	if widget.IconButton(c, glyph, tx.ChatCopy()).Clicked() {
		p.copied, p.copiedPart, p.copiedAt = key, part, c.Now()
		m.do(Action{Kind: DoChatCopy, Name: s})
	}
}

// chatFold builds a row that opens on a click (ADR-0023: tool calls and thinking are
// folded): a line saying what it is, and under it what it holds while open.
func chatFold(c *ui.Context, t *theme.Tokens, p *ChatPane, key ChatKey, label string, head, body func()) {
	open := p.open[key]
	ui.Column(c).Children(func() {
		h := ui.Row(c).Height(t.Height.Control).Margin(0, 0, 0, -theme.Space(1.5)).Padding(0, theme.Space(1.5)).Gap(theme.Space(1.5)).AlignItems(ui.Center).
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
			ui.Column(c).Padding(theme.Space(1), 0, theme.Space(2), theme.Space(6)).Gap(theme.Space(2)).Children(body)
		}
	})
}

// chatBlock builds a text a program wrote, as it is, on Raised, with a copy button on
// its caption.
func chatBlock(c *ui.Context, t *theme.Tokens, m *Model, p *ChatPane, key ChatKey, part int, caption, s string, col ui.Color, cut bool) {
	block := ui.Column(c).Gap(theme.Space(1))
	hover := block.Hovered()
	block.Children(func() {
		ui.Row(c).Height(t.Button.Height).AlignItems(ui.Center).Children(func() {
			text(c, caption, t.Type.Caption, t.Color.TextMuted)
			grow(c)
			if hover && s != "" {
				chatCopy(c, t, m, p, key, part, s)
			}
		})
		ui.Column(c).Background(t.Color.Raised).Radius(t.Radius.Md).Padding(theme.Space(2), theme.Space(2.5)).Children(func() {
			monoBlock(c, t, s, col).Selectable()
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
			chatBlock(c, t, m, p, it.Key(), 0, tx.ChatInput(), it.Text, t.Color.TextSecondary, it.Truncated)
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
// said by anyone, and what failed in Danger.
func chatNotice(c *ui.Context, t *theme.Tokens, m *Model, p *ChatPane, it *ChatItem) {
	tx := locales.In(c.Locale())
	line := func(n icons.Name, col ui.Color, s string) {
		ui.Row(c).Gap(theme.Space(1.5)).AlignItems(ui.Start).Children(func() {
			icon(c, n, t.Icon.Small, col).Margin(theme.Space(.5), 0, 0, 0)
			para(c, s, t.Type.Small, col).Shrink(1).MinWidth(0).Selectable()
		})
	}
	switch it.Notice {
	case proto.ChatNoticeInterrupted:
		line(icons.CircleX, t.Color.TextMuted, tx.ChatInterrupted())
	case proto.ChatNoticeAPIError:
		line(icons.TriangleAlert, t.Color.Danger, it.Text)
	case proto.ChatNoticeCompacted:
		ui.Row(c).Gap(theme.Space(2)).AlignItems(ui.Center).Children(func() {
			ui.Box(c).Height(1).Grow(1).Background(t.Color.Hairline)
			text(c, tx.ChatCompacted(), t.Type.Caption, t.Color.TextMuted)
			ui.Box(c).Height(1).Grow(1).Background(t.Color.Hairline)
		})
	case proto.ChatNoticeCommand:
		chatBlock(c, t, m, p, it.Key(), 0, tx.ChatOutput(), it.Text, t.Color.TextSecondary, it.Truncated)
	case proto.ChatNoticeTask:
		line(icons.Activity, t.Color.TextSecondary, it.Text)
	case proto.ChatNoticeTurnEnd:
		text(c, tx.ChatTook(chatSpan(tx, time.Duration(*it.DurationMs)*time.Millisecond)), t.Type.Caption, t.Color.TextMuted)
	case proto.ChatNoticeInfo:
		line(icons.Info, t.Color.TextMuted, it.Text)
	case proto.ChatNoticeSkipped:
		line(icons.TriangleAlert, t.Color.TextMuted, tx.ChatSkipped())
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

// chatStatus builds the line under the list, and returns its height: what the agent is
// up to, as text only comes a block at a time and blocks can be a minute apart
// (ADR-0023), and the way back to the terminal, where everything else is.
func chatStatus(c *ui.Context, t *theme.Tokens, m *Model, p *ChatPane, name string) float32 {
	tx := locales.In(c.Locale())
	st, _ := m.session(name)
	height := t.Height.TabBar
	ui.Row(c).Height(height).Shrink(0).AlignItems(ui.Center).Gap(theme.Space(2)).Padding(0, theme.Space(2), 0, t.Chat.Inset).
		BorderWidth(1, 0, 0, 0).BorderColor(t.Color.Hairline).Children(func() {
		switch st.State {
		case widget.SessionRunning:
			widget.Spinner(c, t.Icon.Small, t.Color.TextMuted, time.Time{}, false)
			word := tx.ChatThinking()
			if !p.Activity.IsZero() {
				since := c.Now().Sub(p.Activity)
				word = tx.ChatRunning(chatSpan(tx, since))
				c.After(time.Second - since%time.Second)
			}
			text(c, word, t.Type.Small, t.Color.TextSecondary).FontFeatures(t.Type.Tabular...).Shrink(1).MinWidth(0)
		case widget.SessionWaiting, widget.SessionPending:
			dot(c, 6, t.Color.AccentDot)
			word := tx.ChatWaiting()
			switch {
			case p.Prompt.Open && p.promptFocus:
				word = tx.ChatPromptIn()
			case p.Prompt.Open:
				word = tx.ChatPromptHint()
			}
			text(c, word, t.Type.Small, t.Color.TextSecondary).Shrink(1).MinWidth(0)
		default:
			text(c, tx.ChatReadOnly(), t.Type.Small, t.Color.TextMuted).Shrink(1).MinWidth(0)
		}
		grow(c)
		if widget.Button(c, widget.Secondary, tx.ChatBackToTerminal()).Shrink(0).Clicked() {
			m.setChat(name, false)
		}
	})
	return height
}

// chatToLatest is the button back to the end of the conversation, over the list while
// it shows something else: following stops as the user scrolls away (ui.ListState).
func chatToLatest(c *ui.Context, t *theme.Tokens, p *ChatPane, above float32) {
	tx := locales.In(c.Locale())
	ui.Row(c.Key("chat-latest")).Absolute().Left(0).Right(0).Bottom(above + theme.Space(3)).Justify(ui.Center).PassThrough().Children(func() {
		b := ui.Row(c).Height(t.Height.Control).Padding(0, theme.Space(3)).Gap(theme.Space(1.5)).AlignItems(ui.Center).
			Radius(t.Radius.Pill).Background(t.Color.Overlay).Focusable().Label(tx.ChatToLatest())
		t.Elevation.Pop.Apply(b)
		if b.Hovered() || b.Focused() {
			b.Background(t.Color.StateHover)
		}
		b.Children(func() {
			icon(c, icons.ChevronDown, t.Icon.Small, t.Color.TextSecondary)
			text(c, tx.ChatToLatest(), t.Type.Small, t.Color.TextSecondary)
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
