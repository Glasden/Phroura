package app

import (
	"context"
	"slices"
	"time"

	"github.com/egoist/mygo/i18n"

	"phroura/internal/proto"
	"phroura/internal/ui/locales"
)

// spawnCloseRetry is how long a failed automatic close waits to try again: the
// snapshot does not change for it, so nothing else would ask.
const spawnCloseRetry = time.Minute

type spawnExpiry struct {
	connection             *connection
	identity               tmuxIdentity
	state                  string
	since, retry, deadline time.Time
	stop                   func()
	generation             uint64
	running                bool
}

// spawnInView reports whether the user has this session in front of them or
// one click away: its tab, in any stack.
func (a *App) spawnInView(name string) bool {
	return slices.Contains(a.m.Mounted, name) || a.m.Layout != nil && a.m.Layout.StackOf(name) != nil
}

// Ineligible sessions lose their clocks. No time disconnected, attached,
// open in the layout or waiting for a card counts towards automatic closing.
func (a *App) spawnCanExpire(ts proto.TmuxSession) bool {
	if ts.Spawn == nil || ts.ID == "" || ts.Spawn.ID == "" || ts.Attached > 0 ||
		ts.Spawn.Reason == proto.SpawnReasonNoSignal ||
		(ts.Spawn.State != proto.SpawnStateIdle && ts.Spawn.State != proto.SpawnStateExited) ||
		a.spawnInView(ts.Name) {
		return false
	}
	for _, p := range a.m.Pending {
		if p.Session == ts.Name {
			return false
		}
	}
	return true
}

func (a *App) clearSpawnExpiry() {
	for id, e := range a.spawnExpiries {
		if e.stop != nil {
			e.stop()
		}
		delete(a.spawnExpiries, id)
	}
}

// syncSpawnExpiry brings the clocks in line with the settings and the latest
// snapshot. UI thread.
func (a *App) syncSpawnExpiry() {
	c := a.current
	duration := a.m.Settings.Subagents.AutoClose
	a.mu.Lock()
	stale := a.tmuxStale
	a.mu.Unlock()
	if c == nil || !a.live(c) || stale || a.tmux == nil ||
		a.m.Settings.Subagents.Off || duration <= 0 || c.serveClient() == nil {
		a.clearSpawnExpiry()
		return
	}
	for id, e := range a.spawnExpiries {
		found := slices.ContainsFunc(a.tmux.Sessions, func(ts proto.TmuxSession) bool {
			return ts.Spawn != nil && ts.Spawn.ID == id && a.spawnCanExpire(ts) &&
				e.connection == c && e.identity == (tmuxIdentity{a.tmux.Socket, ts.ID, ts.Created}) && e.state == ts.Spawn.State
		})
		if !found {
			if e.stop != nil {
				e.stop()
			}
			delete(a.spawnExpiries, id)
		}
	}
	for _, ts := range a.tmux.Sessions {
		if !a.spawnCanExpire(ts) {
			continue
		}
		id := ts.Spawn.ID
		e := a.spawnExpiries[id]
		if e == nil {
			e = &spawnExpiry{connection: c, identity: tmuxIdentity{a.tmux.Socket, ts.ID, ts.Created}, state: ts.Spawn.State, since: a.now()}
			if a.spawnExpiries == nil {
				a.spawnExpiries = map[string]*spawnExpiry{}
			}
			a.spawnExpiries[id] = e
		}
		if e.running {
			continue
		}
		deadline := e.since.Add(duration)
		if e.retry.After(deadline) {
			deadline = e.retry
		}
		if e.stop != nil && e.deadline == deadline {
			continue
		}
		if e.stop != nil {
			e.stop()
		}
		e.deadline = deadline
		e.generation++
		generation := e.generation
		e.stop = a.after(max(0, deadline.Sub(a.now())), func() {
			// Re-read settings and the latest snapshot on the UI thread before I/O.
			a.syncSpawnExpiry()
			if a.spawnExpiries[id] != e || e.generation != generation || e.running || a.now().Before(e.deadline) {
				return
			}
			e.stop = nil
			for _, current := range a.tmux.Sessions {
				if current.Spawn != nil && current.Spawn.ID == id && a.spawnCanExpire(current) &&
					e.identity == (tmuxIdentity{a.tmux.Socket, current.ID, current.Created}) {
					a.closeSpawn(current.Name, id, e)
					return
				}
			}
		})
	}
}

// closeSpawn ends a session that has waited long enough, by its identity: the
// name may be another session's by now, which no snapshot has told of yet.
func (a *App) closeSpawn(name, id string, e *spawnExpiry) {
	c := e.connection
	serve := c.serveClient()
	if serve == nil || !a.live(c) {
		return
	}
	e.running = true
	a.markClosing(name)
	a.worker(func() {
		ctx, cancel := context.WithTimeout(c.ctx, sessionCallTimeout)
		defer cancel()
		err := serve.KillSessionIdentity(ctx, name, e.identity.id, e.identity.created)
		missing := false
		if rpc, ok := proto.AsError(err); ok && rpc.Code == proto.CodeNotFound {
			missing = true
		}
		a.o.Platform.Post(func() {
			e.running = false
			a.closed(name)
			if !a.live(c) {
				return
			}
			if err != nil && !missing {
				e.retry = a.now().Add(spawnCloseRetry)
				a.syncSpawnExpiry()
				return
			}
			if a.spawnExpiries[id] == e {
				delete(a.spawnExpiries, id)
			}
			// Missing, it ended or was replaced on the server, and the next snapshot
			// says which. Opened while the call was on its way, its tab says it ended,
			// as one closed from the server does: what the user opened stays open.
			if missing || a.spawnInView(name) || a.replacedSession(name, e.identity, true) {
				return
			}
			a.dropSession(name)
		})
	})
}

// closeEndedChildren closes the tabs of the children among the sessions a snapshot
// found gone, unless the setting keeps them or the tab cannot go now (ADR-0019). A
// stack going this way is nobody's closing it: its round ends, and the next batch
// opens another, where watchSpawnRounds would take it for the user's. UI thread.
func (a *App) closeEndedChildren(vanished []proto.TmuxSession) {
	if a.m.Settings.Subagents.Off || a.m.Settings.Subagents.KeepEndedTabs {
		return
	}
	a.watchSpawnRounds()
	for _, old := range vanished {
		if old.Spawn == nil || !slices.Contains(a.m.Mounted, old.Name) || !a.m.CloseEnded(old.Name) {
			continue
		}
		for parent, r := range a.spawnRounds {
			if _, stands := a.m.StackNow(r.stack); !stands && !r.closed {
				delete(a.spawnRounds, parent)
			}
		}
		a.dropSession(old.Name)
	}
}

func (a *App) notifySpawnNoSignal() {
	for _, ts := range a.tmux.Sessions {
		if ts.Spawn == nil || ts.Spawn.ID == "" || ts.Spawn.Reason != proto.SpawnReasonNoSignal || a.spawnNoSignal[ts.Spawn.ID] {
			continue
		}
		if a.spawnNoSignal == nil {
			a.spawnNoSignal = map[string]bool{}
		}
		// First observation consumes it even when notifications are disabled or
		// the user is looking: changing that later is no new waiting event.
		a.spawnNoSignal[ts.Spawn.ID] = true
		if a.m.Settings.NotifyWaiting && a.outOfSight(ts.Name) {
			a.notifySession(ts.Name, locales.In(i18n.Locale()).NotifyWaitingBody())
		}
	}
}
