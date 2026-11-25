package app

import (
	"context"
	"time"

	"phroura/internal/proto"
)

type chatBarTurns struct {
	subscribed bool
	busy       bool
	gone       bool
	// While subscribing, nil entries remember removals that raced the baseline.
	panes map[string]*proto.PaneTurns
	statsBackoff
}

func (a *App) syncChatBarTurns(c *connection, needed bool) {
	if a.barTurns == nil {
		if !needed {
			return
		}
		a.barTurns = &chatBarTurns{}
	}
	w := a.barTurns
	if w.busy || w.gone || w.retry != nil || w.subscribed == needed {
		return
	}
	if needed {
		w.panes = map[string]*proto.PaneTurns{}
	}
	w.busy = true
	q := c.chatQueue
	q.add(a.worker, func() {
		ctx, cancel := context.WithTimeout(c.ctx, chatCallTimeout)
		defer cancel()
		var result proto.TurnsSubscribeResult
		var err error
		if needed {
			result, err = q.serve.TurnsSubscribe(ctx, proto.TurnsSubscribeParams{Steps: true})
			// The serve may have taken the subscription and failed only on its reply
			// (too_large): take it back, as the terminal does not count it as taken.
			if e, _ := proto.AsError(err); err != nil && (e == nil || e.Code != proto.CodeMethodNotFound) {
				back, cancel := context.WithTimeout(c.ctx, chatCallTimeout)
				_ = q.serve.TurnsUnsubscribe(back)
				cancel()
			}
		} else {
			err = q.serve.TurnsUnsubscribe(ctx)
		}
		if err != nil {
			a.logf("turns subscription change failed (%s)", codeReason(err))
		}
		a.o.Platform.Post(func() {
			if !a.live(c) || c.chatQueue != q || a.barTurns != w {
				return
			}
			w.busy = false
			e, _ := proto.AsError(err)
			switch {
			case err == nil:
				w.wait, w.subscribed = 0, needed
				if needed {
					w.initial(result.Panes)
				} else {
					w.panes = nil
				}
			case e != nil && (e.Code == proto.CodeMethodNotFound || chatFailureFinal(e.Code)):
				w.panes, w.subscribed, w.gone = nil, false, true
			default:
				if needed {
					w.panes = nil
				}
				a.statsRetryLater(&w.statsBackoff)
			}
			a.AfterFrame()
		})
	})
}

func (w *chatBarTurns) initial(panes []proto.PaneTurns) {
	// Notifications after the response can reach the UI before the initial
	// snapshot. Preserve all updates and removals we already heard.
	for _, p := range panes {
		if _, changed := w.panes[p.Pane]; !changed && p.Pane != "" {
			w.panes[p.Pane] = &p
		}
	}
	for id, pane := range w.panes {
		if pane == nil {
			delete(w.panes, id)
		}
	}
}

func (a *App) chatBarTurnsChanged(p proto.TurnsChangedParams) {
	w := a.barTurns
	if w == nil || w.panes == nil {
		return
	}
	for _, id := range p.Gone {
		if w.subscribed {
			delete(w.panes, id)
		} else {
			w.panes[id] = nil
		}
	}
	for _, pane := range p.Panes {
		if pane.Pane != "" {
			w.panes[pane.Pane] = &pane
		}
	}
	a.AfterFrame()
}

// chatBarTurnsAt reads a pane's lastAt, zero for none: parsed, as the strings'
// fractions of a second differ in length.
func chatBarTurnsAt(s string) time.Time {
	t, _ := time.Parse(time.RFC3339Nano, s)
	return t
}

func (w *chatBarTurns) latest(key chatBarRecord) *proto.Turn {
	if !w.subscribed || key.path == "" {
		return nil
	}
	// Panes sharing a record: the one whose turn still runs, as the record does, then
	// the one heard from last, then the first by ID, for a choice that stays put.
	var found *proto.PaneTurns
	running := func(p *proto.PaneTurns) bool { return p.Turns[len(p.Turns)-1].End == "" }
	better := func(p *proto.PaneTurns) bool {
		if found == nil || running(p) != running(found) {
			return found == nil || running(p)
		}
		if at, other := chatBarTurnsAt(p.LastAt), chatBarTurnsAt(found.LastAt); !at.Equal(other) {
			return at.After(other)
		}
		return p.Pane < found.Pane
	}
	for _, pane := range w.panes {
		// The serve may still tell a record by the path it had before it moved (chatMoved).
		if pane != nil && pane.Agent == key.agent && chatSameRecord(key.agent, pane.Path, key.path) && len(pane.Turns) != 0 && better(pane) {
			found = pane
		}
	}
	if found == nil {
		return nil
	}
	return &found.Turns[len(found.Turns)-1]
}
