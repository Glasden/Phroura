package helper

import (
	"context"
	"sync"
	"time"

	"phroura/internal/proto"
)

const (
	worktreeMinInterval = 2 * time.Second
	worktreeMaxInterval = 60 * time.Second
	maxWorktreeRepos    = 64
	// Keep room for entries hidden by a truncated listing without growing
	// indefinitely if the visible portion of that listing keeps changing.
	maxCachedRepoWorktrees = 2 * proto.MaxGitWorktrees
	maxWorktreeRefreshes   = 4
)

type worktreeReadingKey struct {
	path, branch, head, baseRef string
}

type worktreeReading struct {
	changes               *int
	state                 *string
	upstream              string
	ahead, behind         *int
	baseAhead, baseBehind *int
}

func (r worktreeReading) apply(w *proto.GitWorktree, baseDisplay string) {
	w.Changes, w.State = r.changes, r.state
	w.Upstream, w.Ahead, w.Behind = r.upstream, r.ahead, r.behind
	if r.baseAhead != nil && r.baseBehind != nil {
		w.Base, w.BaseAhead, w.BaseBehind = baseDisplay, r.baseAhead, r.baseBehind
	}
}

type cachedWorktree struct {
	key       worktreeReadingKey
	reading   worktreeReading
	started   time.Time
	attempted bool
	invalid   bool // removed by a complete worktree listing
	lastQuery uint64
}

type cachedWorktreeRepo struct {
	key        string
	entries    map[string]*cachedWorktree
	average    time.Duration
	hasAverage bool
	lastQuery  uint64
}

func (r *cachedWorktreeRepo) recordDuration(d time.Duration) {
	if r.hasAverage {
		r.average += (d - r.average) / 4
	} else {
		r.average, r.hasAverage = d, true
	}
}

func worktreeRefreshInterval(otherCount int, average time.Duration) time.Duration {
	return min(worktreeMaxInterval, max(worktreeMinInterval, time.Duration(otherCount)*min(average, worktreeMaxInterval)))
}

type worktreeRefresh struct {
	repoKey  string
	entry    *cachedWorktree
	reading  worktreeReading
	finished time.Time
}

type worktreeCache struct {
	mu      sync.Mutex
	repos   map[string]*cachedWorktreeRepo
	flights map[string]*worktreeRefresh
	slots   chan struct{}
	changed chan struct{} // closed and replaced when a refresh finishes
	query   uint64
}

// repository runs with mu held. Its key is the first path before filtering
// the listing, including the path of a bare repository.
func (c *worktreeCache) repository(key string) *cachedWorktreeRepo {
	if c.repos == nil {
		c.repos = make(map[string]*cachedWorktreeRepo)
		c.flights = make(map[string]*worktreeRefresh)
		c.slots = make(chan struct{}, maxWorktreeRefreshes)
		c.changed = make(chan struct{})
	}
	c.query++
	repo := c.repos[key]
	if repo == nil {
		if len(c.repos) == maxWorktreeRepos {
			oldest, lastQuery := "", c.query
			for name, candidate := range c.repos {
				if candidate.lastQuery < lastQuery {
					oldest, lastQuery = name, candidate.lastQuery
				}
			}
			delete(c.repos, oldest)
		}
		repo = &cachedWorktreeRepo{key: key, entries: make(map[string]*cachedWorktree)}
		c.repos[key] = repo
	}
	repo.lastQuery = c.query
	return repo
}

func (c *worktreeCache) prune(r *cachedWorktreeRepo, truncated bool) {
	if !truncated {
		for name, entry := range r.entries {
			if entry.lastQuery != r.lastQuery {
				entry.invalid = true
				delete(r.entries, name)
			}
		}
		// A replaced or evicted entry may only be reachable by its flight.
		for name, flight := range c.flights {
			if flight.repoKey == r.key && r.entries[name] == nil {
				flight.entry.invalid = true
			}
		}
		return
	}
	for len(r.entries) > maxCachedRepoWorktrees {
		oldest, lastQuery := "", r.lastQuery
		for name, entry := range r.entries {
			if entry.lastQuery < lastQuery {
				oldest, lastQuery = name, entry.lastQuery
			}
		}
		delete(r.entries, oldest)
	}
}

func worktreeKey(w proto.GitWorktree, baseRef string) worktreeReadingKey {
	key := worktreeReadingKey{path: w.Path, branch: w.Branch, baseRef: baseRef}
	if w.Head != nil {
		key.head = *w.Head
	}
	return key
}

type worktreeReadWait struct {
	entry   *cachedWorktree
	refresh *worktreeRefresh
	reading worktreeReading
	waiting bool
}

func (c *worktreeCache) prepare(repoKey string, result *proto.GitWorktreesResult, baseRef string, now time.Time) (*cachedWorktreeRepo, []worktreeReadWait) {
	repo := c.repository(repoKey)
	otherCount := len(result.Worktrees)
	for _, w := range result.Worktrees {
		if w.Path == result.Current {
			otherCount--
			break
		}
	}
	interval := worktreeRefreshInterval(otherCount, repo.average)
	waits := make([]worktreeReadWait, len(result.Worktrees))
	for i, w := range result.Worktrees {
		key := worktreeKey(w, baseRef)
		entry := repo.entries[w.Path]
		if entry == nil || entry.invalid || entry.key != key {
			if flight := c.flights[w.Path]; flight != nil && flight.repoKey == repoKey && !flight.entry.invalid && flight.entry.key == key {
				entry = flight.entry
			} else {
				entry = &cachedWorktree{key: key}
			}
			repo.entries[w.Path] = entry
		}
		entry.lastQuery = repo.lastQuery
		freshFor := interval
		if w.Path == result.Current {
			freshFor = worktreeMinInterval
		}
		waits[i] = worktreeReadWait{
			entry: entry, reading: entry.reading,
			waiting: !entry.attempted || !now.Before(entry.started.Add(freshFor)),
		}
	}
	c.prune(repo, result.Truncated)
	return repo, waits
}

func (s *serveState) readWorktreeStatuses(ctx, serveCtx context.Context, g gitRunner, repoKey string, result *proto.GitWorktreesResult, def worktreeDefaultRef) {
	c := &s.gitWorktreeCache
	c.mu.Lock()
	if ctx.Err() != nil {
		// Too late to read or to change the cache; readings already known
		// for exactly these keys still answer.
		if repo := c.repos[repoKey]; repo != nil {
			for i := range result.Worktrees {
				w := &result.Worktrees[i]
				if e := repo.entries[w.Path]; e != nil && !e.invalid && e.key == worktreeKey(*w, def.fullRef) {
					e.reading.apply(w, def.display)
				}
			}
		}
		c.mu.Unlock()
		return
	}
	prepared := s.cli.env.now()
	repo, waits := c.prepare(repoKey, result, def.fullRef, prepared)
	deadline, hasDeadline := ctx.Deadline()
	for {
		stopped := ctx.Err() != nil
		pending := false
		for i := range waits {
			w := &waits[i]
			if !w.waiting {
				continue
			}
			if w.refresh == nil && !stopped {
				if w.entry.attempted && !w.entry.started.Before(prepared) {
					// Read since this request found it stale, by a flight it
					// could not join (another entry held the path then).
					w.reading, w.waiting = w.entry.reading, false
					continue
				}
				w.refresh = s.startWorktreeRefresh(serveCtx, g, repo, w.entry)
			}
			if f := w.refresh; f != nil && !f.finished.IsZero() {
				// The deadline can fire while we're waiting to retake the lock.
				if !hasDeadline || !f.finished.After(deadline) {
					w.reading = f.reading
				}
				w.waiting = false
			}
			pending = pending || w.waiting
		}
		if stopped || !pending {
			break
		}
		changed := c.changed
		c.mu.Unlock()
		select {
		case <-changed:
		case <-ctx.Done():
		}
		c.mu.Lock()
	}
	for i, w := range waits {
		w.reading.apply(&result.Worktrees[i], def.display)
	}
	c.mu.Unlock()
}

// startWorktreeRefresh runs with the cache locked. Another entry for the
// same path waits for the flight to finish before starting its own read.
func (s *serveState) startWorktreeRefresh(serveCtx context.Context, g gitRunner, repo *cachedWorktreeRepo, entry *cachedWorktree) *worktreeRefresh {
	c := &s.gitWorktreeCache
	name := entry.key.path
	if entry.invalid {
		return &worktreeRefresh{entry: entry, finished: time.Now(), reading: entry.reading}
	}
	if flight := c.flights[name]; flight != nil {
		if flight.entry == entry {
			return flight
		}
		return nil
	}
	flight := &worktreeRefresh{repoKey: repo.key, entry: entry}
	waitCtx, cancelWait := context.WithTimeout(serveCtx, commandTimeout)
	if !s.worker(serveCtx, func() {
		defer cancelWait()
		var reading worktreeReading
		var started time.Time
		var duration time.Duration
		var attempted, ok bool
		defer func() {
			finished := time.Now()
			c.mu.Lock()
			// A pruned, evicted or replaced entry is still visible to its
			// waiters. Updating the entry cannot put it back in the cache.
			if attempted {
				entry.started, entry.attempted = started, true
				if ok {
					if entry.key.baseRef != "" && entry.key.head != "" && reading.baseAhead == nil {
						reading.baseAhead, reading.baseBehind = entry.reading.baseAhead, entry.reading.baseBehind
					}
					entry.reading = reading
				}
				repo.recordDuration(duration)
			}
			flight.finished, flight.reading = finished, entry.reading
			delete(c.flights, name)
			close(c.changed)
			c.changed = make(chan struct{})
			c.mu.Unlock()
		}()
		select {
		case c.slots <- struct{}{}:
			defer func() { <-c.slots }()
		case <-waitCtx.Done():
			return
		}
		if waitCtx.Err() != nil {
			return
		}
		cancelWait()
		started, attempted = s.cli.env.now(), true
		readCtx, cancelRead := context.WithTimeout(serveCtx, commandTimeout)
		defer cancelRead()
		reading, ok = readWorktreeStatus(readCtx, g, entry.key)
		duration = max(0, s.cli.env.now().Sub(started))
	}) {
		cancelWait()
		flight.finished, flight.reading = time.Now(), entry.reading
		return flight
	}
	c.flights[name] = flight
	return flight
}
