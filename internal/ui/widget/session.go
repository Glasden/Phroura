package widget

import (
	"cmp"
	"math"
	"strings"
	"time"

	"github.com/egoist/mygo/ui"

	"phroura/internal/textsafe"
	"phroura/internal/ui/icons"
	"phroura/internal/ui/locales"
	"phroura/internal/ui/theme"
)

// SessionState is the state of a session row's session (docs/DESIGN.md
// §9.2), which picks the marker at the row's end.
type SessionState int

const (
	// SessionIdle: the agent is idle. No marker, unless Updated.
	SessionIdle SessionState = iota
	// SessionPending: a request of Phroura's own waits, confirm or input.
	// A pulsing AccentDot.
	SessionPending
	// SessionWaiting: the agent reported it waits for the user. The
	// AccentDot without the ring, so that the ring comes from Phroura
	// alone; the tooltip quotes the agent's message.
	SessionWaiting
	// SessionRunning: a spinner.
	SessionRunning
	// SessionError: a Danger circle-x.
	SessionError
	// SessionShell: no agent, or the agent ended. No marker, unless Updated.
	SessionShell
	// SessionResumable: the tmux session is gone, the agent's conversation
	// is not. The row is dimmed, a Resume button in place of the marker.
	SessionResumable
)

// Session is what a session row shows.
type Session struct {
	// Name is the tmux session's name: it identifies the row.
	Name string
	// Title is what the row shows: the name the user gave it, or the title
	// of the agent's conversation in it; "" shows Name.
	Title string
	Icon  icons.Name // the agent's mark, SquareTerminal for a shell
	State SessionState
	// Status is the state in words, for the tooltip: what a pending
	// request waits for, in Phroura's words; the agent's message, which
	// the tooltip quotes while it waits; how long it has been idle; or
	// the shell's command.
	Status string
	// Updated marks what happened while the user was not looking: the
	// agent finished a turn. A dot shows it, as it does Unread.
	Updated bool
	// Unread counts the agent's content routed to the session while it is
	// not attached (protocol §5.6).
	Unread int
	// External marks a session Phroura did not create (§9.13); Clients
	// counts the tmux clients that have it attached.
	External bool
	Clients  int
	// Offline marks a session of a connection being restored: its marker
	// stands still, hollow, and the row is dimmed.
	Offline bool
	// IdleSince is when the agent of a SessionIdle session went idle, as
	// its hook told; zero when not known. The tooltip says for how long,
	// after the agent's name in Status.
	IdleSince time.Time
	// Child is the display name of a session a parent agent started
	// (ADR-0016); Parent is that parent's session while it lives, and the
	// row goes under its row. A child without a Parent stays in the list by
	// its directory. Created (RFC 3339) orders a parent's children.
	Child, Parent, Created string
	// ParentTitle is what Parent's row is called (DisplayName), for the tooltip;
	// "" says Parent.
	ParentTitle string
	// Spawn is the id of the spawn a child runs (protocol §5.5), "" for any other
	// session: a delegation's round finds its session by it, as the name may go to
	// a new session once the child's has closed (ADR-0077).
	Spawn string
	// Preset is the preset a child runs, shown after its title (ADR-0018).
	Preset string
	// Coordinator marks a coordinator session (ADR-0130): Network after its
	// title, and a line of its tooltip.
	Coordinator bool
	// Note is what Phroura knows of a child that its marker cannot say. The
	// tooltip says it in place of Status.
	Note SessionNote
	// Round is a delegated child's round (ADR-0027), 0 for any other session,
	// and Verdict its round's outcome. The tooltip says both, an overview card
	// the verdict in place of the state's word; the marker stays the state's.
	Round   int
	Verdict SessionVerdict
	// Background counts what the agent of a SessionIdle session left running
	// behind the turn that ended, as its hook said then (ADR-0044): the session
	// is idle, and will start a turn by itself as they end. The row says how
	// many after its title, and the tooltip which.
	Background SessionBackground
	// Unclaimed counts the delegations under a parent's session whose result
	// ended a minute ago or more with neither the parent agent reading it nor
	// anything waiting for it: its wake-up may be lost. A dot shows it, as it
	// does Updated, until the parent agent picks the results up.
	Unclaimed int
}

// DisplayName is what the session is called wherever it shows (DESIGN §9.2):
// its row, its tab, its notifications. Server text: clean it where it shows.
func (s Session) DisplayName() string { return cmp.Or(s.Title, s.Child, s.Name) }

// SessionBackground counts what an agent left running behind a turn that
// ended (protocol §5.5): its own subagents, its workflows, and whatever else
// it calls a background task.
type SessionBackground struct{ Subagents, Workflows, Other int }

// Total is how many there are in all.
func (b SessionBackground) Total() int { return b.Subagents + b.Workflows + b.Other }

// sessionBackground is how many tasks s's row says run behind it: only while
// its agent is idle, as the count is of the turn that last ended.
func sessionBackground(s Session) int {
	if s.State != SessionIdle {
		return 0
	}
	return max(s.Background.Total(), 0)
}

// SessionVerdict is a delegation's verdict (protocol §7.8), as Phroura says it.
// The sub-agent's claims show as its own: what checks found is said apart.
type SessionVerdict uint8

const (
	SessionVerdictNone SessionVerdict = iota
	SessionVerdictWorking
	SessionVerdictNeedsUser
	SessionVerdictDone
	SessionVerdictClaimed
	SessionVerdictUnmet
	SessionVerdictPartial
	SessionVerdictQuestion
	SessionVerdictFailed
	SessionVerdictNoReport
	SessionVerdictNoReply
	SessionVerdictInterrupted
	SessionVerdictCrashed
	SessionVerdictClosed
)

// SessionVerdictWord is v in a word, "" for none.
func SessionVerdictWord(msgs locales.Messages, v SessionVerdict) string {
	switch v {
	case SessionVerdictWorking:
		return msgs.SessionWordRunning()
	case SessionVerdictNeedsUser:
		return msgs.SessionWordNeedsYou()
	case SessionVerdictDone:
		return msgs.SessionVerdictDone()
	case SessionVerdictClaimed:
		return msgs.SessionVerdictClaimed()
	case SessionVerdictUnmet:
		return msgs.SessionVerdictUnmet()
	case SessionVerdictPartial:
		return msgs.SessionVerdictPartial()
	case SessionVerdictQuestion:
		return msgs.SessionVerdictQuestion()
	case SessionVerdictFailed:
		return msgs.SessionVerdictFailed()
	case SessionVerdictNoReport:
		return msgs.SessionVerdictNoReport()
	case SessionVerdictNoReply:
		return msgs.SessionVerdictNoReply()
	case SessionVerdictInterrupted:
		return msgs.SessionVerdictInterrupted()
	case SessionVerdictCrashed:
		return msgs.SessionWordError()
	case SessionVerdictClosed:
		return msgs.SessionVerdictClosed()
	}
	return ""
}

// SessionVerdictTone is the color of v's word. Only needing the user has the
// accent (DESIGN §5.3); passing checks are a success, a failed one warns, a
// crash is an error, and what the sub-agent claims reads as plain text.
func SessionVerdictTone(t *theme.Tokens, v SessionVerdict) ui.Color {
	switch v {
	case SessionVerdictNeedsUser:
		return t.Color.AccentInk
	case SessionVerdictDone:
		return t.Color.Success
	case SessionVerdictUnmet:
		return t.Color.Warning
	case SessionVerdictCrashed:
		return t.Color.Danger
	case SessionVerdictClaimed, SessionVerdictPartial, SessionVerdictQuestion, SessionVerdictFailed, SessionVerdictNoReport:
		return t.Color.Text
	case SessionVerdictClosed:
		return t.Color.TextMuted
	}
	return t.Color.TextSecondary
}

// SessionNote is a Session's Note.
type SessionNote uint8

const (
	SessionNoteNone SessionNote = iota
	// SessionNoteNoSignal: the child has shown no sign of starting its task;
	// it may be stuck on a startup dialog (protocol §6.12).
	SessionNoteNoSignal
	// SessionNoteTurnFailed: an API error ended the child's turn.
	SessionNoteTurnFailed
	// SessionNoteChildError: the child's command failed.
	SessionNoteChildError
	// SessionNoteLaunchFailed: the child's command never started.
	SessionNoteLaunchFailed
)

// SessionRowResult is what the user did with a session row in this frame.
type SessionRowResult struct {
	// Row is the row; its Clicked reports that the user chose the session.
	Row ui.Element
	// Resume reports a click on the Resume button.
	Resume bool
	// Menu is the item of the row's menu chosen, -1 for none.
	Menu int
}

type sessionKey struct{}

// sessionRowState is a row's state from frame to frame: its menu, open
// from its … button, and its session's state since when, which the ring
// and the spinner start from.
type sessionRowState struct {
	menu  bool
	seen  bool
	state SessionState
	since time.Time
}

// SessionRow builds a row of the session list (docs/DESIGN.md §9.2): one
// line, Height.Field high, with the agent's mark, the title, and at its end
// the status marker, or a … button opening menu, as a secondary click and
// the menu key do: the button takes the marker's place while the row is
// hovered, its menu is open or the button has the keyboard focus. What the
// row leaves out, from the end of a long title to the agent's message, its
// tooltip says. The selected row lies on Selected, outlined (ADR-0092). Build each row with
// c.Key of its session's name, or alone in an element keyed so, as the
// session list's items are (theme.Motion.List).
//
// The title and the tooltip are made safe for display (internal/textsafe):
// they come from the server, the status from the agent. The ring of a
// pending dot and the spinner are drawn in Draw callbacks at
// Motion.AmbientFPS (§7.3 level 1), and are still where motion is reduced
// (§7.4).
func SessionRow(c *ui.Context, s Session, selected bool, menu []MenuItem) SessionRowResult {
	t := theme.Of(c)
	tr := t.SessionRow
	msgs := locales.In(c.Locale())
	res := SessionRowResult{Menu: -1}
	title := s.DisplayName()
	title = textsafe.Line(title, 200)
	// A row under its parent's starts further in, its background still the
	// list's width, so that it stays one more row to point at.
	indent := float32(0)
	if s.Parent != "" {
		indent = tr.ChildIndent
	}
	row := ui.ButtonBase(c).Label(title).Tooltip(sessionTip(msgs, s, c.Now())).Height(tr.Height).
		Padding(0, t.Space(2), 0, t.Space(2)+indent).Gap(t.Space(2.5)).Radius(tr.Radius).AlignItems(ui.Center).
		Border(1, ui.Transparent).Transition(t.Motion.Colors())
	res.Row = row
	st := ui.Local(row, sessionKey{}, func() sessionRowState { return sessionRowState{} })
	if !st.seen || st.state != s.State {
		st.seen, st.state, st.since = true, s.State, c.Now()
	}
	hovered := row.Hovered()
	mark, weight := tr.Mark, t.Type.Body.Weight
	switch {
	case selected:
		row.Background(tr.Selected).Border(1, tr.SelectedBorder)
		mark, weight = tr.MarkActive, theme.Medium
	case hovered:
		row.Background(tr.Hover)
		mark = tr.MarkActive
	}
	content := float32(1)
	if s.Offline || s.State == SessionResumable {
		content = t.Opacity.Dim
	}
	row.Children(func() {
		icons.Icon(c, s.Icon, t.Icon.Medium).Shrink(0).TextColor(mark).Opacity(content)
		// The title keeps some room beside a long Resume button. A child's
		// preset stays where they do not both fit: with its footer hidden, it
		// tells the child by what it runs (ADR-0018).
		ui.Row(c).Grow(1).Shrink(1).MinWidth(t.Space(12)).AlignItems(ui.Baseline).Gap(t.Space(1)).Opacity(content).Children(func() {
			ui.Text(c, title).SingleLine().Shrink(1).MinWidth(0).
				FontSize(t.Type.Body.Size).FontWeight(weight).TextColor(tr.Title)
			if s.Coordinator {
				icons.Icon(c, icons.Network, t.Icon.Small).Shrink(0).AlignSelf(ui.Center).TextColor(t.Color.TextMuted).
					Label(msgs.SessionCoordinator())
			}
			if s.Preset != "" && s.Preset != title {
				ui.Text(c, "· "+textsafe.Line(s.Preset, 32)).SingleLine().Shrink(0).
					FontSize(t.Type.Caption.Size).FontWeight(t.Type.Caption.Weight).TextColor(t.Color.TextMuted)
			}
			// Where a child's preset is, and as quiet: nothing here is the user's
			// to deal with (DESIGN §5).
			if n := sessionBackground(s); n > 0 {
				ui.Text(c, "· "+msgs.SessionBackground(n)).SingleLine().Shrink(0).
					FontSize(t.Type.Caption.Size).FontWeight(t.Type.Caption.Weight).TextColor(t.Color.TextMuted).
					FontFeatures(t.Type.Tabular...)
			}
		})
		m := sessionMarker(s)
		if s.State == SessionResumable {
			res.Resume = Button(c, Secondary, msgs.SessionResume(), Compact()).Shrink(0).Clicked()
		}
		if m == markNone && len(menu) == 0 {
			return
		}
		// The marker and the … button share the row's end: the button
		// shows while hovered, its menu is open, or the row or the button
		// has the keyboard focus, and the marker the rest of the time. A
		// hidden button takes no focus, so it shows as Tab reaches the
		// row, for the next Tab to reach it. The slot keeps its width, so
		// that the row does not reflow as the pointer comes.
		slot := tr.MarkerSlot
		if len(menu) > 0 {
			slot = t.Button.Height
		}
		ui.Box(c).Size(slot, slot).Shrink(0).Center().Children(func() {
			more := false
			if len(menu) > 0 {
				b := IconButton(c, icons.Ellipsis, msgs.SessionMore()).Absolute().Top(0).Left(0)
				more = hovered || st.menu || row.FocusVisible() || b.FocusVisible()
				if !more {
					b.Opacity(0).IgnoreInput(true)
				}
				if b.Clicked() {
					st.menu = !st.menu
				}
				if i := Menu(c, b, &st.menu, menu); i >= 0 {
					res.Menu = i
				}
			}
			if m != markNone && !more {
				ui.Box(c).Size(tr.MarkerSlot, tr.MarkerSlot).Center().Opacity(content).Children(func() {
					sessionMarkerView(c, t, m, s.Offline, st.since)
				})
			}
		})
	})
	if len(menu) > 0 {
		if i := ContextMenu(c, row, menu); i >= 0 {
			res.Menu = i
		}
	}
	return res
}

// A marker is what a session row shows at its end (§9.2).
type marker int

const (
	markNone marker = iota
	markPending
	markWaiting
	markError
	markRunning
	markUpdated
)

// Attention is what a session asks of the user, as its row's marker says
// (§9.2): the app icon shows the most that any session asks (§9.18).
type Attention int

const (
	// AttentionNone: nothing, or nothing to do for the user, as an agent
	// running or an error.
	AttentionNone Attention = iota
	// AttentionUpdated: the neutral dot, what happened unseen.
	AttentionUpdated
	// AttentionNeeded: a red dot, a request of Phroura's or the agent
	// waiting for the user.
	AttentionNeeded
)

// SessionAttention returns what s asks of the user, as its row's marker
// says. Offline, an agent waiting may be so no longer, and only what came
// unseen still holds.
func SessionAttention(s Session) Attention {
	switch sessionMarker(s) {
	case markPending, markWaiting:
		if !s.Offline {
			return AttentionNeeded
		}
	case markUpdated:
		return AttentionUpdated
	}
	if s.Offline && (s.Updated || s.Unread > 0 || s.Unclaimed > 0) {
		return AttentionUpdated
	}
	return AttentionNone
}

// sessionMarker returns the marker of s: the first that applies of a
// request of Phroura's waiting, the agent waiting, an error, the agent
// running and what happened unseen.
func sessionMarker(s Session) marker {
	switch s.State {
	case SessionPending:
		return markPending
	case SessionWaiting:
		return markWaiting
	case SessionError:
		return markError
	case SessionRunning:
		return markRunning
	case SessionResumable:
		return markNone
	}
	if s.Updated || s.Unread > 0 || s.Unclaimed > 0 {
		return markUpdated
	}
	return markNone
}

type groupMarkerKey struct{}

// groupMarkerState is a group marker's state from frame to frame: the
// marker it showed and since when, which the ring and the spinner start
// from.
type groupMarkerState struct {
	seen  bool
	mark  marker
	since time.Time
}

// GroupMarker builds, for a collapsed group of the session list, the most
// urgent of its sessions' markers (§9.2, ADR-0032), as their rows would,
// in a box MarkerSlot wide; nothing when none has one. It reports whether
// it built one. Build it alone in an element keyed by the group.
func GroupMarker(c *ui.Context, ss []Session) bool {
	best, offline := markNone, false
	for _, s := range ss {
		if m := sessionMarker(s); m != markNone && (best == markNone || m < best) {
			best, offline = m, s.Offline
		}
	}
	if best == markNone {
		return false
	}
	t := theme.Of(c)
	tr := t.SessionRow
	box := ui.Box(c).Size(tr.MarkerSlot, tr.MarkerSlot).Shrink(0).Center()
	st := ui.Local(box, groupMarkerKey{}, func() groupMarkerState { return groupMarkerState{} })
	if !st.seen || st.mark != best {
		st.seen, st.mark, st.since = true, best, c.Now()
	}
	box.Children(func() { sessionMarkerView(c, t, best, offline, st.since) })
	return true
}

// sessionMarkerView draws marker m, from since: a dot, hollow while
// offline, with a spreading ring for a pending request; a spinner, still
// while offline; or the error's mark.
func sessionMarkerView(c *ui.Context, t *theme.Tokens, m marker, offline bool, since time.Time) {
	tr := t.SessionRow
	switch m {
	case markRunning:
		Spinner(c, tr.SpinnerSize, tr.Spinner, since, offline)
	case markPending:
		statusDot(c, t, tr.PendingDot, offline, true, since)
	case markWaiting:
		statusDot(c, t, tr.PendingDot, offline, false, since)
	case markError:
		// A mark, not a dot: in shape too, apart from the red dots that
		// wait for the user.
		icons.Icon(c, icons.CircleX, tr.SpinnerSize).TextColor(tr.ErrorDot)
	case markUpdated:
		statusDot(c, t, tr.UpdatedDot, offline, false, since)
	}
}

// statusDot draws a status dot, hollow while offline, with a ring spreading
// from it every Motion.PulseWaiting from since when ring is set, unless
// motion is reduced or the session is offline. While the window is
// minimized the ring asks for no frames (Motion.Paused).
func statusDot(c *ui.Context, t *theme.Tokens, color ui.Color, offline, ring bool, since time.Time) {
	tr := t.SessionRow
	dot := ui.Box(c).Size(tr.Dot, tr.Dot).Radius(tr.Dot / 2)
	if offline {
		dot.Border(1.5, color)
	} else {
		dot.Background(color)
	}
	if !ring || offline || t.Motion.Reduced {
		return
	}
	period, fps, paused := t.Motion.PulseWaiting, float32(t.Motion.AmbientFPS), t.Motion.Paused
	dot.DrawOver(func(p *ui.Painter, r ui.Rect) {
		phase := cycle(p.Now(), since, period)
		cx, cy := r.X+r.W/2, r.Y+r.H/2
		rad := tr.Dot/2 + phase*tr.Dot*.75
		// Fades out as it spreads, easing out.
		alpha := float32(.55 * math.Pow(float64(1-phase), 1.6))
		p.Stroke(ui.Rect{X: cx - rad, Y: cy - rad, W: 2 * rad, H: 2 * rad}, color.Alpha(alpha), rad, 1.5)
		if !paused {
			p.AnimationFrameRate(fps)
		}
	})
}

// sessionTip is the tooltip of s's row at now: its title in full, as the row
// may cut it short, then its state in words and what else the row leaves out, a
// line each. The tmux session's name is not among them: a session Phroura named
// shows it until its agent's conversation has a title, and that is the name to
// go by then.
func sessionTip(msgs locales.Messages, s Session, now time.Time) string {
	lines := []string{textsafe.Line(s.DisplayName(), 200)}
	if s.Parent != "" {
		lines = append(lines, msgs.SessionChildOf(textsafe.Line(cmp.Or(s.ParentTitle, s.Parent), 200)))
	}
	if s.Coordinator {
		lines = append(lines, msgs.SessionCoordinator())
	}
	switch note := sessionNote(msgs, s.Note); {
	case note != "":
		lines = append(lines, note)
	case s.Status != "":
		status := textsafe.Line(s.Status, 200)
		switch {
		case s.State == SessionWaiting:
			status = msgs.SessionQuote(status)
		case s.State == SessionIdle && !s.IdleSince.IsZero():
			status = idleFor(msgs, status, now.Sub(s.IdleSince))
		}
		lines = append(lines, status)
	}
	if s.Round > 0 {
		round := msgs.DelegationRound(s.Round)
		if word := SessionVerdictWord(msgs, s.Verdict); word != "" {
			round = msgs.SessionDelegation(s.Round, word)
		}
		lines = append(lines, round)
	}
	if sessionBackground(s) > 0 {
		var what []string
		if n := s.Background.Subagents; n > 0 {
			what = append(what, msgs.SessionBackgroundSubagents(n))
		}
		if n := s.Background.Workflows; n > 0 {
			what = append(what, msgs.SessionBackgroundWorkflows(n))
		}
		if n := s.Background.Other; n > 0 {
			what = append(what, msgs.SessionBackgroundOther(n))
		}
		lines = append(lines, msgs.SessionBackgroundTip(strings.Join(what, msgs.ListSeparator())))
	}
	if s.Unread > 0 {
		lines = append(lines, msgs.SessionUnread(s.Unread))
	}
	if s.Unclaimed > 0 {
		lines = append(lines, msgs.SessionUnclaimed(s.Unclaimed))
	}
	if s.External {
		lines = append(lines, msgs.SessionExternal())
	}
	if s.Clients > 1 {
		lines = append(lines, msgs.SessionClients(s.Clients))
	}
	return strings.Join(lines, "\n")
}

// sessionNote is a SessionNote in words, "" for none.
func sessionNote(msgs locales.Messages, note SessionNote) string {
	switch note {
	case SessionNoteNoSignal:
		return msgs.SessionNoSignal()
	case SessionNoteTurnFailed:
		return msgs.SessionTurnFailed()
	case SessionNoteChildError:
		return msgs.SessionChildError()
	case SessionNoteLaunchFailed:
		return msgs.SessionLaunchFailed()
	}
	return ""
}

// idleFor is the agent's name and how long it has been idle, d, in the
// largest whole unit (§9.2).
func idleFor(msgs locales.Messages, agent string, d time.Duration) string {
	switch {
	case d < time.Minute:
		return msgs.SessionIdleNow(agent)
	case d < time.Hour:
		return msgs.SessionIdleMinutes(agent, int(d/time.Minute))
	case d < 24*time.Hour:
		return msgs.SessionIdleHours(agent, int(d/time.Hour))
	}
	return msgs.SessionIdleDays(agent, int(d/(24*time.Hour)))
}

// cycle returns how far into its period, from 0 to 1, a cycle started at
// since is at now; one with no start counts from the Unix epoch. Not from
// the zero time: Sub saturates beyond 292 years, and the phase would stand
// still.
func cycle(now, since time.Time, period time.Duration) float32 {
	if since.IsZero() {
		since = time.Unix(0, 0)
	}
	d := now.Sub(since) % period
	if d < 0 {
		d += period
	}
	return float32(d) / float32(period)
}
