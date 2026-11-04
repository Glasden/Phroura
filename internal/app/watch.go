package app

import (
	"context"
	"encoding/json"
	"path"
	"slices"

	"phroura/internal/chanb"
	"phroura/internal/proto"
)

// Directory subscriptions belong to one SSH connection. Consumers retain their
// intent and subscribe again on a replacement connection's Ready (filesReady).
// chanb itself restores IDs across serve restarts on the same SSH connection.
type dirWatch struct {
	dir, id, key, mode       string
	recursive                bool
	ignore                   []string
	modes                    map[uint64]func(string)
	pending, failed, waiting bool
	next, slotEpoch          uint64
	subscribers              map[uint64]func(chanb.FSEvent)
}

// watchDir and the returned idempotent stop function run on the UI thread.
func (a *App) watchDir(c *connection, dir string, fn func(chanb.FSEvent)) func() {
	return a.watchDirectory(c, dir, false, nil, fn, nil)
}

// watchDirectory shares registrations with identical recursion and ignore options.
// onMode receives the registration mode on the UI thread, including for a late subscriber.
func (a *App) watchDirectory(c *connection, dir string, recursive bool, ignore []string, fn func(chanb.FSEvent), onMode func(string)) func() {
	dir = path.Clean(dir)
	key := dir
	if recursive || ignore != nil {
		ignore = slices.Clone(ignore)
		slices.Sort(ignore)
		encoded, _ := json.Marshal(ignore)
		key += "\x00" + string(encoded)
		if recursive {
			key += "\x00recursive"
		}
	}
	if c.watches == nil {
		c.watches = make(map[string]*dirWatch)
	}
	w := c.watches[key]
	if w == nil {
		w = &dirWatch{dir: dir, key: key, recursive: recursive, ignore: ignore, subscribers: make(map[uint64]func(chanb.FSEvent)), modes: make(map[uint64]func(string))}
		c.watches[key] = w
	}
	w.next++
	subscriber := w.next
	w.subscribers[subscriber] = fn
	w.modes[subscriber] = onMode
	if onMode != nil && w.mode != "" {
		onMode(w.mode)
	}
	a.startWatch(c, w)
	stopped := false
	return func() {
		if stopped {
			return
		}
		stopped = true
		delete(w.subscribers, subscriber)
		delete(w.modes, subscriber)
		if len(w.subscribers) == 0 {
			// Keep a pending registration shareable if another consumer arrives
			// before its reply. No caller cancels that in-flight Watch.
			if !w.pending && c.watches[key] == w {
				delete(c.watches, key)
			}
			if w.id != "" {
				a.unwatch(c, w.id)
			}
		}
	}
}

func (a *App) unwatch(c *connection, id string) {
	if !a.live(c) {
		return
	}
	retireWatchID(c, id)
	s := c.serveClient()
	if s == nil || c.ctx.Err() != nil {
		return
	}
	a.worker(func() {
		ctx, cancel := context.WithTimeout(c.ctx, chanb.CallTimeout)
		defer cancel()
		if err := s.Unwatch(ctx, id); err != nil {
			a.logf("directory unwatch failed (%s)", codeReason(err))
		} else {
			a.o.Platform.Post(func() { a.retryWaitingWatches(c) })
		}
	})
}

func (a *App) startWatch(c *connection, w *dirWatch) {
	s := c.serveClient()
	if !a.live(c) || s == nil || w.pending || w.failed || w.waiting || w.id != "" || len(w.subscribers) == 0 {
		return
	}
	if _, ready := s.Hello(); !ready {
		return
	}
	w.pending = true
	epoch, slotEpoch := c.watchEpoch, w.slotEpoch
	a.worker(func() {
		ctx, cancel := context.WithTimeout(c.ctx, chanb.CallTimeout)
		defer cancel()
		id, mode, err := s.Watch(ctx, proto.FSWatchParams{Path: w.dir, Recursive: &w.recursive, Ignore: w.ignore})
		a.o.Platform.Post(func() {
			w.pending = false
			defer pruneWatchEarly(c)
			if a.live(c) && c.serveClient() != s {
				// The client asked was replaced (watchesRetired): what it
				// answered means nothing to the next, which is asked anew.
				if c.watches[w.key] == w {
					if len(w.subscribers) == 0 {
						delete(c.watches, w.key)
					} else {
						a.startWatch(c, w)
					}
				}
				return
			}
			if !a.live(c) || c.watches[w.key] != w || len(w.subscribers) == 0 {
				if c.watches[w.key] == w {
					delete(c.watches, w.key)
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
					case proto.CodeNotFound, proto.CodeInvalidParams, proto.CodeUnsupported, proto.CodeMethodNotFound:
						w.failed = true
					case proto.CodeTooLarge:
						w.waiting = true
					case proto.CodeNotReady:
						// Ready's UI post may have overtaken this failed Watch's post.
						a.startWatch(c, w)
						return
					}
				}
				if c.watchEpoch != epoch {
					// Ready may overtake this reply, including a permanent
					// failure from the previous serve instance.
					w.failed, w.waiting = false, false
					a.startWatch(c, w)
				} else if w.waiting && w.slotEpoch != slotEpoch {
					w.waiting = false
					a.startWatch(c, w)
				}
				return
			}
			w.id, w.mode = id, mode
			for _, fn := range w.modes {
				if fn != nil {
					fn(mode)
				}
			}
			if e, ok := c.watchEarly[id]; ok {
				delete(c.watchEarly, id)
				a.dispatchFS(c, e)
			}
		})
	})
}

// watchesRetired forgets the watch IDs of c's channel B client once it is
// replaced, as by a redeployment: the next client knows none of them and
// numbers its own afresh, so the watches register again when it is ready
// (watchesReady), and an event for a reused ID cannot reach the wrong one.
// A client restarting serve itself keeps its IDs (protocol §6.1). UI thread.
func (a *App) watchesRetired(c *connection) {
	for _, w := range c.watches {
		w.id = ""
	}
	c.watchEarly = nil
	c.watchEpoch++
}

func (a *App) watchesReady(c *connection) {
	c.watchEpoch++
	for _, w := range c.watches {
		w.failed, w.waiting = false, false
		a.startWatch(c, w)
	}
	a.filesReady(c)
	a.browsesReady(c)
	a.diffsReady(c)
	a.autosReady()
}

func (a *App) dispatchFS(c *connection, e chanb.FSEvent) {
	if !a.live(c) || e.Watch == "" {
		return
	}
	if cached, ok := c.watchEarly[e.Watch]; ok && cached.Watch == "" {
		return
	}
	for key, w := range c.watches {
		if w.id != e.Watch {
			continue
		}
		if e.Ended {
			delete(c.watches, key)
			w.id = ""
			retireWatchID(c, e.Watch)
		} else if e.Mode != "" && e.Mode != w.mode {
			// A restarted serve restored the watch in another mode.
			w.mode = e.Mode
			for _, fn := range w.modes {
				if fn != nil {
					fn(e.Mode)
				}
			}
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
		if e.Ended {
			a.retryWaitingWatches(c)
		}
		return
	}
	// OnFS can overtake the UI post that installs Watch's returned ID.
	for _, w := range c.watches {
		if w.pending {
			if c.watchEarly == nil {
				c.watchEarly = make(map[string]chanb.FSEvent)
			}
			early := 0
			for _, cached := range c.watchEarly {
				if cached.Watch != "" {
					early++
				}
			}
			if old, exists := c.watchEarly[e.Watch]; exists || early < 32 {
				e.Overflow, e.Ended = true, e.Ended || old.Ended
				e.Paths = nil
				c.watchEarly[e.Watch] = e
			}
			return
		}
	}
}

// Empty Watch values are retired-ID tombstones, kept in the connection's
// existing event map so retire clears them along with the early replies.
// They never consume the 32 slots reserved for actual early events.
func retireWatchID(c *connection, id string) {
	if c.watchEarly == nil {
		c.watchEarly = make(map[string]chanb.FSEvent)
	}
	c.watchEarly[id] = chanb.FSEvent{}
}

func pruneWatchEarly(c *connection) {
	for _, w := range c.watches {
		if w.pending {
			// A pending Watch's local ID is only known once its UI post runs.
			return
		}
	}
	for id, cached := range c.watchEarly {
		if cached.Watch != "" {
			delete(c.watchEarly, id)
		}
	}
}

func (a *App) retryWaitingWatches(c *connection) {
	if !a.live(c) {
		return
	}
	for _, w := range c.watches {
		// Remember releases even while a too_large reply is still queued.
		w.slotEpoch++
		if w.waiting {
			w.waiting = false
			a.startWatch(c, w)
		}
	}
}
