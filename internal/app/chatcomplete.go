package app

import (
	"context"

	"phroura/internal/proto"
	"phroura/internal/ui/view"
)

func (cs *chatState) chatCompleteForget() {
	cs.commandsRead++
	cs.filesRead++
	cs.pane.Commands = view.ChatCommandList{}
	cs.pane.Files = view.ChatFileList{}
	cs.shellCompleteForget()
}

func (cs *chatState) shellCompleteForget() {
	cs.shellRead++
	cs.pane.ResetShellCompletion()
	cs.takeShellDir(cs.nextShellDirRead(), "")
}

func (a *App) chatCommands(name string) {
	cs, c := a.chats[name], a.current
	if cs == nil || !cs.pane.On || cs.pane.Commands.Loading || c == nil || !a.live(c) || c.chatQueue == nil {
		return
	}
	spec, _ := proto.LookupAgent(cs.agent)
	p := proto.ChatCommandsParams{Session: name, Agent: cs.agent}
	if spec.ChatCommands == nil || p.Validate() != nil {
		return
	}
	cs.pane.Commands.Loading = true
	cs.commandsRead++
	read, q := cs.commandsRead, c.chatQueue
	q.add(a.worker, func() {
		ctx, cancel := context.WithTimeout(c.ctx, chatCallTimeout)
		defer cancel()
		res, err := q.serve.Commands(ctx, p)
		var reason string
		if err != nil {
			reason = codeReason(err)
		} else if invalid := res.Validate(); invalid != nil {
			reason = codeReason(invalid)
		} else {
			reason = res.Reason
		}
		a.o.Platform.Post(func() {
			if !a.live(c) || a.chats[name] != cs || cs.commandsRead != read {
				return
			}
			list := view.ChatCommandList{Read: true, At: a.now(), Failed: reason != ""}
			if list.Failed {
				a.logf("chat.commands failed (%s)", reason)
			} else {
				list.Result = res
			}
			cs.pane.Commands = list
			a.AfterFrame()
		})
	})
}

func (a *App) chatFiles(name, query string) {
	cs, c := a.chats[name], a.current
	if cs == nil || !cs.pane.On || c == nil || !a.live(c) || c.chatQueue == nil {
		return
	}
	list := &cs.pane.Files
	if list.Loading && list.Want == query {
		return
	}
	spec, _ := proto.LookupAgent(cs.agent)
	p := proto.ChatFilesParams{Session: name, Agent: cs.agent, Query: query}
	if !spec.ChatFiles || p.Validate() != nil {
		return
	}
	list.Loading, list.Want = true, query
	cs.filesRead++
	read, q := cs.filesRead, c.chatQueue
	dirRead := cs.nextShellDirRead()
	q.add(a.worker, func() {
		ctx, cancel := context.WithTimeout(c.ctx, chatCallTimeout)
		defer cancel()
		res, err := q.serve.Files(ctx, p)
		valid := err == nil && res.Validate() == nil
		result := view.ChatFileList{Read: true, Query: query, Failed: !valid || res.Reason != ""}
		if !result.Failed {
			result.Root, result.Files, result.Complete = res.Root, res.Files, res.Complete
		}
		a.o.Platform.Post(func() {
			if !a.live(c) || a.chats[name] != cs || cs.filesRead != read {
				return
			}
			cs.pane.Files = result
			if valid {
				cs.takeShellDir(dirRead, result.Root)
			}
			a.AfterFrame()
		})
	})
}
