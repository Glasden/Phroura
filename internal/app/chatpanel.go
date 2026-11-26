package app

import (
	"context"
	"errors"
	"slices"
	"sync/atomic"
	"time"

	"phroura/internal/proto"
	"phroura/internal/ui/view"
)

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
	stopped           atomic.Bool
	retry, deadline   func()
}

func (a *App) chatPromptAct(name string, act *view.ChatPromptAct) {
	cs, c := a.chats[name], a.current
	if cs == nil || act == nil || c == nil || !a.live(c) || c.chatQueue == nil || !cs.prompt.on {
		return
	}
	p := &cs.pane.Prompt
	if !p.Native() || p.Doing != view.ChatPromptIdle || p.Screen.Token != act.Token {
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
	} else if len(act.Keys) == 0 {
		return
	}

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

func (op *chatPanelAction) stopTimers() {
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
		case errors.Is(err, context.DeadlineExceeded):
			a.chatPanelFailed(op, proto.ChatReasonUnconfirmed, nil)
		case len(f.Cancel) != 0 && (res.Reason == proto.ChatReasonNoInput || codeReason(err) == "method_not_found"):
			a.chatPanelCloseAndSend(op)
		case err != nil || !res.Sent:
			a.chatPanelFailed(op, res.Reason, err)
		default:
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
		if chatPanelSameTicks(op.before.Screen.Form, f) && chatPanelChecked(f.Input) && f.Input.Text != "" && len(f.Next) != 0 {
			a.chatPromptShowNative(op.cs, op.name, res)
			op.before, op.id = op.cs.pane.Prompt, res.ID
			a.AfterFrame()
			a.chatPanelKeys(op, res.Screen.Token, f.Next, true)
			return
		}
	}
	a.chatPanelShow(op, res, err, true, view.ChatPromptNoNotice, true)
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
	lastErr := context.DeadlineExceeded
	if token != "" {
		op.deadline = a.after(chatPanelReadLimit, func() {
			expired = true
			op.stopTimers()
			if a.chatPanelCurrent(op) {
				done(last, lastErr)
			}
		})
	}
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
				op.retry = a.after(chatPanelReadEvery, read)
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
	case err != nil:
		a.chatPanelFinish(op, view.ChatPromptTerminal)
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
			if chatPanelDisconnected(err) {
				notice = view.ChatPromptOffline
			} else {
				notice = view.ChatPromptTerminal
			}
		}
	} else if !res.Open && !res.InMode {
		chatPromptClear(cs)
		cs.prompt.id, cs.prompt.fallback, cs.prompt.holdGap = "", false, false
	} else {
		if redraw {
			notice = view.ChatPromptChanged
			if a.chatPanelSameForm(op, res) {
				notice = view.ChatPromptRedrawn
			}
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
	if cs.pane.Prompt.Open {
		cs.pane.Prompt.Notice = notice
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
		op.deadline = a.after(chatPanelIdleLimit, func() {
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
		st := a.statuses[op.name]
		idle := st.state == proto.StateIdle && a.chatTold(op.name, op.cs) &&
			(op.proc.pid == 0 || st.chatProcess == op.proc) && chatSameRecord(op.agent, st.chatRecord, op.path) &&
			(!st.at.Before(op.started) || res.Agent != nil && res.Agent.State == proto.StateIdle)
		if idle && !res.Open && !res.InMode {
			op.stopTimers()
			a.chatPanelSend(op)
			return
		}
		op.retry = a.after(chatPromptEvery, func() { a.chatPanelWaitIdle(op) })
	})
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
