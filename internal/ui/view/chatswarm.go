package view

import (
	"github.com/egoist/mygo/ui"

	"phroura/internal/proto"
	"phroura/internal/ui/icons"
	"phroura/internal/ui/locales"
	"phroura/internal/ui/theme"
	"phroura/internal/ui/widget"
)

// agy's swarm (ADR-0110 §5): the conversation coordinates workers that talk on a
// board of their own. Its card stands where the call that added its first member
// is, framed as a workflow's: its title, goal and how it stands; its members; and
// the board's latest post, with the way to the whole board. As the rest of the
// snapshot, all of it is read, and Phroura writes nothing to the board.

// chatSwarmName is what a swarm goes by: its title, else the word for one.
func chatSwarmName(tx locales.Messages, sw *proto.ChatSwarm) string {
	if sw.Title != "" {
		return sw.Title
	}
	return tx.ChatItemSwarm()
}

// swarmBoardOpener opens the board of name's swarm in its subagents tab: the user's
// click (ADR-0110 §6).
func (m *Model) swarmBoardOpener(name string) func() {
	return func() { m.do(Action{Kind: DoSwarmBoardShow, Session: name, On: true}) }
}

// chatSwarmCard builds a swarm's card. Folded, its head and the board's line.
func chatSwarmCard(c *ui.Context, t *theme.Tokens, tx locales.Messages, p *ChatPane, key chatAgentsKey, sw *proto.ChatSwarm, open chatSubOpen, board func()) {
	name := chatSwarmName(tx, sw)
	card := ui.Column(c).Shrink(0).Radius(t.Radius.Lg).Border(1, t.Color.Hairline).Clip().
		Label(tx.ChatSwarmLabel(name, chatAgentStateWord(tx, sw.State, true)))
	f := p.cardFold(t, card, "swarm:"+sw.ID, p.levels.agents != ChatCardsCompact)
	card.Children(func() {
		ui.Row(c).Shrink(0).Padding(t.Space(2.5), t.Space(2), t.Space(2.5), t.Space(3)).Gap(t.Space(3)).AlignItems(ui.Center).Children(func() {
			ui.Box(c).Size(t.Chat.ChangeMark, t.Chat.ChangeMark).Shrink(0).Radius(t.Radius.Md).Background(t.Color.Raised).
				Center().Children(func() { icon(c, icons.MessagesSquare, t.Icon.Small, t.Color.TextSecondary) })
			ui.Column(c).Grow(1).Shrink(1).MinWidth(0).Gap(t.Space(.5)).Children(func() {
				text(c, name, t.Type.BodyStrong, t.Color.Text)
				if sw.Goal != "" {
					text(c, sw.Goal, t.Type.Small, t.Color.TextMuted).Tooltip(sw.Goal)
				}
			})
			chatAgentState(c, t, tx, sw.State, true, p.agents.live)
			chatCardChevron(c, t, p, &f)
		})
		foot := func() { chatSwarmFoot(c, t, tx, sw, board) }
		chatCardBody(c, card, f, foot, func() {
			if len(sw.Members) > 0 {
				chatRule(c, t)
				ui.Column(c).Shrink(0).Padding(t.Space(1), t.Space(1.5)).Children(func() {
					shown := min(len(sw.Members), max(t.Chat.AgentRows, 1))
					build := func(members []proto.ChatSwarmMember) {
						for k := range members {
							mb := &members[k]
							label := tx.ChatAgentLabel(mb.Name, chatAgentStateWord(tx, mb.State, false))
							if chatAgentLine(c.Key(mb.ID), t, tx, label, mb.Name, chatJoin(mb.Role, mb.Model), mb.State, p.agents.live, 0) {
								open(mb.ID, "")
							}
						}
					}
					build(sw.Members[:shown])
					if rest := sw.Members[shown:]; len(rest) > 0 {
						if chatRest(c, t, p.agentsMore[key], card, tx.ChatAgentsMore(len(rest)), tx.ChatAgentsLess(), func() { build(rest) }) {
							p.toggleAgentsMore(key)
						}
					}
				})
			}
			foot()
		})
	})
}

// chatSwarmFoot builds the foot of a swarm's card: the board's latest post, its
// author and first line, how many there are, and the way to the board.
func chatSwarmFoot(c *ui.Context, t *theme.Tokens, tx locales.Messages, sw *proto.ChatSwarm, board func()) {
	chatRule(c, t)
	ui.Row(c.Key("swarm-foot")).Shrink(0).Padding(t.Space(1.5), t.Space(2), t.Space(1.5), t.Space(3)).Gap(t.Space(2)).AlignItems(ui.Center).Children(func() {
		ui.Column(c).Grow(1).Shrink(1).MinWidth(0).Gap(t.Space(.5)).Children(func() {
			if last := sw.Last; last != nil {
				ui.Row(c).Shrink(0).Gap(t.Space(1.5)).AlignItems(ui.Center).Children(func() {
					text(c, last.Agent, t.Type.Small, t.Color.TextSecondary).Shrink(0)
					if last.Text != "" {
						text(c, last.Text, t.Type.Small, t.Color.TextMuted).Shrink(1).MinWidth(0).Tooltip(last.Text)
					}
				})
			}
			count := tx.ChatSwarmPosts(sw.Posts)
			if sw.Posts == 0 {
				count = tx.ChatSwarmNoPosts()
			}
			text(c, count, t.Type.Caption, t.Color.TextMuted).FontFeatures(t.Type.Tabular...)
		})
		if b := widget.Button(c, widget.Ghost, tx.ChatSwarmBoardOpen(), widget.Icon(icons.MessagesSquare), widget.Compact()).Shrink(0); b.Clicked() && board != nil {
			board()
		}
	})
}
