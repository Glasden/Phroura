package view

import (
	"cmp"
	"path"
	"slices"
	"strconv"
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

// A round of a delegation (ADR-0027) shows twice in its parent's Chat (ADR-0045): a
// card of what was asked under the call that started it, and a card of what came
// back where the notice that brought it is. A native subagent's notice, which says
// what it reported, becomes a bar of that instead of a line. All of it is a snapshot
// the server reads of round directories and the record (protocol §6.13), shown as
// is: the parent's brief, the child's claim and the checks' output are untrusted
// text, and nothing here acts for an agent. Its buttons do what the user asks.

// chatDels is the delegations' snapshot a pane holds, made safe to show, and where
// its rounds are found from the record's rows: by the background task of the command
// that started a round, and by that of the command that reported it.
type chatDels struct {
	rounds           []proto.ChatDelegation
	byTask, byReport map[string][]int
	// byItem has the rounds no loaded result names by their task, by the call the
	// round's command came after (ADR-0052); layout works it out.
	byItem map[int][]int
	// live says that a subscription stands behind the snapshot, as chatAgents' does;
	// at is when it came, which a round at work counts its time from when it can't
	// tell when it started.
	live bool
	at   time.Time
}

// SetDelegations takes the server's snapshot in place of what the pane had; nil is
// none. All of its text comes from agents and is cleaned (§3.2 rule 7).
func (p *ChatPane) SetDelegations(d *proto.ChatDelegations) {
	p.dels = chatDelsOf(d)
	p.laid = false
}

// chatDelsOf makes a snapshot of rounds safe to show and finds them by their
// tasks: the Chat's cards and the subagents panel (ADR-0067) hold it alike.
func chatDelsOf(d *proto.ChatDelegations) chatDels {
	g := chatDels{live: true, at: time.Now()}
	if d != nil {
		for _, r := range d.Rounds {
			g.rounds = append(g.rounds, chatDelegationClean(r))
		}
	}
	for i, r := range g.rounds {
		if r.Task != "" {
			if g.byTask == nil {
				g.byTask = map[string][]int{}
			}
			g.byTask[r.Task] = append(g.byTask[r.Task], i)
		}
		if r.Reported != "" {
			if g.byReport == nil {
				g.byReport = map[string][]int{}
			}
			g.byReport[r.Reported] = append(g.byReport[r.Reported], i)
		}
	}
	return g
}

// anchorDelegations places each round that no loaded result names by its task,
// one whose command the record never tied to its call (Claude Code Mode, a
// command run in the foreground): by when the command started, at the last call
// the record has from before then (ADR-0052). Close in time is not the same call,
// so a round placed this way may sit in the segment next to its own; that is all
// that goes wrong. One without the time, or older than what is loaded, has no
// place and no card.
func (p *ChatPane) anchorDelegations() {
	p.dels.byItem = nil
	type pending struct {
		round int
		at    time.Time
	}
	var waiting []pending
	refs := map[string]bool{}
	for k := range p.items {
		it := &p.items[k]
		if it.Result != nil && it.Result.Ref != "" {
			refs[it.Result.Ref] = true
		}
		if it.Kind == proto.ChatKindToolResult && it.Ref != "" {
			refs[it.Ref] = true
		}
	}
	for i := range p.dels.rounds {
		r := &p.dels.rounds[i]
		if r.Task != "" && refs[r.Task] {
			continue
		}
		if at, err := time.Parse(time.RFC3339Nano, r.CalledAt); err == nil {
			waiting = append(waiting, pending{i, at})
		}
	}
	if len(waiting) == 0 {
		return
	}
	// The latest first, from the end of the record back: one pass, parsing only
	// the calls' times, stopping once each has its place.
	slices.SortStableFunc(waiting, func(a, b pending) int { return b.at.Compare(a.at) })
	for k := len(p.items) - 1; k >= 0 && len(waiting) > 0; k-- {
		it := &p.items[k]
		if it.Kind != proto.ChatKindToolUse {
			continue
		}
		at := chatAt(it)
		if at.IsZero() {
			continue
		}
		for len(waiting) > 0 && !waiting[0].at.Before(at) {
			if p.dels.byItem == nil {
				p.dels.byItem = map[int][]int{}
			}
			p.dels.byItem[k] = append(p.dels.byItem[k], waiting[0].round)
			waiting = waiting[1:]
		}
	}
	// Each call's rounds in the order they started.
	for _, rounds := range p.dels.byItem {
		slices.Sort(rounds)
	}
}

// Delegations are the rounds the pane holds, for tests and the app.
func (p *ChatPane) Delegations() []proto.ChatDelegation { return p.dels.rounds }

// chatDelegationClean makes a round safe to show: its one-line fields as lines, its
// brief and the checks' output as blocks that keep their lines.
func chatDelegationClean(r proto.ChatDelegation) proto.ChatDelegation {
	line := func(s *string, n int) { *s = textsafe.Line(*s, n) }
	for _, s := range []*string{&r.Kind, &r.Preset, &r.Model, &r.Effort, &r.Mode, &r.Session} {
		line(s, proto.MaxChatDelegationText)
	}
	line(&r.GitError, proto.MaxChatAgentNoteBytes)
	r.Writes = chatLines(r.Writes, proto.MaxDelegationWritesBytes)
	r.Checks = chatLines(r.Checks, proto.MaxDelegationCheckBytes)
	r.Brief = textsafe.Reading(r.Brief)
	if r.Claim != nil {
		claim := *r.Claim
		line(&claim.Status, proto.MaxChatDelegationText)
		line(&claim.Summary, proto.MaxDelegationSummaryChars)
		r.Claim = &claim
	}
	checks := make([]proto.CheckResult, len(r.CheckResults))
	for i, c := range r.CheckResults {
		c.Cmd, c.Tail = textsafe.Line(c.Cmd, proto.MaxDelegationCheckBytes), textsafe.Reading(c.Tail)
		checks[i] = c
	}
	r.CheckResults = checks
	// A file's path stays as the round reported it, for the click to find the file
	// by; its row cleans it to show (ADR-0077).
	if r.Changes != nil {
		ch := *r.Changes
		files := make([]proto.DelegationChange, len(ch.Files))
		for i, f := range ch.Files {
			f.Status = textsafe.Line(f.Status, 8)
			files[i] = f
		}
		ch.Files = files
		ch.SharedWith = chatLines(ch.SharedWith, 64)
		r.Changes = &ch
	}
	changed := make([]proto.PresetChange, len(r.PresetChanged))
	for i, c := range r.PresetChanged {
		line(&c.Field, proto.MaxChatDelegationText)
		line(&c.From, proto.MaxChatDelegationText)
		line(&c.To, proto.MaxChatDelegationText)
		changed[i] = c
	}
	r.PresetChanged = changed
	return r
}

func chatLines(items []string, n int) []string {
	out := make([]string, 0, len(items))
	for _, s := range items {
		if s = textsafe.Line(s, n); s != "" {
			out = append(out, s)
		}
	}
	return out
}

// delegationsIn are the rounds that the calls of the items from to to started, in
// the calls' order, as places in the snapshot: those of a background command whose
// result's ref is a round's task, and those placed at one of the calls by time.
func (p *ChatPane) delegationsIn(from, to int) []int {
	if len(p.dels.byTask) == 0 && len(p.dels.byItem) == 0 {
		return nil
	}
	var out []int
	for k := from; k < to; k++ {
		it := &p.items[k]
		res := it.Result
		if it.Kind == proto.ChatKindToolResult {
			res = &it.ChatRow
		}
		if res != nil && res.Ref != "" {
			out = append(out, p.dels.byTask[res.Ref]...)
		}
		out = append(out, p.dels.byItem[k]...)
	}
	return out
}

// reportedHere says that the notice that brought round i's result is in the list:
// its card shows there, else under the round's card of what was asked.
func (p *ChatPane) reportedHere(i int) bool {
	r := &p.dels.rounds[i]
	return r.Reported != "" && p.taskNotices[r.Reported]
}

// chatDelegationsUnder builds, under a line of the work, the cards of the rounds dels
// its calls started, each followed by its result's card once it ended, unless the
// notice that brought the result has it.
func chatDelegationsUnder(c *ui.Context, t *theme.Tokens, m *Model, p *ChatPane, dels []int) {
	for _, i := range dels {
		r := &p.dels.rounds[i]
		ui.Column(c.Key("delegation:" + r.ID)).Shrink(0).Gap(t.Space(2)).Children(func() {
			chatTaskCard(c, t, m, p, i)
			if proto.VerdictSettled(r.Verdict) && !p.reportedHere(i) {
				chatResultCard(c, t, m, p, i)
			}
		})
	}
}

// SessionVerdictOf is a verdict of protocol §7.8 as the session rows and the Chat's
// cards say it; one this build doesn't know is none.
func SessionVerdictOf(v string) widget.SessionVerdict {
	return sessionVerdicts[v]
}

var sessionVerdicts = map[string]widget.SessionVerdict{
	proto.VerdictWorking:     widget.SessionVerdictWorking,
	proto.VerdictNeedsUser:   widget.SessionVerdictNeedsUser,
	proto.VerdictDone:        widget.SessionVerdictDone,
	proto.VerdictClaimed:     widget.SessionVerdictClaimed,
	proto.VerdictUnmet:       widget.SessionVerdictUnmet,
	proto.VerdictPartial:     widget.SessionVerdictPartial,
	proto.VerdictQuestion:    widget.SessionVerdictQuestion,
	proto.VerdictFailed:      widget.SessionVerdictFailed,
	proto.VerdictNoReport:    widget.SessionVerdictNoReport,
	proto.VerdictNoReply:     widget.SessionVerdictNoReply,
	proto.VerdictInterrupted: widget.SessionVerdictInterrupted,
	proto.VerdictCrashed:     widget.SessionVerdictCrashed,
	proto.VerdictClosed:      widget.SessionVerdictClosed,
}

// chatVerdictIcon is the mark of a verdict that is a fact: checks that passed or
// didn't, a crash. What the child claims has none.
func chatVerdictIcon(v string) icons.Name {
	switch v {
	case proto.VerdictDone:
		return icons.CircleCheck
	case proto.VerdictUnmet:
		return icons.TriangleAlert
	case proto.VerdictCrashed:
		return icons.CircleX
	}
	return 0
}

// chatAwaitingChecks says that a round ended with its checks yet to run: its verdict
// is the claim's "done" till they did.
func chatAwaitingChecks(r *proto.ChatDelegation) bool {
	return r.Verdict == proto.VerdictClaimed && len(r.Checks) > 0 && len(r.CheckResults) == 0
}

// chatRoundState is how a round stands, in a word and its color, with whether a
// spinner goes before it and the time it has worked: at work, waiting on the user,
// its checks running or waiting, or its verdict.
type chatRoundState struct {
	word  string
	col   ui.Color
	mark  icons.Name
	spin  bool
	needs bool
	// review is the stage or verdict of a review that took the state over
	// (chatReviewState), tip what more its tooltip says.
	review, tip string
}

func chatRoundStateOf(c *ui.Context, t *theme.Tokens, tx locales.Messages, g *chatDels, r *proto.ChatDelegation) chatRoundState {
	switch {
	case r.Verdict == proto.VerdictWorking:
		took := chatRoundTook(c, g, r)
		if g.live {
			c.After(time.Second - took%time.Second)
		}
		return chatRoundState{word: tx.ChatTurnWorkingFor(chatSpan(tx, took)), col: t.Color.TextMuted, spin: true}
	case r.Verdict == proto.VerdictNeedsUser:
		return chatRoundState{word: tx.SessionWordNeedsYou(), col: t.Color.AccentInk, needs: true}
	case chatAwaitingChecks(r) && r.Checking:
		return chatRoundState{word: tx.ChatDelegationChecking(), col: t.Color.TextMuted, spin: true}
	case chatAwaitingChecks(r):
		return chatRoundState{word: tx.ChatDelegationAwaitingChecks(), col: t.Color.TextMuted}
	}
	if s, ok := chatReviewState(t, tx, g, r); ok {
		return s
	}
	v := SessionVerdictOf(r.Verdict)
	return chatRoundState{word: widget.SessionVerdictWord(tx, v), col: widget.SessionVerdictTone(t, v), mark: chatVerdictIcon(r.Verdict)}
}

// chatRoundTook is how long a round at work has worked, as of the snapshot when no
// subscription stands behind it.
func chatRoundTook(c *ui.Context, g *chatDels, r *proto.ChatDelegation) time.Duration {
	now := c.Now()
	if !g.live {
		now = g.at
	}
	if at, err := time.Parse(time.RFC3339Nano, r.StartedAt); err == nil {
		return max(now.Sub(at), 0)
	}
	return time.Duration(r.Seconds)*time.Second + max(now.Sub(g.at), 0)
}

// chatRoundStateView builds a round's state at the end of a card's head.
func chatRoundStateView(c *ui.Context, t *theme.Tokens, g *chatDels, s chatRoundState) {
	row := ui.Row(c)
	if s.tip != "" {
		row.Tooltip(s.tip)
	}
	row.Shrink(0).Gap(t.Space(1.5)).AlignItems(ui.Center).Children(func() {
		switch {
		case s.spin:
			widget.Spinner(c, t.Icon.Small, t.Color.TextMuted, time.Time{}, !g.live)
		case s.needs:
			dot(c, t.Space(2), t.Color.AccentDot)
		case s.mark != 0:
			icon(c, s.mark, t.Icon.Small, s.col)
		}
		text(c, s.word, t.Type.Small, s.col)
	})
}

// chatCardMark builds the square of a card's mark, as the changes' card has.
func chatCardMark(c *ui.Context, t *theme.Tokens, n icons.Name, col ui.Color) {
	ui.Box(c).Size(t.Chat.ChangeMark, t.Chat.ChangeMark).Shrink(0).Radius(t.Radius.Md).Background(t.Color.Raised).
		Center().Children(func() { icon(c, n, t.Icon.Small, col) })
}

// chatKindMark is the mark of the agent a round runs, as its session's row has it.
func chatKindMark(kind string) icons.Name {
	if n := AgentInfoOf(kind).Icon; n != 0 {
		return n
	}
	return icons.Bot
}

// chatPresetName is a round's preset as the CLI names it, with its kind.
func chatPresetName(r *proto.ChatDelegation) string {
	if r.Kind == "" || r.Preset == "" {
		return r.Preset
	}
	return r.Kind + "/" + r.Preset
}

// chatRule builds a card's hairline across.
func chatRule(c *ui.Context, t *theme.Tokens) {
	ui.Box(c).Height(1).Shrink(0).Background(t.Color.Hairline)
}

// chatRoundSession is the session a round runs in, by the name it goes by now,
// while it is there to show: the one whose spawn is the round's (ADR-0077). A
// session given the round's name after its own closed is not it.
func chatRoundSession(m *Model, r *proto.ChatDelegation) (string, bool) {
	if r.ID == "" {
		return "", false
	}
	for _, g := range m.Groups {
		for _, s := range g.Sessions {
			if s.Spawn == r.ID {
				return s.Name, true
			}
		}
	}
	return "", false
}

// chatTaskCard builds the card of what round i was asked (§9.20): whom, which round
// and how it stands; the start of the brief; what it may write and what checks it.
func chatTaskCard(c *ui.Context, t *theme.Tokens, m *Model, p *ChatPane, i int) {
	tx := locales.In(c.Locale())
	r := &p.dels.rounds[i]
	state := chatRoundStateOf(c, t, tx, &p.dels, r)
	card := ui.Column(c.Key("task")).Shrink(0).Radius(t.Radius.Lg).Border(1, t.Color.Hairline).Clip().
		Label(tx.ChatDelegationLabel(r.Name, r.Round, state.word))
	// Folded, its head alone (ADR-0060).
	f := p.cardFold(t, card, "task:"+r.ID, p.levels.dels != ChatCardsCompact)
	card.Children(func() {
		ui.Row(c).Shrink(0).Padding(t.Space(2.5), t.Space(2), t.Space(2.5), t.Space(3)).Gap(t.Space(3)).AlignItems(ui.Center).Children(func() {
			chatCardMark(c, t, chatKindMark(r.Kind), t.Color.TextSecondary)
			ui.Column(c).Grow(1).Shrink(1).MinWidth(0).Gap(t.Space(.5)).Children(func() {
				chatRoundName(c, t, tx, r)
				if about := chatJoin(chatReviewWord(tx, r), chatPresetName(r), strings.TrimSpace(r.Model+" "+r.Effort), r.Session); about != "" {
					text(c, about, t.Type.Small, t.Color.TextMuted).Tooltip(about)
				}
			})
			chatRoundStateView(c, t, &p.dels, state)
			chatCardChevron(c, t, p, &f)
		})
		chatCardBody(c, card, f, nil, func() {
			chatRule(c, t)
			ui.Column(c).Shrink(0).Padding(t.Space(2.5), t.Space(3)).Gap(t.Space(2.5)).Children(func() {
				chatBrief(c, t, m, p, card, r)
				chatContract(c, t, tx, p, r)
				if r.Unread {
					text(c, tx.ChatDelegationUnread(), t.Type.Caption, t.Color.TextMuted)
				}
			})
			if session, live := chatRoundSession(m, r); live {
				ui.Row(c).Shrink(0).Padding(0, t.Space(2), t.Space(2), t.Space(2)).Justify(ui.End).Children(func() {
					if widget.Button(c, widget.Ghost, tx.ChatDelegationOpenSession(), widget.Compact()).Clicked() {
						m.do(Action{Kind: DoOpenSession, Session: session})
					}
				})
			}
		})
	})
}

// chatRoundName builds a round's name and which round it is, at the top of its cards.
func chatRoundName(c *ui.Context, t *theme.Tokens, tx locales.Messages, r *proto.ChatDelegation) {
	ui.Row(c).Shrink(0).Gap(t.Space(2)).AlignItems(ui.Center).Children(func() {
		text(c, r.Name, t.Type.BodyStrong, t.Color.Text).Shrink(1).MinWidth(0)
		text(c, tx.DelegationRound(r.Round), t.Type.Caption, t.Color.TextMuted).Shrink(0)
	})
}

// chatBriefHead is a brief as its card starts it: without the heading that names it
// again, from its first line that says something.
func chatBriefHead(brief, name string) string {
	lines := strings.Split(strings.TrimRight(brief, "\n"), "\n")
	for len(lines) > 0 && strings.TrimSpace(lines[0]) == "" {
		lines = lines[1:]
	}
	if len(lines) > 0 && strings.HasPrefix(lines[0], "# ") && chatSlug(lines[0][2:]) == chatSlug(name) {
		lines = lines[1:]
	}
	for len(lines) > 0 && strings.TrimSpace(lines[0]) == "" {
		lines = lines[1:]
	}
	return strings.Join(lines, "\n")
}

// chatSlug is a name as a delegation's default name is made of a heading, enough to
// tell that the two say the same.
func chatSlug(s string) string {
	var b strings.Builder
	dash := false
	for _, r := range strings.ToLower(strings.TrimSpace(s)) {
		if r >= 'a' && r <= 'z' || r >= '0' && r <= '9' || r == '.' || r == '_' {
			b.WriteRune(r)
			dash = false
		} else if !dash && b.Len() > 0 {
			b.WriteByte('-')
			dash = true
		}
	}
	return strings.Trim(b.String(), "-")
}

// chatFoldText builds text whose first lines show, and the rest, folded away, as
// the user opens it under a row that says more or less (chatRest). key keeps what
// the user chose; card scrolls into view as it opens.
func chatFoldText(c *ui.Context, t *theme.Tokens, p *ChatPane, card ui.Element, key, s string, lines int, more, less string, col ui.Color) {
	all := strings.Split(s, "\n")
	head, rest := s, ""
	if len(all) > lines {
		head, rest = strings.Join(all[:lines], "\n"), strings.Join(all[lines:], "\n")
	}
	open := p.delsOpen[key]
	long := rest != "" || utf8.RuneCountInString(head) > lines*80
	first := para(c, head, t.Type.Small, col).Selectable()
	if !open && long {
		first.MaxLines(lines).Ellipsis("…")
	}
	if !long {
		return
	}
	if chatRest(c, t, open, card, more, less, func() {
		if rest != "" {
			para(c, rest, t.Type.Small, col).Selectable()
		}
	}) {
		p.toggleDelegationOpen(key)
	}
}

// toggleDelegationOpen keeps that the user opened or closed a fold of a card.
func (p *ChatPane) toggleDelegationOpen(key string) {
	if p.delsOpen == nil {
		p.delsOpen = map[string]bool{}
	}
	p.delsOpen[key] = !p.delsOpen[key]
}

// chatBrief builds the start of a round's brief, folded past its first lines, with
// the button that opens all of it when the snapshot holds only its start.
func chatBrief(c *ui.Context, t *theme.Tokens, m *Model, p *ChatPane, card ui.Element, r *proto.ChatDelegation) {
	tx := locales.In(c.Locale())
	head := chatBriefHead(r.Brief, r.Name)
	if head == "" {
		return
	}
	ui.Column(c.Key("brief")).Shrink(0).Children(func() {
		// Markdown, as the parent wrote it (ADR-0107 §1).
		chatMdFold(c, t, p, card, p.mdText("brief:"+r.ID), "brief:"+r.ID, head, max(t.Chat.BriefLines, 1), tx.ChatDelegationBriefMore(), tx.ChatFoldLess(),
			func(url string) { m.chatLink(p, m.chatName(p), head, url) })
		if r.BriefPath != "" && p.delsOpen["brief:"+r.ID] {
			row := chatChangeRow(c, t).Label(tx.ChatDelegationBriefOpen())
			if row.Clicked() {
				m.do(Action{Kind: DoOpenPath, Path: r.BriefPath})
			}
			row.Children(func() {
				text(c, tx.ChatDelegationBriefOpen(), t.Type.Small, t.Color.TextMuted)
				icon(c, icons.ArrowUpRight, t.Icon.Small, t.Color.TextMuted)
			})
		}
	})
}

// chatContract builds what a round may write and what checks it, a label to the
// left of each: the checks marked as they stand, empty till they ran.
func chatContract(c *ui.Context, t *theme.Tokens, tx locales.Messages, p *ChatPane, r *proto.ChatDelegation) {
	row := func(label string, body func()) {
		ui.Row(c).Shrink(0).Gap(t.Space(2)).AlignItems(ui.Start).Children(func() {
			text(c, label, t.Type.Caption, t.Color.TextMuted).Width(t.Chat.Label).Shrink(0).Margin(t.Space(.5), 0, 0, 0)
			ui.Column(c).Grow(1).Shrink(1).MinWidth(0).Gap(t.Space(1)).Children(body)
		})
	}
	if len(r.Reviews) > 0 {
		row(tx.ChatReviewBlocks(), func() {
			ui.Row(c).Shrink(0).Wrap().Gap(t.Space(3)).Children(func() {
				for _, name := range r.Reviews {
					text(c, name, t.Type.Small, t.Color.TextSecondary).Shrink(1).MinWidth(0).Tooltip(name)
				}
			})
		})
	}
	if r.ReviewedBy != "" {
		row(tx.ChatReviewBy(), func() {
			text(c, r.ReviewedBy, t.Type.Small, t.Color.TextSecondary).Shrink(1).MinWidth(0).Tooltip(r.ReviewedBy)
		})
	}
	row(tx.ChatDelegationWrites(), func() {
		if len(r.Writes) == 0 {
			text(c, tx.ChatDelegationReadOnly(), t.Type.Small, t.Color.TextMuted)
			return
		}
		ui.Row(c).Shrink(0).Wrap().Gap(t.Space(3)).Children(func() {
			for _, w := range r.Writes {
				mono(c, t, w, t.Type.Small, t.Color.TextSecondary).Shrink(1).MinWidth(0).Tooltip(w)
			}
		})
	})
	row(tx.ChatDelegationChecks(), func() {
		if len(r.Checks) == 0 {
			text(c, tx.ChatDelegationNoChecks(), t.Type.Small, t.Color.TextMuted)
			return
		}
		for k, cmd := range r.Checks {
			ui.Row(c).Shrink(0).Gap(t.Space(1.5)).AlignItems(ui.Center).Children(func() {
				switch res := chatCheckOf(r, k, cmd); {
				case res != nil && (res.Exit != 0 || res.TimedOut):
					icon(c, icons.CircleX, t.Icon.Small, t.Color.Danger)
				case res != nil:
					icon(c, icons.CircleCheck, t.Icon.Small, t.Color.Success)
				case r.Checking:
					widget.Spinner(c, t.Icon.Small, t.Color.TextMuted, time.Time{}, !p.dels.live)
				default:
					icon(c, icons.Circle, t.Icon.Small, t.Color.TextMuted)
				}
				mono(c, t, cmd, t.Type.Small, t.Color.TextSecondary).Shrink(1).MinWidth(0).Tooltip(cmd)
			})
		}
	})
}

// chatCheckOf is the result of check k, cmd, as the round's results hold it: they
// are in the checks' order, and say which command they ran.
func chatCheckOf(r *proto.ChatDelegation, k int, cmd string) *proto.CheckResult {
	if k < len(r.CheckResults) && r.CheckResults[k].Cmd == cmd {
		return &r.CheckResults[k]
	}
	return nil
}

// chatResultCard builds the card of what came back of round i (§9.20): its verdict
// and time; what the child claims, as such; and what Phroura measured, the checks
// and the files.
func chatResultCard(c *ui.Context, t *theme.Tokens, m *Model, p *ChatPane, i int) {
	tx := locales.In(c.Locale())
	r := &p.dels.rounds[i]
	state := chatRoundStateOf(c, t, tx, &p.dels, r)
	card := ui.Column(c.Key("result")).Shrink(0).Radius(t.Radius.Lg).Border(1, t.Color.Hairline).Clip().
		Label(tx.ChatDelegationResultLabel(r.Name, r.Round, state.word))
	// Folded, its head and what Phroura measured (ADR-0060).
	f := p.cardFold(t, card, "result:"+r.ID, p.levels.dels != ChatCardsCompact)
	card.Children(func() {
		ui.Row(c).Shrink(0).Padding(t.Space(2.5), t.Space(2), t.Space(2.5), t.Space(3)).Gap(t.Space(3)).AlignItems(ui.Center).Children(func() {
			if state.mark != 0 {
				chatCardMark(c, t, state.mark, state.col)
			} else {
				chatCardMark(c, t, chatKindMark(r.Kind), t.Color.TextSecondary)
			}
			ui.Column(c).Grow(1).Shrink(1).MinWidth(0).Gap(t.Space(.5)).Children(func() {
				chatRoundName(c, t, tx, r)
				took := ""
				if r.Seconds > 0 {
					took = tx.ChatWorkflowTook(chatSpan(tx, time.Duration(r.Seconds)*time.Second))
				}
				if about := chatJoin(chatReviewWord(tx, r), took, chatPresetName(r), r.Model); about != "" {
					text(c, about, t.Type.Small, t.Color.TextMuted).Tooltip(about)
				}
			})
			chatRoundStateView(c, t, &p.dels, state)
			chatCardChevron(c, t, p, &f)
		})
		chatCardBody(c, card, f, func() {
			if r.Review != nil {
				chatReviewFacts(c, t, tx, r.Review)
			} else {
				chatResultFacts(c, t, tx, r)
			}
		}, func() { chatResultBody(c, t, m, p, card, r) })
	})
}

// chatResultBody builds a round's result card under its head, open: what the child
// claims, as such; what Phroura measured, the checks and the files; and the buttons
// to the whole report and the session.
func chatResultBody(c *ui.Context, t *theme.Tokens, m *Model, p *ChatPane, card ui.Element, r *proto.ChatDelegation) {
	tx := locales.In(c.Locale())
	if r.Review != nil {
		chatRule(c, t)
		chatReviewSection(c, t, tx, &p.dels, r)
	}
	chatRule(c, t)
	chatSection(c, t, tx.ChatDelegationClaimTitle(), func() { chatClaim(c, t, tx, r) })
	chatRule(c, t)
	chatSection(c, t, tx.ChatDelegationFactsTitle(), func() {
		chatChecks(c, t, tx, p, r)
		chatDelegationChanges(c, t, m, p, card, r)
	})
	// The whole report is the child's Chat while it has one; else the file its reply
	// went to (an exec child has no Chat, and its terminal shows only the command).
	session, live := chatRoundSession(m, r)
	inChat := live && m.chatEntry(session)
	report := inChat || r.ReplyPath != ""
	if report || live {
		ui.Row(c).Shrink(0).Padding(0, t.Space(2), t.Space(2), t.Space(2)).Gap(t.Space(1)).Justify(ui.End).Children(func() {
			if report && widget.Button(c, widget.Ghost, tx.ChatDelegationReport(), widget.Compact()).Clicked() {
				if inChat {
					m.do(Action{Kind: DoOpenSession, Session: session})
					m.do(Action{Kind: DoChatShow, Session: session, On: true})
				} else {
					m.do(Action{Kind: DoOpenPath, Path: r.ReplyPath})
				}
			}
			if live && widget.Button(c, widget.Ghost, tx.ChatDelegationOpenSession(), widget.Compact()).Clicked() {
				m.do(Action{Kind: DoOpenSession, Session: session})
			}
		})
	}
}

// chatSection builds a part of a result's card under its small title.
func chatSection(c *ui.Context, t *theme.Tokens, title string, body func()) {
	ui.Column(c).Shrink(0).Padding(t.Space(2.5), t.Space(3)).Gap(t.Space(1.5)).Children(func() {
		text(c, title, t.Type.Caption, t.Color.TextMuted)
		body()
	})
}

// chatClaim builds what the child claims: its STATUS line and summary, as it wrote
// them; or that it wrote none, or did not reply.
func chatClaim(c *ui.Context, t *theme.Tokens, tx locales.Messages, r *proto.ChatDelegation) {
	switch {
	case r.Verdict == proto.VerdictNoReply:
		text(c, tx.SessionVerdictNoReply(), t.Type.Small, t.Color.TextMuted)
	case r.Claim == nil || r.Claim.Status == "":
		text(c, tx.ChatDelegationNoStatus(), t.Type.Small, t.Color.TextMuted)
		if r.Claim != nil && r.Claim.Summary != "" {
			para(c, r.Claim.Summary, t.Type.Small, t.Color.TextSecondary).Selectable()
		}
	default:
		mono(c, t, "STATUS: "+r.Claim.Status, t.Type.Small, t.Color.TextSecondary)
		if r.Claim.Summary != "" {
			para(c, r.Claim.Summary, t.Type.Small, t.Color.TextSecondary).Selectable()
		}
	}
}

// chatChecks builds a row for each check as it came out, one that failed opening on
// the end of its output; or that they wait to run.
func chatChecks(c *ui.Context, t *theme.Tokens, tx locales.Messages, p *ChatPane, r *proto.ChatDelegation) {
	if len(r.Checks) == 0 && len(r.CheckResults) == 0 {
		text(c, tx.ChatDelegationNoChecks(), t.Type.Small, t.Color.TextMuted)
		return
	}
	if len(r.CheckResults) == 0 {
		word := tx.ChatDelegationAwaitingChecks()
		if r.Checking {
			word = tx.ChatDelegationChecking()
		}
		text(c, word, t.Type.Small, t.Color.TextMuted)
		return
	}
	ui.Column(c).Shrink(0).Margin(0, -t.Space(1.5)).Children(func() {
		for k := range r.CheckResults {
			res := &r.CheckResults[k]
			failed := res.Exit != 0 || res.TimedOut
			key := "tail:" + r.ID + ":" + strconv.Itoa(k)
			open := failed && p.delsOpen[key]
			label := tx.ChatDelegationCheckPassed(res.Cmd)
			switch {
			case res.TimedOut:
				label = tx.ChatDelegationCheckTimedOut(res.Cmd)
			case failed:
				label = tx.ChatDelegationCheckFailed(res.Cmd)
			}
			row := chatChangeRow(c.Key(key), t).Label(label)
			if failed {
				row.Role(ui.RoleDisclosure).Expanded(open)
				if row.Clicked() {
					p.toggleDelegationOpen(key)
				}
			}
			row.Children(func() {
				if failed {
					icon(c, icons.CircleX, t.Icon.Small, t.Color.Danger)
				} else {
					icon(c, icons.CircleCheck, t.Icon.Small, t.Color.Success)
				}
				mono(c, t, res.Cmd, t.Type.Small, t.Color.TextSecondary).Shrink(1).MinWidth(0).Tooltip(res.Cmd)
				grow(c)
				if res.TimedOut {
					text(c, tx.ChatDelegationTimedOut(), t.Type.Caption, t.Color.Danger).Shrink(0)
				}
				text(c, chatSpan(tx, time.Duration(res.Seconds*float64(time.Second))), t.Type.Caption, t.Color.TextMuted).
					FontFeatures(t.Type.Tabular...).Shrink(0)
			})
			if open && res.Tail != "" {
				ui.Box(c).Shrink(0).Margin(0, t.Space(1.5), t.Space(1), t.Space(1.5)).Padding(t.Space(2), t.Space(2.5)).
					Radius(t.Radius.Md).Background(t.Color.Raised).Children(func() {
					ui.Text(c, res.Tail).FontSize(t.Type.Caption.Size).Font(t.Font.Mono).FontFeatures(monoFeatures(t)...).
						TextColor(t.Color.TextSecondary).Selectable()
				})
			}
		}
	})
}

// chatDelegationChanges builds what the round changed, as the command that reported
// it measured: how many files and lines, outside its scope, commits, then a row for
// each of the first files, and what to keep in mind of the numbers.
func chatDelegationChanges(c *ui.Context, t *theme.Tokens, m *Model, p *ChatPane, card ui.Element, r *proto.ChatDelegation) {
	tx := locales.In(c.Locale())
	ch := r.Changes
	if ch == nil {
		if r.GitError != "" {
			para(c, tx.ChatDelegationGitError(r.GitError), t.Type.Caption, t.Color.TextMuted)
		}
		return
	}
	outside, others := chatPathSet(ch.Outside), chatPathSet(ch.OthersWrites)
	added, removed, counted := chatChangeTotals(ch)
	n := len(ch.Files) + ch.More
	ui.Row(c).Shrink(0).Gap(t.Space(2)).AlignItems(ui.Center).Margin(t.Space(1), 0, 0, 0).Children(func() {
		if n == 0 {
			text(c, tx.ChatDelegationNoChanges(), t.Type.Small, t.Color.TextSecondary)
		} else {
			text(c, tx.ChatDelegationChanged(n), t.Type.Small, t.Color.TextSecondary).Shrink(0)
			if counted {
				chatChangeCounts(c, t, added, removed)
			}
		}
		if k := len(ch.Outside) + ch.OutsideMore; k > 0 {
			text(c, tx.ChatDelegationOutside(k), t.Type.Small, t.Color.Warning).Shrink(0)
		}
		if ch.Commits > 0 {
			text(c, tx.ChatDelegationCommits(ch.Commits), t.Type.Small, t.Color.TextSecondary).Shrink(0)
		}
		grow(c)
		if n > 0 && r.CWD != "" && widget.Button(c, widget.Secondary, tx.ChatChangesView(), widget.Compact()).Shrink(0).Clicked() {
			m.do(Action{Kind: DoOpenChanges, Dir: r.CWD})
		}
	})
	// What it changed outside its scope comes first, not folded away; then what lies
	// in another delegation's.
	files := slices.Clone(ch.Files)
	rank := func(f proto.DelegationChange) int {
		switch {
		case outside[f.Path]:
			return 0
		case others[f.Path]:
			return 1
		}
		return 2
	}
	slices.SortStableFunc(files, func(a, b proto.DelegationChange) int { return rank(a) - rank(b) })
	mark := func(f proto.DelegationChange) chatFileMark {
		switch {
		case outside[f.Path]:
			return chatFileOutside
		case others[f.Path]:
			return chatFileOthers
		}
		return chatFileOwn
	}
	if len(files) > 0 {
		ui.Column(c).Shrink(0).Margin(0, -t.Space(1.5)).Children(func() {
			// The files outside the scope are not folded away (DESIGN §9.20).
			listed := 0
			for _, f := range files {
				if outside[f.Path] {
					listed++
				}
			}
			shown := min(len(files), max(t.Chat.ChangeFiles, 1, listed))
			for _, f := range files[:shown] {
				chatDelegationFile(c.Key(f.Path), t, m, r, f, mark(f))
			}
			if rest := files[shown:]; len(rest) > 0 {
				key := "files:" + r.ID
				if chatRest(c, t, p.delsOpen[key], card, tx.ChatChangesMore(len(rest)), tx.ChatChangesLess(), func() {
					for _, f := range rest {
						chatDelegationFile(c.Key(f.Path), t, m, r, f, mark(f))
					}
				}) {
					p.toggleDelegationOpen(key)
				}
			}
		})
	}
	var notes []string
	if ch.More > 0 {
		notes = append(notes, tx.ChatDelegationUnlisted(ch.More))
	}
	if ch.Shared {
		notes = append(notes, tx.ChatDelegationShared())
	}
	// Whose scope a file lies in is no proof of who wrote it, as the command says too.
	if k := len(ch.OthersWrites) + ch.OthersMore; k > 0 {
		notes = append(notes, tx.ChatDelegationOthers(k, chatNames(tx, ch.SharedWith)))
	}
	if ch.DirtyAtStart > 0 {
		notes = append(notes, tx.ChatDelegationDirty(ch.DirtyAtStart))
	}
	if ch.Partial {
		notes = append(notes, tx.ChatDelegationPartial())
	}
	for _, note := range notes {
		para(c, note, t.Type.Caption, t.Color.TextMuted)
	}
	if len(r.PresetChanged) > 0 {
		var parts []string
		for _, pc := range r.PresetChanged {
			parts = append(parts, strings.TrimSpace(pc.Field+" "+chatArrow(pc.From, pc.To)))
		}
		para(c, tx.ChatDelegationPresetChanged(strings.Join(parts, " · ")), t.Type.Caption, t.Color.Warning)
	}
}

// chatArrow says a change from one value to another; an empty side says nothing.
func chatArrow(from, to string) string {
	switch {
	case from == "" && to == "":
		return ""
	case from == "":
		return "→ " + to
	case to == "":
		return from + " →"
	}
	return from + " → " + to
}

// chatFileMark is what a round's changed file is to its scope.
type chatFileMark int

const (
	chatFileOwn     chatFileMark = iota
	chatFileOutside              // outside what it may write
	chatFileOthers               // in what another delegation in its tree may write
)

// chatPathSet is a set of a round's paths.
func chatPathSet(paths []string) map[string]bool {
	set := make(map[string]bool, len(paths))
	for _, p := range paths {
		set[p] = true
	}
	return set
}

// chatChangeTotals is how many lines a round's files gained and lost, all of them
// as the round reported it, or the listed ones' sum from a helper that did not.
func chatChangeTotals(ch *proto.ChatDelegationChanges) (added, removed int, counted bool) {
	// A direction without a count is not shown as none.
	if ch.Added != nil && ch.Deleted != nil {
		return *ch.Added, *ch.Deleted, true
	}
	if ch.Added != nil || ch.Deleted != nil {
		return 0, 0, false
	}
	for _, f := range ch.Files {
		if f.Added != nil && f.Deleted != nil {
			added, removed, counted = added+*f.Added, removed+*f.Deleted, true
		}
	}
	return added, removed, counted
}

// chatDelegationFile builds a changed file's row, as the changes' card has it; its
// path is from the root of the round's working tree (ADR-0077). One outside the
// round's scope, or in another delegation's, says so at its end.
func chatDelegationFile(c *ui.Context, t *theme.Tokens, m *Model, r *proto.ChatDelegation, f proto.DelegationChange, mark chatFileMark) {
	tx := locales.In(c.Locale())
	shown := textsafe.Line(f.Path, chatChangePathMost)
	dir, base := "", shown
	if i := strings.LastIndexByte(shown, '/'); i >= 0 {
		dir, base = shown[:i+1], shown[i+1:]
	}
	label := tx.ChatChangesFile(shown)
	row := chatChangeRow(c, t).Label(label).Tooltip(label)
	near := row.Hovered() || row.Focused()
	// The work tree's root is where the diff is looked up too: a file gone with its
	// folder would send the lookup to a folder no longer there.
	if root := cmp.Or(r.Changes.Root, r.CWD); row.Clicked() && root != "" {
		m.do(Action{Kind: DoOpenChanges, Dir: root, Path: path.Join(root, f.Path)})
	}
	row.Children(func() {
		ui.Row(c).Grow(1).Shrink(1).MinWidth(0).AlignItems(ui.Center).Children(func() {
			if dir != "" {
				mono(c, t, dir, t.Type.Small, t.Color.TextMuted).Shrink(100).MinWidth(0)
			}
			mono(c, t, base, t.Type.Small, t.Color.Text).Shrink(1).MinWidth(0)
		})
		switch mark {
		case chatFileOutside:
			icon(c, icons.TriangleAlert, t.Icon.Small, t.Color.Warning).Tooltip(tx.ChatDelegationOutsideTip())
		case chatFileOthers:
			icon(c, icons.Bot, t.Icon.Small, t.Color.TextMuted).Tooltip(tx.ChatDelegationOthersTip())
		}
		if f.Added != nil && f.Deleted != nil {
			chatChangeCounts(c, t, *f.Added, *f.Deleted)
		}
		ui.Box(c).Size(t.Icon.Small, t.Icon.Small).Shrink(0).TextColor(t.Color.TextMuted).Children(func() {
			if near {
				icons.Icon(c, icons.ArrowUpRight, t.Icon.Small)
			}
		})
	})
}

// chatTaskNotice builds a background task's notice: the cards of the delegations'
// rounds it brought back, the card of what a native subagent or a workflow
// reported (ADR-0046), or the line it always was. It reports whether it built anything but the line.
func chatTaskNotice(c *ui.Context, t *theme.Tokens, m *Model, p *ChatPane, name string, it *ChatItem) bool {
	tx := locales.In(c.Locale())
	key := strconv.FormatInt(it.Key().Offset, 10) + ":" + strconv.Itoa(it.Key().Index)
	if rounds := p.dels.byReport[it.Ref]; it.Ref != "" && len(rounds) > 0 {
		cards := func() {
			ui.Column(c).Shrink(0).Gap(t.Space(2)).Children(func() {
				for _, i := range rounds {
					ui.Column(c.Key("delegation:" + p.dels.rounds[i].ID)).Shrink(0).Children(func() { chatResultCard(c, t, m, p, i) })
				}
			})
		}
		if p.levels.dels == ChatCardsLine {
			// A line for them all, which opens into their cards (ADR-0060).
			ui.Column(c.Key("results-line")).Shrink(0).Children(func() {
				chatCardsFold(c, t, p, chatResultsLine(c, t, tx, p, "results:"+key, rounds), cards)
			})
			return true
		}
		ui.Column(c.Key("results")).Shrink(0).Padding(0, 0, t.Space(2), 0).Children(cards)
		return true
	}
	sub, flow := p.taskAgents(it)
	if it.Task == nil || it.Task.Result == "" && sub == nil && flow == nil {
		return false
	}
	switch p.levels.agents {
	case ChatCardsHidden:
		return false
	case ChatCardsLine:
		ui.Column(c.Key("result-line")).Shrink(0).Children(func() {
			chatCardsFold(c, t, p, chatNativeResultLine(t, tx, "result:"+key, it, sub, flow), func() {
				chatNativeResult(c, t, m, p, name, it, sub, flow)
			})
		})
		return true
	}
	chatNativeResult(c, t, m, p, name, it, sub, flow)
	return true
}

// taskAgents are the subagent and the workflow a task notice is of, as the snapshot
// knows them: by the call that started it, or for agy's subagent replies, which
// name no call, by the subagent its ref names (protocol §6.13).
func (p *ChatPane) taskAgents(it *ChatItem) (*proto.ChatSubagent, *proto.ChatWorkflow) {
	if it.ToolID == "" {
		if it.Ref != "" {
			for i := range p.agents.subs {
				if s := &p.agents.subs[i]; s.ID == it.Ref {
					return s, nil
				}
			}
		}
		return nil, nil
	}
	if i, ok := p.agents.byTool[it.ToolID]; ok {
		return &p.agents.subs[i], nil
	}
	if k, ok := p.tools[it.ToolID]; ok && k < len(p.items) {
		return nil, p.workflowOf(&p.items[k])
	}
	return nil, nil
}

// chatTaskStateWord is how a task's notice says it ended, and in what color: a
// failure in Danger, as the subagents' rows say theirs.
func chatTaskStateWord(t *theme.Tokens, tx locales.Messages, status string, flow bool) (string, ui.Color, bool) {
	switch status {
	case "failed":
		if flow {
			return tx.ChatWorkflowFailed(), t.Color.Danger, true
		}
		return tx.ChatAgentFailed(), t.Color.Danger, true
	case "killed", "stopped":
		return tx.ChatAgentStopped(), t.Color.TextMuted, false
	}
	return tx.ChatAgentDone(), t.Color.TextMuted, false
}

// ChatTask is a notice's task, cleaned for the list: none is the zero task.
func ChatTask(it *ChatItem) proto.ChatTask {
	if it.Task == nil {
		return proto.ChatTask{}
	}
	return *it.Task
}
