package view

import (
	"regexp"
	"slices"
	"strconv"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"

	"github.com/egoist/mygo/ui"

	"phroura/internal/proto"
	"phroura/internal/ui/icons"
	"phroura/internal/ui/locales"
	"phroura/internal/ui/theme"
	"phroura/internal/ui/theme/colorx"
	"phroura/internal/ui/widget"
)

// A prompt the server read with a form (protocol §6.14) shows as a panel of the Chat's
// own (ADR-0124), where the terminal's rows show for any other (chatPrompt): what is to
// be approved, the question and its options, the user's other answer and the button,
// all from what the server read, in the Chat's font, tokens and zoom. What it answers
// goes through the app (DoChatPromptAct), which has the server press the keys only on
// the screen the panel showed: nothing it does goes into the terminal.
const (
	// chatPanelFoldRows is how many rows of a prompt's upper part show before the rest
	// fold away (DESIGN-mobile §6.2), and chatPanelPlanLines how many lines of a plan.
	chatPanelFoldRows  = 8
	chatPanelPlanLines = 10
	// chatPanelLabelMost is the longest label, in characters, the button names: a
	// longer one it calls by its place (DESIGN-mobile §6.1).
	chatPanelLabelMost = 28
	// chatPanelRoom is the most of what the box leaves of the Chat's height the panel
	// takes: the list keeps the rest. What doesn't fit in it scrolls, the status, the
	// field and the button staying.
	chatPanelRoom = .72
	// chatTermWash is how much of a color a background read off the pane shows of it:
	// a faint wash, as the agent drew it for its own ground.
	chatTermWash = .16
)

// chatPanelState is what a panel keeps from frame to frame of the prompt it shows,
// box: the option chosen, as an index in the form's, -1 for none; what the user
// opened; and the other answer as the last frame had it.
type chatPanelState struct {
	box      int
	sel      int
	all, raw bool
	words    string
}

// chatPanel builds the panel of the prompt p shows, between the list and the box. As
// the terminal's rows, it takes nothing till the user goes in: by a click on it, or by
// Enter in the list or the empty box (§9.20), and none of these in the 500 ms after it
// comes (§3.2 rule 8). Till then Tab passes it by. In, the keyboard is on its options,
// where a digit answers with the option it names, ↑ and ↓ choose, Enter answers with
// the option chosen and Esc goes back to the list; it stays as another prompt takes the
// panel, which is armed anew. carry puts the keyboard on the options: the user was in
// the terminal's rows this panel took the place of. room is the most it takes, 0 for no
// bound. It returns the height it takes.
func chatPanel(c *ui.Context, t *theme.Tokens, m *Model, p *ChatPane, name string, list ui.Element, room float32, carry bool) float32 {
	tx := locales.In(c.Locale())
	pr := &p.Prompt
	s := pr.Screen
	f := s.Form
	since := c.Now().Sub(pr.Since)
	armed := since >= chatPromptArm
	if !armed {
		c.After(chatPromptArm - since)
	}
	idle := pr.Doing == ChatPromptIdle
	// Held: a read found no prompt since this one showed, and the next may be another
	// drawn just alike, which only the next read can tell (protocol §6.14).
	can := armed && idle && !pr.Hold
	shown := chatPanelShown(p.Agent, f)
	dialog := pr.Waiting == proto.AgentWaitingDialog
	press := func(kind ChatPromptActKind, keys []string, option int, text string) {
		m.do(Action{Kind: DoChatPromptAct, Session: name, Prompt: &ChatPromptAct{
			Kind: kind, Token: s.Token, Keys: slices.Clone(keys), Option: option, Text: text}})
	}
	answer := func(i int) {
		kind := ChatPromptKeysAnswer
		if f.Multi {
			kind = ChatPromptKeysTick
		}
		press(kind, f.Options[i].Keys, i, "")
	}
	outer := ui.Row(c.Key("chat-panel")).Shrink(0).Justify(ui.Center).Padding(t.Space(1), t.Chat.Inset, 0, t.Chat.Inset)
	outer.Children(func() {
		ui.Row(c).Grow(1).Shrink(1).MinWidth(0).MaxWidth(chatWidth(c, t)).Children(func() {
			panel := ui.Column(c.Key("chat-panel-" + name)).Grow(1).Shrink(1).MinWidth(0).Gap(t.Space(2)).
				Background(t.Color.Raised).Radius(t.Radius.Xl).Label(tx.ChatPrompt())
			if room > 0 {
				panel.MaxHeight(room)
			}
			in := panel.FocusWithin()
			border := t.Color.Border
			if in {
				border = t.Color.FocusRing
			}
			panel.Border(1, border)
			focus := carry
			if !carry && !p.promptRefocus && p.promptIn && p.promptFocus && !in {
				// The user went out of it, to the list or anywhere: it takes nothing again.
				p.promptIn = false
			}
			if p.promptRefocus {
				// The button that had the keyboard gave way to its spinner: the keyboard
				// stays in the panel, on its options (ADR-0124 §4).
				p.promptRefocus = false
				focus = focus || p.promptIn
			}
			p.promptFocus = in || carry
			st := ui.Local(panel, "panel", func() chatPanelState { return chatPanelState{box: -1, sel: -1} })
			cur := chatPanelCurrent(f, shown)
			if st.box != pr.Box {
				// Another prompt: nothing chosen in it yet, unless the keyboard is on the
				// panel, where the choice starts at the TUI's own cursor (ADR-0124 §4).
				*st = chatPanelState{box: pr.Box, sel: -1, words: p.PromptWords}
				if in || carry {
					st.sel = cur
				}
			}
			if st.sel >= 0 && !slices.Contains(shown, st.sel) {
				st.sel = -1
			}
			if p.PromptWords != st.words {
				// Writing another answer takes the place of a choice (DESIGN-mobile §6.3).
				if strings.TrimSpace(p.PromptWords) != "" && !f.Multi {
					st.sel = -1
				}
				st.words = p.PromptWords
			}
			if p.promptEnter && armed {
				p.EnterPrompt()
				focus = true
				if st.sel < 0 {
					st.sel = cur
				}
			}
			if panel.Clicked() && armed {
				// Anywhere on it but what takes a click of its own: in.
				if !p.promptIn {
					p.EnterPrompt()
				}
				focus = true
			}
			act := chatPanelAct(tx, p, f, shown, st.sel, p.PromptWords)
			submit := func() {
				if act.do != nil && can {
					p.promptRefocus = true
					act.do(press)
				}
			}
			box := pr.Box
			enter := func(text string) {
				// The field's Enter can come between frames, with what was typed since the
				// last one: what it does is worked out from the field as it is now, for the
				// prompt this frame showed, and only as the frame would have let it.
				if !can || p.Prompt.Box != box || p.Prompt.Doing != ChatPromptIdle || p.Prompt.Hold {
					return
				}
				if a := chatPanelEnterAct(tx, p, f, shown, st.sel, text); a.do != nil {
					a.do(press)
				}
			}
			panel.Children(func() {
				chatPanelHead(c, t, tx, m, p, in, dialog)
				if pr.Notice != ChatPromptNoNotice {
					ui.Box(c).Padding(0, t.Space(3.5)).Shrink(0).Children(func() { chatPanelNotice(c, t, tx, pr.Notice) })
				}
				ui.Scroll(c.Key("chat-panel-middle")).Shrink(1).MinHeight(0).Children(func() {
					ui.Column(c).Gap(t.Space(2.5)).Padding(0, t.Space(3.5)).Children(func() {
						if dialog {
							para(c, tx.ChatPanelDialogNote(), t.Type.Small, t.Color.TextSecondary)
						}
						chatPanelUpper(c, t, tx, m, p, name, st, p.promptIn, p.promptIn && armed)
						if f.Question != "" || f.Multi {
							ui.Column(c).Gap(t.Space(1)).Children(func() {
								if f.Question != "" {
									para(c, f.Question, t.Type.Reading, t.Color.Text).FontWeight(theme.Semibold).
										LineHeight(t.Chat.Markdown.LineHeight)
								}
								if f.Multi {
									para(c, tx.ChatPanelMultiHint(), t.Type.Small, t.Color.TextSecondary)
								}
							})
						}
						opts := ui.Column(c.Key("chat-panel-options")).Gap(t.Space(0.5)).FocusRing(false).Label(tx.ChatPanelOptions())
						if p.promptIn {
							opts.Focusable()
						}
						if pr.Doing == ChatPromptAnswering || pr.Doing == ChatPromptWording {
							opts.Opacity(t.Opacity.Disabled)
						}
						clicked := -1
						opts.Children(func() {
							for _, i := range shown {
								if chatPanelOption(c, t, f, i, st.sel == i, pr.Ticking == i+1, can) {
									clicked = i
								}
							}
						})
						if clicked >= 0 {
							// A click on an option goes in too, and chooses it; on a multiple
							// choice's it ticks it, as in the terminal (ADR-0124 §3).
							if !p.promptIn {
								p.EnterPrompt()
							}
							focus, st.sel = true, clicked
							if f.Multi {
								answer(clicked)
							}
						}
						if p.promptIn {
							chatPanelKeys(opts, f, shown, st, cur, can, answer, func() { p.promptLeave = true })
						}
						if focus {
							opts.Focus()
						}
					})
				})
				chatPanelBottom(c, t, tx, p, f, dialog, armed, idle, act, submit, enter, press)
			})
		})
	})
	return outer.LayoutBounds().H
}

// chatPanelKeys takes the keys of the panel's options, which have the keyboard: a digit
// answers with the option whose keys it is, ↑ and ↓ choose, Enter answers with the
// option chosen, Space ticks it on a multiple choice, and Esc goes back to the list
// (leave). Nothing answers before the panel is armed, nor while an answer is on its
// way: those keys go, not to be sent later.
func chatPanelKeys(opts ui.Element, f *proto.ChatForm, shown []int, st *chatPanelState, cur int, can bool, answer func(int), leave func()) {
	for d := 0; d <= 9; d++ {
		if !opts.Shortcut(0, ui.Key0+ui.Key(d)) || !can {
			// Taken and dropped while it can't answer: not even the choice moves, for
			// an Enter after the 500 ms to answer with (§3.2 rule 8).
			continue
		}
		digit := strconv.Itoa(d)
		for _, i := range shown {
			if chatPanelDigit(f.Options[i]) == digit {
				st.sel = i
				if can {
					answer(i)
				}
			}
		}
	}
	at := slices.Index(shown, st.sel)
	switch {
	case opts.Shortcut(0, ui.KeyEscape):
		leave()
	case !can:
		// The rest are taken and dropped as the digits are.
		opts.Shortcut(0, ui.KeyUp)
		opts.Shortcut(0, ui.KeyDown)
		opts.Shortcut(0, ui.KeyEnter)
		opts.Shortcut(0, ui.KeySpace)
	case opts.Shortcut(0, ui.KeyUp):
		if at < 0 {
			st.sel = cur
		} else if at > 0 {
			st.sel = shown[at-1]
		}
	case opts.Shortcut(0, ui.KeyDown):
		if at < 0 {
			st.sel = cur
		} else if at < len(shown)-1 {
			st.sel = shown[at+1]
		}
	case opts.Shortcut(0, ui.KeyEnter):
		if st.sel < 0 {
			st.sel = cur
		} else {
			answer(st.sel)
		}
	case opts.Shortcut(0, ui.KeySpace):
		if f.Multi && st.sel >= 0 {
			answer(st.sel)
		}
	}
}

// chatPanelAction is what the panel's button does, and what it says.
type chatPanelAction struct {
	label string
	busy  bool
	// do answers through press; nil when the button can't.
	do func(press func(kind ChatPromptActKind, keys []string, option int, text string))
}

// chatPanelEnterAct is what Enter in the panel's field does, with text, what the field
// holds as Enter comes: the model may not have it yet, nor the button its action.
func chatPanelEnterAct(tx locales.Messages, p *ChatPane, f *proto.ChatForm, shown []int, sel int, text string) chatPanelAction {
	if strings.TrimSpace(text) != "" && !f.Multi {
		// Writing another answer takes the place of a choice.
		sel = -1
	}
	return chatPanelAct(tx, p, f, shown, sel, text)
}

// chatPanelAct is what the button does with the option chosen, sel, and the other
// answer the user wrote (DESIGN-mobile §6.1, §6.3, §6.4).
func chatPanelAct(tx locales.Messages, p *ChatPane, f *proto.ChatForm, shown []int, sel int, text string) chatPanelAction {
	pr := &p.Prompt
	words := strings.TrimSpace(text)
	switch pr.Doing {
	case ChatPromptAnswering:
		return chatPanelAction{label: tx.ChatPanelSending(), busy: true}
	case ChatPromptWording:
		if f.Input != nil {
			return chatPanelAction{label: tx.ChatPanelSending(), busy: true}
		}
		return chatPanelAction{label: tx.ChatPanelSendingWords(), busy: true}
	case ChatPromptTicking, ChatPromptNexting:
		return chatPanelAction{label: tx.ChatPanelSyncing(), busy: true}
	case ChatPromptClosing:
		return chatPanelAction{label: tx.ChatPanelSendingWords(), busy: true}
	}
	takes := f.Input != nil || len(f.Cancel) > 0
	// A multiple choice with a field of its own takes the words with its next page
	// (below); one with none, by closing it and sending them, whatever is ticked or
	// chosen (ADR-0050 §3).
	if takes && words != "" && (f.Multi && f.Input == nil || !f.Multi && sel < 0) {
		label := tx.ChatPanelSendWords()
		if f.Input != nil {
			switch f.Input.Kind {
			case proto.ChatFormInputDeny:
				label = tx.ChatPanelDenyWithWords()
			case proto.ChatFormInputRevise:
				label = tx.ChatPanelReviseWithWords()
			default:
				label = tx.ChatPanelWithWords()
			}
		}
		return chatPanelAction{label: label, do: func(press func(ChatPromptActKind, []string, int, string)) {
			press(ChatPromptWords, nil, -1, text)
		}}
	}
	if f.Multi {
		in := f.Input
		typed := in != nil && (words != "" || strings.TrimSpace(in.Text) != "" && (in.Checked == nil || *in.Checked))
		ticked := slices.ContainsFunc(f.Options, func(o proto.ChatFormOption) bool { return o.Checked != nil && *o.Checked })
		if !typed && !ticked {
			return chatPanelAction{label: tx.ChatPanelCheckFirst()}
		}
		a := chatPanelAction{label: tx.ChatPanelNext()}
		if len(f.Next) == 0 {
			return a
		}
		next := f.Next
		if in != nil && words != "" {
			a.do = func(press func(ChatPromptActKind, []string, int, string)) { press(ChatPromptWordsNext, nil, -1, text) }
		} else {
			a.do = func(press func(ChatPromptActKind, []string, int, string)) { press(ChatPromptKeysNext, next, -1, "") }
		}
		return a
	}
	at := slices.Index(shown, sel)
	if at < 0 {
		return chatPanelAction{label: tx.ChatPanelChooseFirst()}
	}
	o := f.Options[sel]
	label := tx.ChatPanelChooseNth(at + 1)
	if utf8.RuneCountInString(o.Label) <= chatPanelLabelMost {
		label = tx.ChatPanelChoose(o.Label)
	}
	keys := o.Keys
	return chatPanelAction{label: label, do: func(press func(ChatPromptActKind, []string, int, string)) {
		press(ChatPromptKeysAnswer, keys, sel, "")
	}}
}

// chatPanelHead builds the panel's first line: whose wait it is and how long, in the
// kiln red but for a dialog the terminal opened, which isn't the agent asking; with the
// keyboard in it, what the keys do.
func chatPanelHead(c *ui.Context, t *theme.Tokens, tx locales.Messages, m *Model, p *ChatPane, in, dialog bool) {
	pr := &p.Prompt
	dotCol, ink := t.Color.AccentDot, t.Color.AccentInk
	var word string
	switch {
	case p.Send == ChatSendSwitching:
		// The confirmation of the Chat's own switch (ADR-0024).
		word, dotCol, ink = tx.ChatPanelStatusSwitch(), t.Color.TextSecondary, t.Color.Text
	case dialog:
		word, dotCol, ink = tx.ChatPanelStatusDialog(), t.Color.TextSecondary, t.Color.Text
	case pr.Waiting == proto.AgentWaitingQuestion:
		word = tx.ChatPanelStatusQuestion()
	default:
		word = tx.ChatPanelStatusPermission()
	}
	if ink == t.Color.AccentInk && !pr.WaitedSince.IsZero() {
		waited := max(c.Now().Sub(pr.WaitedSince), 0)
		switch {
		case waited < time.Minute:
			word = tx.ChatPanelWaitedNow(word)
		case waited < time.Hour:
			word = tx.ChatPanelWaitedMinutes(word, int(waited/time.Minute))
		default:
			word = tx.ChatPanelWaitedHours(word, int(waited/time.Hour))
		}
		c.After(time.Minute - waited%time.Minute)
	}
	ui.Row(c.Key("chat-panel-head")).Height(t.Height.Compact).Shrink(0).AlignItems(ui.Center).Gap(t.Space(2)).
		Padding(t.Space(2), t.Space(3.5), 0, t.Space(3.5)).Children(func() {
		dot(c, 6, dotCol)
		text(c, word, t.Type.Small, ink).FontWeight(theme.Semibold).FontFeatures(t.Type.Tabular...).Shrink(1).MinWidth(0)
		grow(c)
		if in {
			hint := tx.ChatPanelKeys()
			if pr.Screen.Form.Multi {
				hint = tx.ChatPanelKeysMulti()
			}
			text(c, hint, t.Type.Caption, t.Color.TextMuted).Shrink(1).MinWidth(0)
		}
	})
}

// chatPanelNotice builds why the last answer did not go (DESIGN-mobile §6.5): never in
// the kiln red, as nothing is wrong that the user must see to.
func chatPanelNotice(c *ui.Context, t *theme.Tokens, tx locales.Messages, n ChatPromptNotice) {
	var ic icons.Name
	var title, body string
	switch n {
	case ChatPromptChanged:
		ic, title, body = icons.RotateCw, tx.ChatPanelChangedTitle(), tx.ChatPanelChangedBody()
	case ChatPromptRedrawn:
		ic, title = icons.RotateCw, tx.ChatPanelRedrawnTitle()
	case ChatPromptBusy:
		ic, title, body = icons.SquareTerminal, tx.ChatPanelBusyTitle(), tx.ChatPanelBusyBody()
	case ChatPromptDraft:
		ic, title, body = icons.SquareTerminal, tx.ChatPanelDraftTitle(), tx.ChatPanelInTerminalBody()
	case ChatPromptFocus:
		ic, title, body = icons.RotateCw, tx.ChatPanelFocusTitle(), tx.ChatPanelFocusBody()
	case ChatPromptUnconfirmed:
		ic, title, body = icons.SquareTerminal, tx.ChatPanelUnconfirmedTitle(), tx.ChatPanelInTerminalBody()
	case ChatPromptOffline:
		ic, title, body = icons.WifiOff, tx.ChatPanelOfflineTitle(), tx.ChatPanelOfflineBody()
	case ChatPromptUncertain:
		ic, title, body = icons.SquareTerminal, tx.ChatPanelUncertainTitle(), tx.ChatPanelUncertainBody()
	case ChatPromptUnread:
		ic, title, body = icons.SquareTerminal, tx.ChatPanelUnreadTitle(), tx.ChatPanelUnreadBody()
	default:
		ic, title, body = icons.Info, tx.ChatPanelTerminalTitle(), tx.ChatPanelTerminalBody()
	}
	line := t.Type.Small.Size * t.Chat.Markdown.LineHeight
	ui.Row(c.Key("chat-panel-notice")).AlignItems(ui.Start).Gap(t.Space(2)).Padding(t.Space(2), t.Space(2.5)).
		Radius(t.Radius.Lg).Background(t.Color.StateHover).Children(func() {
		ui.Row(c).Height(line).Shrink(0).AlignItems(ui.Center).Children(func() {
			icon(c, ic, t.Icon.Small, t.Color.TextSecondary)
		})
		ui.Column(c).Grow(1).Shrink(1).MinWidth(0).Gap(t.Space(0.5)).Children(func() {
			para(c, title, t.Type.Small, t.Color.Text).FontWeight(theme.Semibold).LineHeight(t.Chat.Markdown.LineHeight)
			if body != "" {
				para(c, body, t.Type.Small, t.Color.TextSecondary).LineHeight(t.Chat.Markdown.LineHeight)
			}
		})
	})
}

// chatPanelUpper builds what the prompt is about, above its question: a leaving plan's
// plan from the record, as Markdown, when it is the one on the screen (DESIGN-mobile
// §6.2), else the box's rows above the question, as the terminal shows them; with the
// toggles that show all of it and the whole box as the terminal has it. keys says that
// the toggles take the keyboard.
//
// live says that what the plan's Markdown holds takes the pointer and the keyboard, its
// links and its code's copy buttons: once the user is in and the panel is armed, as the
// rest of the panel (§3.2 rule 8).
func chatPanelUpper(c *ui.Context, t *theme.Tokens, tx locales.Messages, m *Model, p *ChatPane, name string, st *chatPanelState, keys, live bool) {
	s := p.Prompt.Screen
	upper := chatScreenUpper(s.Lines, s.Form.Question)
	plan, found := chatPanelPlanText(p)
	cut := found && !chatPlanMatches(plan, upper)
	if cut {
		plan = ""
	}
	ui.Column(c.Key("chat-panel-upper")).Gap(t.Space(0.5)).Children(func() {
		var long bool
		var rows int
		switch {
		case st.raw:
			chatTermBlock(c, t, chatScreenWhole(s.Lines), false, tx.ChatPanelRaw())
		case plan != "":
			rows = strings.Count(strings.TrimRight(plan, "\n"), "\n") + 1
			long = rows > chatPanelPlanLines
			chatPanelPlanBlock(c, t, tx, m, p, name, plan, rows, long && !st.all, live)
		case len(upper) > 0:
			rows = chatTermRows(upper)
			long = rows > chatPanelFoldRows
			if cut {
				ui.Row(c).Height(t.Height.Compact).AlignItems(ui.Center).Gap(t.Space(1.5)).Children(func() {
					icon(c, icons.FileText, t.Icon.Small, t.Color.TextMuted)
					text(c, tx.ChatPanelPlanScreenOnly(), t.Type.Caption, t.Color.TextMuted).Shrink(1).MinWidth(0)
				})
			}
			chatTermBlock(c, t, upper, long && !st.all, tx.ChatPanelFrame())
		}
		ui.Row(c).Gap(t.Space(2)).Children(func() {
			if long && !st.raw {
				label := tx.ChatPanelExpandAll(rows)
				if plan != "" {
					label = tx.ChatPanelExpandPlan()
				}
				if st.all {
					label = tx.ChatPanelCollapse()
				}
				if chatPanelToggle(c, t, "chat-panel-all", label, keys) {
					st.all = !st.all
				}
			}
			label := tx.ChatPanelExpandRaw()
			if st.raw {
				label = tx.ChatPanelCollapseRaw()
			}
			if chatPanelToggle(c, t, "chat-panel-raw", label, keys) {
				st.raw = !st.raw
			}
		})
	})
}

// chatPanelToggle builds a quiet toggle under the upper part: a click works at once, as
// it answers nothing; it takes the keyboard only with the panel's (keys).
func chatPanelToggle(c *ui.Context, t *theme.Tokens, key, label string, keys bool) bool {
	b := ui.Row(c.Key(key)).Height(t.Height.Compact).AlignItems(ui.Center).Padding(0, t.Space(1.5)).Radius(t.Radius.Sm)
	if keys {
		b.Focusable()
	}
	if b.Hovered() {
		b.Background(t.Color.StateHover)
	}
	b.Children(func() { text(c, label, t.Type.Small, t.Color.TextSecondary) })
	return b.Clicked() || b.Shortcut(0, ui.KeyEnter) || b.Shortcut(0, ui.KeySpace)
}

// chatPanelPlanBlock builds the plan the agent asks to leave plan mode with, from its
// record (ADR-0124 §2): as Markdown under a line that says how long it is, its start
// only while fold, fading out under its edge.
func chatPanelPlanBlock(c *ui.Context, t *theme.Tokens, tx locales.Messages, m *Model, p *ChatPane, name, plan string, rows int, fold, live bool) {
	ui.Row(c).Height(t.Height.Compact).AlignItems(ui.Center).Gap(t.Space(1.5)).Children(func() {
		icon(c, icons.FileText, t.Icon.Small, t.Color.TextMuted)
		text(c, tx.ChatPanelPlanHeader(rows), t.Type.Caption, t.Color.TextMuted)
	})
	k := t.Chat.BlockMarkdown
	// Till live, a click on it goes to the panel, which goes in.
	ui.Column(c.Key("chat-panel-plan")).Border(1, t.Color.Hairline).Radius(t.Radius.Md).Padding(t.Space(2), t.Space(2.5)).
		IgnoreInput(!live).Children(func() {
		clip := ui.Column(c).Shrink(0)
		clip.Children(func() {
			// As a reply: what can't show as Markdown shows as it is (§3.2 rule 7).
			if d := p.mdText("chat-panel-plan"); d.blocked(plan) != mdOK {
				chatPlain(c, t, plan, t.Color.TextSecondary)
			} else {
				mdView(c, t, d, plan, false, k, t.Color.TextSecondary, func(url string) { m.chatLink(p, name, plan, url) })
			}
			if fold {
				ui.Box(c.Key("fade")).Absolute().Left(0).Right(0).Bottom(0).Height(t.Chat.FadeHeight).
					Gradient(colorx.WithAlpha(t.Color.Raised, 0), t.Color.Raised, 180).PassThrough()
			}
		})
		if fold {
			clip.ClipY().Height(t.Type.Small.Size * k.LineHeight * chatPanelPlanLines)
		}
	})
}

// chatPanelOption builds option i of form f as a row: the digit that answers with it,
// a multiple choice's tick (a spinner while ticking), its label and what it says
// under it, as the screen has them. chosen says that it is the option the button and
// Enter answer with. It reports a click, once can.
func chatPanelOption(c *ui.Context, t *theme.Tokens, f *proto.ChatForm, i int, chosen, ticking, can bool) bool {
	o := f.Options[i]
	line := t.Type.Reading.Size * t.Chat.Markdown.LineHeight
	row := ui.Row(c.Key(i)).AlignItems(ui.Start).Gap(t.Space(2.5)).Padding(t.Space(1.5), t.Space(2)).Radius(t.Radius.Md)
	switch {
	case chosen:
		row.Background(t.Color.StateActive)
	case row.Hovered() && can:
		row.Background(t.Color.StateHover)
	}
	clicked := row.Clicked() && can
	row.Children(func() {
		// The digit's column, empty for an option with none, keeps the labels in line.
		ui.Row(c).Width(t.Space(5)).Height(line).Shrink(0).AlignItems(ui.Center).Children(func() {
			if d := chatPanelDigit(o); d != "" {
				kbd(c, t, d)
			}
		})
		if f.Multi {
			ui.Row(c).Width(t.Icon.Medium).Height(line).Shrink(0).AlignItems(ui.Center).Justify(ui.Center).Children(func() {
				switch {
				case ticking:
					widget.Spinner(c, t.Icon.Small, t.Color.TextMuted, time.Time{}, false)
				case o.Checked != nil && *o.Checked:
					// As widget.Checkbox draws one, which the panel can't use: the tick
					// is what the screen says, not a value of the panel's.
					ui.Box(c).Size(t.Icon.Medium, t.Icon.Medium).Shrink(0).Radius(t.Radius.Xs).Background(t.Switch.On).
						Border(1, t.Switch.On).Center().TextColor(t.Switch.KnobOn).Children(func() {
						icons.Icon(c, icons.Check, t.Icon.Small)
					})
				default:
					ui.Box(c).Size(t.Icon.Medium, t.Icon.Medium).Shrink(0).Radius(t.Radius.Xs).Border(1, t.Switch.OffBorder)
				}
			})
		}
		ui.Column(c).Grow(1).Shrink(1).MinWidth(0).Gap(t.Space(0.5)).Children(func() {
			para(c, o.Label, t.Type.Reading, t.Color.Text).LineHeight(t.Chat.Markdown.LineHeight)
			if o.Detail != "" {
				para(c, o.Detail, t.Type.Small, t.Color.TextSecondary).LineHeight(t.Chat.Markdown.LineHeight)
			}
		})
	})
	return clicked
}

// chatPanelBottom builds the panel's last row: the field for another answer, when the
// prompt takes one, and the buttons. Before the user goes in neither takes the keyboard,
// nor the pointer: a click on them goes in, as on the rest of the panel.
func chatPanelBottom(c *ui.Context, t *theme.Tokens, tx locales.Messages, p *ChatPane, f *proto.ChatForm, dialog, armed, idle bool,
	act chatPanelAction, do func(), enter func(string), press func(ChatPromptActKind, []string, int, string)) {
	takes := f.Input != nil || len(f.Cancel) > 0
	ui.Row(c.Key("chat-panel-bottom")).Shrink(0).AlignItems(ui.End).Gap(t.Space(2)).
		Padding(t.Space(0.5), t.Space(3.5), t.Space(3), t.Space(3.5)).IgnoreInput(!p.promptIn).Children(func() {
		if takes {
			box := ui.Column(c.Key("chat-panel-field")).Grow(1).Shrink(1).MinWidth(0).Background(t.Color.Stage).
				Radius(t.Radius.Lg).Padding(t.Space(1.5), t.Space(3))
			border := t.Color.Border
			if box.FocusWithin() {
				border = t.Color.FocusRing
			}
			box.Border(1, border)
			hint := tx.ChatPanelOtherHint()
			if f.Input != nil && f.Input.Kind == proto.ChatFormInputRevise {
				hint = tx.ChatPanelOtherPlanHint()
			}
			box.Children(func() {
				area := ui.TextAreaBase(c, &p.PromptWords).Lines(1, 4).FontSize(t.Type.Reading.Size).
					LineHeight(t.Chat.Markdown.LineHeight).FocusRing(false).Placeholder(hint).Label(tx.ChatPanelOther()).
					ReadOnly(!idle)
				area.OnTextKey(func(k ui.TextKey) bool {
					switch {
					case k.Key == ui.KeyEnter && k.Mods == 0:
						// Enter is the button, for the field as it is now; Shift+Enter
						// breaks the line.
						enter(k.Text())
						return true
					case k.Key == ui.KeyEscape && k.Mods == 0:
						p.promptLeave = true
						return true
					}
					return false
				})
			})
		} else {
			grow(c)
		}
		if dialog && len(f.Cancel) > 0 && idle {
			cancel := f.Cancel
			if widget.Button(c, widget.Ghost, tx.ChatPanelDialogEsc(), widget.Arming(armed, 1)).Shrink(0).Clicked() && armed && !p.Prompt.Hold {
				p.promptRefocus = true
				press(ChatPromptKeysClose, cancel, -1, "")
			}
		}
		if act.busy {
			ui.Row(c.Key("chat-panel-busy")).Height(t.Button.Height).Shrink(0).AlignItems(ui.Center).Gap(t.Space(2)).
				Padding(0, t.Space(3)).Children(func() {
				widget.Spinner(c, t.Icon.Small, t.Color.TextMuted, time.Time{}, false)
				text(c, act.label, t.Type.Label, t.Color.TextSecondary)
			})
			return
		}
		if widget.Button(c, widget.Primary, act.label, widget.Arming(armed && act.do != nil, 1)).Shrink(0).Clicked() {
			do()
		}
	})
}

// chatPanelShown are the options the panel lists, as indexes in the form's: all but
// those the agent's own say do what another answer does (ADR-0124 §2). agy's "Chat
// about this" is an answer its model wrote, and shows.
func chatPanelShown(agent string, f *proto.ChatForm) []int {
	spec, _ := proto.LookupAgent(agent)
	out := make([]int, 0, len(f.Options))
	for i, o := range f.Options {
		if slices.Contains(spec.ChatPromptOmit, o.Label) {
			continue
		}
		out = append(out, i)
	}
	return out
}

// chatPanelDigit is the digit that answers with option o, "" for none: only an option
// whose keys are a single digit has one, the digit the screen gave it, not its place
// (ADR-0124 §2): Claude's field is no option, and the digits skip it.
func chatPanelDigit(o proto.ChatFormOption) string {
	if len(o.Keys) == 1 && len(o.Keys[0]) == 1 && o.Keys[0][0] >= '0' && o.Keys[0][0] <= '9' {
		return o.Keys[0]
	}
	return ""
}

// chatPanelCurrent is the option of those shown that the TUI's cursor is on, the first
// if none; -1 for no option.
func chatPanelCurrent(f *proto.ChatForm, shown []int) int {
	for _, i := range shown {
		if f.Options[i].Current {
			return i
		}
	}
	if len(shown) > 0 {
		return shown[0]
	}
	return -1
}

// chatPanelPlanText is the plan of the last ExitPlanMode in the record still without a
// result: the plan the agent waits to have approved, if found.
func chatPanelPlanText(p *ChatPane) (string, bool) {
	for i := len(p.items) - 1; i >= 0; i-- {
		it := &p.items[i]
		if it.Kind != proto.ChatKindToolUse || it.Tool != "ExitPlanMode" {
			continue
		}
		if it.Result != nil || strings.TrimSpace(it.Text) == "" {
			return "", false
		}
		return it.Text, true
	}
	return "", false
}

// chatTermBlock builds rows of the pane, made safe (ChatScreenClean), as a block on
// the terminal's ground: in its monospace, the colors mapped to the terminal's palette
// (chatTermColor), their common indent left out; long rows wrap, never scroll aside, as
// a command's tail must not hide; a rule across is a hairline. fold shows the first
// chatPanelFoldRows lines, fading out under its edge.
func chatTermBlock(c *ui.Context, t *theme.Tokens, lines [][]proto.ChatSpan, fold bool, label string) {
	size, lh := t.Type.Small.Size, t.Chat.Markdown.CodeLineHeight
	ui.Column(c).Background(t.Color.Stage).Radius(t.Radius.Md).Padding(t.Space(2), t.Space(2.5)).Label(label).Children(func() {
		clip := ui.Column(c).Shrink(0)
		clip.Children(func() {
			for _, row := range chatDedent(lines) {
				chatTermRow(c, t, row, size, lh)
			}
			if fold {
				ui.Box(c.Key("fade")).Absolute().Left(0).Right(0).Bottom(0).Height(t.Chat.FadeHeight).
					Gradient(colorx.WithAlpha(t.Color.Stage, 0), t.Color.Stage, 180).PassThrough()
			}
		})
		if fold {
			clip.ClipY().Height(size * lh * chatPanelFoldRows)
		}
	})
}

// chatTermRow builds a row of chatTermBlock's. A row whose text all lies on one
// background, as a line of a difference does, has it across its width.
func chatTermRow(c *ui.Context, t *theme.Tokens, row []proto.ChatSpan, size, lh float32) {
	s := chatRowText(row)
	switch {
	case chatIsRule(s):
		ui.Box(c).Height(1).Shrink(0).Margin(t.Space(1.25), 0).Background(t.Color.Hairline)
		return
	case strings.TrimSpace(s) == "":
		ui.Box(c).Height(size * lh).Shrink(0)
		return
	}
	bg, across := chatRowBackground(t, row)
	spans := make([]ui.Span, 0, len(row))
	features := strings.Join(monoFeatures(t), ",")
	for _, sp := range row {
		spans = append(spans, chatTermSpan(t, sp, size, features, !across))
	}
	if !across {
		ui.RichText(c, spans...).LineHeight(lh)
		return
	}
	ui.Box(c).Background(bg).Children(func() { ui.RichText(c, spans...).LineHeight(lh) })
}

// chatRowBackground is the one background a row's text lies on, if it has one: none
// is the block's, and a reversed span has its own.
func chatRowBackground(t *theme.Tokens, row []proto.ChatSpan) (ui.Color, bool) {
	var bg *proto.ChatColor
	seen := false
	for _, sp := range row {
		if strings.TrimSpace(sp.Text) == "" {
			continue
		}
		if sp.Reverse || sp.BG == nil {
			return ui.Color{}, false
		}
		if seen && *sp.BG != *bg {
			return ui.Color{}, false
		}
		bg, seen = sp.BG, true
	}
	if !seen {
		return ui.Color{}, false
	}
	return chatTermColor(t, bg, true)
}

// chatTermSpan is span sp of a row of the pane in the block's monospace: dim is muted,
// bold the text's own color, reversed the block's ground on the span's color. ownBG
// says that the span shows its own background, the row having none across.
func chatTermSpan(t *theme.Tokens, sp proto.ChatSpan, size float32, features string, ownBG bool) ui.Span {
	col, ok := chatTermColor(t, sp.FG, false)
	switch {
	case sp.Dim:
		col, ok = t.Color.TextMuted, true
	case !ok && sp.Bold:
		col, ok = t.Color.Text, true
	case !ok:
		col = t.Color.TextSecondary
	}
	out := ui.Span{Text: sp.Text, Font: t.Font.Mono, Size: size, Color: col, Italic: sp.Italic, Underline: sp.Underline, Features: features}
	if sp.Bold {
		out.Weight = theme.Semibold
	}
	if ownBG {
		if bg, ok := chatTermColor(t, sp.BG, true); ok {
			out.Background = bg
		}
	}
	if sp.Reverse {
		out.Background, out.Color = col, t.Color.Stage
	}
	return out
}

// chatTermColor is a color read off the pane on the terminal's palette (§5.4, as
// DESIGN-mobile §6.2 maps it to the phone's): the sixteen are its own, black and white
// the block's text, bright black muted; the rest go by hue to the nearest of the six
// colors, grays to the block's text. A background is a faint wash of its color, none
// for black, white and grays. False for the block's own.
func chatTermColor(t *theme.Tokens, col *proto.ChatColor, background bool) (ui.Color, bool) {
	if col == nil {
		return ui.Color{}, false
	}
	pal := t.Terminal.Theme.Palette
	wash := func(x ui.Color) (ui.Color, bool) { return colorx.WithAlpha(x, chatTermWash), true }
	var rgb int
	if col.RGB != "" {
		v, err := strconv.ParseUint(strings.TrimPrefix(col.RGB, "#"), 16, 32)
		if err != nil || len(col.RGB) != 7 {
			return ui.Color{}, false
		}
		rgb = int(v)
	} else {
		i := col.Index
		switch {
		case i < 0 || i > 255:
			return ui.Color{}, false
		case i < 16 && background:
			if i == 0 || i == 7 || i == 8 || i == 15 {
				return ui.Color{}, false
			}
			return wash(pal[i])
		case i < 16:
			switch i {
			case 7, 15:
				return ui.Color{}, false
			case 8:
				return t.Color.TextMuted, true
			}
			return pal[i], true
		}
		rgb = chatXterm(i)
	}
	r, g, b := rgb>>16&255, rgb>>8&255, rgb&255
	hi, lo := max(r, g, b), min(r, g, b)
	d := hi - lo
	saturated := d >= 24 && float64(d)/float64(hi) >= .25
	if background {
		saturated = d >= 14
	}
	if !saturated {
		if background {
			return ui.Color{}, false
		}
		if v := float64(hi) / 255; v > .8 || v < .25 {
			return ui.Color{}, false
		}
		return t.Color.TextMuted, true
	}
	var hue float64
	switch {
	case hi == r:
		hue = 60 * float64((g-b+6*d)%(6*d)) / float64(d)
	case hi == g:
		hue = 60 * (float64(b-r)/float64(d) + 2)
	default:
		hue = 60 * (float64(r-g)/float64(d) + 4)
	}
	if hue < 0 {
		hue += 360
	}
	n := 5
	switch {
	case hue < 20 || hue >= 330:
		n = 1
	case hue < 70:
		n = 3
	case hue < 160:
		n = 2
	case hue < 200:
		n = 6
	case hue < 260:
		n = 4
	}
	if background {
		return wash(pal[n])
	}
	return pal[n], true
}

// chatXterm is xterm's color i past the sixteen, as 0xRRGGBB.
func chatXterm(i int) int {
	if i >= 232 {
		v := 8 + 10*(i-232)
		return v<<16 | v<<8 | v
	}
	n := i - 16
	level := func(x int) int {
		if x == 0 {
			return 0
		}
		return 55 + 40*x
	}
	return level(n/36)<<16 | level(n/6%6)<<8 | level(n%6)
}

// chatRowText is a row's text.
func chatRowText(row []proto.ChatSpan) string {
	var b strings.Builder
	for _, sp := range row {
		b.WriteString(sp.Text)
	}
	return b.String()
}

// chatIsRule says that a row is all ─ or ╌: the block draws it as a hairline.
func chatIsRule(s string) bool {
	s = strings.TrimSpace(s)
	return utf8.RuneCountInString(s) >= 3 && strings.Trim(s, "─╌") == ""
}

// chatIsTopEdge says that a row is a box's top edge (protocol §6.14): a rule, or ▔s.
func chatIsTopEdge(s string) bool {
	return chatIsRule(s) || strings.Contains(s, "▔▔▔▔▔▔▔▔")
}

// chatFirstChoice is the row a list of options starts at, "1." after the cursor if any.
var chatFirstChoice = regexp.MustCompile("^[\\s ]*(?:[❯>][\\s ]+)?1\\.[\\s ]")

// chatScreenUpper is the box's rows above its question (DESIGN-mobile §6.2): the top
// edge, and blank rows and rules at either end, left out. The question is the nearest
// row above the last list that starts at 1, as the server reads it.
func chatScreenUpper(lines [][]proto.ChatSpan, question string) [][]proto.ChatSpan {
	if question == "" {
		return nil
	}
	texts := make([]string, len(lines))
	for i, l := range lines {
		texts[i] = chatRowText(l)
	}
	choices := len(texts)
	for i := len(texts) - 1; i >= 0; i-- {
		if chatFirstChoice.MatchString(texts[i]) {
			choices = i
			break
		}
	}
	q := -1
	for i := choices - 1; i >= 0; i-- {
		if s := strings.TrimSpace(texts[i]); s != "" && !chatIsRule(s) {
			q = i
			break
		}
	}
	if q < 0 {
		return nil
	}
	blank := func(i int) bool { return strings.TrimSpace(texts[i]) == "" || chatIsRule(texts[i]) }
	start := 0
	if start < q && chatIsTopEdge(texts[start]) {
		start++
	}
	for start < q && blank(start) {
		start++
	}
	end := q
	for end > start && blank(end-1) {
		end--
	}
	if start == 0 && end == 1 && q > 1 && chatIsRule(texts[1]) {
		return nil
	}
	return lines[start:end]
}

// chatScreenWhole is the whole box, options and hints too, its top edge left out.
func chatScreenWhole(lines [][]proto.ChatSpan) [][]proto.ChatSpan {
	if len(lines) > 0 && chatIsTopEdge(chatRowText(lines[0])) {
		return lines[1:]
	}
	return lines
}

// chatTermRows is how many rows "show all" counts: rules aside.
func chatTermRows(lines [][]proto.ChatSpan) int {
	n := 0
	for _, l := range lines {
		if !chatIsRule(chatRowText(l)) {
			n++
		}
	}
	return n
}

// chatDedent is rows without their common indent: the terminal's margin is not content.
func chatDedent(lines [][]proto.ChatSpan) [][]proto.ChatSpan {
	indent := -1
	for _, l := range lines {
		s := chatRowText(l)
		if strings.TrimSpace(s) == "" || chatIsRule(s) {
			continue
		}
		n := utf8.RuneCountInString(s) - utf8.RuneCountInString(strings.TrimLeftFunc(s, unicode.IsSpace))
		if indent < 0 || n < indent {
			indent = n
		}
	}
	if indent <= 0 {
		return lines
	}
	out := make([][]proto.ChatSpan, len(lines))
	for i, l := range lines {
		if chatIsRule(chatRowText(l)) {
			out[i] = l
			continue
		}
		out[i] = chatDropLeading(l, indent)
	}
	return out
}

// chatDropLeading is row without its first n spaces.
func chatDropLeading(row []proto.ChatSpan, n int) []proto.ChatSpan {
	out := make([]proto.ChatSpan, 0, len(row))
	for _, sp := range row {
		if n == 0 {
			out = append(out, sp)
			continue
		}
		rest := strings.TrimLeft(sp.Text, " ")
		dropped := len(sp.Text) - len(rest)
		if dropped > n {
			rest = sp.Text[n:]
			dropped = n
		}
		n -= dropped
		if rest != "" {
			n = 0
			sp.Text = rest
			out = append(out, sp)
		}
	}
	return out
}

// chatPlanMatches says that the record's plan is the one on the screen (DESIGN-mobile
// §6.2): the first row of the box's plan area is in it. The area starts after the
// dashed rule, or after the first rule when there is none.
func chatPlanMatches(plan string, upper [][]proto.ChatSpan) bool {
	texts := make([]string, len(upper))
	for i, l := range upper {
		texts[i] = chatRowText(l)
	}
	at := slices.IndexFunc(texts, func(s string) bool { return strings.Contains(s, "╌╌╌") })
	if at < 0 {
		at = slices.IndexFunc(texts, chatIsRule)
	}
	if at < 0 {
		return false
	}
	norm := func(s string) string {
		s = strings.Map(func(r rune) rune {
			switch r {
			case '*', '_', '`', '#', '>':
				return -1
			}
			return r
		}, s)
		return strings.Join(strings.Fields(s), " ")
	}
	for _, s := range texts[at+1:] {
		s = strings.TrimSpace(s)
		if s == "" || chatIsRule(s) || s == "↓" || s == "↑" {
			continue
		}
		return strings.Contains(norm(plan), norm(s))
	}
	return false
}
