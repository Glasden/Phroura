package app

import (
	"context"
	"path"

	"glaterm/internal/chanb"
	"glaterm/internal/proto"
)

// Directory subscriptions belong to one SSH connection. Consumers retain their
// intent and subscribe again on a replacement connection's Ready (filesReady).
// chanb itself restores IDs across serve restarts on the same SSH connection.
type dirWatch struct {
	dir, id         string
	pending, failed bool
	next            uint64
	subscribers     map[uint64]func(chanb.FSEvent)
}

// watchDir and the returned idempotent stop function run on the UI thread.
func (a *App) watchDir(c *connection, dir string, fn func(chanb.FSEvent)) func() {
	dir = path.Clean(dir)
	if c.watches == nil {
		c.watches = make(map[string]*dirWatch)
	}
	w := c.watches[dir]
	if w == nil {
		w = &dirWatch{dir: dir, subscribers: make(map[uint64]func(chanb.FSEvent))}
		c.watches[dir] = w
	}
	w.next++
	key := w.next
	w.subscribers[key] = fn
	a.startWatch(c, w)
	stopped := false
	return func() {
		if stopped {
			return
		}
		stopped = true
		delete(w.subscribers, key)
		if len(w.subscribers) == 0 {
			// Keep a pending registration shareable if another consumer arrives
			// before its reply. No caller cancels that in-flight Watch.
			if !w.pending && c.watches[dir] == w {
				delete(c.watches, dir)
			}
			if w.id != "" {
				a.unwatch(c, w.id)
			}
		}
	}
}

func (a *App) unwatch(c *connection, id string) {
	s := c.serveClient()
	if s == nil || c.ctx.Err() != nil {
		return
	}
	a.worker(func() {
		ctx, cancel := context.WithTimeout(c.ctx, chanb.CallTimeout)
		defer cancel()
		if err := s.Unwatch(ctx, id); err != nil {
			a.logf("directory unwatch failed (%s)", codeReason(err))
		}
	})
}

func (a *App) startWatch(c *connection, w *dirWatch) {
	s := c.serveClient()
	if !a.live(c) || s == nil || w.pending || w.failed || w.id != "" || len(w.subscribers) == 0 {
		return
	}
	if _, ready := s.Hello(); !ready {
		return
	}
	w.pending = true
	epoch := c.watchEpoch
	a.worker(func() {
		ctx, cancel := context.WithTimeout(c.ctx, chanb.CallTimeout)
		defer cancel()
		recursive := false
		id, _, err := s.Watch(ctx, proto.FSWatchParams{Path: w.dir, Recursive: &recursive})
		a.o.Platform.Post(func() {
			w.pending = false
			if !a.live(c) || c.watches[w.dir] != w || len(w.subscribers) == 0 {
				if c.watches[w.dir] == w {
					delete(c.watches, w.dir)
				}
				delete(c.watchEarly, id)
				if err == nil {
					a.unwatch(c, id)
				}
				return
			}
			if err != nil {
				a.logf("directory watch failed (%s)", codeReason(err))
				if pe, ok := proto.AsError(err); ok {
					switch pe.Code {
					case proto.CodeNotFound, proto.CodeTooLarge, proto.CodeInvalidParams, proto.CodeUnsupported, proto.CodeMethodNotFound:
						w.failed = true
					case proto.CodeNotReady:
						// Ready's UI post may have overtaken this failed Watch's post.
						a.startWatch(c, w)
						return
					}
				}
				if !w.failed && c.watchEpoch != epoch {
					a.startWatch(c, w)
				}
				return
			}
			w.id = id
			if e, ok := c.watchEarly[id]; ok {
				delete(c.watchEarly, id)
				a.dispatchFS(c, e)
			}
		})
	})
}

func (a *App) watchesReady(c *connection) {
	c.watchEpoch++
	for _, w := range c.watches {
		a.startWatch(c, w)
	}
	a.filesReady(c)
	a.browsesReady(c)
}

func (a *App) dispatchFS(c *connection, e chanb.FSEvent) {
	if !a.live(c) {
		return
	}
	for dir, w := range c.watches {
		if w.id != e.Watch {
			continue
		}
		if e.Ended {
			delete(c.watches, dir)
			w.id = ""
		}
		// Callbacks may remove themselves or other subscribers.
		callbacks := make(map[uint64]func(chanb.FSEvent), len(w.subscribers))
		for key, fn := range w.subscribers {
			callbacks[key] = fn
		}
		for key, fn := range callbacks {
			if w.subscribers[key] != nil {
				fn(e)
			}
		}
		return
	}
	// OnFS can overtake the UI post that installs Watch's returned ID.
	for _, w := range c.watches {
		if w.pending {
			if c.watchEarly == nil {
				c.watchEarly = make(map[string]chanb.FSEvent)
			}
			if old, exists := c.watchEarly[e.Watch]; exists || len(c.watchEarly) < 32 {
				e.Overflow, e.Ended = true, e.Ended || old.Ended
				e.Paths = nil
				c.watchEarly[e.Watch] = e
			}
			return
		}
	}
}
