package view

import (
	"strings"
	"time"

	"github.com/egoist/mygo/ui"

	"phroura/internal/ui/icons"
	"phroura/internal/ui/locales"
	"phroura/internal/ui/theme"
	"phroura/internal/ui/widget"
)

// chatSendRetry says that a send the server refused can be tried again as it is: what
// stood in the way is in the terminal, for the user to clear there.
func chatSendRetry(s ChatSend) bool {
	return s == ChatSendReady || s == ChatSendAway || s == ChatSendMode || s == ChatSendFailed
}

// chatCanSend says that the box's text can go now, as far as the view knows: the app
// checks again, and the server checks the pane (ADR-0023).
func chatCanSend(p *ChatPane, text string) bool {
	return !p.Sending && chatSendRetry(p.Send) && strings.TrimSpace(text) != ""
}

// chatComposer builds the box under the list where the user writes to the agent, with
// what the agent is doing under the text, and returns its height. Enter sends what the
// box holds, Shift+Enter breaks the line; the text goes the way typing in the terminal
// does (ADR-0023), and only when nothing stands in the way. Otherwise it stays, and the
// line under it says why.
//
// It takes the keyboard where the terminal would, as the user shows the Chat (§8 rule
// 6), and never as the agent does anything: keyboard says that this build may.
func chatComposer(c *ui.Context, t *theme.Tokens, m *Model, s stackPane, p *ChatPane, name string, own, keyboard bool) float32 {
	tx := locales.In(c.Locale())
	dock := ui.Row(c.Key("chat-dock")).Shrink(0).Justify(ui.Center).
		Padding(theme.Space(2), t.Chat.Inset, theme.Space(3), t.Chat.Inset)
	p.dockH = dock.Bounds().H
	dock.Children(func() {
		ui.Row(c).Grow(1).Shrink(1).MinWidth(0).MaxWidth(t.Chat.Width).Gap(theme.Space(1)).Children(func() {
			box := ui.Column(c).Grow(1).Shrink(1).MinWidth(0).Background(t.Color.Raised).Radius(t.Radius.Lg).
				Padding(theme.Space(2.5), theme.Space(2), theme.Space(1.5), theme.Space(3)).Gap(theme.Space(1.5))
			border := t.Color.Border
			if box.FocusWithin() {
				border = t.Color.FocusRing
			}
			box.Border(1, border)
			box.Children(func() {
				in := ui.TextAreaBase(c, &p.Draft).Lines(1, 8).Margin(0, theme.Space(1), 0, 0).
					FontSize(t.Type.Reading.Size).LineHeight(t.Chat.Markdown.LineHeight).FocusRing(false).
					Placeholder(tx.ChatComposerPlaceholder(AgentInfoOf(p.Agent).Name)).Label(tx.ChatComposer()).
					ReadOnly(p.Sending)
				in.OnTextKey(func(k ui.TextKey) bool { return chatComposerKey(m, p, name, k) })
				p.sentSeen = p.Sent
				if own {
					in.Bind(m.termHandle(s.id))
					if keyboard {
						in.AutoFocus()
					}
				}
				chatToolbar(c, t, m, p, name, func() {
					// The button clicked can go as it acts, as the interrupt does as the
					// agent stops: the keyboard would be nowhere (§8 rule 6).
					if own {
						m.termHandle(s.id).Focus(c)
					}
				})
			})
			// The copy buttons' column, for the box to end where the messages do.
			ui.Box(c).Width(t.Button.Height).Shrink(0)
		})
	})
	if p.dockH <= 0 {
		// Before its first frame: about one line and the bar under it.
		p.dockH = t.Height.TabBar + theme.Space(13)
	}
	return p.dockH
}

// chatComposerKey takes the keys that type nothing in the box. It can run between
// frames: what it reads of the text comes from k.
func chatComposerKey(m *Model, p *ChatPane, name string, k ui.TextKey) bool {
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
		if chatCanSend(p, text) {
			// The bound value takes the text now, for the app to empty it as the text
			// goes: the editor writes what it holds over a value set from here.
			k.SetText(text)
			p.lastSent = text
			m.do(Action{Kind: DoChatSend, Session: name, Name: text})
		}
		return true
	case k.Key == ui.KeyUp && k.Mods == 0 && k.Text() == "" && p.lastSent != "" && !p.Sending:
		k.SetText(p.lastSent)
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

// chatToolbar builds the line under the box's text: on the left what the agent is doing,
// or what stands in the way of sending; on the right the way back to the terminal, the
// interrupt while the agent runs, and send. back puts the keyboard in the box.
func chatToolbar(c *ui.Context, t *theme.Tokens, m *Model, p *ChatPane, name string, back func()) {
	tx := locales.In(c.Locale())
	st, _ := m.session(name)
	running := st.State == widget.SessionRunning
	ui.Row(c).Height(t.Height.Compact).AlignItems(ui.Center).Gap(theme.Space(1.5)).Children(func() {
		ui.Row(c).Grow(1).Shrink(1).MinWidth(0).Gap(theme.Space(2)).AlignItems(ui.Center).Children(func() {
			chatState(c, t, m, p, name, st)
		})
		if p.Send == ChatSendSetup && widget.Button(c, widget.Ghost, tx.ChatSetupOpen(), widget.Compact()).Shrink(0).Clicked() {
			agent := p.Agent
			m.later(func() {
				m.Page = PageSettings
				m.openAgentTab(agent)
			})
		}
		if widget.Button(c, widget.Ghost, tx.ChatBackToTerminal(), widget.Compact()).Shrink(0).Clicked() {
			m.setChat(name, false)
		}
		if running && p.Send == ChatSendReady {
			if widget.Button(c, widget.Secondary, tx.ChatInterrupt(), widget.Icon(icons.Square), widget.Compact()).Shrink(0).Clicked() {
				m.do(Action{Kind: DoChatInterrupt, Session: name})
				back()
			}
		}
		if widget.Button(c, widget.Primary, tx.ChatSend(), widget.Icon(icons.ArrowUp), widget.Compact(),
			widget.Disabled(!chatCanSend(p, p.Draft))).Shrink(0).Clicked() {
			text := p.Draft
			p.lastSent = text
			m.do(Action{Kind: DoChatSend, Session: name, Name: text})
			back()
		}
	})
}

// chatState builds what the agent is doing, as the left of the bar says it: text comes a
// block at a time, blocks can be a minute apart (ADR-0023), so it says how long since
// the last. What stands in the way of sending comes first, as it is what the user needs
// to know as they write.
func chatState(c *ui.Context, t *theme.Tokens, m *Model, p *ChatPane, name string, st widget.Session) {
	tx := locales.In(c.Locale())
	say := func(s string, col ui.Color) {
		text(c, s, t.Type.Small, col).FontFeatures(t.Type.Tabular...).Shrink(1).MinWidth(0)
	}
	switch {
	case st.State == widget.SessionWaiting || st.State == widget.SessionPending || p.Send == ChatSendWaiting:
		dot(c, 6, t.Color.AccentDot)
		word := tx.ChatWaiting()
		switch {
		case p.Prompt.Open && p.promptFocus:
			word = tx.ChatPromptIn()
		case p.Prompt.Open && p.list.Focused(c):
			word = tx.ChatPromptHint()
		case p.Prompt.Open:
			word = tx.ChatPromptClick()
		}
		say(word, t.Color.TextSecondary)
	case p.Send != ChatSendReady:
		say(chatSendWord(tx, p.Send), t.Color.TextSecondary)
	case st.State == widget.SessionRunning:
		widget.Spinner(c, t.Icon.Small, t.Color.TextMuted, time.Time{}, false)
		word := tx.ChatThinking()
		switch {
		case len(p.Queued) > 0:
			word = tx.ChatQueued(len(p.Queued), chatQueuedLine(p.Queued[0]))
		case !p.Activity.IsZero():
			since := c.Now().Sub(p.Activity)
			word = tx.ChatRunning(chatSpan(tx, since))
			c.After(time.Second - since%time.Second)
		}
		say(word, t.Color.TextSecondary)
	default:
		say(tx.ChatComposerHint(), t.Color.TextMuted)
	}
}

// chatQueuedLine is the start of a queued message, on one line.
func chatQueuedLine(s string) string {
	s = strings.Join(strings.Fields(s), " ")
	if r := []rune(s); len(r) > 60 {
		s = string(r[:60]) + "…"
	}
	return s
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
	case ChatSendAway:
		return tx.ChatSendAway()
	case ChatSendMode:
		return tx.ChatSendMode()
	case ChatSendFailed:
		return tx.ChatSendFailed()
	case ChatSendHeld:
		return tx.ChatSendHeld()
	}
	return tx.ChatWaiting()
}
