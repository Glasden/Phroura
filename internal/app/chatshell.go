package app

import (
	"context"
	"errors"
	"slices"
	"time"

	"phroura/internal/proto"
	"phroura/internal/ui/view"
)

type shellJobRef struct {
	pane *view.ChatPane
	key  int
}

func (r shellJobRef) job() *view.ShellJob { return r.pane.ShellJob(r.key) }

func (r shellJobRef) refuse(reason view.ShellRefusal) {
	if j := r.job(); j != nil && j.State == view.ShellStarting {
		j.State, j.Refused = view.ShellRefused, reason
		r.pane.TrimShellJobs()
	}
}

// shellJobs belongs to one connection and is cleared between its serves. Keep
// completed jobs addressable for forwarding until the view drops them.
type shellJobs struct {
	// A pending run is true once the UI has approved dispatch to serve.
	pending    map[shellJobRef]bool
	byID       map[string]shellJobRef
	early      map[string]*view.ShellJob
	earlyOrder []string
}

func (s *shellJobs) drop(pane *view.ChatPane) {
	for ref, dispatched := range s.pending {
		if ref.pane == pane {
			if !dispatched {
				ref.refuse(view.ShellRefusedNoAgent)
			} else if j := ref.job(); j != nil && j.State == view.ShellStarting {
				j.State = view.ShellLost
				ref.pane.TrimShellJobs()
			}
			delete(s.pending, ref)
		}
	}
	for id, ref := range s.byID {
		if ref.pane == pane {
			delete(s.byID, id)
		}
	}
	if len(s.pending) == 0 {
		clear(s.early)
		s.earlyOrder = nil
	}
}

func (s *shellJobs) lose() {
	for ref := range s.pending {
		if j := ref.job(); j != nil && !j.Ended() {
			j.State = view.ShellLost
			ref.pane.TrimShellJobs()
		}
	}
	for _, ref := range s.byID {
		if j := ref.job(); j != nil {
			if !j.Ended() {
				j.State = view.ShellLost
			}
			if j.Forward == view.ShellForwarding {
				j.Forward = view.ShellForwardFailed
			}
			ref.pane.TrimShellJobs()
		}
	}
	*s = shellJobs{}
}

func (s *shellJobs) update(event proto.ShellJob) {
	if ref, ok := s.byID[event.Job]; ok {
		if j := ref.job(); j != nil {
			applyShellEvent(j, event)
			if j.Ended() {
				ref.pane.TrimShellJobs()
			}
		}
		return
	}
	if len(s.pending) == 0 {
		return
	}
	// The reader may post notifications before the run's caller posts its
	// reply. Accumulate their output and final state until we have the key.
	j := s.early[event.Job]
	if j == nil {
		// Keep both early terminal events and room for newly seen IDs.
		limit := len(s.pending) + proto.MaxShellJobs
		for len(s.earlyOrder) >= limit {
			i := slices.IndexFunc(s.earlyOrder, func(id string) bool { return !s.early[id].Ended() })
			if i < 0 {
				if event.State == proto.ShellJobRunning {
					return
				}
				// If every slot holds a terminal event, reserve the first
				// candidates for outstanding replies as well as the latest ones.
				i = len(s.pending)
			}
			s.takeEarly(s.earlyOrder[i])
		}
		if s.early == nil {
			s.early = make(map[string]*view.ShellJob)
		}
		j = &view.ShellJob{State: view.ShellRunning}
		s.early[event.Job] = j
	} else if j.Ended() {
		return
	} else {
		s.earlyOrder = slices.DeleteFunc(s.earlyOrder, func(id string) bool { return id == event.Job })
	}
	s.earlyOrder = append(s.earlyOrder, event.Job)
	applyShellEvent(j, event)
}

func (s *shellJobs) takeEarly(id string) *view.ShellJob {
	j := s.early[id]
	if j != nil {
		delete(s.early, id)
		s.earlyOrder = slices.DeleteFunc(s.earlyOrder, func(other string) bool { return other == id })
	}
	return j
}

func applyShellEvent(j *view.ShellJob, event proto.ShellJob) {
	if j.State != view.ShellRunning {
		return
	}
	// Invalid source bytes can each expand to a three-byte replacement rune.
	if len(j.Head)+len(event.Output) <= 3*proto.ShellHeadBytes {
		j.Head += event.Output
	}
	if event.Tail != "" || event.OmittedBytes != nil {
		j.Tail = event.Tail
	}
	if event.OmittedBytes != nil {
		j.Omitted = *event.OmittedBytes
	}
	switch event.State {
	case proto.ShellJobDone:
		j.State = view.ShellDone
		if event.Exit != nil {
			j.Exit = *event.Exit
		}
		j.Signal = event.Signal
	case proto.ShellJobFailed:
		j.State = view.ShellStartFailed
		if event.Reason == proto.ShellJobTimeout {
			j.State = view.ShellTimeout
		}
	case proto.ShellJobCanceled:
		j.State = view.ShellCanceled
	default:
		return
	}
	j.Env = event.Env
	if event.ElapsedMs != nil {
		j.Took = time.Duration(*event.ElapsedMs) * time.Millisecond
	}
	if event.Bytes != nil {
		j.Bytes = *event.Bytes
	}
}

func (a *App) shellConnection() *connection {
	c := a.current
	if c == nil || !a.live(c) || c.chatQueue == nil {
		return nil
	}
	return c
}

func (a *App) chatShellRun(name string, key int, command string) {
	cs := a.chats[name]
	if cs == nil {
		return
	}
	ref := shellJobRef{cs.pane, key}
	j := ref.job()
	if j == nil || j.State != view.ShellStarting {
		return
	}
	c := a.shellConnection()
	if c == nil {
		ref.refuse(view.ShellRefusedOffline)
		return
	}
	if _, ok := c.shell.pending[ref]; ok {
		return
	}
	identity, known := a.sessionIdentity(name)
	if !known {
		ref.refuse(view.ShellRefusedNoAgent)
		return
	}
	for id, prev := range c.shell.byID {
		if prev.pane == ref.pane && prev.job() == nil {
			delete(c.shell.byID, id)
		}
	}
	if c.shell.pending == nil {
		c.shell.pending = make(map[shellJobRef]bool)
	}
	c.shell.pending[ref] = false
	q := c.chatQueue
	dirRead := cs.nextShellDirRead()
	p := proto.ShellRunParams{Session: name, Agent: cs.pane.Agent, Command: command}
	cs.shellRead++
	cs.pane.ResetShellCompletion()
	// A completion requested after this run should see its history entry.
	q.add(a.worker, func() {
		// A completion ahead of the run may have kept it waiting while tmux
		// replaced the named session. Recheck on the UI thread at dispatch.
		target := make(chan string, 1)
		a.o.Platform.Post(func() {
			name := ""
			if _, pending := c.shell.pending[ref]; pending && a.live(c) && c.chatQueue == q {
				name = a.shellRunSession(cs, identity)
				if name == "" {
					r := proto.ShellRunResult{Reason: proto.ChatReadyNoAgent}
					a.chatShellStarted(c, cs, ref, dirRead, r, nil)
				} else {
					c.shell.pending[ref] = true
				}
			}
			target <- name
		})
		select {
		case <-c.ctx.Done():
			return
		case p.Session = <-target:
			if p.Session == "" || c.ctx.Err() != nil {
				return
			}
		}
		ctx, cancel := context.WithTimeout(c.ctx, chatCallTimeout)
		defer cancel()
		r, err := q.serve.ShellRun(ctx, p)
		a.o.Platform.Post(func() {
			if c.chatQueue == q {
				a.chatShellStarted(c, cs, ref, dirRead, r, err)
			}
		})
	})
}

// shellRunSession resolves the captured session in the latest tmux snapshot.
// A rename can move the same Chat, but a reused name cannot borrow its run.
func (a *App) shellRunSession(cs *chatState, identity tmuxIdentity) string {
	if a.tmux != nil && a.tmux.Socket == identity.socket {
		for _, ts := range a.tmux.Sessions {
			if ts.ID == identity.id && ts.Created == identity.created && a.chats[ts.Name] == cs {
				return ts.Name
			}
		}
	}
	return ""
}

func (a *App) chatShellStarted(c *connection, cs *chatState, ref shellJobRef, dirRead uint64, r proto.ShellRunResult, err error) {
	if _, ok := c.shell.pending[ref]; !ok {
		return
	}
	delete(c.shell.pending, ref)
	early := c.shell.takeEarly(r.Job)
	if len(c.shell.pending) == 0 {
		clear(c.shell.early)
		c.shell.earlyOrder = nil
	}
	j := ref.job()
	if j == nil || j.State != view.ShellStarting {
		return
	}
	defer ref.pane.TrimShellJobs()
	// Channel B closes this serve when the call's context expires. This
	// reply may reach the UI before the serve's restart notification.
	if !a.live(c) || errors.Is(err, proto.ErrClosed) || errors.Is(err, context.DeadlineExceeded) || errors.Is(err, context.Canceled) {
		j.State = view.ShellLost
		return
	}
	if reason := codeReason(err); err != nil || r.Reason != "" {
		j.State, j.Refused = view.ShellRefused, view.ShellRefusedFailed
		switch {
		case err == nil && r.Reason == proto.ChatReadyNoAgent:
			j.Refused = view.ShellRefusedNoAgent
			cs.takeShellDir(dirRead, "")
		case reason == "busy":
			j.Refused = view.ShellRefusedBusy
		case reason == "not_found":
			j.Refused = view.ShellRefusedNoDir
			cs.takeShellDir(dirRead, "")
		case reason == "not_ready":
			j.Refused = view.ShellRefusedOffline
		}
		return
	}
	if _, exists := c.shell.byID[r.Job]; exists {
		j.State, j.Refused = view.ShellRefused, view.ShellRefusedFailed
		return
	}
	result := view.ShellJob{State: view.ShellRunning}
	if early != nil {
		result = *early
	}
	result.Key, result.Command, result.Started = ref.key, j.Command, a.now()
	result.ID, result.Dir = r.Job, r.CWD
	*j = result
	cs.takeShellDir(dirRead, r.CWD)
	if c.shell.byID == nil {
		c.shell.byID = make(map[string]shellJobRef)
	}
	c.shell.byID[r.Job] = ref
}

func (a *App) chatShellCancel(name string, key int) {
	cs, c := a.chats[name], a.shellConnection()
	if cs == nil || c == nil {
		return
	}
	ref := shellJobRef{cs.pane, key}
	j := ref.job()
	if j == nil || j.State != view.ShellRunning || c.shell.byID[j.ID] != ref {
		return
	}
	serve, id := c.chatQueue.serve, j.ID
	a.worker(func() {
		ctx, cancel := context.WithTimeout(c.ctx, chatCallTimeout)
		defer cancel()
		// The event settles the job, including when cancel races its exit.
		_ = serve.ShellCancel(ctx, id)
	})
}

func (a *App) chatShellForward(name string, key int) {
	cs := a.chats[name]
	if cs == nil {
		return
	}
	ref := shellJobRef{cs.pane, key}
	j := ref.job()
	if j == nil || j.Forward != view.ShellForwarding {
		return
	}
	c := a.shellConnection()
	if c == nil || c.shell.byID[j.ID] != ref {
		j.Forward = view.ShellForwardGone
		return
	}
	q, id := c.chatQueue, j.ID
	a.worker(func() {
		ctx, cancel := context.WithTimeout(c.ctx, chatCallTimeout)
		defer cancel()
		r, err := q.serve.ShellForward(ctx, id)
		a.o.Platform.Post(func() {
			if c.chatQueue != q || c.shell.byID[id] != ref {
				return
			}
			j := ref.job()
			if j == nil || j.Forward != view.ShellForwarding {
				return
			}
			switch {
			case err == nil && a.live(c):
				cs.pane.ShellForwarded(key, r.Text)
			case codeReason(err) == "not_found":
				j.Forward = view.ShellForwardGone
			default:
				j.Forward = view.ShellForwardFailed
			}
		})
	})
}

func (a *App) chatShellComplete(name, text string) {
	cs := a.chats[name]
	if cs == nil || !cs.pane.On {
		return
	}
	cs.shellRead++
	read := cs.shellRead
	dirRead := cs.nextShellDirRead()
	c := a.shellConnection()
	if c == nil {
		cs.pane.Shell.Complete = view.ShellCompletion{Text: text, Read: true, Failed: true}
		return
	}
	cs.pane.Shell.Complete.Loading, cs.pane.Shell.Complete.Want = true, text
	q := c.chatQueue
	p := proto.ShellCompleteParams{Session: name, Agent: cs.pane.Agent, Text: text}
	q.add(a.worker, func() {
		ctx, cancel := context.WithTimeout(c.ctx, chatCallTimeout)
		defer cancel()
		r, err := q.serve.ShellComplete(ctx, p)
		a.o.Platform.Post(func() {
			if !a.live(c) || c.chatQueue != q || a.chats[name] != cs || cs.shellRead != read {
				return
			}
			result := view.ShellCompletion{Text: text, Read: true, Failed: err != nil || r.Reason != ""}
			if !result.Failed {
				result.Env, result.Commands = r.Env, r.Commands
				for _, h := range r.History {
					result.History = append(result.History, view.ShellHistory{Command: h.Command, Match: h.Match})
				}
			}
			if !result.Failed {
				cs.takeShellDir(dirRead, r.CWD)
			} else if err == nil && r.Reason == proto.ChatReadyNoAgent || codeReason(err) == "not_found" {
				cs.takeShellDir(dirRead, "")
			}
			cs.pane.Shell.Complete = result
		})
	})
}

func (cs *chatState) nextShellDirRead() uint64 {
	cs.shellDirRead++
	return cs.shellDirRead
}

// The three calls that report a directory can finish in a different order
// from the requests. An old report must not replace a newer one or a reset.
func (cs *chatState) takeShellDir(read uint64, dir string) {
	if read > cs.shellDirApplied {
		cs.shellDirApplied = read
		cs.pane.Shell.Dir = dir
	}
}
