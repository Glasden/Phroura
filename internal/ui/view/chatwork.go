package view

import (
	"strconv"
	"strings"
	"time"

	"github.com/egoist/mygo/ui"

	"phroura/internal/proto"
	"phroura/internal/textsafe"
	"phroura/internal/ui/icons"
	"phroura/internal/ui/locales"
	"phroura/internal/ui/theme"
	"phroura/internal/ui/widget"
)

// A turn's work folds in two levels (ADR-0026): its line opens on what the agent
// said between its segments and a line for each segment, and a segment's line on a
// line for each thought and tool call, each of which opens on what it holds.

// chatDisclosure is what chatDisclose builds a fold of: its line and what it holds.
type chatDisclosure struct {
	// label names the line for assistive technology, and the tests.
	label string
	open  bool
	// head builds the line's content, given how far the fold is open (0 to 1, as it
	// moves) and whether the pointer or the keyboard is on its line.
	head func(progress float32, near bool)
	body func()
	// indent is how far what it holds lies in from its line.
	indent float32
	// rule draws a hairline under the line, over what it holds: a turn's line, which
	// stands between the message and the reply.
	rule bool
	// under builds what stays under the line, open or not, over what it holds: the
	// images a segment's calls read (ADR-0039). nil for nothing.
	under func()
}

// chatDisclose builds a fold: a line that opens and closes it on a click or Enter,
// and under it what it holds, growing into view and back over Motion.Base, at once
// where motion is reduced (S14). What the user opens comes into view as it grows,
// the list scrolling as little as shows it, its line at the top where it is taller
// than the list (ADR-0028). It returns whether the user opened or closed it, the
// caller keeping that: the fold holds no state of its own, as list rows come and go.
func chatDisclose(c *ui.Context, t *theme.Tokens, d chatDisclosure) (toggled bool) {
	open := d.open
	fold := ui.Column(c).Shrink(0)
	fold.Children(func() {
		h := ui.Row(c).Height(t.Chat.Line).Shrink(0).Margin(0, 0, 0, -t.Space(1.5)).Padding(0, t.Space(1.5)).
			Gap(t.Space(1.5)).AlignItems(ui.Center).Radius(t.Radius.Sm).Focusable().Label(d.label).Role(ui.RoleDisclosure)
		if h.Clicked() || h.Shortcut(0, ui.KeyEnter) {
			toggled, open = true, !open
		}
		// reveal: the user opened it, and it is still growing. Only then: in every
		// frame, the user couldn't scroll it away; and what opens by itself, as the
		// turn that runs, moves nothing.
		reveal := ui.Local(h, "reveal", func() bool { return false })
		if toggled {
			*reveal = open
		}
		h.Expanded(open)
		near := h.Hovered() || h.Focused()
		if near {
			h.Background(t.Color.StateHover)
		}
		p := h.AnimateTo("open", chatB2F(open), ui.Animation{Duration: t.Motion.Base.Duration, Ease: t.Motion.Base.Ease})
		h.Children(func() { d.head(p, near) })
		if d.rule {
			ui.Box(c).Height(1).Shrink(0).Background(t.Color.Hairline)
		}
		if d.under != nil {
			d.under()
		}
		if !open && p == 0 {
			return
		}
		clip := ui.Column(c).Shrink(0)
		var inner ui.Element
		clip.Children(func() {
			inner = ui.Column(c).Shrink(0).Padding(t.Space(.5), 0, t.Space(1), d.indent)
			inner.Children(d.body)
		})
		if p < 1 {
			// The height it had in the last frame, which is 0 as it starts to open.
			clip.ClipY().Height(p * inner.LayoutBounds().H)
		}
		if *reveal {
			// The whole fold, its line with it, as it is in this frame: the last
			// frame of its growing shows it whole.
			fold.ScrollIntoView()
			*reveal = p < 1
		}
		if !open && inner.FocusWithin() {
			// It folds away with the keyboard in it, as a turn's work folds as the
			// turn ends: its line takes it, where it was, not the box or nothing.
			h.Focus()
		}
	})
	return toggled
}

func chatB2F(b bool) float32 {
	if b {
		return 1
	}
	return 0
}

// chatChevron is a fold's chevron, turned as far as the fold is open: from right to
// down, or for a turn's line, whose chevron follows its text, from down to up.
func chatChevron(c *ui.Context, t *theme.Tokens, progress float32, after bool) {
	n, turn := icons.ChevronRight, 90*progress
	if after {
		n, turn = icons.ChevronDown, 180*progress
	}
	ui.Box(c).Shrink(0).TextColor(t.Color.TextMuted).Children(func() {
		icons.Icon(c, n, t.Icon.Small).Rotate(turn)
	})
}

// chatToggle keeps that the user opened or closed a fold of turn ti's work: the turn
// won't fold by itself as it ends, and the list stays where it is while the fold
// moves, its line under the pointer (S14), but for what it scrolls to show of it
// (chatDisclose). At the end of the list, with the turn's work its last row, the list
// keeps following instead (ADR-0028): what opens there grows up into view all the
// same, and the list, still at its end, follows what comes next. Shown only as far
// as its fold, it would stop short of the end by its padding, under the button back
// to the latest.
func (p *ChatPane) chatToggle(c *ui.Context, t *theme.Tokens, ti int) {
	if p.touched == nil {
		p.touched = map[ChatKey]bool{}
	}
	p.touched[p.turns[ti].key(p.items)] = true
	if n := len(p.entries); n > 0 && p.entries[n-1].kind == chatEntryWork && p.entries[n-1].turn == ti && p.list.AtEnd() {
		return
	}
	p.followAt = c.Now().Add(t.Motion.Base.Duration)
	c.After(t.Motion.Base.Duration)
}

// lastRuns says that the record's last turn has not ended: what the end of the list
// shows is still growing, as far as the record knows.
func (p *ChatPane) lastRuns() bool {
	return len(p.turns) > 0 && p.turns[len(p.turns)-1].state == chatTurnRunning
}

// workOpen says whether turn t's work shows open: as the user left it, else open
// while the turn runs and folded once it ended.
func (p *ChatPane) workOpen(t *chatTurn) bool {
	if open, ok := p.work[t.key(p.items)]; ok {
		return open
	}
	return t.state == chatTurnRunning
}

// settle folds the work of the turn that ran as it ends, unless the user opened or
// closed anything of it, or reads elsewhere in the list (ADR-0026): what they read
// would go from under them (S14 case E). Those turns stay open.
func (p *ChatPane) settle() {
	var live ChatKey
	on := false
	for i := len(p.turns) - 1; i >= 0; i-- {
		if t := &p.turns[i]; t.hasWork() {
			if t.state == chatTurnRunning {
				live, on = t.key(p.items), true
			}
			break
		}
	}
	if p.liveOn && (!on || live != p.live) {
		if _, chosen := p.work[p.live]; !chosen && (p.touched[p.live] || !p.list.AtEnd()) {
			if p.work == nil {
				p.work = map[ChatKey]bool{}
			}
			p.work[p.live] = true
		}
	}
	p.live, p.liveOn = live, on
}

// chatRuns says that the session's agent is at work by its hook, for what moves in
// a running turn: its spinners and its time. The record alone says that a turn runs
// (ADR-0026), but an agent gone with a turn not ended would spin for ever.
func (m *Model) chatRuns(name string) bool {
	s, ok := m.session(name)
	return ok && (s.State == widget.SessionRunning || s.State == widget.SessionWaiting)
}

// chatWork builds the work of turn ti: its line, saying how it went, and under it,
// open, what the agent said and did.
func chatWork(c *ui.Context, t *theme.Tokens, m *Model, p *ChatPane, name string, ti int) {
	tr := &p.turns[ti]
	if !tr.hasWork() {
		chatWorkLine(c, t, p, tr, false)
		return
	}
	tx := locales.In(c.Locale())
	running := tr.state == chatTurnRunning
	moving := running && m.chatRuns(name)
	line := chatTurnLine(c, tx, p, tr, moving)
	open := p.workOpen(tr)
	// Folded, the work keeps the images it read in sight, all of them under its line
	// (ADR-0039); open, each segment's are under the segment's.
	// So it does the subagents and the workflows it started, which mostly outlast
	// it (ADR-0044).
	var under func()
	if !open {
		var refs []chatImageRef
		if m.Settings.ChatImages {
			refs = p.segmentImages(tr.from, tr.tail)
		}
		subs, flows := p.agentsShownIn(tr.from, tr.tail)
		dels := p.delegationsIn(tr.from, tr.tail)
		if len(refs) > 0 || len(subs) > 0 || len(flows) > 0 || len(dels) > 0 {
			under = func() {
				if len(refs) > 0 {
					chatShots(c, t, m, p, name, refs, 0)
				}
				if len(subs) > 0 || len(flows) > 0 || len(dels) > 0 {
					chatAgentsUnder(c, t, m, p, chatAgentsKey{ChatKey: tr.key(p.items), Turn: true}, subs, flows, dels, 0, m.chatSubOpener(name))
				}
			}
		}
	}
	ui.Column(c).Children(func() {
		if chatDisclose(c, t, chatDisclosure{
			label: line,
			open:  open,
			rule:  true,
			under: under,
			head: func(progress float32, near bool) {
				if moving {
					widget.Spinner(c, t.Icon.Small, t.Color.TextMuted, time.Time{}, false)
				}
				col := t.Color.TextMuted
				if tr.state == chatTurnFailed {
					col = t.Color.Danger
				}
				text(c, line, t.Type.Small, col).Shrink(1).MinWidth(0).FontFeatures(t.Type.Tabular...)
				chatChevron(c, t, progress, true)
			},
			body: func() { chatWorkParts(c, t, m, p, name, ti, moving) },
		}) {
			if p.work == nil {
				p.work = map[ChatKey]bool{}
			}
			key := tr.key(p.items)
			p.work[key] = !open
			p.chatToggle(c, t, ti)
		}
	})
}

// chatStarted builds the line of a turn that runs with nothing in the record yet but
// what started it, as the user's message just sent: it turns while the agent is at it,
// as the line of its work does, which takes its place as the work comes, rule and all.
// An agent gone with the turn not ended leaves nothing to say.
func chatStarted(c *ui.Context, t *theme.Tokens, m *Model, p *ChatPane, name string, ti int) {
	if m.chatRuns(name) {
		chatWorkLine(c, t, p, &p.turns[ti], true)
	}
}

// chatWorkLine shows the turn's status when it has nothing to expand.
func chatWorkLine(c *ui.Context, t *theme.Tokens, p *ChatPane, tr *chatTurn, moving bool) {
	tx := locales.In(c.Locale())
	line := chatTurnLine(c, tx, p, tr, moving)
	col := t.Color.TextMuted
	if tr.state == chatTurnFailed {
		col = t.Color.Danger
	}
	ui.Column(c).Shrink(0).Children(func() {
		ui.Row(c).Height(t.Chat.Line).Shrink(0).Margin(0, 0, 0, -t.Space(1.5)).Padding(0, t.Space(1.5)).
			Gap(t.Space(1.5)).AlignItems(ui.Center).Children(func() {
			if moving {
				widget.Spinner(c, t.Icon.Small, t.Color.TextMuted, time.Time{}, false)
			}
			text(c, line, t.Type.Small, col).Shrink(1).MinWidth(0).FontFeatures(t.Type.Tabular...)
		})
		ui.Box(c).Height(1).Shrink(0).Background(t.Color.Hairline)
	})
}

// chatTurnLine is what the line of a turn's work says: how it went and how long it
// took, counting while the agent is at it.
func chatTurnLine(c *ui.Context, tx locales.Messages, p *ChatPane, tr *chatTurn, moving bool) string {
	switch tr.state {
	case chatTurnRunning:
		first := tr.start
		if first < 0 {
			first = tr.from
		}
		since := chatAt(&p.items[first])
		if since.IsZero() {
			return tx.ChatTurnWorking()
		}
		end := c.Now()
		if !moving {
			end = since
			for k := tr.end - 1; k >= tr.from; k-- {
				if at := chatAt(&p.items[k]); !at.IsZero() {
					end = at
					break
				}
			}
		}
		took := max(end.Sub(since), 0)
		if moving {
			c.After(time.Second - took%time.Second)
		}
		return tx.ChatTurnWorkingFor(chatSpan(tx, took))
	case chatTurnInterrupted:
		if tr.tookKnown {
			return tx.ChatTurnInterruptedAfter(chatSpan(tx, tr.took))
		}
		return tx.ChatTurnInterrupted()
	case chatTurnFailed:
		if tr.tookKnown {
			return tx.ChatTurnFailedAfter(chatSpan(tx, tr.took))
		}
		return tx.ChatTurnFailed()
	}
	if tr.tookKnown {
		return tx.ChatTurnDoneIn(chatSpan(tx, tr.took))
	}
	return tx.ChatTurnDone()
}

// chatWorkParts builds the parts of turn ti's work, in order: what the agent said,
// as its replies show, notices, and a fold for each segment.
func chatWorkParts(c *ui.Context, t *theme.Tokens, m *Model, p *ChatPane, name string, ti int, moving bool) {
	tr := &p.turns[ti]
	parts := p.workParts(tr)
	ui.Column(c).Gap(t.Space(1.5)).Padding(t.Space(1), 0, 0, 0).Children(func() {
		for i, part := range parts {
			it := &p.items[part.from]
			c.Key(it.Key())
			switch {
			case part.segment:
				live := moving && i == len(parts)-1
				chatSegment(c, t, m, p, name, ti, part, live)
			case it.Kind == proto.ChatKindText:
				ui.Column(c).Padding(t.Space(1), 0).Children(func() { chatReply(c, t, m, p, name, it) })
			default:
				chatNotice(c, t, m, p, name, it)
			}
		}
	})
}

// chatSegment builds a segment's fold: a line counting what it did, or while it is
// what the agent does, saying that; open, a line for each thought and call.
func chatSegment(c *ui.Context, t *theme.Tokens, m *Model, p *ChatPane, name string, ti int, part chatWorkPart, live bool) {
	tx := locales.In(c.Locale())
	key := p.items[part.from].Key()
	sum := p.segmentSum(part.from, part.to)
	var doing, about string
	if live {
		doing, about = chatDoing(tx, p, part, sum.hideScripts)
	}
	line := chatSegmentLine(tx, sum)
	label := line
	if live {
		label = doing
		if about != "" {
			label += " · " + about
		}
	}
	var under func()
	var refs []chatImageRef
	if m.Settings.ChatImages {
		refs = p.segmentImages(part.from, part.to)
	}
	subs, flows := p.agentsShownIn(part.from, part.to)
	dels := p.delegationsIn(part.from, part.to)
	if len(refs) > 0 || len(subs) > 0 || len(flows) > 0 || len(dels) > 0 {
		under = func() {
			if len(refs) > 0 {
				chatShots(c, t, m, p, name, refs, t.Chat.Indent)
			}
			if len(subs) > 0 || len(flows) > 0 || len(dels) > 0 {
				chatAgentsUnder(c, t, m, p, chatAgentsKey{ChatKey: key}, subs, flows, dels, t.Chat.Indent, m.chatSubOpener(name))
			}
		}
	}
	if chatDisclose(c, t, chatDisclosure{
		label:  label,
		open:   p.segs[key],
		indent: t.Chat.Indent,
		under:  under,
		head: func(progress float32, near bool) {
			if live && !near && progress == 0 {
				widget.Spinner(c, t.Icon.Small, t.Color.TextMuted, time.Time{}, false)
			} else {
				chatChevron(c, t, progress, false)
			}
			if live {
				text(c, doing, t.Type.Small, t.Color.TextSecondary).Shrink(0)
				if about != "" {
					text(c, "·", t.Type.Small, t.Color.TextMuted).Shrink(0)
					text(c, about, t.Type.Small, t.Color.TextMuted).Shrink(1).MinWidth(0)
				}
				return
			}
			text(c, line, t.Type.Small, t.Color.TextMuted).Shrink(1).MinWidth(0)
			if sum.failed > 0 {
				ui.Row(c).Shrink(0).Gap(t.Space(1)).AlignItems(ui.Center).Children(func() {
					icon(c, icons.CircleX, t.Icon.Small, t.Color.Danger)
					text(c, tx.ChatSegmentFailed(sum.failed), t.Type.Small, t.Color.Danger)
				})
			}
		},
		body: func() {
			// A window as tall as its lines up to a part of the list, scrolling past it
			// (ADR-0028); the wheel goes on to the list at its ends. It reaches as far
			// left as its lines' hover does, past where they start.
			st := p.segmentScroll(key)
			ui.Column(c).Shrink(0).Margin(0, 0, 0, -t.Space(1.5)).Children(func() {
				win := ui.Scroll(c).Shrink(0).Padding(0, 0, 0, t.Space(1.5)).TrackScroll(st)
				if most := p.segmentMost(t); most > 0 {
					win.MaxHeight(most)
				}
				win.Children(func() {
					for k := part.from; k < part.to; k++ {
						it := &p.items[k]
						if chatMarks(it) || sum.hideScripts && it.completedScript() {
							continue
						}
						c.Key(it.Key())
						chatWorkItem(c, t, m, p, ti, it, live)
					}
				})
				// What lies past an edge fades into it, as the window last scrolled.
				if st.Y > .5 {
					ui.Box(c.Key("fade-top")).Absolute().Left(0).Right(0).Top(0).Height(t.Chat.FadeHeight).
						Gradient(t.Chat.FadeClear, t.Chat.Fade, 0).PassThrough()
				}
				if st.Y < st.MaxY-.5 {
					ui.Box(c.Key("fade-bottom")).Absolute().Left(0).Right(0).Bottom(0).Height(t.Chat.FadeHeight).
						Gradient(t.Chat.FadeClear, t.Chat.Fade, 180).PassThrough()
				}
			})
		},
	}) {
		if p.segs == nil {
			p.segs = map[ChatKey]bool{}
		}
		p.segs[key] = !p.segs[key]
		p.chatToggle(c, t, ti)
	}
}

// segmentMost is the most an open segment's lines take before they scroll: a part of
// the list as tall as it was in the last frame, so that the segment's line and its
// window come into view together (ADR-0028), but never so little that a few lines
// don't show. 0 before the list was laid out: nothing caps it then.
func (p *ChatPane) segmentMost(t *theme.Tokens) float32 {
	if p.view <= 0 {
		return 0
	}
	return max(p.view*t.Chat.SegmentMost, 4*t.Chat.Line)
}

// segmentScroll is where the window of the segment of key is scrolled, kept as its
// row goes out of the list and comes back.
func (p *ChatPane) segmentScroll(key ChatKey) *ui.ScrollState {
	st := p.segScroll[key]
	if st == nil {
		st = &ui.ScrollState{}
		if p.segScroll == nil {
			p.segScroll = map[ChatKey]*ui.ScrollState{}
		}
		p.segScroll[key] = st
	}
	return st
}

// chatSegmentLine is what a segment's line says of what it did: its calls by kind,
// joined by " · ", the first three kinds in the order they came and a count of the
// rest; a segment that only thought says how long. Each part is a sentence of its
// own (DESIGN §10 rule 1).
func chatSegmentLine(tx locales.Messages, s chatSegmentSum) string {
	if len(s.counts) == 0 {
		if s.thoughtKnown {
			return tx.ChatThoughtFor(chatSpan(tx, s.thought))
		}
		return tx.ChatThought()
	}
	var parts []string
	rest := 0
	for i, n := range s.counts {
		if i >= 3 {
			rest += n.n
			continue
		}
		parts = append(parts, chatDid(tx, n))
	}
	if rest > 0 {
		parts = append(parts, tx.ChatDidMore(rest))
	}
	return strings.Join(parts, " · ")
}

// chatDid says what n calls of a kind did.
func chatDid(tx locales.Messages, n chatSegmentCount) string {
	switch n.kind {
	case chatToolRun:
		return tx.ChatDidRun(n.n)
	case chatToolRead:
		return tx.ChatDidRead(n.n)
	case chatToolWrite:
		return tx.ChatDidWrite(n.n)
	case chatToolEdit:
		return tx.ChatDidEdit(n.n)
	case chatToolSearch:
		return tx.ChatDidSearch(n.n)
	case chatToolWeb:
		return tx.ChatDidWeb(n.n)
	case chatToolAgent:
		return tx.ChatDidAgent(n.n)
	case chatToolTodo:
		return tx.ChatDidTodo()
	case chatToolSkill:
		return tx.ChatDidSkill(n.n)
	case chatToolMCP:
		return tx.ChatDidMCP(n.n)
	case chatToolWorkflow:
		return tx.ChatDidWorkflow(n.n)
	}
	return tx.ChatDidOther(n.n)
}

// chatDoing is what the line of the segment the agent is in says: what its last
// thought or call does, and what about. Claude's Code Mode code says in its own words
// what it does, as Claude Code shows it while the code runs; the Poll that waits
// for it says nothing, and the calls the code made come after it returns.
func chatDoing(tx locales.Messages, p *ChatPane, part chatWorkPart, hideScripts bool) (doing, about string) {
	polling := false
	for k := part.to - 1; k >= part.from; k-- {
		it := &p.items[k]
		if it.Kind == proto.ChatKindToolUse && it.Script {
			switch {
			case it.Tool == "Poll":
				polling = polling || it.Result == nil
				continue
			case it.Tool == "REPL" && it.Title != "" && (polling || !(hideScripts && it.completedScript())):
				return it.Title, ""
			}
		}
		if hideScripts && it.completedScript() {
			continue
		}
		switch it.Kind {
		case proto.ChatKindThinking:
			return tx.ChatDoingThinking(), ""
		case proto.ChatKindToolUse:
			kind := chatToolKindOf(it.Tool)
			about = chatItemAbout(p, it, kind)
			switch kind {
			case chatToolRun:
				return tx.ChatDoingRun(), about
			case chatToolRead:
				return tx.ChatDoingRead(), about
			case chatToolWrite:
				return tx.ChatDoingWrite(), about
			case chatToolEdit:
				return tx.ChatDoingEdit(), about
			case chatToolSearch:
				return tx.ChatDoingSearch(), about
			case chatToolWeb:
				return tx.ChatDoingWeb(), about
			case chatToolAgent:
				return tx.ChatDoingAgent(), about
			case chatToolTodo:
				return tx.ChatDoingTodo(), ""
			case chatToolSkill:
				return tx.ChatDoingSkill(), about
			case chatToolWorkflow:
				return tx.ChatDoingWorkflow(), about
			}
			return tx.ChatDoingTool(chatToolName(it.Tool)), about
		}
	}
	return tx.ChatDoingThinking(), ""
}

// chatToolName is how a tool's name shows: an MCP tool's as its server's and its
// own, the rest as the agent named them.
func chatToolName(tool string) string {
	if chatToolKindOf(tool) == chatToolMCP {
		server, name := chatMCPName(tool)
		if name != "" {
			return server + " · " + name
		}
		return server
	}
	return tool
}

// chatItemAbout is what a call's line says it was about: the agent's own words for
// it, else its summary, a path written from where the agent works.
func chatItemAbout(p *ChatPane, it *ChatItem, kind chatToolKind) string {
	if it.Command {
		if line := chatFirstLine(it.Text); line != "" {
			return textsafe.Truncate(line, proto.MaxChatSummaryChars)
		}
		return it.Summary
	}
	if kind == chatToolWorkflow {
		// Its call holds a script, and says nothing of what it is for: its name does,
		// once the server read it (ADR-0044).
		if w := p.workflowOf(it); w != nil && w.Name != "" {
			return w.Name
		}
	}
	if kind.files() || it.Title == "" {
		return chatShortPath(it.Summary, p.Dir, p.Home)
	}
	return it.Title
}

// chatWorkItem builds the line of a thought or a call in a segment, and open, what it
// holds.
func chatWorkItem(c *ui.Context, t *theme.Tokens, m *Model, p *ChatPane, ti int, it *ChatItem, live bool) {
	tx := locales.In(c.Locale())
	key := it.Key()
	var glyph icons.Name
	var verb, about string
	useMono := false
	kind := chatToolOther
	res := it.Result
	switch it.Kind {
	case proto.ChatKindThinking:
		glyph, verb, about = icons.Brain, tx.ChatItemThinking(), chatFirstLine(it.Text)
	case proto.ChatKindToolResult:
		res = &it.ChatRow
		glyph, verb = icons.Wrench, tx.ChatOutput()
	default:
		kind = chatToolKindOf(it.Tool)
		glyph, verb = chatItemGlyph(tx, it.Tool, kind)
		about = chatItemAbout(p, it, kind)
		useMono = kind.files() || it.Title == "" && kind != chatToolAgent && kind != chatToolSkill && kind != chatToolWorkflow
	}
	failed := res != nil && res.Error
	waiting := it.Kind == proto.ChatKindToolUse && res == nil && p.turns[ti].state == chatTurnRunning
	sub, flow := p.subagentOf(it), p.workflowOf(it)
	label := verb
	if about != "" {
		label += " · " + about
	}
	if chatDisclose(c, t, chatDisclosure{
		label:  label,
		open:   p.open[key],
		indent: t.Chat.Indent,
		head: func(progress float32, near bool) {
			if near || progress > 0 {
				chatChevron(c, t, progress, false)
			} else {
				col := t.Color.TextMuted
				if failed {
					col = t.Color.Danger
				}
				icon(c, glyph, t.Icon.Small, col)
			}
			col := t.Color.TextSecondary
			if failed {
				col = t.Color.Danger
			}
			text(c, verb, t.Type.Small, col).Shrink(0).MaxWidthPercent(40)
			if about != "" {
				text(c, "·", t.Type.Small, t.Color.TextMuted).Shrink(0)
				switch {
				case it.Command:
					mono(c, t, about, t.Type.Small, t.Color.Text).Shrink(1).MinWidth(0)
				case useMono:
					chatMono(c, t, about).Shrink(1).MinWidth(0)
				default:
					text(c, about, t.Type.Small, t.Color.TextMuted).Shrink(1).MinWidth(0)
				}
			}
			chatItemTally(c, t, it, res)
			switch {
			case failed:
				icon(c, icons.CircleX, t.Icon.Small, t.Color.Danger)
			case sub != nil:
				// What its call started goes on behind the conversation (ADR-0044):
				// the line ends in how that stands, as its row under the segment does.
				chatAgentState(c, t, tx, sub.State, false, p.agents.live)
			case flow != nil:
				chatAgentState(c, t, tx, flow.State, true, p.agents.live)
			case waiting && live:
				widget.Spinner(c, t.Icon.Small, t.Color.TextMuted, time.Time{}, false)
			}
		},
		body: func() { chatItemBody(c, t, m, p, it, res, failed) },
	}) {
		if p.open == nil {
			p.open = map[ChatKey]bool{}
		}
		if p.open[key] {
			delete(p.open, key)
		} else {
			p.open[key] = true
		}
		p.chatToggle(c, t, ti)
	}
}

// chatMono builds a path or a command in a line of the work: monospace, in the line's
// size, as the terminal shows them.
func chatMono(c *ui.Context, t *theme.Tokens, s string) ui.Element {
	return mono(c, t, s, t.Type.Small, t.Color.TextMuted)
}

// chatItemGlyph is the icon and the word of a kind of call.
func chatItemGlyph(tx locales.Messages, tool string, kind chatToolKind) (icons.Name, string) {
	switch kind {
	case chatToolRun:
		return icons.SquareTerminal, tx.ChatItemRun()
	case chatToolRead:
		return icons.FileText, tx.ChatItemRead()
	case chatToolWrite:
		return icons.FilePlus, tx.ChatItemWrite()
	case chatToolEdit:
		return icons.FilePen, tx.ChatItemEdit()
	case chatToolSearch:
		return icons.Search, tx.ChatItemSearch()
	case chatToolWeb:
		return icons.Globe, tx.ChatItemWeb()
	case chatToolAgent:
		return icons.Bot, tx.ChatItemAgent()
	case chatToolTodo:
		return icons.ListTodo, tx.ChatItemTodo()
	case chatToolSkill:
		return icons.Sparkles, tx.ChatItemSkill()
	case chatToolMCP:
		return icons.Plug, chatToolName(tool)
	case chatToolWorkflow:
		return icons.Workflow, tx.ChatItemWorkflow()
	}
	return icons.Wrench, tool
}

// chatItemTally builds what a call's line ends in: a file written's size, and the
// lines a change added and took away, once its result says.
func chatItemTally(c *ui.Context, t *theme.Tokens, it *ChatItem, res *proto.ChatRow) {
	if it.Bytes == nil && (res == nil || res.Added == nil || res.Removed == nil) {
		return
	}
	ui.Row(c).Shrink(0).Gap(t.Space(1.5)).AlignItems(ui.Center).Children(func() {
		if it.Bytes != nil {
			text(c, size(c.Locale(), int64(*it.Bytes)), t.Type.Caption, t.Color.TextMuted).FontFeatures(t.Type.Tabular...)
		}
		if res != nil && res.Added != nil && res.Removed != nil {
			mono(c, t, "+"+strconv.Itoa(*res.Added), t.Type.Caption, t.Diff.AddedCount)
			mono(c, t, "−"+strconv.Itoa(*res.Removed), t.Type.Caption, t.Diff.RemovedCount)
		}
	})
}

// chatItemBody builds what a thought or a call holds: the thought's text; a change's
// difference, where its result has one, else what the call was given; and what it
// returned.
func chatItemBody(c *ui.Context, t *theme.Tokens, m *Model, p *ChatPane, it *ChatItem, res *proto.ChatRow, failed bool) {
	tx := locales.In(c.Locale())
	ui.Column(c).Gap(t.Space(2)).Padding(t.Space(1), 0, t.Space(1), 0).Children(func() {
		if it.Kind == proto.ChatKindThinking {
			para(c, it.Text, t.Type.Small, t.Color.TextSecondary).LineHeight(t.Chat.Markdown.LineHeight).Selectable()
			chatCut(c, t, it.Truncated)
			return
		}
		diff := res != nil && res.Patch != "" && !failed
		if it.Kind == proto.ChatKindToolUse && !diff {
			chatBlock(c, t, m, p, it.Key(), 0, tx.ChatInput(), it.Text, t.Color.TextSecondary, it.Truncated)
		}
		if diff {
			chatPatch(c, t, m, p, it.Key(), res.Patch)
			return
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

// chatPatch builds a change's difference: its lines on Raised, those it adds and
// takes away tinted, as far as Chat.DiffLines, and how many more there are.
func chatPatch(c *ui.Context, t *theme.Tokens, m *Model, p *ChatPane, key ChatKey, patch string) {
	tx := locales.In(c.Locale())
	lines := strings.Split(patch, "\n")
	shown := lines
	if len(shown) > t.Chat.DiffLines {
		shown = shown[:t.Chat.DiffLines]
	}
	block := ui.Column(c).Gap(t.Space(1))
	hover := block.Hovered()
	block.Children(func() {
		ui.Row(c).Height(t.Button.Height).AlignItems(ui.Center).Children(func() {
			text(c, tx.ChatChange(), t.Type.Caption, t.Color.TextMuted)
			grow(c)
			if hover {
				chatCopy(c, t, m, p, key, 0, patch)
			}
		})
		ui.Column(c).Background(t.Color.Raised).Radius(t.Radius.Md).Padding(t.Space(2), 0).Clip().Children(func() {
			for _, line := range shown {
				bg, col := ui.Transparent, t.Color.TextSecondary
				switch {
				case strings.HasPrefix(line, "@@"):
					col = t.Color.TextMuted
				case strings.HasPrefix(line, "+"):
					bg, col = t.Chat.Added, t.Chat.AddedText
				case strings.HasPrefix(line, "-"):
					bg, col = t.Chat.Removed, t.Chat.RemovedText
				}
				ui.Row(c).Background(bg).Padding(0, t.Space(2.5)).Children(func() {
					monoBlock(c, t, line, col).Shrink(1).MinWidth(0)
				})
			}
			if more := len(lines) - len(shown); more > 0 {
				ui.Row(c).Padding(t.Space(1), t.Space(2.5), 0, t.Space(2.5)).Children(func() {
					text(c, tx.ChatChangeMore(more), t.Type.Caption, t.Color.TextMuted)
				})
			}
		}).Selectable()
	})
}
