package view

import (
	"slices"

	"github.com/egoist/mygo/ui"

	"phroura/internal/proto"
	"phroura/internal/textsafe"
	"phroura/internal/ui/icons"
	"phroura/internal/ui/locales"
	"phroura/internal/ui/theme"
	"phroura/internal/ui/widget"
)

// agy's subagents ask the user to approve their tools in the terminal, under the
// parent's composer, which stays in use (ADR-0110 §7): the Chat, the subagents tab and
// the chip say so, and only say. Approving stays in the terminal: nothing here presses
// a key for the user.

// SetBlocked takes the subagents waiting for approval as the latest tmux snapshot
// read them off the screen, nil for none. All of it is the screen's text, untrusted.
func (p *ChatPane) SetBlocked(items []proto.PaneBlocked) {
	var out []proto.PaneBlocked
	for _, b := range proto.NormalizedBlocked(items) {
		b.Type = textsafe.Line(b.Type, proto.MaxPaneBlockedBytes)
		b.Role = textsafe.Line(b.Role, proto.MaxPaneBlockedBytes)
		b.Tool = textsafe.Line(b.Tool, proto.MaxPaneBlockedBytes)
		b.Detail = textsafe.Line(b.Detail, proto.MaxPaneBlockedDetailBytes)
		if b.Type != "" && b.Tool != "" {
			out = append(out, b)
		}
	}
	p.blocked = out
}

// Blocked are the subagents waiting for approval, for tests and the app.
func (p *ChatPane) Blocked() []proto.PaneBlocked { return p.blocked }

// chatBlockedAt is where the subagents waiting for approval are in the subagents
// tab's snapshot: by the ID of the subagent, swarm member or workflow agent each is
// of, where it is of exactly one that runs. The rest are only the session's.
type chatBlockedAt struct {
	byID      map[string]proto.PaneBlocked
	unmatched []proto.PaneBlocked
}

// blockedAt matches what waits for approval to what the snapshot says runs, by the
// type and role the screen showed (ADR-0110 §7): a subagent by its type and its role,
// a swarm member by its role and its name, a workflow's agent by its role.
func (p *ChatPane) blockedAt() chatBlockedAt {
	var out chatBlockedAt
	if len(p.blocked) == 0 {
		return out
	}
	g := &p.board.agents
	for _, b := range p.blocked {
		var ids []string
		add := func(id string) {
			if id != "" && !slices.Contains(ids, id) {
				ids = append(ids, id)
			}
		}
		for i := range g.subs {
			if s := &g.subs[i]; s.State == proto.ChatAgentRunning && s.Type == b.Type && (b.Role == "" || s.Label == b.Role) {
				add(s.ID)
			}
		}
		for i := range g.swarms {
			for k := range g.swarms[i].Members {
				mb := &g.swarms[i].Members[k]
				if mb.State != proto.ChatAgentRunning {
					continue
				}
				if b.Role != "" && b.Role == mb.Name && (b.Type == mb.Role || b.Type == "") || b.Role == "" && b.Type == mb.Role {
					add(mb.ID)
				}
			}
		}
		for i := range g.flows {
			for k := range g.flows[i].Agents {
				if a := &g.flows[i].Agents[k]; a.State == proto.ChatAgentRunning && b.Role != "" && a.Label == b.Role {
					add(a.ID)
				}
			}
		}
		if _, taken := out.byID[ids0(ids)]; len(ids) != 1 || taken {
			out.unmatched = append(out.unmatched, b)
			continue
		}
		if out.byID == nil {
			out.byID = map[string]proto.PaneBlocked{}
		}
		out.byID[ids[0]] = b
	}
	return out
}

func ids0(ids []string) string {
	if len(ids) == 0 {
		return ""
	}
	return ids[0]
}

// chatBlockedWho is what a subagent waiting for approval is called: its type and
// its role, as the screen showed them.
func chatBlockedWho(b proto.PaneBlocked) string { return chatJoin(b.Type, b.Role) }

// chatApprovalBar builds, above the Chat's box, what says that agy's subagents wait
// for the user's approval (ADR-0110 §7): the first's type, role and tool, what the
// tool is to do, and how many more wait. Approving is the terminal's: its button
// shows the terminal in the Chat's place, the user's click (invariant 4).
func chatApprovalBar(c *ui.Context, t *theme.Tokens, m *Model, p *ChatPane, name string) {
	if len(p.blocked) == 0 {
		return
	}
	tx := locales.In(c.Locale())
	b := p.blocked[0]
	title := tx.ChatApprovalTitle(chatBlockedWho(b), b.Tool)
	ui.Row(c.Key("chat-approval")).Shrink(0).Gap(t.Space(2)).AlignItems(ui.Center).Radius(t.Radius.Lg).
		Background(t.Color.Raised).Border(1, t.Color.Hairline).Padding(t.Space(2), t.Space(1.5), t.Space(2), t.Space(3.5)).
		Label(title).Children(func() {
		dot(c, 6, t.Color.AccentDot)
		ui.Column(c).Grow(1).Shrink(1).MinWidth(0).Gap(t.Space(.5)).Children(func() {
			text(c, title, t.Type.Small, t.Color.AccentInk).Shrink(1).MinWidth(0).Tooltip(title)
			var under []string
			if b.Detail != "" {
				under = append(under, b.Detail)
			}
			if n := len(p.blocked) - 1; n > 0 {
				under = append(under, tx.ChatApprovalMore(n))
			}
			if len(under) > 0 {
				line := chatJoin(under...)
				text(c, line, t.Type.Caption, t.Color.TextMuted).Font(t.Font.Mono).FontFeatures(monoFeatures(t)...).
					Shrink(1).MinWidth(0).Tooltip(line)
			}
		})
		if widget.Button(c, widget.Ghost, tx.ChatApprovalOpen(), widget.Icon(icons.SquareTerminal), widget.Compact()).Shrink(0).Clicked() {
			m.setChat(name, false)
		}
	})
}
