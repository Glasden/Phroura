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
	// usageProbeAgain is how old an agent's answer must be before the usage
	// page opening asks it again (ADR-0096): each ask runs its command on
	// the server.
	usageProbeAgain   = 5 * time.Minute
	usageProbeTimeout = 45 * time.Second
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
	wanted  bool     // reads wanted, as last applied: the setting on or the page open
	page    bool     // the usage page open, as last applied
	// probes are the asks of the agents that tell their usage only when
	// asked (ADR-0096), by kind.
	probes map[string]*usageProbe
	shown  usageShown
}

// usageProbe is asking an agent for its usage on this connection.
type usageProbe struct {
	busy   bool
	at     time.Time         // when the last ask ended
	usage  *proto.AgentUsage // what it told last
	reason string            // why the last ask told none
}

// usageShown is what view.Model.Usage and UsagePage were last worked out of.
type usageShown struct {
	on, page, live bool
	version        uint64
	focus          usageKey
}

// usageReady reads the usage as c's serve becomes ready, a serve started
// again too. Another connection starts afresh. UI thread.
func (a *App) usageReady(c *connection) {
	if a.usage.conn != c {
		a.usageStop()
		a.usage = usageState{conn: c, wanted: a.usage.wanted, page: a.usage.page}
		a.m.Usage = nil
	}
	a.usage.off = false
	a.readUsage()
	if a.usage.page {
		a.usageProbeAll(false)
	}
}

// usageWanted says whether to read the usage: for the status bar while it
// shows any (ADR-0114), for the usage page while it shows (ADR-0096). UI
// thread.
func (a *App) usageWanted() bool {
	return a.m.Settings.UsageOn() || a.usagePageShown() || a.spendPageShown()
}

// usagePageShown says the usage page is on the screen: open, and this App
// the current server's. UI thread.
func (a *App) usagePageShown() bool {
	return a.m.UsagePageOpen() && (a.o.Current == nil || a.o.Current())
}

// usageSoon reads the usage a little after a turn ended, in any session.
// UI thread.
func (a *App) usageSoon() {
	if !a.usageWanted() || a.usage.soon != nil {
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
	if !a.usageWanted() || a.usage.conn != a.current || a.usage.off {
		return
	}
	sent := a.usage.sent
	if !slices.ContainsFunc(a.usageRecords(), func(r string) bool { return !slices.Contains(sent, r) }) {
		return
	}
	a.usageReadAgain()
}

// usageReadAgain reads the usage now, or once the read under way is in.
// UI thread.
func (a *App) usageReadAgain() {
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
	if !a.usageWanted() || c == nil || c != a.usage.conn || !a.live(c) || c.serveClient() == nil || a.usage.busy || a.usage.off {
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
			if !a.usageWanted() {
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

// mergeUsage keeps what a read gave, each account's newest. What an agent
// keeps in its records is merged by window instead: each read had only the
// records it was given, a session's record may be gone from the next, and
// the newest record need not hold the most used (ADR-0095). UI thread.
func (a *App) mergeUsage(list []proto.AgentUsage) {
	if a.usage.entries == nil {
		a.usage.entries = map[usageKey]proto.AgentUsage{}
	}
	changed := false
	for _, u := range list {
		k := usageKey{u.Agent, u.Home}
		old, ok := a.usage.entries[k]
		if spec, _ := proto.LookupAgent(u.Agent); ok && spec.UsageRecords {
			u = proto.MergeRecordUsage(old, u)
		} else if ok && usageAt(old).After(usageAt(u)) {
			continue
		}
		if ok && reflect.DeepEqual(old, u) {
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

// syncUsage applies the setting and the usage page opening, and shows the
// usage in the status bar and on the page as the entries, the asks or the
// session shown change: after every frame, cheap while nothing does. UI
// thread.
func (a *App) syncUsage() {
	on, page := a.m.Settings.UsageOn(), a.usagePageShown()
	// The analytics page takes its This cycle from the accounts' windows.
	if wanted := on || page || a.spendPageShown(); wanted != a.usage.wanted {
		a.usage.wanted = wanted
		if wanted {
			a.readUsage()
		} else {
			a.usageStop()
		}
	}
	if page && !a.usage.page {
		a.usage.page = true
		a.usageProbeAll(false)
	}
	a.usage.page = page
	live := a.current != nil && a.current == a.usage.conn && a.live(a.current)
	key := usageShown{on: on, page: page, live: live, version: a.usage.version, focus: a.usageFocus()}
	if key == a.usage.shown {
		return
	}
	a.usage.shown = key
	// The usage page's status bar section draws the status bar's too, the
	// choice empty as well (ADR-0114).
	var shown []view.AgentUsage
	if on || page {
		shown = usageView(a.usage.entries, key.focus, a.serverHome)
	}
	var sections view.UsagePage
	if page {
		sections = usagePage(a.usage.entries, a.usage.probes, a.serverHome, live)
	}
	if !reflect.DeepEqual(shown, a.m.Usage) || !reflect.DeepEqual(sections, a.m.UsagePage) {
		a.m.Usage, a.m.UsagePage = shown, sections
		a.o.Platform.Post(func() {})
	}
}

// usageProbeAll asks each agent that tells its usage only when asked, as
// the usage page opens: again only once its last answer is old, unless
// force (DoUsageProbe). UI thread.
func (a *App) usageProbeAll(force bool) {
	for _, kind := range proto.UsageProbeAgents {
		a.probeUsage(kind, force)
	}
}

// probeUsage asks kind's own command on the current connection's server
// for its account's usage (protocol §6.33, ADR-0096); one ask at a time,
// and not again within usageProbeAgain unless force. UI thread.
func (a *App) probeUsage(kind string, force bool) {
	c := a.current
	if spec, ok := proto.LookupAgent(kind); !ok || !spec.UsageProbe || c == nil || c != a.usage.conn || !a.live(c) || c.serveClient() == nil {
		return
	}
	if a.usage.probes == nil {
		a.usage.probes = map[string]*usageProbe{}
	}
	p := a.usage.probes[kind]
	if p == nil {
		p = &usageProbe{}
		a.usage.probes[kind] = p
	}
	if p.busy || !force && !p.at.IsZero() && time.Since(p.at) < usageProbeAgain {
		return
	}
	p.busy = true
	a.usage.version++
	serve := c.serveClient()
	a.worker(func() {
		ctx, cancel := context.WithTimeout(c.ctx, usageProbeTimeout)
		defer cancel()
		r, err := serve.UsageProbe(ctx, kind)
		if err != nil {
			a.logf("usage.probe failed (%s)", codeReason(err))
		}
		a.o.Platform.Post(func() {
			if a.usage.conn != c || a.usage.probes[kind] != p {
				return
			}
			p.busy = false
			a.usage.version++
			if a.current != c {
				// Its connection went while it was asked: it tells nothing of
				// the server shown now.
				a.syncUsage()
				return
			}
			p.at = time.Now()
			switch {
			case err != nil:
				p.reason = proto.UsageProbeFailed
			case r.Usage != nil:
				p.usage, p.reason = r.Usage, ""
			default:
				p.reason = r.Reason
			}
			a.syncUsage()
			if err == nil && r.Usage != nil {
				// The serve kept it for usage.read as well, the status bar's
				// (§6.33, ADR-0114).
				a.usageReadAgain()
			}
		})
	})
}

// usageView is what the status bar shows of the entries (DESIGN §9.21):
// for each agent with any, the account of the session shown if it is that
// agent's, or else the one heard of last; its folder only where the agent
// has more than one. Configuration directories found to be one account
// (sameUsageAccount) are one, their numbers the newest heard, merged by
// window where they come from records (ADR-0095).
func usageView(entries map[usageKey]proto.AgentUsage, focus usageKey, home string) []view.AgentUsage {
	var shown []view.AgentUsage
	for _, kind := range proto.UsageAgents {
		spec, _ := proto.LookupAgent(kind)
		accounts := usageAccounts(entries, kind)
		if len(accounts) == 0 {
			continue
		}
		focused := func(g []proto.AgentUsage) bool {
			return focus.agent == kind && slices.ContainsFunc(g, func(u proto.AgentUsage) bool { return u.Home == focus.home })
		}
		pick := slices.IndexFunc(accounts, focused)
		if pick < 0 {
			pick = 0
			for i, g := range accounts {
				if usageAt(usageNewest(g)).After(usageAt(usageNewest(accounts[pick]))) {
					pick = i
				}
			}
		}
		group := accounts[pick]
		named := usageNewest(group).Home
		if focused(group) {
			named = focus.home
		}
		v := usageEntryView(usageAccount(spec, group), home)
		if len(accounts) > 1 {
			v.Home = homePath(home, named)
		}
		shown = append(shown, v)
	}
	return shown
}

// usageAccounts are kind's entries, the configuration directories found one
// account together (sameUsageAccount), by their first directory.
func usageAccounts(entries map[usageKey]proto.AgentUsage, kind string) [][]proto.AgentUsage {
	var accounts [][]proto.AgentUsage
	for _, k := range slices.SortedFunc(maps.Keys(entries), func(a, b usageKey) int { return cmp.Compare(a.home, b.home) }) {
		if k.agent != kind {
			continue
		}
		u := entries[k]
		// One found the same account as two (each by a window of its own)
		// makes them one.
		group := []proto.AgentUsage{u}
		var rest [][]proto.AgentUsage
		for _, g := range accounts {
			if slices.ContainsFunc(g, func(o proto.AgentUsage) bool { return sameUsageAccount(o, u) }) {
				group = append(g, group...)
			} else {
				rest = append(rest, g)
			}
		}
		accounts = append(rest, group)
	}
	for _, g := range accounts {
		slices.SortFunc(g, func(a, b proto.AgentUsage) int { return cmp.Compare(a.Home, b.Home) })
	}
	slices.SortFunc(accounts, func(a, b []proto.AgentUsage) int { return cmp.Compare(a[0].Home, b[0].Home) })
	return accounts
}

// usageAccount is an account's numbers out of its directories' (ADR-0095):
// the newest heard, merged by window where they come from records.
func usageAccount(spec proto.AgentSpec, group []proto.AgentUsage) proto.AgentUsage {
	u := usageNewest(group)
	if spec.UsageRecords {
		for _, o := range group {
			u = proto.MergeRecordUsage(u, o)
		}
	}
	return u
}

// usageEntryView is an entry as the view shows it, with no folder.
func usageEntryView(u proto.AgentUsage, home string) view.AgentUsage {
	v := view.AgentUsage{Agent: u.Agent, At: usageAt(u), Limits: usageLimitsView(u.Limits), Account: u.Account}
	for _, g := range u.Groups {
		v.Groups = append(v.Groups, view.UsageGroup{Name: g.Name, Limits: usageLimitsView(g.Limits)})
	}
	if c := u.Credits; c != nil {
		v.Credits = &view.UsageCredits{Unlimited: c.Unlimited}
		if c.Balance != nil {
			v.Credits.Balance = *c.Balance
		}
	}
	return v
}

func usageLimitsView(limits []proto.UsageLimit) []view.UsageLimit {
	var shown []view.UsageLimit
	for _, l := range limits {
		resets, _ := time.Parse(time.RFC3339, l.ResetsAt)
		shown = append(shown, view.UsageLimit{Window: time.Duration(l.Window) * time.Minute, Used: l.Used, ResetsAt: resets})
	}
	return shown
}

// usagePage is the usage group's sections (DESIGN §11.7, ADR-0096): for
// each agent with limits to tell, in Agents' order, every account, the
// directories found one account merged as the status bar merges them, with
// all their folders; and how asking those that tell only when asked went.
// live says the connection the asks go to is up.
func usagePage(entries map[usageKey]proto.AgentUsage, probes map[string]*usageProbe, home string, live bool) view.UsagePage {
	var page view.UsagePage
	for _, spec := range proto.Agents {
		if !spec.Usage && !spec.UsageProbe {
			continue
		}
		sec := view.UsageSection{Agent: spec.Kind, Source: view.UsageFromStatusline, Statusline: spec.Usage && spec.UsageProbe}
		switch {
		case spec.UsageProbe:
			sec.Source = view.UsageFromProbe
		case spec.UsageRecords:
			sec.Source = view.UsageFromRecords
		}
		var asked *proto.AgentUsage
		if p := probes[spec.Kind]; spec.UsageProbe && p != nil {
			sec.Asking, sec.Reason, asked = p.busy, p.reason, p.usage
		}
		if asked != nil {
			v := usageEntryView(*asked, home)
			v.Homes = []string{homePath(home, asked.Home)}
			sec.Accounts = append(sec.Accounts, v)
		}
		if spec.UsageProbe && !live && !sec.Asking {
			// What it told stays, as of when; it cannot be asked again.
			sec.Reason = view.UsageOffline
		}
		for _, group := range usageAccounts(entries, spec.Kind) {
			// What the agent told when asked is the newer of the two.
			if asked != nil && slices.ContainsFunc(group, func(u proto.AgentUsage) bool { return u.Home == asked.Home }) {
				continue
			}
			v := usageEntryView(usageAccount(spec, group), home)
			for _, u := range group {
				v.Homes = append(v.Homes, homePath(home, u.Home))
			}
			sec.Accounts = append(sec.Accounts, v)
		}
		page.Sections = append(page.Sections, sec)
	}
	return page
}

// usageNewest is the entry of group heard of last.
func usageNewest(group []proto.AgentUsage) proto.AgentUsage {
	newest := group[0]
	for _, u := range group[1:] {
		if usageAt(u).After(usageAt(newest)) {
			newest = u
		}
	}
	return newest
}

// sameUsageAccount reports two configuration directories' usage one
// account's: by the digests of their accounts where both tell one
// (ADR-0099), else by a window of the same length resetting at the same
// second, not on a whole minute (ADR-0095). A window starts with an
// account's first use after its last reset, which two accounts do not
// share to the second; Claude rounds its resets, and rounded ones can meet
// by chance. Once a window has reset and one directory been used again,
// the two share no window until the other is used too: the digest still
// tells.
func sameUsageAccount(a, b proto.AgentUsage) bool {
	if a.Account != "" && b.Account != "" {
		return a.Account == b.Account
	}
	for _, l := range a.Limits {
		reset, err := time.Parse(time.RFC3339, l.ResetsAt)
		if err != nil || reset.Second() == 0 {
			continue
		}
		if slices.ContainsFunc(b.Limits, func(k proto.UsageLimit) bool { return k.Window == l.Window && k.ResetsAt == l.ResetsAt }) {
			return true
		}
	}
	return false
}

func usageAt(u proto.AgentUsage) time.Time {
	at, _ := time.Parse(time.RFC3339, u.At)
	return at
}
