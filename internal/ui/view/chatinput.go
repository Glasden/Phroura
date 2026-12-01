package view

import (
	"slices"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/egoist/mygo/ui"

	"phroura/internal/proto"
	"phroura/internal/textsafe"
	"phroura/internal/ui/icons"
	"phroura/internal/ui/locales"
	"phroura/internal/ui/theme"
	"phroura/internal/ui/widget"
)

// chatSendRetry says the composer can try a new send after a refusal.
func chatSendRetry(s ChatSend) bool {
	switch s {
	case ChatSendReady, ChatSendAway, ChatSendMode, ChatSendComposer, ChatSendCommand, ChatSendFailed, ChatSendSwitchLost, ChatModelChanged,
		ChatQueueDelivered:
		return true
	}
	return false
}

// chatSteers says that the box's text can go as the agent runs, into its TUI's own
// queue (ADR-0098): its process takes Phroura's submit chord, and nothing else stands in
// the way.
func chatSteers(p *ChatPane) bool {
	return p.Send == ChatSendRunning && p.Steer == proto.SteerReady && p.chatSpec().ChatSteer
}

// chatCanSend says that the box's text can go now, as far as the view knows: the app
// checks again, and the server checks the pane (ADR-0023). Attachments can go with no
// text, once all of them are on the server (ADR-0025), but to an agent that sends
// nothing for attachments alone (ADR-0063).
func chatCanSend(p *ChatPane, text string) bool {
	hasText := strings.TrimSpace(text) != ""
	if !p.Sending && chatSteers(p) {
		// Only text goes as it runs (ADR-0098).
		return hasText && len(p.Attachments) == 0
	}
	if p.Sending || !chatSendRetry(p.Send) {
		return false
	}
	spec := p.chatSpec()
	if !spec.ChatAttachments {
		return hasText
	}
	if !hasText && len(p.Attachments) > 0 && spec.ChatAttachmentsNeedText {
		return false
	}
	return (hasText || len(p.Attachments) > 0) && ChatAttachReadyAll(p.Attachments)
}

const (
	// chatComposerLines are the lines the box shows at least, for room to write more
	// than a line in, and chatComposerLinesPrompt while the agent's prompt shows above
	// it, which needs the room more. It grows to chatComposerLinesMost as the text does.
	chatComposerLines       = 2
	chatComposerLinesPrompt = 1
	chatComposerLinesMost   = 8
	// chatDirMost and chatBranchMost are the most runes the line under the box shows of
	// the directory, whose middle gives way, and of the branch.
	chatDirMost    = 64
	chatBranchMost = 48
)

// chatDock builds the box under the list where the user writes to the agent, or the
// read-only footer, and returns its height. Enter sends what the box holds, Shift+Enter breaks the
// line; the text goes the way typing in the terminal does (ADR-0023), and only when
// nothing stands in the way. Otherwise it stays: when supported, the round button can
// interrupt a running agent. At an embedded prompt the box says how to go in, or the
// line above does with text in the box. The line also says what else stands in the way.
//
// It takes the keyboard where the terminal would, as the user shows the Chat (§8 rule
// 6), and never as the agent does anything: keyboard says that this build may.
func chatDock(c *ui.Context, t *theme.Tokens, m *Model, s stackPane, p *ChatPane, name string, own, keyboard bool) float32 {
	tx := locales.In(c.Locale())
	readOnly := p.ReadOnly()
	attachments := p.chatSpec().ChatAttachments
	dock := ui.Row(c.Key("chat-dock")).Shrink(0).Justify(ui.Center).
		Padding(t.Space(1), t.Chat.Inset, t.Space(2.5), t.Chat.Inset)
	p.dockH = dock.Bounds().H
	dock.Children(func() {
		ui.Row(c).Grow(1).Shrink(1).MinWidth(0).MaxWidth(chatWidth(c, t)).Children(func() {
			// Keyed, as the lines above and under the box come and go: the box keeps what
			// it holds and the keyboard in it.
			ui.Column(c).Grow(1).Shrink(1).MinWidth(0).Gap(t.Space(1.5)).Children(func() {
				if readOnly {
					para(c, tx.ChatReadOnly(), t.Type.Small, t.Color.TextMuted).Padding(0, t.Space(3.5))
					chatWhere(c, t, m, s, p, name)
					return
				}
				chatApprovalBar(c, t, m, p, name)
				chatStatus(c, t, m, p, name)
				chatQueueTray(c, t, m, p, name, func() {
					if own {
						m.termHandle(s.id).Focus(c)
					}
				})
				// A command still running, or one that ended, while its panel is closed
				// (ADR-0134 §3).
				chatShellChip(c, t, p, func() {
					if own {
						m.termHandle(s.id).Focus(c)
					}
				})
				// The box holds what the user writes over the bar (ADR-0104), whose rule
				// goes across it short of the border.
				box := ui.Column(c.Key("chat-box")).Background(t.Color.Raised).Radius(t.Radius.Xl)
				if p.shell.on {
					// Command mode: the box lies on the terminal's own surface (ADR-0134 §1).
					box.Background(t.Color.Stage)
				}
				border := t.Color.Border
				if box.FocusWithin() {
					border = t.Color.FocusRing
				}
				box.Border(1, border)
				box.Children(func() {
					ui.Column(c).Padding(t.Space(3), t.Space(2), t.Space(2), t.Space(3.5)).Gap(t.Space(1)).Children(func() {
						chatComposer(c, t, m, s, p, name, own, keyboard, attachments)
					})
					// Not before the conversation begins: a new Chat's box in the middle
					// stands alone (ADR-0104).
					if p.begun {
						st, _ := m.session(name)
						chatInfoBar(c, t, m, p, m.Settings.Bar(), st.State == widget.SessionWaiting, c.Now(), true, func(act Action) {
							act.Session = name // the session's own name; s.active is the shared tree's key
							m.later(func() {
								m.FocusStack(s.id)
								m.do(act)
							})
						})
					}
				})
				if p.shell.on {
					chatShellPopView(c, t, m, p, name, box)
				} else {
					chatPop(c, t, m, p, name, box)
				}
				chatWhere(c, t, m, s, p, name)
			})
		})
	})
	if p.dockH <= 0 {
		if readOnly {
			return t.Height.Compact + t.Space(6)
		}
		// Before its first frame: two lines, the bar under them, the info bar once the
		// conversation has begun, and the line under the box.
		p.dockH = t.Height.TabBar + t.Space(26)
		if p.begun {
			p.dockH += t.Height.Compact
		}
	}
	return p.dockH
}

// chatComposer is the box's own: the attachments, the text and the bar under it.
func chatComposer(c *ui.Context, t *theme.Tokens, m *Model, s stackPane, p *ChatPane, name string, own, keyboard, attachments bool) {
	tx := locales.In(c.Locale())
	if attachments {
		chatAttachments(c, t, m, p, name)
	}
	least := chatComposerLines
	if p.promptOpen() {
		least = chatComposerLinesPrompt
	}
	back := func() {
		if own {
			m.termHandle(s.id).Focus(c)
		}
	}
	if p.Draft != p.shell.built {
		p.SetPlainDraft(p.Draft)
	}
	chatShellTyped(p)
	p.Draft = p.ComposerDraft()
	p.shell.built = p.Draft
	// Text the user inserted from a menu (§9.16) goes in where the caret was as
	// the box was last built, as typing would, and the caret after it. A box the
	// keyboard isn't in with its caret at the start takes it after what it holds.
	// Before the box is built: it takes what Draft holds as it is built.
	caret := -1
	if len(p.Inserts) > 0 {
		at := p.caret
		if at == 0 && !p.caretIn {
			at = utf8.RuneCountInString(p.Draft)
		}
		var draft string
		draft, caret = takeInserts(p.Draft, at, p.Inserts)
		p.SetPlainDraft(draft)
		p.Inserts = nil
	}
	if p.shell.input == nil {
		p.shell.input = ui.NewTextBuffer(p.Draft)
		p.shell.resetTyping(p.Draft)
	}
	shell := p.shell.on
	modeChanged := p.shell.editorMode != shell
	p.shell.editorMode = shell
	if modeChanged {
		p.shell.resetTyping(p.Draft)
	}
	if shell {
		least = chatComposerLinesPrompt
	}
	var in ui.Element
	// Use separate editor histories. Undo in a command must never reach text
	// that the ordinary message editor held, even across several undo steps.
	row := ui.Row(c.Key("chat-line")).AlignItems(ui.Start).Gap(t.Space(2)).Margin(0, t.Space(1.5), 0, 0)
	keepFocus := modeChanged && row.FocusWithin()
	row.Children(func() {
		key := "chat-text"
		if shell {
			chatShellMark(c, t, p, back)
			key = "chat-shell-text"
		}
		in = ui.TextAreaBufferBase(c.Key(key), p.shell.input)
		in.Grow(1).Shrink(1).MinWidth(0).Lines(least, chatComposerLinesMost).
			FontSize(t.Type.Reading.Size).LineHeight(t.Chat.Markdown.LineHeight).FocusRing(false).
			Placeholder(chatPlaceholder(tx, m, p, name)).Label(tx.ChatComposer()).
			ReadOnly(p.Sending)
		if p.shell.on {
			in.Font(t.Font.Mono).FontFeatures(monoFeatures(t)...)
		}
	})
	if chatShellTyped(p) {
		c.Invalidate()
	}
	p.Draft = p.ComposerDraft()
	p.shell.built = p.Draft
	in.HandleInput(func(ev ui.InputEvent) bool { return chatShellInput(p, ev) }).
		OnTextKey(func(k ui.TextKey) bool { return chatComposerKey(m, p, name, k) }).
		ContextMenu(func(menu *ui.Menu) {
			p.shell.typing = false
			menu.EditItems()
		})
	switch {
	case p.shell.caretEnd:
		n := utf8.RuneCountInString(p.Draft)
		in.SetTextSelection(n, n)
		p.shell.caretEnd, p.caret = false, n
	case p.shell.pop.caretSet:
		// After what the completion put in (ADR-0134 §5).
		n := min(p.shell.pop.caret, utf8.RuneCountInString(p.Draft))
		in.SetTextSelection(n, n)
		p.shell.pop.caretSet, p.caret = false, n
	case p.fillEnd:
		// The box holds the suggestion from this build on: the caret goes after it, to
		// change or send it as it is.
		n := utf8.RuneCountInString(p.Draft)
		in.SetTextSelection(n, n)
		p.fillEnd, p.caret = false, n
	case p.pop.caretSet:
		// After what the popup put in (ADR-0131): the popup reads the word there next.
		n := min(p.pop.caret, utf8.RuneCountInString(p.Draft))
		in.SetTextSelection(n, n)
		p.pop.caretSet, p.caret = false, n
	case caret >= 0:
		in.SetTextSelection(caret, caret)
		p.caret = caret
	default:
		_, p.caret = in.TextAnchorCaret()
	}
	if keepFocus {
		in.Focus()
	}
	p.caretIn = in.Focused()
	if !p.caretIn {
		p.shell.typing = false
	}
	p.shell.plainWrite = false
	in.OnPaste(func(text string) bool {
		if chatShellPaste(p, text) {
			return true
		}
		// With no text, the app can take the clipboard files or image.
		if text == "" && attachments && !p.shell.on {
			m.do(Action{Kind: DoChatAttachPaste, Session: name})
			return true
		}
		return false
	})
	p.sentSeen = p.Sent
	if own {
		in.Bind(m.termHandle(s.id))
		if keyboard && !modeChanged {
			in.AutoFocus()
		}
		if p.promptBack {
			in.Focus()
		}
	}
	p.promptBack = false
	if p.shell.on {
		chatShellToolbar(c, t, m, p, name, back)
		return
	}
	// The button clicked can go as it acts, as the interrupt does as the agent stops: the
	// keyboard would be nowhere (§8 rule 6).
	chatToolbar(c, t, m, p, name, back)
}

// chatComposerKey takes the keys that type nothing in the box. It can run between
// frames: what it reads of the text comes from k.
func chatComposerKey(m *Model, p *ChatPane, name string, k ui.TextKey) bool {
	if p.Draft != p.shell.built || len(p.Inserts) > 0 {
		// A program wrote a draft since the editor was built. Keep it and
		// let the next frame draw it before taking another composer action.
		p.SetPlainDraft(p.ComposerDraft())
		return true
	}
	if chatShellTyped(p) {
		chatShellSet(p, k, "")
	}
	p.shell.typing = false
	if p.shell.plainWrite {
		return true
	}
	if p.shell.on {
		return chatShellKey(m, p, name, k)
	}
	if chatPopTakeKey(m, p, name, k) {
		return true
	}
	if k.Key == ui.KeyEscape && k.Mods == 0 && p.shell.open {
		// The box goes back to a message as a command runs: Escape closes the panel
		// there too (ADR-0134 §3).
		p.shell.open = false
		return true
	}
	switch {
	case k.Key == ui.KeyEnter && k.Mods == 0:
		// Enter sends, or does nothing: a line break the user didn't ask for would be
		// as surprising as a send that didn't go.
		if p.sentSeen != p.Sent {
			// A send went since the box was built, which still holds its text till the
			// next frame: that Enter would send it again.
			return true
		}
		text := k.Text()
		if strings.TrimSpace(text) == "" && len(p.Attachments) == 0 && chatGoIn(m, p, name) {
			// Nothing here to send, and the agent waits at its prompt: Enter goes into
			// it, as it does from the list, once the prompt is armed (chatPrompt). With
			// anything in the box Enter only ever sends (§9.20).
			p.promptEnter = true
			return true
		}
		if chatPickerCommand(p.chatSpec(), text) {
			// The agent's picker, or its confirmation, would take the terminal's keys with
			// nothing to say so: the Chat's opens instead (ADR-0024).
			chatShellSet(p, k, "")
			chatOpenPicker(m, p, name)
			return true
		}
		if chatCanSend(p, text) {
			// The bound value takes the text now, for the app to empty it as the text
			// goes: the editor writes what it holds over a value set from here.
			chatShellSet(p, k, text)
			p.lastSent = text
			m.do(Action{Kind: DoChatSend, Session: name, Name: text})
		}
		return true
	case k.Key == ui.KeyUp && k.Mods == 0 && k.Text() == "" && p.lastSent != "" && !p.Sending:
		// The last message back, as the program's text: never into command mode.
		chatShellSet(p, k, p.lastSent)
		return true
	case (k.Key == ui.KeyTab || k.Key == ui.KeyRight) && k.Mods == 0 && k.Text() == "" && chatSuggestion(m, p, name) != "":
		// Into the box, never sent from here: the user sends it as any text (ADR-0119).
		// Right, as in the agent's own box: in an empty box it moves nothing. The agent's
		// text: never into command mode, whatever it begins with (ADR-0134 §1).
		chatShellSet(p, k, chatSuggestion(m, p, name))
		p.fillEnd = true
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

// chatToolbar builds the line under the box's text, with the send button and the
// available controls for attachments, models and interrupting. back puts the keyboard
// in the box.
func chatToolbar(c *ui.Context, t *theme.Tokens, m *Model, p *ChatPane, name string, back func()) {
	tx := locales.In(c.Locale())
	st, _ := m.session(name)
	spec := p.chatSpec()
	// Text in the box goes as the agent runs when its process takes the chord; an empty
	// box interrupts (ADR-0098).
	steer := chatSteers(p) && strings.TrimSpace(p.Draft) != ""
	stop := spec.ChatInterrupt && st.State == widget.SessionRunning && p.Send == ChatSendRunning && !steer
	bar := ui.Row(c).Height(t.Height.Field).AlignItems(ui.Center).Gap(t.Space(1.5))
	// The button turns under the pointer as a turn begins or ends: a click meant for
	// send, a moment late or doubled, would interrupt the turn it began. Each takes the
	// pointer once it has been there as long as a prompt waits (§3.2 rule 8); Enter only
	// ever sends. What it was as the Chat came is no turn under the pointer.
	was := ui.Local(bar, "stop", func() bool { return stop })
	at := ui.Local(bar, "stopAt", func() time.Time { return time.Time{} })
	now := c.Now()
	if stop != *was {
		*was, *at = stop, now
	}
	since := now.Sub(*at)
	armed := at.IsZero() || since >= chatPromptArm
	if !armed {
		c.After(chatPromptArm - since)
	}
	// The buttons right of the gap are keyed: what shows before them comes and goes,
	// and by their place they would take one another's state, their colors fading
	// from the other's fill.
	bar.Children(func() {
		if spec.ChatAttachments && widget.IconButton(c, icons.Paperclip, tx.ChatAttach(),
			widget.Disabled(len(p.Attachments) >= ChatAttachMost)).Shrink(0).Clicked() {
			m.do(Action{Kind: DoChatAttach, Session: name})
			back()
		}
		if w := chatModeWord(tx, p); w != "" {
			// Quiet, as it is no warning: the mode decides what the agent may do (ADR-0100).
			chipText(c, t, t.Chip.Port, w).Shrink(0).Tooltip(tx.ChatModeTip())
		}
		if s := chatSuggestion(m, p, name); s != "" && strings.TrimSpace(p.Draft) == "" {
			chatSuggestionFill(c, t, p, s, back)
		}
		grow(c)
		if spec.ChatModel {
			chatPicker(c, t, m, p, name)
		}
		if stop {
			if widget.RoundIconButton(c.Key("chat-send"), widget.Primary, icons.Square, chatInterruptWord(tx, p)).Shrink(0).Clicked() && armed {
				m.do(Action{Kind: DoChatInterrupt, Session: name})
				back()
			}
			return
		}
		send := tx.ChatSend()
		if steer {
			send = tx.ChatSendSteer()
			if spec.ChatSteerDefaultKey {
				// agy's goes in at once, its running command going to the background.
				send = tx.ChatSendSteerNow()
			}
			if spec.ChatSteerTurn {
				// Codex's follow-up waits for the turn's end and can come back; its steer
				// can't (ADR-0098).
				send = tx.ChatSendSteerCodex()
				if widget.Button(c.Key("chat-send-after-turn"), widget.Ghost, tx.ChatSendAfterTurn(), widget.Disabled(!chatCanSend(p, p.Draft))).
					Shrink(0).Tooltip(tx.ChatSendAfterTurnTip()).Clicked() && armed {
					p.lastSent = p.Draft
					m.do(Action{Kind: DoChatSend, Session: name, Name: p.Draft, On: true})
					back()
				}
			}
		}
		if widget.RoundIconButton(c.Key("chat-send"), widget.Primary, icons.ArrowUp, send,
			widget.Disabled(!chatCanSend(p, p.Draft))).Shrink(0).Clicked() && armed {
			text := p.Draft
			if chatPickerCommand(spec, text) {
				p.SetPlainDraft("")
				chatOpenPicker(m, p, name)
				return
			}
			p.lastSent = text
			m.do(Action{Kind: DoChatSend, Session: name, Name: text})
			back()
		}
	})
}

// chatWaits says that the agent waits for the user. A switch the agent asks to confirm
// waits for the user too, with no hook to say so: the prompt the screen showed is all
// there is (ADR-0024).
func chatWaits(m *Model, p *ChatPane, name string) bool {
	st, _ := m.session(name)
	// agy's subagents waiting for approval leave the box in use: the bar above it says
	// so, not the line (ADR-0110 §7).
	waiting := st.State == widget.SessionWaiting && len(p.blocked) == 0
	return waiting || st.State == widget.SessionPending || p.Send == ChatSendWaiting ||
		p.Send == ChatSendSwitching && p.promptOpen()
}

// chatAnswer says that the agent waits at the prompt the Chat shows: the prompt takes the
// answer, not the box, where Enter only ever sends (§9.20). A panel shows only for a
// prompt on the screen (ADR-0124).
func chatAnswer(m *Model, p *ChatPane, name string) bool {
	return p.promptOpen() && (p.Prompt.Native() || m.Terminal != nil && chatWaits(m, p, name))
}

// chatGoIn says that the box says how to go into the agent's prompt: it waits there, and
// the user hasn't gone in.
func chatGoIn(m *Model, p *ChatPane, name string) bool {
	return chatAnswer(m, p, name) && !p.promptIn
}

// chatPlaceholder is what the empty box says: whom it writes to, or, at the agent's
// prompt, how to go in. With attachments to an agent that needs text with them, that
// they need it (ADR-0063).
func chatPlaceholder(tx locales.Messages, m *Model, p *ChatPane, name string) string {
	if p.shell.on {
		return chatShellPlaceholder(tx, p)
	}
	if chatGoIn(m, p, name) {
		return tx.ChatPromptGoIn()
	}
	if len(p.Attachments) > 0 && p.chatSpec().ChatAttachmentsNeedText {
		return tx.ChatAttachNeedText(AgentInfoOf(p.Agent).Name)
	}
	if s := chatSuggestion(m, p, name); s != "" {
		// The agent's suggestion, as dim as in its own box: Tab puts it in (ADR-0119).
		return s
	}
	if p.chatSpec().ChatModelRoles && p.Mode == chatModePlan {
		return tx.ChatComposerPlaceholderPlan(AgentInfoOf(p.Agent).Name)
	}
	return tx.ChatComposerPlaceholder(AgentInfoOf(p.Agent).Name)
}

// The TUI modes the box names (ADR-0100): agy's default, auto, goes unsaid.
const (
	chatModePlan        = "plan"
	chatModeAcceptEdits = "accept-edits"
)

// chatModeWord names the agent's TUI mode by the box, "" for none to name.
func chatModeWord(tx locales.Messages, p *ChatPane) string {
	if !p.chatSpec().ChatModelRoles {
		return ""
	}
	switch p.Mode {
	case chatModePlan:
		return tx.ChatModePlan()
	case chatModeAcceptEdits:
		return tx.ChatModeAcceptEdits()
	}
	return ""
}

// chatStatus builds the line above the box, only for what nothing else in the Chat says:
// what stands in the way of sending, and the agent waiting where the Chat shows no
// prompt or, with text in the box, how to go into the one it shows. A running turn shows
// in the list, its line turning (ADR-0026); the agent's prompt says that it waits and
// takes the answer, the empty box saying how to go in. With nothing to say there is no
// line.
func chatStatus(c *ui.Context, t *theme.Tokens, m *Model, p *ChatPane, name string) {
	tx := locales.In(c.Locale())
	waiting := chatWaits(m, p, name)
	answer := chatAnswer(m, p, name)
	// What the app says stands in the way comes first, but for the wait the prompt shows;
	// an attachment that failed to upload stands in it too, till the user takes it out
	// (ADR-0025).
	refused := p.Send != ChatSendReady && p.Send != ChatSendRunning &&
		!(answer && (p.Send == ChatSendWaiting || p.Send == ChatSendSwitching))
	failed := p.chatSpec().ChatAttachments && chatAttachFailed(p)
	// Anything in the box, a space too, hides its placeholder, which says how to go
	// into the prompt.
	hint := chatGoIn(m, p, name) && p.Draft != ""
	steer, steerSetup := chatSteerWhy(tx, p)
	if p.shell.on {
		// A command, which goes to no agent: nothing stands in its way but what its run
		// says (ADR-0134 §1).
		refused, failed, hint, steer, steerSetup = false, false, false, "", false
	}
	// What came of the panel's last answer, for the few seconds it shows, comes before
	// the wait: the wait is what it is about.
	said := p.PromptSaid != ChatSendReady
	// A command chosen in the popup that belongs in the terminal (ADR-0131 §2).
	noted := chatPopNoting(c, tx, p)
	if !said && noted == "" && !(waiting && !answer) && !refused && !failed && !hint && steer == "" {
		return
	}
	say := func(s string) {
		text(c, s, t.Type.Small, t.Color.TextSecondary).FontFeatures(t.Type.Tabular...).Shrink(1).MinWidth(0)
	}
	ui.Row(c.Key("chat-status")).Height(t.Height.Compact).AlignItems(ui.Center).Gap(t.Space(2)).
		Padding(0, t.Space(1), 0, t.Space(3.5)).Children(func() {
		switch {
		case said:
			say(chatSendWord(tx, p.PromptSaid))
		case noted != "":
			icon(c, icons.SquareTerminal, t.Icon.Small, t.Color.TextMuted)
			say(noted)
		case waiting && !answer:
			dot(c, 6, t.Color.AccentDot)
			say(tx.ChatWaiting())
		case refused:
			if p.Send == ChatSendSwitching {
				widget.Spinner(c, t.Icon.Small, t.Color.TextMuted, time.Time{}, false)
			}
			say(chatSendWord(tx, p.Send))
		case failed:
			icon(c, icons.CircleX, t.Icon.Small, t.Color.Danger)
			say(tx.ChatAttachBlocked())
		case steer != "":
			say(steer)
		default:
			say(tx.ChatPromptClick())
		}
		if (steerSetup && !refused || p.Send == ChatSendKeys) &&
			widget.Button(c, widget.Ghost, tx.ChatSteerSetupOpen(), widget.Compact()).Shrink(0).Clicked() {
			agent := p.Agent
			m.later(func() {
				m.Page = PageSettings
				m.openAgent(agent)
			})
		}
		if p.Send == ChatSendSetup && widget.Button(c, widget.Ghost, tx.ChatSetupOpen(), widget.Compact()).Shrink(0).Clicked() {
			agent := p.Agent
			m.later(func() {
				m.Page = PageSettings
				m.openAgent(agent)
			})
		}
		if p.Send == ChatSendUntrusted && widget.Button(c, widget.Ghost, tx.SetupRecheck(), widget.Compact(),
			widget.Disabled(m.Setup.Busy)).Shrink(0).Clicked() {
			m.do(Action{Kind: DoSetupRecheck})
		}
	})
}

// chatWhere builds the line under the box: where the agent works and the git branch
// there, as its record says last. Both come from the agent, so they show made safe,
// the directory's middle giving way to keep its end. Each is the way to the right
// island's view of it: the directory to the file browser there, the branch to the Git
// tab of the agent's directory, which is where the branch is, a worktree's maybe.
// They open for this stack's session, which takes the focus first.
func chatWhere(c *ui.Context, t *theme.Tokens, m *Model, s stackPane, p *ChatPane, name string) {
	coordinator := m.SessionRoles[name] == proto.RoleCoordinator
	if p.Dir == "" && p.Branch == "" && !coordinator {
		return
	}
	tx := locales.In(c.Locale())
	open := func(act Action) {
		m.later(func() {
			m.FocusStack(s.id)
			m.do(act)
		})
	}
	// The buttons' own padding stands where the line's was: their words keep to the
	// box's.
	ui.Row(c.Key("chat-where")).Height(t.Height.Compact).AlignItems(ui.Center).Gap(t.Space(1)).
		Padding(0, t.Space(1), 0, t.Space(2)).Children(func() {
		// A coordinator session says so first (ADR-0130 §8): words, not a button.
		if coordinator {
			ui.Row(c.Key("chat-role")).Height(t.Chip.Height).Shrink(0).Padding(0, t.Space(1.5)).Gap(t.Space(1.5)).
				AlignItems(ui.Center).Label(tx.SessionCoordinator()).Tooltip(tx.SessionCoordinator()).Children(func() {
				icon(c, icons.Network, t.Icon.Small, t.Color.TextMuted).Shrink(0)
				text(c, tx.NewSessionCoordinator(), t.Type.Small, t.Color.TextMuted).Shrink(0)
			})
		}
		if p.Dir != "" {
			dir := tilde(p.Home, p.Dir)
			full := tx.ChatDirOpen(textsafe.MiddlePath(dir, 96))
			if chatWhereButton(c, t, "chat-dir", icons.Folder, textsafe.MiddlePath(dir, chatDirMost), full, full, true) {
				open(Action{Kind: DoBrowseProject, Dir: p.Dir})
			}
		}
		if p.Branch != "" {
			branch := textsafe.Line(p.Branch, chatBranchMost)
			if chatWhereButton(c, t, "chat-branch", icons.GitBranch, branch, tx.BranchOpenGit(branch), tx.BranchOpenGitTip(), false) {
				open(Action{Kind: DoOpenChanges, Dir: p.Dir})
			}
		}
	})
}

// chatWhereButton is one of the line's two: quiet as the words they were until the
// pointer comes, as the tab bar's branch. The directory's gives way.
func chatWhereButton(c *ui.Context, t *theme.Tokens, key string, ic icons.Name, words, label, tip string, shrink bool) bool {
	b := ui.ButtonBase(c.Key(key)).Height(t.Chip.Height).Padding(0, t.Space(1.5)).Gap(t.Space(1.5)).
		AlignItems(ui.Center).Radius(t.Chip.Radius).Label(label).Tooltip(tip)
	if shrink {
		b.Shrink(1).MinWidth(0)
	} else {
		b.Shrink(0)
	}
	fg := t.Color.TextMuted
	if b.Hovered() {
		b.Background(t.Color.StateHover)
		fg = t.Color.TextSecondary
	}
	b.Children(func() {
		icon(c, ic, t.Icon.Small, fg).Shrink(0)
		text(c, words, t.Type.Small, fg).Shrink(1).MinWidth(0)
	})
	return b.Clicked()
}

// chatSendWord says what stands in the way of sending.
func chatSendWord(tx locales.Messages, s ChatSend) string {
	switch s {
	case ChatSendOffline:
		return tx.ChatSendOffline()
	case ChatSendUnknown:
		return tx.ChatSendUnknown()
	case ChatSendEnded:
		return tx.ChatSendEnded()
	case ChatSendChecking:
		return tx.ChatSendChecking()
	case ChatSendSetup:
		return tx.ChatSendSetup()
	case ChatSendUntrusted:
		return tx.ChatSendUntrusted()
	case ChatSendAway:
		return tx.ChatSendAway()
	case ChatSendMode:
		return tx.ChatSendMode()
	case ChatSendComposer:
		return tx.ChatSendComposer()
	case ChatSendCommand:
		return tx.ChatSendCommand()
	case ChatSendFailed:
		return tx.ChatSendFailed()
	case ChatSendUnconfirmed:
		return tx.ChatSendUnconfirmed()
	case ChatSendHeld:
		return tx.ChatSendHeld()
	case ChatSendImages:
		return tx.ChatSendImages()
	case ChatSendChanged:
		return tx.ChatSendChanged()
	case ChatSendSwitching:
		return tx.ChatSendSwitching()
	case ChatSendSwitchLost:
		return tx.ChatSendSwitchLost()
	case ChatModelConflict:
		return tx.ChatModelConflict()
	case ChatModelChanged:
		return tx.ChatModelChanged()
	case ChatSendPromptMissed:
		return tx.ChatSendPromptMissed()
	case ChatSendPromptUnsure:
		return tx.ChatSendPromptUnsure()
	case ChatSendKeys:
		return tx.ChatSendKeys()
	case ChatSendRestart:
		return tx.ChatSendRestart()
	case ChatSendLeft:
		return tx.ChatSendLeft()
	case ChatQueueDelivered:
		return tx.ChatQueueDelivered()
	case ChatQueueLeft:
		return tx.ChatQueueLeft()
	case ChatQueueUnknown:
		return tx.ChatQueueUnknown()
	}
	return tx.ChatWaiting()
}

// chatSteerWhy says why what the box holds can't go as the agent runs, "" when it can
// or the agent doesn't run (ADR-0098); setup, that the settings turn the chord on.
func chatSteerWhy(tx locales.Messages, p *ChatPane) (why string, setup bool) {
	if p.Send != ChatSendRunning || !p.chatSpec().ChatSteer {
		return "", false
	}
	if chatSteers(p) {
		if len(p.Attachments) > 0 {
			return tx.ChatSteerNoAttachments(), false
		}
		return "", false
	}
	if strings.TrimSpace(p.Draft) == "" {
		return "", false
	}
	switch p.Steer {
	case proto.SteerSetup:
		if p.chatSpec().ChatSteerDefaultKey {
			// Nothing to turn on: the user gave agy's alt+m to something else.
			return tx.ChatSteerKeysChanged(), false
		}
		return tx.ChatSteerSetup(), true
	case proto.SteerRestart:
		return tx.ChatSteerRestart(), false
	}
	return tx.ChatSteerLater(), false
}

// chatInterruptWord is the interrupt button's name: with messages queued it says what
// the agent's Esc does with them (ADR-0098).
func chatInterruptWord(tx locales.Messages, p *ChatPane) string {
	items := p.Queue.Items
	switch {
	case len(items) == 0:
		return tx.ChatInterrupt()
	case slices.ContainsFunc(items, func(i proto.ChatQueueItem) bool { return i.When == proto.ChatRunningTurn }):
		return tx.ChatInterruptFollowUps()
	}
	return tx.ChatInterruptQueued()
}

// chatQueueShown is how many queued messages the block over the box lists.
const chatQueueShown = 3

// chatQueueTray builds what the agent's TUI holds to send, over the box (protocol §6.13's
// queue, ADR-0098): a line of each message's text, made safe, and for Codex when it goes;
// in its head, the TUI's own send-now and withdraw, for all of them at once as the TUI
// has them. It is the TUI's queue, shown: Chat keeps none of its own. back puts the
// keyboard in the box.
func chatQueueTray(c *ui.Context, t *theme.Tokens, m *Model, p *ChatPane, name string, back func()) {
	items := p.Queue.Items
	if len(items) == 0 {
		return
	}
	tx := locales.In(c.Locale())
	spec := p.chatSpec()
	sendNow := spec.ChatSendNow && p.Queue.SendNow
	withdraw := spec.ChatWithdraw && slices.ContainsFunc(items, func(i proto.ChatQueueItem) bool { return i.Withdrawable })
	ui.Column(c.Key("chat-queue")).Border(1, t.Color.Hairline).Radius(t.Radius.Lg).Label(tx.ChatQueue()).
		Padding(t.Space(0.5), t.Space(1), t.Space(2), t.Space(3.5)).Children(func() {
		ui.Row(c).Height(t.Height.Compact).AlignItems(ui.Center).Gap(t.Space(1)).Children(func() {
			text(c, tx.ChatQueueTitle(len(items)), t.Type.Caption, t.Color.TextMuted).FontFeatures(t.Type.Tabular...).Shrink(0)
			grow(c)
			if sendNow {
				tip := tx.ChatQueueSendNowTip()
				if spec.ChatSteerTurn {
					tip = tx.ChatQueueSendNowSteerTip()
				} else if spec.ChatSteerDefaultKey {
					tip = tx.ChatQueueSendNowBackgroundTip()
				}
				if widget.Button(c, widget.Ghost, tx.ChatQueueSendNow(), widget.Compact(), widget.Disabled(p.Sending)).
					Shrink(0).Tooltip(tip).Clicked() {
					m.do(Action{Kind: DoChatSendNow, Session: name})
					back()
				}
			}
			if withdraw {
				tip := tx.ChatQueueWithdrawTip()
				if spec.ChatSteerTurn {
					tip = tx.ChatQueueWithdrawFollowUpsTip()
				}
				if widget.Button(c, widget.Ghost, tx.ChatQueueWithdraw(), widget.Compact(), widget.Icon(icons.Undo2),
					widget.Disabled(p.Sending)).Shrink(0).Tooltip(tip).Clicked() {
					m.do(Action{Kind: DoChatWithdraw, Session: name})
					back()
				}
			}
		})
		ui.Column(c).Gap(t.Space(1)).Padding(0, t.Space(2), 0, 0).Children(func() {
			for _, item := range items[:min(len(items), chatQueueShown)] {
				ui.Row(c).AlignItems(ui.Center).Gap(t.Space(3)).Children(func() {
					text(c, textsafe.Line(item.Text, 400), t.Type.Small, t.Color.TextSecondary).Shrink(1).MinWidth(0).Grow(1)
					if !spec.ChatSteerTurn {
						// Claude's all go in at the next step: nothing to tell apart.
						return
					}
					if item.When == proto.ChatRunningTurn {
						text(c, tx.ChatQueueTurn(), t.Type.Caption, t.Color.TextMuted).Shrink(0)
						return
					}
					text(c, tx.ChatQueueStep(), t.Type.Caption, t.Color.TextMuted).Shrink(0).Tooltip(tx.ChatQueueStepTip())
				})
			}
			if extra := len(items) - chatQueueShown; extra > 0 {
				text(c, tx.ChatQueueMore(extra), t.Type.Caption, t.Color.TextMuted).FontFeatures(t.Type.Tabular...)
			}
		})
	})
}
