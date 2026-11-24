package view

import (
	"slices"
	"time"

	"github.com/egoist/mygo/ui"

	"phroura/internal/proto"
	"phroura/internal/textsafe"
	"phroura/internal/ui/icons"
	"phroura/internal/ui/locales"
	"phroura/internal/ui/theme"
	"phroura/internal/ui/widget"
)

// The message board of the conversation's swarm (ADR-0110 §6) shows in the session's
// subagents tab in place of its list, as the user opens it from the swarm's row or
// card. It is only read: Phroura writes nothing to the board, and agy's own board
// takes no posts either. Its posts come from a subscription of their own (protocol
// §6.38), all of their text the agents', cleaned here.

// SwarmBoard is the board a session's subagents tab shows: the posts the app holds of
// it, oldest first.
type SwarmBoard struct {
	// Phase is ChatLoading till the first posts come, ChatGone once the server said
	// that the board can't be read.
	Phase ChatPhase
	// More is how many older posts the board has before the first held, and Paging
	// says that some are on their way. Live says that a subscription stands behind
	// it: without one it is as it was last told.
	More   int
	Paging bool
	Live   bool
	posts  []proto.SwarmPost
	md     map[int64]*mdText
	list   ui.ListState
}

// swarmPostsSafe cleans what the server sent for the list: the author's name to a
// line, the text to what may show.
func swarmPostsSafe(posts []proto.SwarmPost) []proto.SwarmPost {
	out := make([]proto.SwarmPost, 0, len(posts))
	for _, p := range posts {
		p.Agent = textsafe.Line(p.Agent, proto.MaxSwarmPostAgentBytes)
		p.Kind = textsafe.Line(p.Kind, 32)
		p.Text = textsafe.Block(p.Text, proto.MaxSwarmPostTextBytes)
		out = append(out, p)
	}
	return out
}

// Reset takes the latest posts in place of what the board held, more older ones
// left out.
func (b *SwarmBoard) Reset(posts []proto.SwarmPost, more int) {
	b.posts, b.More, b.Phase, b.Paging = swarmPostsSafe(posts), max(more, 0), ChatLive, false
	b.md = nil
}

// swarmBoardMost is how many posts a board holds: past it the oldest go, and count
// as older ones to ask for again.
const swarmBoardMost = 1000

// Append takes posts that follow what the board holds; one it holds already goes.
func (b *SwarmBoard) Append(posts []proto.SwarmPost) {
	last := b.Last()
	for _, p := range swarmPostsSafe(posts) {
		if p.Seq > last {
			b.posts, last = append(b.posts, p), p.Seq
		}
	}
	if over := len(b.posts) - swarmBoardMost; over > 0 {
		for _, p := range b.posts[:over] {
			delete(b.md, p.Seq)
		}
		b.posts = slices.Clone(b.posts[over:])
		b.More += over
	}
	b.Phase = ChatLive
}

// Prepend takes older posts before what the board holds, more older still.
func (b *SwarmBoard) Prepend(posts []proto.SwarmPost, more int) {
	first := b.First()
	older := slices.DeleteFunc(swarmPostsSafe(posts), func(p proto.SwarmPost) bool { return first > 0 && p.Seq >= first })
	b.posts, b.More, b.Paging = append(older, b.posts...), max(more, 0), false
}

// First is the seq of the oldest post held, Last of the newest, 0 with none.
func (b *SwarmBoard) First() int64 {
	if len(b.posts) == 0 {
		return 0
	}
	return b.posts[0].Seq
}

func (b *SwarmBoard) Last() int64 {
	if len(b.posts) == 0 {
		return 0
	}
	return b.posts[len(b.posts)-1].Seq
}

// Posts are what the board holds, for tests and the app.
func (b *SwarmBoard) Posts() []proto.SwarmPost { return b.posts }

// postMd is what a post's Markdown keeps between frames.
func (b *SwarmBoard) postMd(seq int64) *mdText {
	if b.md == nil {
		b.md = map[int64]*mdText{}
	}
	d := b.md[seq]
	if d == nil {
		d = &mdText{}
		b.md[seq] = d
	}
	return d
}

// swarmCoordinator is the name the coordinator posts by (agy's members.json).
const swarmCoordinator = "coordinator"

// swarmOfPane is the swarm the board is of, as a snapshot says it: the subagents
// tab's, else the Chat's; nil while neither does.
func swarmOfPane(p *ChatPane) *proto.ChatSwarm {
	for _, g := range []*chatAgents{&p.board.agents, &p.agents} {
		if len(g.swarms) > 0 {
			return &g.swarms[0]
		}
	}
	return nil
}

// agentsSwarmBoard builds, in a session's subagents tab, the board of its
// conversation's swarm (ADR-0110 §6): a bar that leads back to the list and says
// whose board it is, and its posts, oldest first, in the Chat's font and zoom. It
// follows new posts while it shows the last, and stops as the user scrolls up, as
// the Chat does; Esc goes back.
func agentsSwarmBoard(c *ui.Context, wt *theme.Tokens, m *Model, a *AgentsTab, main *ChatPane) {
	tx := locales.In(c.Locale())
	name := a.Session
	bd := main.SwarmBoard
	t := m.chatTokens(wt)
	root := ui.Themed(c.Key("swarm-board:"+name), &t.UI).Background(ui.Transparent).Grow(1).Shrink(1).MinHeight(0).
		HandleInput(m.zoomGesture(ZoomChat))
	if root.FocusWithin() {
		m.zoomFocus = ZoomChat
	}
	back := func() { m.do(Action{Kind: DoSwarmBoardShow, Session: name}) }
	sw := swarmOfPane(main)
	root.Children(func() {
		swarmBoardBar(c, t, tx, sw, back)
		switch {
		case bd.Phase == ChatGone:
			empty(c, t, icons.MessagesSquare, tx.SwarmBoardGoneTitle(), tx.SwarmBoardGoneDesc(), tx.AgentsBack(), back)
			return
		case len(bd.posts) == 0 && bd.Phase == ChatLoading:
			ui.Column(c).Fill().Center().Children(func() { text(c, tx.SwarmBoardLoading(), t.Type.Small, t.Color.TextMuted) })
			return
		case len(bd.posts) == 0:
			empty(c, t, icons.MessagesSquare, tx.ChatSwarmNoPosts(), "", "", nil)
			return
		}
		// The way to older posts is the list's first row while there are some.
		older := 0
		if bd.More > 0 {
			older = 1
		}
		bd.list.FollowEnd = true
		bd.list.Key = func(i int) any {
			if i < older {
				return "older"
			}
			return bd.posts[i-older].Seq
		}
		list := ui.List(c, &bd.list, older+len(bd.posts), func(i int) {
			if i < older {
				swarmBoardOlder(c, t, tx, m, bd, name)
				return
			}
			swarmPostView(c, t, tx, m, main, name, bd, i-older)
		}).Grow(1).Shrink(1).MinHeight(0).Padding(t.Space(3), 0).Focusable().FocusRing(false).Label(tx.SwarmBoardList())
		if list.Shortcut(0, ui.KeyEscape) {
			back()
		}
	})
}

// swarmBoardBar builds the bar over the board: back to the list, and whose board it
// is, with how many posts it has.
func swarmBoardBar(c *ui.Context, t *theme.Tokens, tx locales.Messages, sw *proto.ChatSwarm, back func()) {
	ui.Row(c.Key("swarm-board-bar")).Shrink(0).Justify(ui.Center).Padding(t.Space(1.5), t.Chat.Inset).Children(func() {
		ui.Row(c).Grow(1).Shrink(1).MinWidth(0).MaxWidth(chatWidth(c, t)).Gap(t.Space(2)).AlignItems(ui.Center).Children(func() {
			b := widget.Button(c, widget.Ghost, tx.AgentsBack(), widget.Icon(icons.ArrowLeft), widget.Compact()).
				Shrink(0).Margin(0, 0, 0, -t.Space(1.5))
			if b.Clicked() {
				back()
			}
			ui.Box(c).Width(1).Height(t.Icon.Small).Shrink(0).Background(t.Color.Hairline)
			icon(c, icons.MessagesSquare, t.Icon.Small, t.Color.TextMuted)
			text(c, tx.AgentsBoard(), t.Type.Small, t.Color.Text).Shrink(0)
			if sw != nil {
				title := chatSwarmName(tx, sw)
				text(c, title, t.Type.Caption, t.Color.TextMuted).Shrink(1).MinWidth(0).Tooltip(title)
				grow(c)
				text(c, tx.ChatSwarmPosts(sw.Posts), t.Type.Small, t.Color.TextMuted).Shrink(0).FontFeatures(t.Type.Tabular...)
			}
		})
	})
	ui.Box(c).Height(1).Shrink(0).Background(t.Color.Hairline)
}

// swarmBoardOlder builds the row that asks for older posts, or says that they are
// on their way.
func swarmBoardOlder(c *ui.Context, t *theme.Tokens, tx locales.Messages, m *Model, bd *SwarmBoard, name string) {
	ui.Row(c).Justify(ui.Center).Padding(0, t.Chat.Inset, t.Space(2), t.Chat.Inset).Children(func() {
		if bd.Paging {
			widget.Spinner(c, t.Icon.Small, t.Color.TextMuted, time.Time{}, false)
			return
		}
		if widget.Button(c, widget.Ghost, tx.SwarmBoardOlder(bd.More), widget.Compact()).Clicked() {
			m.do(Action{Kind: DoSwarmHistory, Session: name})
		}
	})
}

// swarmPostView builds a post: its author, the coordinator marked, and when, over
// its text as Markdown in the size of a subagent's result. An @name in it stays as
// written.
func swarmPostView(c *ui.Context, t *theme.Tokens, tx locales.Messages, m *Model, main *ChatPane, name string, bd *SwarmBoard, i int) {
	post := &bd.posts[i]
	ui.Row(c).Justify(ui.Center).Padding(t.Space(2.5), t.Chat.Inset).Children(func() {
		ui.Column(c).Grow(1).Shrink(1).MinWidth(0).MaxWidth(chatWidth(c, t)).Gap(t.Space(1)).Children(func() {
			ui.Row(c).Shrink(0).Gap(t.Space(1.5)).AlignItems(ui.Center).Children(func() {
				text(c, post.Agent, t.Type.BodyStrong, t.Color.Text).Shrink(1).MinWidth(0)
				if post.Agent == swarmCoordinator {
					ui.Box(c).Shrink(0).Padding(0, t.Space(1.5)).Radius(t.Radius.Sm).Background(t.Color.Raised).Children(func() {
						text(c, tx.SwarmCoordinator(), t.Type.Caption, t.Color.TextMuted)
					})
				}
				grow(c)
				if at, ok := proto.ParseChatAgentTime(post.Time); ok {
					text(c, agentsAgo(c, tx, at), t.Type.Caption, t.Color.TextMuted).Shrink(0)
				}
			})
			s := post.Text
			mdView(c, t, bd.postMd(post.Seq), s, false, t.Chat.ResultMarkdown, t.Color.TextSecondary, func(url string) { m.chatLink(main, name, s, url) })
		})
	})
}
