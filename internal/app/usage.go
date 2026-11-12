package app

import (
	"cmp"
	"context"
	"maps"
	"reflect"
	"slices"
	"time"

	"phroura/internal/proto"
	"phroura/internal/ui/view"
)

const (
	// usagePoll is how often the usage is read while the setting is on
	// (ADR-0043): a minute is fresh enough for limits of hours and days.
	usagePoll = time.Minute
	// usageAfterTurn lets the agent's record and status line catch up with a
	// turn's last request before the read that shows what it used.
	usageAfterTurn = 3 * time.Second
	usageTimeout   = 10 * time.Second
)

// usageKey is an account: an agent's configuration directory.
type usageKey struct{ agent, home string }

// usageState is the agents' usage on the current connection (DESIGN §9.21).
// UI thread.
type usageState struct {
	conn    *connection // whose serve the entries came from
	entries map[usageKey]proto.AgentUsage
	version uint64   // counts the changes of entries
	busy    bool     // a usage.read in flight
	again   bool     // a turn ended during it: read once more after it
	sent    []string // the records the last read gave
	off     bool     // this serve does not know usage.read
	poll    func()   // cancels the next poll
	soon    func()   // cancels the read after a turn
	on      bool     // the setting, as last applied
	shown   usageShown
}

// usageShown is what view.Model.Usage was last worked out of.
type usageShown struct {
	on      bool
	version uint64
	focus   usageKey
}

// usageReady reads the usage as c's serve becomes ready, a serve started
// again too. Another connection starts afresh. UI thread.
func (a *App) usageReady(c *connection) {
	if a.usage.conn != c {
		a.usageStop()
		a.usage = usageState{conn: c, on: a.usage.on}
		a.m.Usage = nil
	}
	a.usage.off = false
	a.readUsage()
}

// usageSoon reads the usage a little after a turn ended, in any session.
// UI thread.
func (a *App) usageSoon() {
	if !a.m.Settings.StatusUsage || a.usage.soon != nil {
		return
	}
	a.usage.soon = a.after(usageAfterTurn, func() {
		a.usage.soon = nil
		if a.usage.busy {
			a.usage.again = true
			return
		}
		a.readUsage()
	})
}

// usageNewRecords reads the usage again at once when there are records the
// last read did not give: sessions.list answers after the serve is ready,
// and a server where no Codex runs in the sessions has only its records.
// UI thread.
func (a *App) usageNewRecords() {
	if !a.m.Settings.StatusUsage || a.usage.conn != a.current || a.usage.off {
		return
	}
	sent := a.usage.sent
	if !slices.ContainsFunc(a.usageRecords(), func(r string) bool { return !slices.Contains(sent, r) }) {
		return
	}
	if a.usage.busy {
		a.usage.again = true
		return
	}
	a.readUsage()
}

// usageStop cancels the reads to come. UI thread.
func (a *App) usageStop() {
	for _, cancel := range []*func(){&a.usage.poll, &a.usage.soon} {
		if *cancel != nil {
			(*cancel)()
			*cancel = nil
		}
	}
}

// readUsage asks the current connection's serve for the usage (protocol
// §6.19), giving it the Codex records it knows, and reads again in a
// minute. One read at a time. UI thread.
func (a *App) readUsage() {
	c := a.current
	if !a.m.Settings.StatusUsage || c == nil || c != a.usage.conn || !a.live(c) || c.serveClient() == nil || a.usage.busy || a.usage.off {
		return
	}
	if a.usage.poll != nil {
		a.usage.poll()
		a.usage.poll = nil
	}
	serve := c.serveClient()
	p := proto.UsageReadParams{Records: a.usageRecords()}
	a.usage.busy, a.usage.again, a.usage.sent = true, false, p.Records
	a.worker(func() {
		ctx, cancel := context.WithTimeout(c.ctx, usageTimeout)
		defer cancel()
		list, err := serve.UsageRead(ctx, p)
		if err != nil {
			a.logf("usage.read failed (%s)", codeReason(err))
		}
		a.o.Platform.Post(func() {
			if a.usage.conn != c {
				return
			}
			a.usage.busy = false
			if !a.live(c) {
				return
			}
			// A helper of another build: nothing to read from it.
			if e, ok := proto.AsError(err); ok && (e.Code == proto.CodeMethodNotFound || e.Code == proto.CodeUnsupported) {
				a.usage.off = true
				return
			}
			if err == nil {
				a.mergeUsage(list)
			}
			if !a.m.Settings.StatusUsage {
				return
			}
			if a.usage.again {
				a.readUsage()
				return
			}
			a.usage.poll = a.after(usagePoll, func() {
				a.usage.poll = nil
				a.readUsage()
			})
		})
	})
}

// usageRecords are the records to read the usage of, of the agents that
// keep it there (proto.AgentSpec.UsageRecords): those the sessions' hooks
// told of, then the newest conversation of each configuration directory
// sessions.list found, for a server where none runs yet or one runs outside
// the sessions (ADR-0043). UI thread.
func (a *App) usageRecords() []string {
	var records []string
	add := func(kind, r string) {
		spec, ok := proto.LookupAgent(kind)
		if ok && spec.UsageRecords && len(records) < proto.MaxUsageRecords && proto.ValidUsagePath(r) && spec.TranscriptRoot(r) != "" && !slices.Contains(records, r) {
			records = append(records, r)
		}
	}
	for _, name := range slices.Sorted(maps.Keys(a.statuses)) {
		st := a.statuses[name]
		add(st.kind, st.chatRecord)
	}
	// sessions.list gives each directory's newest first.
	roots := map[usageKey]bool{}
	for _, s := range a.history {
		spec, _ := proto.LookupAgent(s.Agent)
		k := usageKey{s.Agent, spec.TranscriptRoot(s.TranscriptPath)}
		if k.home != "" && !roots[k] {
			roots[k] = true
			add(s.Agent, s.TranscriptPath)
		}
	}
	return records
}

// mergeUsage keeps what a read gave, each account's newest. UI thread.
func (a *App) mergeUsage(list []proto.AgentUsage) {
	if a.usage.entries == nil {
		a.usage.entries = map[usageKey]proto.AgentUsage{}
	}
	changed := false
	for _, u := range list {
		k := usageKey{u.Agent, u.Home}
		old, ok := a.usage.entries[k]
		if ok && usageAt(old).After(usageAt(u)) || ok && reflect.DeepEqual(old, u) {
			continue
		}
		a.usage.entries[k] = u
		changed = true
	}
	if changed {
		a.usage.version++
		a.syncUsage()
	}
}

// usageFocus is the account of the agent in the session shown, as its hook
// told the record. UI thread.
func (a *App) usageFocus() usageKey {
	st, ok := a.statuses[a.m.Shown]
	if !ok || st.chatRecord == "" {
		return usageKey{}
	}
	spec, ok := proto.LookupAgent(st.kind)
	if !ok {
		return usageKey{}
	}
	return usageKey{st.kind, spec.TranscriptRoot(st.chatRecord)}
}

// syncUsage applies the setting and shows the usage in the status bar as
// the entries or the session shown change: after every frame, cheap while
// nothing does. UI thread.
func (a *App) syncUsage() {
	on := a.m.Settings.StatusUsage
	if on != a.usage.on {
		a.usage.on = on
		if on {
			a.readUsage()
		} else {
			a.usageStop()
		}
	}
	key := usageShown{on: on, version: a.usage.version, focus: a.usageFocus()}
	if key == a.usage.shown {
		return
	}
	a.usage.shown = key
	var shown []view.AgentUsage
	if on {
		shown = usageView(a.usage.entries, key.focus, a.serverHome)
	}
	if !reflect.DeepEqual(shown, a.m.Usage) {
		a.m.Usage = shown
		a.o.Platform.Post(func() {})
	}
}

// usageView is what the status bar shows of the entries (DESIGN §9.21):
// for each agent with any, the account of the session shown if it is that
// agent's, or else the one heard of last; its folder only where the agent
// has more than one.
func usageView(entries map[usageKey]proto.AgentUsage, focus usageKey, home string) []view.AgentUsage {
	var shown []view.AgentUsage
	for _, kind := range proto.UsageAgents {
		var pick *proto.AgentUsage
		accounts := 0
		for _, k := range slices.SortedFunc(maps.Keys(entries), func(a, b usageKey) int { return cmp.Compare(a.home, b.home) }) {
			if k.agent != kind {
				continue
			}
			u := entries[k]
			accounts++
			if pick == nil || usageAt(u).After(usageAt(*pick)) {
				pick = &u
			}
		}
		if u, ok := entries[focus]; ok && focus.agent == kind {
			pick = &u
		}
		if pick == nil {
			continue
		}
		v := view.AgentUsage{Agent: kind, At: usageAt(*pick)}
		if accounts > 1 {
			v.Home = homePath(home, pick.Home)
		}
		for _, l := range pick.Limits {
			resets, _ := time.Parse(time.RFC3339, l.ResetsAt)
			v.Limits = append(v.Limits, view.UsageLimit{Window: time.Duration(l.Window) * time.Minute, Used: l.Used, ResetsAt: resets})
		}
		shown = append(shown, v)
	}
	return shown
}

func usageAt(u proto.AgentUsage) time.Time {
	at, _ := time.Parse(time.RFC3339, u.At)
	return at
}
