package app

import (
	"context"
	"errors"
	"slices"
	"strings"
	"sync/atomic"
	"time"
	"unicode/utf8"

	"phroura/internal/proto"
	"phroura/internal/ui/view"
)

// errPanelNoRead is what a reread brings when no read came back in time: the prompt
// stays as it showed, for the reads that come after to tell.
var errPanelNoRead = errors.New("no read in time")

const (
	chatPanelReadEvery = 100 * time.Millisecond
	chatPanelReadLimit = 1500 * time.Millisecond
	chatPanelIdleLimit = 30 * time.Second
)

// chatPanelAction binds an answer and its follow-up calls to the Chat that
// displayed it. Only stopped is shared with the queue worker.
type chatPanelAction struct {
	c                 *connection
	q                 *chatQueue
	cs                *chatState
	name, agent, path string
	proc              agentProcess
	panePID           int
	follows           int
	before            view.ChatPrompt
	id, text          string
	started           time.Time
	escaped           bool
	// gone says that a read since the Esc found no prompt: any after it is another,
	// drawn alike or not.
	gone            bool
	stopped         atomic.Bool
	retry, deadline func()
	// timers counts the stops of retry and deadline, for a timer whose fn was posted as
	// it was stopped (later).
	timers int
}

func (a *App) chatPromptAct(name string, act *view.ChatPromptAct) {
	cs, c := a.chats[name], a.current
	if cs == nil || act == nil || c == nil || !a.live(c) || c.chatQueue == nil || !cs.prompt.on {
		return
	}
	p := &cs.pane.Prompt
	if !p.Native() || p.Doing != view.ChatPromptIdle || p.Screen.Token != act.Token || p.Hold || cs.prompt.holdGap {
		// Held: a read found none since this prompt showed, and one drawn just alike
		// may be there now, whose token would be the same (protocol §6.14). The next
		// read tells, and arms it anew.
		return
	}
	f := p.Screen.Form
	var doing view.ChatPromptDoing
	switch act.Kind {
	case view.ChatPromptKeysAnswer:
		doing = view.ChatPromptAnswering
	case view.ChatPromptKeysTick:
		if act.Option < 0 || act.Option >= len(f.Options) {
			return
		}
		doing = view.ChatPromptTicking
	case view.ChatPromptKeysNext, view.ChatPromptWordsNext:
		doing = view.ChatPromptNexting
	case view.ChatPromptKeysClose:
		doing = view.ChatPromptClosing
	case view.ChatPromptWords:
		doing = view.ChatPromptWording
	default:
		return
	}
	text := proto.NormalizeChatText(act.Text)
	words := act.Kind == view.ChatPromptWords || act.Kind == view.ChatPromptWordsNext
	if words {
		if text == "" || f.Input == nil && len(f.Cancel) == 0 {
			return
		}
		// The field as Enter took it, which the model may not have caught up with: what
		// goes back to it, or to the Chat's box, if the words don't go. It takes no
		// keys till the answer lands.
		cs.pane.PromptWords = act.Text
	} else if len(act.Keys) == 0 {
		return
	}
	a.chatPromptUnsay(cs)

	op := &chatPanelAction{
		c: c, q: c.chatQueue, cs: cs, name: name, agent: cs.agent, path: cs.path,
		proc: cs.proc, panePID: cs.prompt.panePID, follows: cs.follows,
		before: *p, id: cs.prompt.id, text: text, started: a.now(),
	}
	cs.prompt.action = op
	if cs.prompt.timer != nil {
		cs.prompt.timer()
		cs.prompt.timer = nil
	}
	p.Doing, p.Notice = doing, view.ChatPromptNoNotice
	if doing == view.ChatPromptTicking {
		p.Ticking = act.Option + 1
	}
	a.noteInput(name)
	a.AfterFrame()
	if words {
		a.chatPanelWords(op, act.Kind == view.ChatPromptWordsNext)
	} else {
		a.chatPanelKeys(op, act.Token, slices.Clone(act.Keys), false)
	}
}

func (op *chatPanelAction) sameTarget(a *App) bool {
	cs := op.cs
	return a.chats[op.name] == cs && cs.agent == op.agent && cs.path == op.path &&
		cs.follows == op.follows && (op.proc.pid == 0 || cs.proc == op.proc)
}

func (op *chatPanelAction) seesSameAgent(ag *proto.PaneAgent) bool {
	pid := op.panePID
	if pid == 0 {
		pid = op.proc.pid
	}
	return ag == nil || proto.ShownAgentKind(ag.Kind) == op.agent &&
		(pid == 0 || ag.PID == 0 || ag.PID == pid) &&
		(ag.TranscriptPath == "" || chatSameRecord(op.agent, op.path, ag.TranscriptPath))
}

// later runs fn on the UI thread after d, unless the action's timers stop first: a
// timer that fired has its fn posted already, which its stop can't take back.
func (op *chatPanelAction) later(a *App, d time.Duration, fn func()) func() {
	n := op.timers
	return a.after(d, func() {
		if op.timers == n {
			fn()
		}
	})
}

func (op *chatPanelAction) stopTimers() {
	op.timers++
	if op.retry != nil {
		op.retry()
		op.retry = nil
	}
	if op.deadline != nil {
		op.deadline()
		op.deadline = nil
	}
}

func chatPanelStop(cs *chatState) {
	if op := cs.prompt.action; op != nil {
		op.stopped.Store(true)
		op.stopTimers()
		cs.prompt.action = nil
		cs.pane.Prompt.Doing, cs.pane.Prompt.Ticking = view.ChatPromptIdle, 0
	}
}

// chatPanelCurrent checks a completed or deferred call on the UI thread.
func (a *App) chatPanelCurrent(op *chatPanelAction) bool {
	if a.shutdown || op.cs.prompt.action != op {
		return false
	}
	if !op.sameTarget(a) {
		a.chatPromptForget(op.cs)
		a.AfterFrame()
		return false
	}
	if !a.live(op.c) || op.c.chatQueue != op.q {
		a.chatPanelOffline(op)
		return false
	}
	return true
}

func chatPanelCall[T any](a *App, op *chatPanelAction, call func(context.Context) (T, error), done func(T, error)) {
	op.q.add(a.worker, func() {
		if op.stopped.Load() {
			return
		}
		ctx, cancel := context.WithTimeout(op.c.ctx, chatCallTimeout)
		res, err := call(ctx)
		cancel()
		a.o.Platform.Post(func() {
			if a.chatPanelCurrent(op) {
				done(res, err)
			}
		})
	})
}

func (a *App) chatPanelPress(op *chatPanelAction, token string, keys []string, done func(proto.ChatActionResult, error)) {
	p := proto.ChatKeysParams{Session: op.name, Agent: op.agent, Token: token, Keys: keys}
	if err := p.Validate(); err != nil {
		done(proto.ChatActionResult{}, err)
		return
	}
	chatPanelCall(a, op, func(ctx context.Context) (proto.ChatActionResult, error) {
		return op.q.serve.Keys(ctx, p)
	}, done)
}

func (a *App) chatPanelKeys(op *chatPanelAction, token string, keys []string, wordsNext bool) {
	a.chatPanelPress(op, token, keys, func(res proto.ChatActionResult, err error) {
		if err != nil || !res.Sent {
			a.chatPanelFailed(op, res.Reason, err)
			return
		}
		op.cs.prompt.answered = a.now()
		a.chatPanelReread(op, token, func(res proto.ChatPromptResult, err error) {
			if wordsNext && err == nil && !a.chatPanelSameForm(op, res) {
				op.cs.pane.PromptWords = ""
			}
			arm := op.cs.pane.Prompt.Doing != view.ChatPromptTicking
			a.chatPanelShow(op, res, err, arm, view.ChatPromptNoNotice, false)
		})
	})
}

func (a *App) chatPanelWords(op *chatPanelAction, next bool) {
	f, token := op.before.Screen.Form, op.before.Screen.Token
	if f.Input == nil {
		a.chatPanelCloseAndSend(op)
		return
	}
	if next && f.Input.Text == op.text && chatPanelChecked(f.Input) && len(f.Next) != 0 {
		a.chatPanelKeys(op, token, f.Next, true)
		return
	}
	p := proto.ChatFillParams{Session: op.name, Agent: op.agent, Token: token, Text: op.text}
	if err := p.Validate(); err != nil {
		a.chatPanelFailed(op, "", err)
		return
	}
	chatPanelCall(a, op, func(ctx context.Context) (proto.ChatSendResult, error) {
		return op.q.serve.Fill(ctx, p)
	}, func(res proto.ChatSendResult, err error) {
		switch {
		case len(f.Cancel) != 0 && (res.Reason == proto.ChatReasonNoInput || codeReason(err) == "method_not_found"):
			a.chatPanelCloseAndSend(op)
		case err != nil || !res.Sent:
			a.chatPanelFailed(op, res.Reason, err)
		default:
			op.cs.prompt.answered = a.now()
			if !next || f.Input.Submit {
				op.cs.pane.PromptWords = ""
				a.chatPanelReread(op, token, func(res proto.ChatPromptResult, err error) {
					a.chatPanelShow(op, res, err, true, view.ChatPromptNoNotice, false)
				})
				return
			}
			a.chatPanelReread(op, token, func(res proto.ChatPromptResult, err error) {
				a.chatPanelFilledNext(op, res, err)
			})
		}
	})
}

func chatPanelChecked(input *proto.ChatFormInput) bool {
	return input != nil && (input.Checked == nil || *input.Checked)
}

func chatPanelSameTicks(before, after *proto.ChatForm) bool {
	return slices.EqualFunc(before.Options, after.Options, func(x, y proto.ChatFormOption) bool {
		if x.Checked == nil || y.Checked == nil {
			return x.Checked == y.Checked
		}
		return *x.Checked == *y.Checked
	})
}

func (a *App) chatPanelFilledNext(op *chatPanelAction, res proto.ChatPromptResult, err error) {
	if err == nil && a.chatPanelSameForm(op, res) {
		f := res.Screen.Form
		if chatPanelSameTicks(op.before.Screen.Form, f) && chatPanelChecked(f.Input) && len(f.Next) != 0 && !chatPanelFilled(f.Input.Text, op.text) {
			// The field holds something else than what went in, or what can't be told
			// from it: the page stays, for the user to look at before going on, and the
			// words stay in the panel's field.
			a.chatPanelShow(op, res, nil, false, view.ChatPromptUnconfirmed, false)
			return
		}
		if chatPanelSameTicks(op.before.Screen.Form, f) && chatPanelChecked(f.Input) && len(f.Next) != 0 {
			a.chatPromptShowNative(op.cs, op.name, res)
			op.before, op.id = op.cs.pane.Prompt, res.ID
			a.AfterFrame()
			a.chatPanelKeys(op, res.Screen.Token, f.Next, true)
			return
		}
	}
	if err == nil && !res.Open && !res.InMode {
		// The words went in, and the prompt went before its page was turned: by the TUI
		// on them, or by another hand; which, isn't known.
		a.chatPanelShow(op, res, nil, true, view.ChatPromptUnconfirmed, false)
		return
	}
	// A read that failed says nothing of the page: the words went in, and the rest isn't
	// known (chatPanelShow).
	a.chatPanelShow(op, res, err, true, view.ChatPromptNoNotice, err == nil)
}

// chatPanelFilled says that what a read found in a prompt's field, read, is the text
// that was filled, sent: alike but for the white space the screen wraps, or its start
// when the server cut it (proto.MaxChatFormTextChars).
func chatPanelFilled(read, sent string) bool {
	norm := func(s string) string { return strings.Join(strings.Fields(s), " ") }
	r, s := norm(read), norm(sent)
	if r == s {
		return r != ""
	}
	// Cut, it is the limit's length to the rune, its last the ellipsis; shorter, an
	// ellipsis is what someone wrote.
	if utf8.RuneCountInString(read) == proto.MaxChatFormTextChars {
		if cut, ok := strings.CutSuffix(r, "…"); ok && strings.TrimSpace(cut) != "" {
			return strings.HasPrefix(s, strings.TrimSpace(cut))
		}
	}
	return false
}

func (a *App) chatPanelSameForm(op *chatPanelAction, res proto.ChatPromptResult) bool {
	return !op.cs.prompt.holdGap && chatPromptHasForm(res) && chatPromptSameForm(op.id, op.before, res.ID,
		a.chatPromptWaiting(op.name, res), view.ChatScreenClean(res.Screen))
}

// chatPanelReread reads once on refusal, or until the answered token changes.
// The deadline leaves an in-flight read to finish on the shared serve.
func (a *App) chatPanelReread(op *chatPanelAction, token string, done func(proto.ChatPromptResult, error)) {
	p := chatPromptParams(op.name, op.agent)
	var read func()
	var expired bool
	var last proto.ChatPromptResult
	lastErr := errPanelNoRead
	// One read on a refusal is bounded as the rereads after a key are: a read stuck on
	// the server does not keep the panel from the user for a whole call's time.
	op.deadline = op.later(a, chatPanelReadLimit, func() {
		expired = true
		op.stopTimers()
		if a.chatPanelCurrent(op) {
			done(last, lastErr)
		}
	})
	read = func() {
		asked := a.now()
		chatPanelCall(a, op, func(ctx context.Context) (proto.ChatPromptResult, error) {
			return op.q.serve.Prompt(ctx, p)
		}, func(res proto.ChatPromptResult, err error) {
			if expired {
				return
			}
			if !a.chatPanelTakeAgent(op, res.Agent, asked) {
				return
			}
			last, lastErr = res, err
			if token != "" && err == nil && res.Open && !res.InMode && res.Screen != nil && res.Screen.Token == token {
				op.retry = op.later(a, chatPanelReadEvery, read)
				return
			}
			op.stopTimers()
			done(res, err)
		})
	}
	read()
}

func (a *App) chatPanelTakeAgent(op *chatPanelAction, ag *proto.PaneAgent, asked time.Time) bool {
	if ag == nil {
		return true
	}
	if !op.seesSameAgent(ag) {
		if op.escaped && op.cs.pane.PromptWords == "" {
			op.cs.pane.PromptWords = op.text
		}
		a.chatPromptForget(op.cs)
		a.chatSendRefused(op.cs, view.ChatSendChanged)
		a.AfterFrame()
		return false
	}
	a.chatPromptApplySelf(op.name, *ag, asked)
	if op.panePID == 0 {
		op.panePID = ag.PID
	}
	if op.proc.pid == 0 && ag.PID != 0 {
		op.proc = op.cs.proc
	}
	return a.chatPanelCurrent(op)
}

func (a *App) chatPanelFailed(op *chatPanelAction, reason string, err error) {
	switch {
	case chatPanelDisconnected(err):
		a.chatPanelOffline(op)
	case err != nil && chatPanelRefusedBefore(err):
		a.chatPanelFinish(op, view.ChatPromptTerminal)
	case err != nil:
		// A timeout, or a failure that may come after the keys: they may have gone in
		// or not. A read shows what is there now, and the notice says what isn't known.
		a.chatPanelReread(op, "", func(res proto.ChatPromptResult, err error) {
			a.chatPanelShow(op, res, err, true, view.ChatPromptUncertain, false)
		})
	case reason == proto.ChatReasonBusy:
		a.chatPanelFinish(op, view.ChatPromptBusy)
	default:
		notice, redraw := view.ChatPromptNoNotice, false
		switch reason {
		case proto.ChatReasonChanged, proto.ChatReadyIdle, proto.ChatReadyRunning:
			redraw = true
		case proto.ChatReadyDraft:
			notice = view.ChatPromptDraft
		case proto.ChatReasonFocus:
			notice = view.ChatPromptFocus
		case proto.ChatReasonUnconfirmed:
			notice = view.ChatPromptUnconfirmed
		default:
			a.chatPanelFinish(op, view.ChatPromptTerminal)
			return
		}
		a.chatPanelReread(op, "", func(res proto.ChatPromptResult, err error) {
			a.chatPanelShow(op, res, err, true, notice, redraw)
		})
	}
}

func (a *App) chatPanelShow(op *chatPanelAction, res proto.ChatPromptResult, err error, arm bool, notice view.ChatPromptNotice, redraw bool) {
	cs, p := op.cs, &op.cs.pane.Prompt
	if err != nil {
		if notice == view.ChatPromptNoNotice {
			switch {
			case redraw:
				// Kept back: serve pressed nothing, whatever came of the read.
				notice = view.ChatPromptChanged
			case errors.Is(err, errPanelNoRead):
				// Gone in, and no read in time: the panel stays as it was, for the
				// reads after to tell.
			case chatPanelDisconnected(err):
				notice = view.ChatPromptOffline
			default:
				notice = view.ChatPromptUnread
			}
		}
	} else if !res.Open && !res.InMode {
		if redraw && notice == view.ChatPromptNoNotice {
			// Kept back, and the prompt went: the status line says so (chatPanelFinish).
			notice = view.ChatPromptChanged
		}
		chatPromptClear(cs)
		cs.prompt.id, cs.prompt.fallback, cs.prompt.holdGap = "", false, false
	} else {
		same := a.chatPanelSameForm(op, res)
		if redraw {
			notice = view.ChatPromptChanged
			if same {
				notice = view.ChatPromptRedrawn
			}
		}
		// Kept back, serve pressed nothing: the same prompt's 500 ms are not to run
		// again. After keys that went they do, as the same box's next page may share
		// its id.
		if kept := redraw || notice == view.ChatPromptDraft || notice == view.ChatPromptFocus; same && kept {
			arm = false
		}
		a.chatPromptPlace(cs, op.name, true, res, nil)
	}
	if arm && p.Open {
		p.Since = a.now()
	}
	a.chatPanelFinish(op, notice)
}

func (a *App) chatPanelFinish(op *chatPanelAction, notice view.ChatPromptNotice) {
	cs := op.cs
	chatPanelStop(cs)
	if cs.pane.Prompt.Native() {
		cs.pane.Prompt.Notice = notice
	} else if notice != view.ChatPromptNoNotice {
		// The prompt went, or shows as the terminal's rows, where no notice shows: the
		// status line tells what came of the answer.
		why := view.ChatSendPromptMissed
		switch notice {
		case view.ChatPromptUnconfirmed, view.ChatPromptOffline, view.ChatPromptUncertain, view.ChatPromptUnread:
			// What came of them isn't known.
			why = view.ChatSendPromptUnsure
		}
		a.chatPromptSay(cs, why)
	}
	if cs.prompt.on && a.live(op.c) && op.c.chatQueue == op.q {
		a.chatPromptReadIn(op.c, cs, chatPromptEvery)
	}
	a.AfterFrame()
}

func (a *App) chatPanelCloseAndSend(op *chatPanelAction) {
	f := op.before.Screen.Form
	a.chatPanelPress(op, op.before.Screen.Token, f.Cancel, func(res proto.ChatActionResult, err error) {
		if err != nil || !res.Sent {
			a.chatPanelFailed(op, res.Reason, err)
			return
		}
		op.escaped = true
		op.deadline = op.later(a, chatPanelIdleLimit, func() {
			if a.chatPanelCurrent(op) {
				a.chatPanelSendDone(op, view.ChatSendWaiting)
			}
		})
		a.chatPanelWaitIdle(op)
	})
}

func (a *App) chatPanelWaitIdle(op *chatPanelAction) {
	p, asked := chatPromptParams(op.name, op.agent), a.now()
	chatPanelCall(a, op, func(ctx context.Context) (proto.ChatPromptResult, error) {
		return op.q.serve.Prompt(ctx, p)
	}, func(res proto.ChatPromptResult, err error) {
		if !a.chatPanelTakeAgent(op, res.Agent, asked) {
			return
		}
		if err != nil {
			if chatPanelDisconnected(err) {
				a.chatPanelOffline(op)
			} else {
				a.chatPanelSendDone(op, view.ChatSendFailed)
			}
			return
		}
		if res.Open && !res.InMode && (op.gone || !a.chatPanelSameForm(op, res)) {
			// Another prompt came up after the Esc, or one after a read of none, alike
			// or not: the words were for the one closed, and go neither to this one nor
			// after it, but to the Chat's box.
			op.stopTimers()
			a.chatPanelWordsMissed(op, res)
			return
		}
		if !res.Open && !res.InMode {
			op.gone = true
		}
		st := a.statuses[op.name]
		idle := st.state == proto.StateIdle && a.chatTold(op.name, op.cs) &&
			(op.proc.pid == 0 || st.chatProcess == op.proc) && chatSameRecord(op.agent, st.chatRecord, op.path) &&
			(!st.at.Before(op.started) || res.Agent != nil && res.Agent.State == proto.StateIdle)
		if idle && !res.Open && !res.InMode {
			op.stopTimers()
			a.chatPanelSend(op)
			return
		}
		op.retry = op.later(a, chatPromptEvery, func() { a.chatPanelWaitIdle(op) })
	})
}

// chatPanelWordsMissed ends a send of words in place of a prompt that another prompt
// came up after: the words go to the Chat's box, and the panel shows the new prompt,
// armed anew. UI thread.
func (a *App) chatPanelWordsMissed(op *chatPanelAction, res proto.ChatPromptResult) {
	cs := op.cs
	if cs.pane.PromptWords == "" {
		cs.pane.PromptWords = op.text
	}
	chatPromptDraft(cs.pane)
	a.chatPromptSay(cs, view.ChatSendChanged)
	a.chatPromptPlace(cs, op.name, true, res, nil)
	a.chatPanelFinish(op, view.ChatPromptNoNotice)
}

// chatPanelRefusedBefore says that serve, or the client, turned a call down before it
// did anything: its parameters, or a method the helper doesn't have.
func chatPanelRefusedBefore(err error) bool {
	switch codeReason(err) {
	case proto.ReasonOf(proto.CodeInvalidParams), proto.ReasonOf(proto.CodeMethodNotFound):
		return true
	}
	return false
}

func chatPanelDisconnected(err error) bool {
	return errors.Is(err, proto.ErrClosed) || errors.Is(err, context.Canceled)
}

func (a *App) chatPanelOffline(op *chatPanelAction) {
	if op.escaped {
		a.chatPanelSendDone(op, view.ChatSendOffline)
	} else {
		a.chatPanelFinish(op, view.ChatPromptOffline)
	}
}

func (a *App) chatPanelSend(op *chatPanelAction) {
	p := proto.ChatSendParams{Session: op.name, Agent: op.agent, TranscriptPath: op.path, Text: op.text}
	if err := p.Validate(); err != nil {
		a.chatPanelSendDone(op, view.ChatSendFailed)
		return
	}
	a.chatSendClear(op.cs)
	chatPanelCall(a, op, func(ctx context.Context) (proto.ChatSendResult, error) {
		return op.q.serve.Send(ctx, p)
	}, func(res proto.ChatSendResult, err error) {
		switch {
		case err != nil, res.Pasted:
			a.chatPanelSendDone(op, view.ChatSendLeft)
		case res.Sent:
			a.chatPanelSendDone(op, view.ChatSendReady)
		default:
			a.chatPanelSendDone(op, chatSteerRefusal(res.Reason))
		}
	})
}

func (a *App) chatPanelSendDone(op *chatPanelAction, why view.ChatSend) {
	cs := op.cs
	if why == view.ChatSendReady {
		cs.pane.PromptWords = ""
	} else {
		if cs.pane.PromptWords == "" {
			cs.pane.PromptWords = op.text
		}
		a.chatSendRefused(cs, why)
	}
	chatPromptClear(cs)
	cs.prompt.holdGap = true
	cs.prompt.soon = a.now().Add(chatProbeSoonFor)
	a.chatPanelFinish(op, view.ChatPromptNoNotice)
}
