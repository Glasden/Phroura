package app

import (
	"context"
	"slices"
	"strings"
	"sync/atomic"
	"time"

	"phroura/internal/proto"
	"phroura/internal/ui/view"
)

// A model change holds sending until its result appears in the record. Claude may
// show a confirmation without a hook, so its screen is also read during the wait
// (ADR-0024). Codex reports the new settings directly (ADR-0030).
const (
	// chatSwitchWait is how long the Chat waits for the command's result with no prompt
	// on the screen: past it, the command or its result went astray, and sending goes
	// again.
	chatSwitchWait = 10 * time.Second
)

// chatSwitchTarget also watches for results arriving before the model RPC reply.
type chatSwitchTarget struct {
	command string
	from    int64
	model   proto.ChatModel
	seen    bool
	stopped atomic.Bool
}

// chatSwitchBegin waits for the record once serve confirms sending the command.
func (a *App) chatSwitchBegin(cs *chatState, target *chatSwitchTarget, next []string) {
	a.chatSwitchEnd(cs)
	cs.send.switching, cs.send.switchFrom = target.command, target.from
	cs.send.switchModel, cs.send.switchNext = target.model, next
	a.chatSwitchArm(cs)
}

// chatSwitchArm ends the wait after a timeout. A visible confirmation and a Chat
// that is not being watched both defer the timeout.
func (a *App) chatSwitchArm(cs *chatState) {
	cs.send.switchTimer = a.after(chatSwitchWait, func() {
		cs.send.switchTimer = nil
		if a.shutdown || cs.send.switching == "" {
			return
		}
		watching := cs.prompt.on
		if cs.send.switchModel.ID != "" {
			watching = cs.id != ""
		}
		if cs.pane.Prompt.Open || !watching {
			a.chatSwitchArm(cs)
			return
		}
		a.logf("chat switch: no result")
		a.chatSwitchEnd(cs)
		a.chatSendRefused(cs, view.ChatSendSwitchLost)
		a.AfterFrame()
	})
}

// chatSwitchEnd stops waiting. UI thread.
func (a *App) chatSwitchEnd(cs *chatState) {
	if target := cs.send.switchPending; target != nil {
		target.stopped.Store(true)
		cs.send.switchPending = nil
	}
	if cs.send.switchTimer != nil {
		cs.send.switchTimer()
	}
	cs.send.switching, cs.send.switchTimer = "", nil
	cs.send.switchModel, cs.send.switchNext = proto.ChatModel{}, nil
}

// chatSwitchResult accepts the requested settings from Codex or the command row
// from Claude, after the position where the command went; Claude's next command goes
// then. UI thread.
func (a *App) chatSwitchResult(cs *chatState, p proto.ChatRowsParams) {
	s := &cs.send
	if target := s.switchPending; target != nil {
		target.seen = target.seen || chatSwitchConfirmed(p, target.from, target.command, target.model)
	}
	if s.switching != "" && chatSwitchConfirmed(p, s.switchFrom, s.switching, s.switchModel) {
		a.chatSwitchAdvance(cs)
	}
}

func chatSwitchConfirmed(p proto.ChatRowsParams, from int64, command string, want proto.ChatModel) bool {
	if want.ID != "" {
		return p.End > from && p.Model != nil && p.Model.ID == want.ID && p.Model.Effort == want.Effort &&
			(want.Speed == "" || p.Model.Speed == want.Speed)
	}
	for _, r := range p.Rows {
		if r.Kind == proto.ChatKindUser && r.Offset >= from && r.Text == command {
			return true
		}
	}
	return false
}

func (a *App) chatSwitchAdvance(cs *chatState) {
	next := cs.send.switchNext
	a.chatSwitchEnd(cs)
	if name, ok := a.chatName(cs); ok && len(next) != 0 {
		a.chatCommand(name, next)
	}
}

// chatModelCommandParams reverses the canonical commands of the recorded Chat
// pickers. Round tripping checks the protocol's aliases, levels and tiers.
func chatModelCommandParams(spec proto.AgentSpec, command string) (proto.ChatModelParams, bool) {
	p := proto.ChatModelParams{Agent: spec.Kind}
	switch spec.Kind {
	case proto.AgentClaude:
		switch command {
		case proto.ChatUltracodeOn, proto.ChatUltracodeOff:
			p.Ultracode = new(command == proto.ChatUltracodeOn)
		case proto.ChatFastOn, proto.ChatFastOff:
			p.Fast = new(command == proto.ChatFastOn)
		default:
			prefix, arg, _ := strings.Cut(command, " ")
			switch prefix {
			case proto.ChatModelCommandPrefix:
				p.Model = arg
			case proto.ChatEffortCommandPrefix:
				p.Effort = arg
			}
		}
	case proto.AgentCodex:
		args, _ := strings.CutPrefix(command, proto.ChatModelCommandPrefix+" ")
		model, settings, _ := strings.Cut(args, " --reasoning=")
		p.Model = model
		p.Effort, p.Speed, _ = strings.Cut(settings, " --speed=")
	default:
		return p, false
	}
	canonical, ok := proto.ChatModelCommand(spec, p)
	return p, ok && command == canonical
}

// chatCommand submits the Claude picker's changes one at a time, advancing only
// as each command appears in the record (ADR-0113).
func (a *App) chatCommand(name string, commands []string) {
	cs := a.chats[name]
	if cs == nil || cs.send.busy || len(commands) == 0 {
		return
	}
	spec, _ := proto.LookupAgent(cs.agent)
	if spec.Kind != proto.AgentClaude {
		return
	}
	for _, command := range commands {
		if _, ok := chatModelCommandParams(spec, command); !ok {
			return
		}
	}
	a.chatSwitchSend(name, cs, spec, commands[0], slices.Clone(commands[1:]))
}

func (a *App) chatSwitchSend(name string, cs *chatState, spec proto.AgentSpec, command string, next []string) {
	c := a.current
	if !cs.pane.On || cs.path == "" || cs.send.busy || cs.prompt.action != nil || a.chatSendBlock(name, cs) != view.ChatSendReady {
		return
	}
	p, ok := chatModelCommandParams(spec, command)
	p.Session, p.TranscriptPath = name, cs.path
	if !ok || p.Validate() != nil {
		return
	}
	target := &chatSwitchTarget{command: command, from: cs.end}
	if spec.Kind == proto.AgentCodex {
		target.model = proto.ChatModel{ID: p.Model, Effort: p.Effort, Speed: p.Speed}
	}
	a.noteInput(name)
	a.chatSendClear(cs)
	cs.send.busy, cs.send.serverAction = true, true
	cs.send.switchPending = target
	cs.send.gen++
	gen, q := cs.send.gen, c.chatQueue
	a.chatSendSync(name, cs)
	q.add(a.worker, func() {
		if target.stopped.Load() {
			return
		}
		ctx, cancel := context.WithTimeout(c.ctx, chatCallTimeout)
		res, err := q.serve.Model(ctx, p)
		cancel()
		a.o.Platform.Post(func() {
			if a.shutdown || cs.send.gen != gen {
				return
			}
			cs.send.busy, cs.send.serverAction, cs.send.switchPending = false, false, nil
			defer a.AfterFrame()
			if a.chats[name] != cs || !a.live(c) || c.chatQueue != q || cs.path != p.TranscriptPath {
				return
			}
			switch {
			case res.Pasted:
				a.chatSendRefused(cs, view.ChatSendLeft)
			case err != nil:
				a.chatSendRefused(cs, view.ChatSendFailed)
			case res.Sent && res.Reason == "":
				a.chatSwitchBegin(cs, target, next)
				if target.seen {
					a.chatSwitchAdvance(cs)
				}
			default:
				a.chatSendRefused(cs, chatSteerRefusal(res.Reason))
			}
			a.chatProbeSoon(cs)
		})
	})
}

// chatModels refreshes the choices when the picker opens. A stale response belongs
// to its old subscription, never to the session that took its place.
func (a *App) chatModels(name string) {
	cs, c := a.chats[name], a.current
	if cs == nil || !cs.pane.On || cs.pane.ModelsLoading {
		return
	}
	if spec, _ := proto.LookupAgent(cs.agent); !spec.ChatModelCatalog {
		return
	} else if spec.ChatModelLive {
		w := cs.modelWatch
		if w == nil {
			// syncChatModel reads this open menu when the target becomes known.
			return
		}
		w.retried = false
		if cs.send.modelApplying {
			// Read the catalog with its new binding when the write completes.
			cs.pane.ModelsLoading = true
		} else {
			a.readLiveModel(cs, w, false)
		}
		return
	}
	if paneModels(cs) {
		if c != nil && a.live(c) && c.chatQueue != nil {
			a.readPaneModel(c, name, cs, false)
		}
		return
	}
	if c == nil || !a.live(c) || c.chatQueue == nil || cs.id == "" {
		return
	}
	id, q := cs.id, c.chatQueue
	cs.pane.ModelsLoading = true
	q.add(a.worker, func() {
		ctx, cancel := context.WithTimeout(c.ctx, chatCallTimeout)
		defer cancel()
		res, err := q.serve.Models(ctx, proto.ChatModelsParams{SubscriptionID: id, Session: name})
		a.o.Platform.Post(func() {
			if a.shutdown || !a.live(c) || cs.id != id || a.chats[name] != cs {
				return
			}
			cs.pane.ModelOptions, cs.pane.ModelsLoading = nil, false
			if err == nil && res.Valid() {
				cs.pane.ModelOptions = res.Models
			}
			a.AfterFrame()
		})
	})
}

// chatModelChoose submits only a model and effort advertised to this Chat, and a
// speed, "" for none, of the model's service tiers (ADR-0103). Keep its draft and
// attachments in place, and wait for Codex's thread settings event.
func (a *App) chatModelChoose(name, id, effort, speed string, roles *[2]proto.ChatModelRole) {
	cs := a.chats[name]
	if cs == nil {
		return
	}
	spec, _ := proto.LookupAgent(cs.agent)
	if spec.ChatModelLive {
		a.chooseLiveModel(name, id, effort, roles, false)
		return
	}
	if paneModels(cs) {
		a.choosePaneModel(name, cs, id, effort, speed)
		return
	}
	if cs.id == "" || cs.pane.ModelsLoading {
		return
	}
	if !spec.ChatModelCatalog || !spec.ChatSend {
		return
	}
	if current := cs.pane.AgentModel; current.ID == id && current.Effort == effort && (speed == "" || speed == current.Speed) {
		return
	}
	if !slices.ContainsFunc(cs.pane.ModelOptions, func(option proto.ChatModelOption) bool {
		return chatModelOffers(option, id, effort, speed)
	}) {
		return
	}
	command, ok := proto.ChatModelCommand(spec, proto.ChatModelParams{Model: id, Effort: effort, Speed: speed})
	if !ok {
		return
	}
	a.chatSwitchSend(name, cs, spec, command, nil)
}

// chatModelTake takes what an event says of the agent's model settings (protocol §6.13):
// a reset says all there is, and other events only what they carry, as one resuming
// knows nothing of what came before it. UI thread.
func (a *App) chatModelTake(cs *chatState, m *proto.ChatModel, reset bool) {
	if spec, _ := proto.LookupAgent(cs.agent); spec.ChatModelLive && cs.pane.Available {
		return
	}
	if reset {
		// What the status line said last is not older than a record read again now.
		cs.pane.AgentModel = cs.base
		defer a.chatModelTake(cs, cs.live, false)
	}
	if m == nil {
		return
	}
	am := &cs.pane.AgentModel
	// The name and the ID are of one model: another model's ID takes away the name
	// the one before had, and its name the ID.
	if m.ID != "" {
		if am.ID != "" && m.ID != am.ID {
			if m.Name == "" {
				am.Name = ""
			}
			if m.Window == 0 {
				am.Window = 0
			}
		}
		am.ID = m.ID
	}
	if m.Name != "" {
		if am.Name != "" && m.Name != am.Name && m.ID == "" {
			am.ID = ""
			if m.Window == 0 {
				am.Window = 0
			}
		}
		am.Name = m.Name
	}
	if m.Window != 0 {
		am.Window = m.Window
	}
	if m.Effort != "" {
		am.Effort = m.Effort
	}
	if m.Ultracode != nil {
		am.Ultracode = *m.Ultracode
	}
	if m.Speed != "" {
		am.Speed = m.Speed
	}
}

// chatModelOffers says that option is the model id with the level effort, and that
// speed is "", Standard or one of the model's service tiers (ADR-0103).
func chatModelOffers(option proto.ChatModelOption, id, effort, speed string) bool {
	return option.ID == id && option.Valid() && slices.Contains(option.Efforts, effort) &&
		(speed == "" || speed == proto.ChatSpeedStandard || slices.Contains(option.Tiers, speed))
}
