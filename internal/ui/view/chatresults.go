package view

import (
	"slices"
	"strconv"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/egoist/mygo/ui"

	"phroura/internal/proto"
	"phroura/internal/ui/icons"
	"phroura/internal/ui/locales"
	"phroura/internal/ui/theme"
	"phroura/internal/ui/widget"
)

// A native subagent's or a workflow's notice brings back what it reported: a card
// of that where the notice is (ADR-0046, DESIGN §9.20). Its frame and head are
// those of a delegation's result card; with no contract to tell apart from what it
// claims, its body is the result alone. A subagent's result is its last reply, in
// Markdown; a workflow's is what its script returned, as an outline of its JSON.

// chatNativeResult builds the card of what a native subagent or a workflow reported,
// as its notice it says, sub and flow it as the snapshot knows them.
func chatNativeResult(c *ui.Context, t *theme.Tokens, m *Model, p *ChatPane, name string, it *ChatItem, sub *proto.ChatSubagent, flow *proto.ChatWorkflow) {
	tx := locales.In(c.Locale())
	task := ChatTask(it)
	who, about, mark := it.Text, "", icons.Bot
	switch {
	case sub != nil:
		who, about = chatSubagentName(tx, sub)
	case flow != nil:
		mark, who = icons.Workflow, flow.Name
		if who == "" {
			who = tx.ChatItemWorkflow()
		}
	}
	word, col, failed := chatTaskStateWord(t, tx, task.Status, flow != nil)
	markCol := t.Color.TextSecondary
	if failed {
		mark, markCol = icons.CircleX, col
	}
	key := strconv.FormatInt(it.Key().Offset, 10) + ":" + strconv.Itoa(it.Key().Index)
	ui.Column(c.Key("result")).Shrink(0).Padding(0, 0, t.Space(2), 0).Children(func() {
		card := ui.Column(c).Shrink(0).Radius(t.Radius.Lg).Border(1, t.Color.Hairline).Clip().Label(tx.ChatResultLabel(who, word))
		// Folded, its head and a workflow's phases (ADR-0060).
		f := p.cardFold(t, card, "native:"+key, p.levels.agents != ChatCardsCompact)
		card.Children(func() {
			ui.Row(c).Shrink(0).AlignItems(ui.Center).Children(func() {
				// A subagent's head shows its record; the chevron, outside it, folds the card.
				var head ui.Element
				if sub != nil {
					head = ui.ButtonBase(c).Tooltip(tx.ChatSubOpen())
				} else {
					head = ui.Row(c)
				}
				head.Grow(1).Shrink(1).MinWidth(0).Padding(t.Space(2.5), t.Space(3)).Gap(t.Space(3)).AlignItems(ui.Center)
				if task.Result != "" {
					head.Padding(t.Space(2.5), t.Space(1.5), t.Space(2.5), t.Space(3))
				}
				if sub != nil && (head.Hovered() || head.Focused()) {
					head.Background(t.Color.StateHover)
				}
				if sub != nil && head.Clicked() {
					m.chatSubOpener(name)(sub.ID, "")
				}
				head.Children(func() {
					chatCardMark(c, t, mark, markCol)
					ui.Column(c).Grow(1).Shrink(1).MinWidth(0).Gap(t.Space(.5)).Children(func() {
						text(c, who, t.Type.BodyStrong, t.Color.Text)
						if line := chatJoin(about, chatResultUsage(c, tx, task, flow)); line != "" {
							text(c, line, t.Type.Small, t.Color.TextMuted).FontFeatures(t.Type.Tabular...).Tooltip(line)
						}
					})
					ui.Row(c).Shrink(0).Gap(t.Space(1.5)).AlignItems(ui.Center).Children(func() {
						if failed {
							icon(c, icons.CircleX, t.Icon.Small, col)
						}
						text(c, word, t.Type.Small, col)
					})
				})
				// Nothing to fold, nothing to fold it with.
				if task.Result != "" {
					ui.Box(c).Shrink(0).Margin(0, t.Space(2), 0, t.Space(1.5)).Children(func() { chatCardChevron(c, t, p, &f) })
				}
			})
			if flow != nil {
				chatResultPhases(c, t, tx, flow, failed)
			}
			if task.Result == "" {
				return
			}
			chatCardBody(c, card, f, nil, func() { chatNativeResultBody(c, t, m, p, name, card, it, task, sub, flow, key) })
		})
	})
}

// chatNativeResultBody builds the result a card holds under its head, open: a
// subagent's reply, a workflow's outline, and the button to all of a workflow's.
func chatNativeResultBody(c *ui.Context, t *theme.Tokens, m *Model, p *ChatPane, name string, card ui.Element, it *ChatItem, task proto.ChatTask, sub *proto.ChatSubagent, flow *proto.ChatWorkflow, key string) {
	tx := locales.In(c.Locale())
	chatRule(c, t)
	result := task.Result
	if task.ResultTruncated {
		result += "…"
	}
	// A workflow's result is its script's JSON; so may be one whose run the
	// snapshot lost. A subagent's is its reply, in Markdown, as is what isn't
	// JSON, or breaks off before any of it can show.
	v := p.resultView(it, result)
	if sub == nil && len(v.rows) > 0 {
		chatResultOutline(c, t, p, card, "outline:"+key, v)
	} else {
		chatResultReply(c, t, m, p, name, card, v, "reply:"+key, result)
	}
	if flow != nil && flow.File != "" {
		ui.Row(c).Shrink(0).Padding(0, t.Space(2), t.Space(2), t.Space(2)).Justify(ui.End).Children(func() {
			if widget.Button(c, widget.Ghost, tx.ChatResultFull(), widget.Compact()).Clicked() {
				m.do(Action{Kind: DoOpenPath, Path: flow.File})
			}
		})
	}
}

// chatResultUsage is what a result's card says it took: a workflow's totals as its
// summary has them, else the notice's tokens, tool calls and time, after the count
// of a workflow's agents.
func chatResultUsage(c *ui.Context, tx locales.Messages, task proto.ChatTask, flow *proto.ChatWorkflow) string {
	if flow != nil {
		if total := chatWorkflowTotal(c, tx, flow, flow.State != proto.ChatAgentRunning); total != "" {
			return total
		}
	}
	var parts []string
	if flow != nil && len(flow.Agents) > 0 {
		parts = append(parts, tx.ChatWorkflowPhaseAgents(len(flow.Agents)))
	}
	if task.Tokens > 0 {
		parts = append(parts, tx.ChatWorkflowTokens(chatTokens(tx, c.Locale(), task.Tokens)))
	}
	if task.ToolUses > 0 {
		parts = append(parts, tx.ChatWorkflowCalls(task.ToolUses))
	}
	if task.DurationMs > 0 {
		parts = append(parts, chatSpan(tx, time.Duration(task.DurationMs)*time.Millisecond))
	}
	return strings.Join(parts, " · ")
}

// chatResultPhases builds the line of a workflow's phases on its result card, each
// with how many agents it ran, and how many of them failed; and the error a failed
// workflow ended on. Nothing when the snapshot has neither.
func chatResultPhases(c *ui.Context, t *theme.Tokens, tx locales.Messages, w *proto.ChatWorkflow, failed bool) {
	var heads []chatFlowRow
	for _, r := range chatWorkflowRows(w) {
		if r.agent < 0 && r.started > 0 {
			heads = append(heads, r)
		}
	}
	bad := 0
	for _, a := range w.Agents {
		if a.State == proto.ChatAgentFailed {
			bad++
		}
	}
	errText := ""
	if failed {
		errText = w.Error
	}
	if len(heads) == 0 && bad == 0 && errText == "" {
		return
	}
	chatRule(c, t)
	ui.Column(c).Shrink(0).Padding(t.Space(2), t.Space(3)).Gap(t.Space(1)).Children(func() {
		if len(heads) > 0 || bad > 0 {
			ui.Row(c).Shrink(0).Gap(t.Space(3)).AlignItems(ui.Center).Children(func() {
				ui.Row(c).Grow(1).Shrink(1).MinWidth(0).Wrap().Gap(t.Space(1)).AlignItems(ui.Center).Children(func() {
					for i, h := range heads {
						if i > 0 {
							icon(c, icons.ChevronRight, t.Icon.Small, t.Color.TextMuted)
						}
						text(c, h.phase+" "+strconv.Itoa(h.started), t.Type.Caption, t.Color.TextMuted).FontFeatures(t.Type.Tabular...)
					}
				})
				if bad > 0 {
					text(c, tx.ChatResultFailedAgents(bad), t.Type.Caption, t.Color.Danger).Shrink(0)
				}
			})
		}
		if errText != "" {
			para(c, errText, t.Type.Small, t.Color.Danger).Selectable()
		}
	})
}

// chatResultReply builds what a subagent reported: Markdown, as the agent's replies
// are, in a card's Small, Chat.ResultLines lines tall until opened, the rest faded
// out under its edge.
func chatResultReply(c *ui.Context, t *theme.Tokens, m *Model, p *ChatPane, name string, card ui.Element, r *chatResultView, key, result string) {
	tx := locales.In(c.Locale())
	ui.Column(c).Shrink(0).Padding(t.Space(2.5), t.Space(3), t.Space(1), t.Space(3)).Children(func() {
		chatMdFold(c, t, p, card, &r.mdText, key, result, max(t.Chat.ResultLines, 1), tx.ChatResultMore(), tx.ChatFoldLess(),
			func(url string) { m.chatLink(p, name, result, url) })
	})
}

// chatMdFold builds Markdown on a card (ADR-0107): in the card's Small, lines lines
// tall until opened under a row that says more or less, the rest faded out under its
// edge; or its source, as the user chose with the button that comes up at its corner
// as the pointer is on it; or as its text when it cannot show as Markdown. key keeps
// what the user chose; card scrolls into view as it opens.
func chatMdFold(c *ui.Context, t *theme.Tokens, p *ChatPane, card ui.Element, d *mdText, key, s string, lines int, more, less string, link func(string)) {
	tx := locales.In(c.Locale())
	k := t.Chat.ResultMarkdown
	clamp := t.Type.Small.Size * k.LineHeight * float32(lines)
	open := p.delsOpen[key]
	why := mdWhy(tx, d.blocked(s))
	wrap := ui.Column(c.Key(key)).Shrink(0)
	hover := wrap.Hovered()
	progress := wrap.AnimateTo("open", chatB2F(open), ui.Animation{Duration: t.Motion.Base.Duration, Ease: t.Motion.Base.Ease})
	// How tall it all is, as the last frame laid it out: until one did, a guess by
	// its lines.
	full := ui.Local(wrap, "full", func() float32 { return 0 })
	laid := ui.Local(wrap, "laid", func() bool { return false })
	long := *full > clamp+1
	if *full == 0 {
		long = chatResultLong(s, lines)
	}
	wrap.Children(func() {
		clip := ui.Column(c).Shrink(0)
		var inner ui.Element
		clip.Children(func() {
			inner = ui.Column(c).Shrink(0)
			inner.Children(func() {
				if why != "" {
					para(c, s, t.Type.Small, t.Color.TextSecondary).Selectable()
					return
				}
				mdView(c, t, d, s, d.Source, k, t.Color.TextSecondary, link)
			})
			// The text fades out under the fold's edge, not over the row that opens it.
			if long && progress < .5 {
				ui.Box(c.Key("fade")).Absolute().Left(0).Right(0).Bottom(0).Height(min(t.Chat.FadeHeight, clamp/2)).
					Gradient(t.Chat.FadeClear, t.Chat.Fade, 180).PassThrough()
			}
		})
		// What it decides is drawn again with what it measured: once laid out, and
		// as that changes.
		if h := inner.LayoutBounds().H; h != *full || h == 0 && !*laid {
			*full, *laid = h, true
			c.After(time.Millisecond)
		}
		if long {
			if progress < 1 {
				h := clamp
				if *full > clamp {
					h += (*full - clamp) * progress
				}
				clip.ClipY().Height(h)
			}
			if chatResultToggle(c, t, card, open, progress, more, less) {
				p.toggleDelegationOpen(key)
			}
		}
		// The button between its preview and its source, over its corner while the
		// pointer is on it, as a code block's copy button is: last, for what comes
		// and goes with the pointer not to move what is before it.
		if hover && why == "" {
			ui.Box(c.Key("flip")).Absolute().Top(0).Right(0).Children(func() { mdFlip(c, d, why, widget.Compact()) })
		}
	})
}

// chatResultLong guesses that a result takes more than lines lines, as
// chatFoldText does: more lines than that, or more text than they hold.
func chatResultLong(s string, lines int) bool {
	return strings.Count(s, "\n") >= lines || utf8.RuneCountInString(s) > lines*80
}

// chatResultToggle builds the row under a folded result that opens and closes it,
// its chevron turning with progress, and reports that it was clicked. card scrolls
// into view as the result opens.
func chatResultToggle(c *ui.Context, t *theme.Tokens, card ui.Element, open bool, progress float32, more, less string) bool {
	label := more
	if open {
		label = less
	}
	reveal := ui.Local(card, "reveal", func() bool { return false })
	if *reveal {
		card.ScrollIntoView()
		*reveal = progress < 1
	}
	row := chatChangeRow(c, t).Label(label).Role(ui.RoleDisclosure).Expanded(open)
	clicked := row.Clicked()
	if clicked {
		*reveal = !open
		// The fold moves from the next frame, which nothing else may ask for.
		c.After(time.Millisecond)
	}
	row.Children(func() {
		text(c, label, t.Type.Small, t.Color.TextMuted).Shrink(1).MinWidth(0)
		ui.Box(c).Shrink(0).TextColor(t.Color.TextMuted).Children(func() {
			icons.Icon(c, icons.ChevronDown, t.Icon.Small).Rotate(180 * progress)
		})
	})
	return clicked
}

// chatResultOutline builds what a workflow returned: as the outline of its JSON
// (ADR-0046), Chat.ResultRows rows of it until opened, each value on a line of its
// own; opened, all of it, long values wrapped. It opens as well when its rows are
// few but a value of them is longer than its line.
func chatResultOutline(c *ui.Context, t *theme.Tokens, p *ChatPane, card ui.Element, key string, v *chatResultView) {
	tx := locales.In(c.Locale())
	rows, cut := v.rows, v.cut
	n := min(max(t.Chat.ResultRows, 1), len(rows))
	opens := len(rows) > n || slices.ContainsFunc(rows, chatOutlineWraps)
	ui.Column(c.Key(key)).Shrink(0).Padding(t.Space(2.5), t.Space(3), t.Space(1), t.Space(3)).Children(func() {
		open := opens && p.delsOpen[key]
		build := func(rows []chatOutlineRow) {
			for _, r := range rows {
				chatOutlineLine(c, t, r, open)
			}
		}
		build(rows[:n])
		mark := func() {
			if cut {
				mono(c, t, "…", t.Type.Small, t.Color.TextMuted)
			}
		}
		if len(rows) == n {
			mark()
		}
		if opens && chatRest(c, t, open, card, tx.ChatResultMore(), tx.ChatFoldLess(), func() {
			build(rows[n:])
			if len(rows) > n {
				mark()
			}
		}) {
			p.toggleDelegationOpen(key)
		}
	})
}

// chatOutlineWraps says that a row's value takes more than its line: a string of
// more than one, or one long enough that the card's width may cut it. Open, it
// wraps.
func chatOutlineWraps(r chatOutlineRow) bool {
	return strings.Contains(r.value, "\n") || utf8.RuneCountInString(r.value) > 40
}

// chatOutlineLine builds a row of an outline: its indent, dash and key muted, its
// value after them; a string's first line while folded, all of it wrapped once open.
func chatOutlineLine(c *ui.Context, t *theme.Tokens, r chatOutlineRow, open bool) {
	lead := chatOutlineLead(r)
	ui.Row(c).Shrink(0).AlignItems(ui.Start).Children(func() {
		if lead != "" {
			mono(c, t, lead, t.Type.Small, t.Color.TextMuted).Shrink(0)
		}
		if r.value == "" {
			return
		}
		if open && chatOutlineWraps(r) {
			para(c, chatOutlineValue(r, false), t.Type.Small, t.Color.TextSecondary).Font(t.Font.Mono).FontFeatures(monoFeatures(t)...).
				Grow(1).Shrink(1).MinWidth(0).Selectable()
			return
		}
		mono(c, t, chatOutlineValue(r, true), t.Type.Small, t.Color.TextSecondary).Shrink(1).MinWidth(0)
	})
}

// chatResultView is what the list keeps of a result it has shown, worked out as it
// first shows: as Markdown, as chatReplyView is for a reply; as the outline of its
// JSON, rows none when it is none or shows nothing before it breaks off.
type chatResultView struct {
	chatReplyView
	rows []chatOutlineRow
	cut  bool
}

// resultView is the view of the result of the notice it, which result is.
func (p *ChatPane) resultView(it *ChatItem, result string) *chatResultView {
	key := it.Key()
	r := p.results[key]
	if r == nil {
		r = &chatResultView{}
		if rows, cut, ok := chatOutline(result); ok {
			r.rows, r.cut = rows, cut
		}
		if p.results == nil {
			p.results = map[ChatKey]*chatResultView{}
		}
		p.results[key] = r
	}
	return r
}
