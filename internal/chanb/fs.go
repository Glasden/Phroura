package chanb

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"slices"
	"time"

	"phroura/internal/proto"
)

// FSEvent identifies a client-side watch, stable across serve restarts.
type FSEvent struct {
	Watch    string
	Paths    []string // Relative paths from the server: untrusted.
	Overflow bool     // Refresh the entire watched directory.
	Ended    bool     // Registration removed; Watch is no longer valid.
	// Mode is the restarted serve's mode, "inotify" or "poll", on the
	// overflow of a watch restored after a restart; empty otherwise.
	Mode string
}

type fsWatch struct {
	id     string
	params proto.FSWatchParams
	serve  *fsServe
	remote string
}

// conn and retry are immutable; the remaining fields are protected by c.mu.
type fsServe struct {
	conn    *proto.Conn
	pending int
	// Notifications can overtake the goroutine installing a watch response.
	// Coalesce those into overflow, retaining ended, until its ID is known.
	early map[string]bool
	lost  bool
	// Removals made during restoration and failed remote unwatch calls.
	// Keep IDs here until acknowledged so notifications cannot be staged early.
	unwatch []string
	retry   chan struct{}
}

// Watch registers a directory while channel B is ready. IDs survive restarts.
// Notifications may arrive before Watch returns. Allow at least CallTimeout.
func (c *Client) Watch(ctx context.Context, p proto.FSWatchParams) (id string, mode string, err error) {
	if e := p.Validate(); e != nil {
		return "", "", e
	}
	// Own mutable parameters so later caller changes cannot alter restoration.
	if p.Ignore != nil {
		p.Ignore = append([]string{}, p.Ignore...)
	}
	if p.Recursive != nil {
		value := *p.Recursive
		p.Recursive = &value
	}
	c.mu.Lock()
	if !c.ready || c.ctx.Err() != nil || connClosed(c.conn) {
		c.mu.Unlock()
		return "", "", proto.Errorf(proto.CodeNotReady, "channel B is not ready")
	}
	fs := c.fs
	fs.pending++
	c.mu.Unlock()
	w := &fsWatch{params: p}
	var result proto.FSWatchResult
	err = call(ctx, fs.conn, proto.MethodFSWatch, p, &result)
	_, err = c.finishWatch(fs, w, result, err, false)
	if err != nil {
		if _, remote := proto.AsError(err); !remote && !errors.Is(err, proto.ErrTooLarge) {
			fs.conn.Close()
		}
		return "", "", err
	}
	return w.id, result.Mode, nil
}

// Unwatch removes the registration first, including while serve is restarting.
// Unknown client IDs and a server's not_found are successful no-ops.
func (c *Client) Unwatch(ctx context.Context, id string) error {
	c.callbacks.Lock()
	c.mu.Lock()
	var w *fsWatch
	for _, registered := range c.watches {
		if registered.id == id {
			w = registered
			c.removeWatch(w)
			break
		}
	}
	var conn *proto.Conn
	if w != nil && c.ctx.Err() == nil && w.serve == c.fs && !connClosed(w.serve.conn) {
		if c.ready {
			conn = c.conn
		} else {
			c.fs.unwatch = append(c.fs.unwatch, w.remote)
		}
	}
	c.mu.Unlock()
	c.callbacks.Unlock()
	if conn == nil {
		return nil
	}
	err := call(ctx, conn, proto.MethodFSUnwatch, proto.FSUnwatchParams{WatchID: w.remote}, nil)
	if e, ok := proto.AsError(err); ok && e.Code == proto.CodeNotFound {
		return nil
	}
	if err != nil {
		c.mu.Lock()
		if c.fs == w.serve && c.ctx.Err() == nil && !connClosed(conn) {
			c.fs.unwatch = append(c.fs.unwatch, w.remote)
			delete(c.fs.early, w.remote)
			select {
			case c.fs.retry <- struct{}{}:
			default:
			}
		}
		c.mu.Unlock()
	}
	return err
}

// removeWatch requires c.mu.
func (c *Client) removeWatch(w *fsWatch) {
	if i := slices.Index(c.watches, w); i >= 0 {
		c.watches = slices.Delete(c.watches, i, i+1)
	}
}

// finishWatch installs a response only on the serve that answered it. A new
// watch that raced a restart returns ErrClosed instead of registering a ghost.
// A restored watch removed during setup is left unregistered for remote cleanup.
func (c *Client) finishWatch(fs *fsServe, w *fsWatch, r proto.FSWatchResult, err error, restoring bool) (bool, error) {
	c.callbacks.Lock()
	defer c.callbacks.Unlock()
	c.mu.Lock()
	defer func() {
		fs.pending--
		if fs.pending == 0 {
			fs.early, fs.lost = nil, false
		}
		c.mu.Unlock()
	}()
	if err != nil {
		return false, err
	}
	params := proto.FSUnwatchParams{WatchID: r.WatchID}
	if c.fs != fs || c.ctx.Err() != nil || connClosed(fs.conn) || fs.lost ||
		params.Validate() != nil || r.Mode != "inotify" && r.Mode != "poll" {
		return false, proto.ErrClosed
	}
	if restoring {
		if !slices.Contains(c.watches, w) {
			return false, nil
		}
	} else {
		c.nextWatch++
		w.id = fmt.Sprintf("fs_%d", c.nextWatch)
		c.watches = append(c.watches, w)
	}
	w.serve, w.remote = fs, r.WatchID
	ended, early := fs.early[r.WatchID]
	delete(fs.early, r.WatchID)
	if ended {
		c.removeWatch(w)
	}
	if (restoring || early) && c.opts.OnFS != nil {
		// Callbacks may call Hello, so never hold the state lock across one.
		c.mu.Unlock()
		e := FSEvent{Watch: w.id, Overflow: true, Ended: ended}
		if restoring {
			e.Mode = r.Mode
		}
		c.opts.OnFS(e)
		c.mu.Lock()
	}
	return true, nil
}

// fsChanged runs under callbacks, as do all other notification handlers.
func (c *Client) fsChanged(fs *fsServe, raw json.RawMessage) {
	var p proto.FSChangedParams
	valid := json.Unmarshal(raw, &p) == nil && p.Paths != nil
	watch := proto.FSUnwatchParams{WatchID: p.WatchID}
	if !valid || watch.Validate() != nil {
		if c.opts.Logf != nil {
			c.opts.Logf("channel B: invalid fs.changed params")
		}
		return
	}
	c.mu.Lock()
	if c.fs != fs || slices.Contains(fs.unwatch, p.WatchID) {
		c.mu.Unlock()
		return
	}
	var found *fsWatch
	for _, w := range c.watches {
		if w.serve == fs && w.remote == p.WatchID {
			found = w
			break
		}
	}
	if found == nil {
		if fs.pending > 0 {
			if fs.early == nil {
				fs.early = make(map[string]bool)
			}
			// A serve supports 32 watches. Bound untrusted early IDs too; if
			// exceeded, reject the pending calls rather than lose an ended.
			if _, known := fs.early[p.WatchID]; known || len(fs.early) < 32 {
				fs.early[p.WatchID] = fs.early[p.WatchID] || p.Ended
			} else {
				fs.lost = true
			}
		}
		c.mu.Unlock()
		return
	}
	if p.Ended {
		c.removeWatch(found)
	}
	c.mu.Unlock()
	if c.opts.OnFS != nil {
		c.opts.OnFS(FSEvent{Watch: found.id, Paths: p.Paths, Overflow: p.Overflow || p.Ended, Ended: p.Ended})
	}
}

func permanentWatchError(err error) bool {
	e, ok := proto.AsError(err)
	return ok && (e.Code == proto.CodeNotFound || e.Code == proto.CodeTooLarge ||
		e.Code == proto.CodeInvalidParams || e.Code == proto.CodeUnsupported || e.Code == proto.CodeMethodNotFound)
}

// restoreWatches runs after tmux and ports, before Ready.
func (c *Client) restoreWatches(fs *fsServe) error {
	c.mu.Lock()
	watches := slices.Clone(c.watches)
	c.mu.Unlock()
	for _, w := range watches {
		c.mu.Lock()
		if !slices.Contains(c.watches, w) {
			c.mu.Unlock()
			continue
		}
		fs.pending++
		c.mu.Unlock()
		var r proto.FSWatchResult
		err := setupCall(c.ctx, fs.conn, proto.MethodFSWatch, w.params, &r)
		kept, err := c.finishWatch(fs, w, r, err, true)
		if permanentWatchError(err) {
			c.callbacks.Lock()
			c.mu.Lock()
			present := slices.Contains(c.watches, w)
			c.removeWatch(w)
			c.mu.Unlock()
			if present && c.ctx.Err() == nil && c.opts.OnFS != nil {
				c.opts.OnFS(FSEvent{Watch: w.id, Overflow: true, Ended: true})
			}
			c.callbacks.Unlock()
			continue
		}
		if err != nil {
			return err
		}
		if !kept {
			// Unwatch already removed it while setupCall was in flight.
			err = setupCall(c.ctx, fs.conn, proto.MethodFSUnwatch, proto.FSUnwatchParams{WatchID: r.WatchID}, nil)
			if e, ok := proto.AsError(err); ok && e.Code == proto.CodeNotFound {
				err = nil
			}
			if err != nil {
				return err
			}
		}
	}
	return nil
}

// readyWithWatches drains removals made during restoration. Readiness and the
// final empty-queue check share mu, so Unwatch cannot leave an orphan between
// the last setup response and Ready.
func (c *Client) readyWithWatches(fs *fsServe) error {
	for {
		c.mu.Lock()
		if c.ctx.Err() != nil || connClosed(fs.conn) {
			c.mu.Unlock()
			return proto.ErrClosed
		}
		if len(fs.unwatch) == 0 {
			c.conn, c.ready = fs.conn, true
			c.mu.Unlock()
			return nil
		}
		c.mu.Unlock()
		if err := c.retryUnwatches(fs); err != nil {
			return err
		}
	}
}

// retryUnwatches makes one pass, retaining rejected IDs. Setup failures retire
// the serve; once ready, serve retries three times with backoff before retiring.
func (c *Client) retryUnwatches(fs *fsServe) error {
	c.mu.Lock()
	ids := slices.Clone(fs.unwatch)
	c.mu.Unlock()
	var rejected error
	for _, id := range ids {
		err := setupCall(c.ctx, fs.conn, proto.MethodFSUnwatch, proto.FSUnwatchParams{WatchID: id}, nil)
		if e, ok := proto.AsError(err); ok && e.Code == proto.CodeNotFound {
			err = nil
		}
		if err != nil {
			if _, remote := proto.AsError(err); !remote {
				return err
			}
			rejected = err
			continue
		}
		c.mu.Lock()
		fs.unwatch = slices.DeleteFunc(fs.unwatch, func(pending string) bool { return pending == id })
		c.mu.Unlock()
	}
	return rejected
}

// waitServe also owns background unwatch cleanup, requiring no extra worker.
// Retiring after three failed passes bounds retries and releases orphan watches.
func (c *Client) waitServe(fs *fsServe, readDone <-chan struct{}) error {
	var retry <-chan time.Time
	timer := time.NewTimer(time.Hour)
	timer.Stop()
	defer timer.Stop()
	attempts := 0
	for {
		select {
		case <-readDone:
			return nil
		case <-fs.conn.Done():
			return proto.ErrClosed
		case <-fs.retry:
			if retry == nil {
				timer.Reset(100 * time.Millisecond)
				retry = timer.C
			}
		case <-retry:
			err := c.retryUnwatches(fs)
			if err == nil {
				attempts, retry = 0, nil
				continue
			}
			attempts++
			if _, remote := proto.AsError(err); !remote || attempts >= 3 {
				return err
			}
			timer.Reset(100 * time.Millisecond << attempts)
		}
	}
}
