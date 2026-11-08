package view

import (
	"slices"
	"strings"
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

// The Chat's model picker (ADR-0024) sets the model and the level of thinking the way
// the user would in the terminal, with /model and /effort, and only with the commands of
// these tables: an alias, never an id, follows the agent to the newest model of its
// kind, and nothing the user or the agent wrote goes into a command.
var (
	// chatModels are the aliases the picker offers, the agent's default first.
	chatModels = []string{"default", "opus", "fable", "sonnet", "haiku"}
	// chatEfforts are the levels of thinking, auto first (protocol §6.13).
	chatEfforts = []string{"auto", "low", "medium", "high", "xhigh", "max"}
)

const (
	chatModelCmd     = "/model"
	chatEffortCmd    = "/effort"
	chatUltracodeOn  = "/effort ultracode on"
	chatUltracodeOff = "/effort ultracode off"
	// chatModelMost is the most runes the picker's button shows of a model's name.
	chatModelMost = 32
)

// ChatCommandValid says whether text is one of the picker's commands: the app sends no
// other for it.
func ChatCommandValid(text string) bool {
	if text == chatUltracodeOn || text == chatUltracodeOff {
		return true
	}
	if alias, ok := strings.CutPrefix(text, chatModelCmd+" "); ok {
		return slices.Contains(chatModels, alias)
	}
	if level, ok := strings.CutPrefix(text, chatEffortCmd+" "); ok {
		return slices.Contains(chatEfforts, level)
	}
	return false
}

// chatHasPicker says whether a Chat of agent has the model picker: the commands and what
// the record says of them are the agent's (ADR-0024), Claude's for now.
func chatHasPicker(agent string) bool {
	spec, ok := proto.LookupAgent(agent)
	return ok && spec.ChatModel
}

// chatPickerCommand says whether what the box holds is one of the agent's commands the
// picker stands for. It opens the picker and goes nowhere: in the terminal it would bring
// up the agent's own picker, or a confirmation, with nothing to tell the Chat that keys
// now answer it (ADR-0024).
func chatPickerCommand(text string) bool {
	t := strings.TrimLeftFunc(text, unicode.IsSpace)
	for _, cmd := range []string{chatModelCmd, chatEffortCmd} {
		if rest, ok := strings.CutPrefix(t, cmd); ok {
			if r, _ := utf8.DecodeRuneInString(rest); rest == "" || unicode.IsSpace(r) {
				return true
			}
		}
	}
	return false
}

// chatCanSwitch says that the picker's commands can go now, as far as the view knows:
// as a send can, and the app checks again.
func chatCanSwitch(p *ChatPane) bool { return !p.Sending && chatSendRetry(p.Send) }

// chatModelName is the name a model shows by: the one the agent gave, else one made of
// its id, made safe either way.
func chatModelName(m ChatModelState) string {
	name := m.Name
	if name == "" {
		name = chatModelOfID(m.ID)
	}
	return textsafe.Line(name, chatModelMost)
}

// chatModelOfID makes a name of a Claude model's id as the agent writes its names:
// "claude-opus-5-5" is Opus 5.5, "claude-3-5-sonnet-20241022" Sonnet 3.5. An id it can't
// read shows as it is.
func chatModelOfID(id string) string {
	_, s, ok := strings.Cut(id, "claude-")
	if !ok {
		return id
	}
	suffix := ""
	if i := strings.IndexByte(s, '['); i >= 0 {
		s, suffix = s[:i], " "+s[i:]
	}
	if i := strings.IndexAny(s, "@:"); i >= 0 {
		s = s[:i]
	}
	family := ""
	var version []string
parts:
	for _, part := range strings.Split(s, "-") {
		switch {
		case part != "" && strings.Trim(part, "abcdefghijklmnopqrstuvwxyz") == "" && family == "":
			family = part
		case part != "" && len(part) <= 2 && strings.Trim(part, "0123456789") == "":
			version = append(version, part)
		case family != "":
			// A date, or a provider's revision: the name is complete.
			break parts
		}
	}
	if family == "" {
		return id
	}
	name := strings.ToUpper(family[:1]) + family[1:]
	if len(version) > 0 {
		name += " " + strings.Join(version, ".")
	}
	return name + suffix
}

// chatModelIs says whether the agent's model is of alias's kind, as its name or id says.
// The default is a choice, not a kind: nothing says the agent is on it.
func chatModelIs(m ChatModelState, alias string) bool {
	s := m.Name
	if s == "" {
		s = m.ID
	}
	return alias != chatModels[0] && strings.Contains(strings.ToLower(s), alias)
}

// chatModelLabel is what the picker calls an alias: the kinds by Anthropic's names, the
// same in every language.
func chatModelLabel(tx locales.Messages, alias string) string {
	if alias == chatModels[0] {
		return tx.ChatModelDefault()
	}
	return strings.ToUpper(alias[:1]) + alias[1:]
}

// chatEffortWord says a level of thinking.
func chatEffortWord(tx locales.Messages, level string) string {
	switch level {
	case "auto":
		return tx.ChatEffortAuto()
	case "low":
		return tx.ChatEffortLow()
	case "medium":
		return tx.ChatEffortMedium()
	case "high":
		return tx.ChatEffortHigh()
	case "xhigh":
		return tx.ChatEffortXHigh()
	case "max":
		return tx.ChatEffortMax()
	}
	return ""
}

// chatPicker builds the picker's button on the box's bar, the model and the level of
// thinking as the record says them, and the picker under it while it is open.
func chatPicker(c *ui.Context, t *theme.Tokens, m *Model, p *ChatPane, name string) {
	tx := locales.In(c.Locale())
	am := p.AgentModel
	label := chatModelName(am)
	if label == "" {
		label = tx.ChatModel()
	}
	if w := chatEffortWord(tx, am.Effort); w != "" {
		label += " · " + w
	}
	if am.Ultracode {
		label += " · " + tx.ChatUltracode()
	}
	b := ui.ButtonBase(c).Height(t.Height.Control).Shrink(1).MinWidth(0).Padding(0, theme.Space(1.5), 0, theme.Space(2.5)).
		Gap(theme.Space(1)).Radius(t.Radius.Md).AlignItems(ui.Center).Label(tx.ChatModelPicker()).
		Tooltip(tx.ChatModelPicker()).Transition(t.Motion.Colors())
	fg := t.Color.TextSecondary
	if b.Hovered() || p.pickerOpen {
		b.Background(t.Color.StateHover)
		fg = t.Color.Text
	}
	b.Children(func() {
		text(c, label, t.Type.Small, fg).FontFeatures(t.Type.Tabular...).Shrink(1).MinWidth(0)
		icon(c, icons.ChevronDown, t.Icon.Small, t.Color.TextMuted)
	})
	if b.Clicked() {
		p.pickerOpen = !p.pickerOpen
	}
	widget.Popover(c, b, &p.pickerOpen, func(panel ui.Element) { chatPickerPanel(c, t, m, p, name, panel) })
}

// chatPickerPanel builds the picker: the models, the levels and ultracode, the one the
// agent is on marked, and what choosing does to the next sessions. A choice closes it,
// and its command goes as a send would; the Chat then waits for the result (ADR-0024).
// While nothing can go it shows why, all of it disabled.
func chatPickerPanel(c *ui.Context, t *theme.Tokens, m *Model, p *ChatPane, name string, panel ui.Element) {
	tx := locales.In(c.Locale())
	am := p.AgentModel
	can := chatCanSwitch(p)
	send := func(cmd string) {
		p.pickerOpen = false
		m.do(Action{Kind: DoChatCommand, Session: name, Name: cmd})
	}
	inset := theme.Space(2.5)
	heading := func(s string) {
		text(c, s, t.Type.Caption, t.Color.TextMuted).Margin(theme.Space(2), inset, theme.Space(1), inset)
	}
	line := func() {
		ui.Box(c).Height(1).Shrink(0).Margin(theme.Space(1), theme.Space(1)).Background(t.Color.Hairline)
	}
	panel.Width(t.Layout.MenuMin + theme.Space(45)).Padding(theme.Space(1)).Children(func() {
		if !can {
			why := chatSendWord(tx, p.Send)
			if p.Send == ChatSendRunning {
				why = tx.ChatModelBusy()
			}
			para(c, why, t.Type.Small, t.Color.TextSecondary).Margin(theme.Space(2), inset, theme.Space(1), inset)
			line()
		}
		heading(tx.ChatModel())
		for _, alias := range chatModels {
			row := ui.ButtonBase(c.Key("chat-model-"+alias)).Disabled(!can).Height(t.Height.MenuRow).Shrink(0).
				Padding(0, inset).Gap(theme.Space(2.5)).Radius(t.Radius.Md).AlignItems(ui.Center).
				Label(chatModelLabel(tx, alias))
			if !can {
				row.Opacity(t.Opacity.Disabled)
			} else if row.Hovered() {
				row.Background(t.Color.StateHover)
			}
			row.Children(func() {
				text(c, chatModelLabel(tx, alias), t.Type.Body, t.Color.Text)
				if alias == chatModels[0] {
					text(c, tx.ChatModelDefaultNote(), t.Type.Small, t.Color.TextMuted).Shrink(1).MinWidth(0)
				}
				grow(c)
				check := ui.Box(c).Size(t.Icon.Medium, t.Icon.Medium).Shrink(0).TextColor(t.Color.TextSecondary)
				if chatModelIs(am, alias) {
					check.Children(func() { icons.Icon(c, icons.Check, t.Icon.Medium) })
				}
			})
			if row.Clicked() && can {
				send(chatModelCmd + " " + alias)
			}
		}
		line()
		heading(tx.ChatEffort())
		labels := make([]string, len(chatEfforts))
		for i, level := range chatEfforts {
			labels[i] = chatEffortWord(tx, level)
		}
		// At one address from frame to frame, for the indicator to slide (Segmented), and
		// set from the record each frame: a choice shows as the agent takes it.
		sel := ui.Local(panel, "chat-effort", func() int { return -1 })
		*sel = slices.Index(chatEfforts, am.Effort)
		ui.Row(c).Margin(0, inset, theme.Space(1.5), inset).Children(func() {
			seg := widget.Segmented(c, sel, labels, widget.Disabled(!can)).Label(tx.ChatEffort())
			if seg.Changed() && can && *sel >= 0 {
				send(chatEffortCmd + " " + chatEfforts[*sel])
			}
		})
		line()
		on := am.Ultracode
		ui.Column(c).Margin(theme.Space(1.5), inset, theme.Space(1.5), inset).Gap(theme.Space(.5)).Children(func() {
			sw := widget.Switch(c, &on, tx.ChatUltracode(), widget.Disabled(!can))
			if sw.Changed() && can {
				if on {
					send(chatUltracodeOn)
				} else {
					send(chatUltracodeOff)
				}
			}
			para(c, tx.ChatUltracodeNote(), t.Type.Small, t.Color.TextMuted)
		})
		line()
		para(c, tx.ChatModelSaved(), t.Type.Small, t.Color.TextMuted).Margin(theme.Space(1.5), inset, theme.Space(2), inset)
	})
}
