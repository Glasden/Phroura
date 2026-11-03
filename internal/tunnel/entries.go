package tunnel

import (
	"context"
	"sort"
)

// Source follows protocol §5.5; it is fixed by the first creator.
type Source string

const (
	Agent Source = "agent"
	User  Source = "user"
	Auto  Source = "auto"
)

// Entry is local controller data, independent of the wire's TunnelInfo.
type Entry struct {
	ID, RemoteHost        string
	RemotePort, LocalPort int
	Source                Source
	Session               string
	Conns                 int
}

// pending is an Open waiting for its port, with the session the tunnel it
// publishes will record: ReconcileSessions follows it there too.
type pending struct {
	cancel   context.CancelFunc
	session  string
	orphaned bool
}

// OnChange installs a nonblocking subscriber. It is called without manager or
// tunnel locks; subscribers should enqueue work instead of doing I/O.
func (ts *Manager) OnChange(fn func()) {
	ts.mu.Lock()
	ts.changed = fn
	ts.mu.Unlock()
}
func (ts *Manager) notify() {
	ts.mu.Lock()
	fn := ts.changed
	ts.mu.Unlock()
	if fn != nil {
		fn()
	}
}

// Tag fills the creator's session once. Ensure already reserves agent ownership,
// so a late preview cannot claim a user/automatic tunnel it happened to reuse.
func (ts *Manager) Tag(id string, source Source, session string) {
	ts.mu.Lock()
	for _, t := range ts.byPort {
		if t.id == id && t.source == source && source == Agent && t.session == "" && !t.orphaned {
			t.session = session
			break
		}
	}
	ts.mu.Unlock()
	ts.notify()
}

// ReconcileSessions follows the sessions changes renames, or removes with
// "", in the agents' tunnels, as the permission grants do: a tunnel of a
// session that is gone is no session's, and neither a new session that
// takes the name nor a later Tag makes it one's (protocol §5.5
// tunnel.close "created by this session"). Tunnels still waiting for their
// port follow too, as they publish later.
func (ts *Manager) ReconcileSessions(changes map[string]string) {
	changed := false
	ts.mu.Lock()
	for _, t := range ts.byPort {
		name, ok := changes[t.session]
		if t.source != Agent || t.session == "" || !ok {
			continue
		}
		t.session, t.orphaned, changed = name, name == "", true
	}
	for _, waits := range ts.waits {
		for w := range waits {
			if name, ok := changes[w.session]; ok && w.session != "" {
				w.session, w.orphaned = name, name == ""
			}
		}
	}
	ts.mu.Unlock()
	if changed {
		ts.notify()
	}
}

func (ts *Manager) Entries() []Entry {
	ts.mu.Lock()
	defer ts.mu.Unlock()
	all := make([]*tunnel, 0, len(ts.byPort))
	for _, t := range ts.byPort {
		all = append(all, t)
	}
	sort.Slice(all, func(i, j int) bool { return all[i].n < all[j].n })
	entries := make([]Entry, 0, len(all))
	for _, t := range all {
		t.mu.Lock()
		entries = append(entries, Entry{t.id, t.remoteHost, t.remotePort, t.localPort, t.source, t.session, t.active})
		t.mu.Unlock()
	}
	return entries
}

func (ts *Manager) closeID(id string) {
	ts.mu.Lock()
	var found *tunnel
	for key, t := range ts.byPort {
		if t.id != id {
			continue
		}
		found = t
		delete(ts.byPort, key)
		for w := range ts.waits[key] {
			w.cancel()
		}
		break
	}
	ts.mu.Unlock()
	if found != nil {
		found.close()
		ts.notify()
	}
}
