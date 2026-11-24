package app

import (
	"cmp"
	"context"
	"errors"
	"maps"
	"path"
	"slices"
	"strings"
	"time"

	"phroura/internal/proto"
	"phroura/internal/ui/theme"
	"phroura/internal/ui/view"
)

const (
	// spendPoll is how often the analytics page reads again while it shows.
	spendPoll = 5 * time.Minute
	// spendTimeout bounds a read's queries: the first may wait 30 seconds
	// for the scan (protocol §6.37).
	spendTimeout = 90 * time.Second
	// spendMostParts is how many of an open row's parts are named; the rest
	// fold into one.
	spendMostParts = 8
)

// spendState is the analytics page's reads (ADR-0111). UI thread.
type spendState struct {
	conn  *connection
	shown bool // the page showed in the last frame
	busy  bool
	// again asks for another read once this one ends: the choices changed,
	// or a poll or retry came, scan saying whether to scan.
	again, scan bool
	asked       spendQuery // what the page's numbers answer, or the read out asks
	poll        func()
	off         bool // this serve has no stats.summary
	empty       bool // the last read found no ledger
	// slots are the series' colors, by harness and dimension, then by the
	// dimension's value: kept while this App lives (DESIGN §5.6).
	slots map[string]map[string]int
}

// spendQuery is what the page's choices ask stats.summary.
type spendQuery struct {
	agent    string // "" for the default
	from, to time.Time
	monthly  bool
	account  string
	dim      int
	tokens   bool
	focusing bool
	focus    string
	pages    int
	open     string
}

// spendDims are the dimensions' groupings, by view.SpendBy*.
var spendDims = [...]string{view.SpendByModel: proto.StatsByModel, view.SpendByOrigin: proto.StatsByOrigin, view.SpendByProject: proto.StatsByProject}

// spendPageShown says the analytics page is on the screen: open, and this
// App the current server's. UI thread.
func (a *App) spendPageShown() bool {
	return a.m.SpendPageOpen() && (a.o.Current == nil || a.o.Current())
}

// syncSpend reads the analytics as its page opens and as its choices
// change, and says what the page can show. UI thread, every frame.
func (a *App) syncSpend() {
	p := &a.m.SpendPage
	if !a.spendPageShown() {
		if a.spend.shown {
			a.spend.shown = false
			if a.spend.poll != nil {
				a.spend.poll()
				a.spend.poll = nil
			}
		}
		return
	}
	c := a.current
	if c != a.spend.conn {
		a.spend.conn, a.spend.off, a.spend.empty, a.spend.busy, a.spend.again = c, false, false, false, false
		a.spend.asked = spendQuery{}
		p.Busy = false
		if a.spend.poll != nil {
			a.spend.poll()
			a.spend.poll = nil
		}
	}
	now := a.now()
	p.Cycles = spendCycles(a.usage.entries, p.Agent, a.serverHome, now)
	state := view.SpendReady
	switch {
	case c == nil || !a.live(c) || c.chatQueue == nil:
		state = view.SpendOffline
	case a.spend.off:
		state = view.SpendTooOld
	case a.spend.empty:
		state = view.SpendEmpty
	}
	p.State = state
	if state == view.SpendOffline || state == view.SpendTooOld {
		a.spend.shown = false
		return
	}
	first := !a.spend.shown
	a.spend.shown = true
	if p.Range.Kind == view.SpendThisCycle && !slices.ContainsFunc(p.Cycles, func(cy view.SpendCycle) bool { return len(cy.Homes) > 0 && cy.Homes[0] == p.Range.Home }) && a.usage.version > 0 {
		// The account's window is gone, or it is another harness's.
		p.Range = view.SpendRange{}
	}
	q := spendQueryOf(p, now)
	if first || q != a.spend.asked {
		a.readSpend(q, first)
	}
}

// spendRetry reads again after a failure (DoSpendRetry). UI thread.
func (a *App) spendRetry() {
	if a.spendPageShown() {
		a.readSpend(spendQueryOf(&a.m.SpendPage, a.now()), true)
	}
}

// spendQueryOf is what the page's choices ask.
func spendQueryOf(p *view.SpendPage, now time.Time) spendQuery {
	q := spendQuery{agent: p.Agent, dim: p.Dim, tokens: p.Tokens, focusing: p.Focusing, pages: max(p.Pages, 1), open: p.Open}
	if q.dim < 0 || q.dim >= len(spendDims) {
		q.dim = view.SpendByModel
	}
	if q.focusing {
		q.focus = p.Focus
	}
	q.from, q.to, q.account = spendRangeOf(p.Range, p.Cycles, now)
	q.monthly = q.to.Sub(q.from) > view.SpendMonthly
	return q
}

// spendRangeOf is the time a range covers, and the account it is of.
func spendRangeOf(r view.SpendRange, cycles []view.SpendCycle, now time.Time) (from, to time.Time, account string) {
	y, m, d := now.Local().Date()
	end := time.Date(y, m, d+1, 0, 0, 0, 0, time.Local)
	switch r.Kind {
	case view.SpendLast7:
		return end.AddDate(0, 0, -7), end, ""
	case view.SpendThisCycle:
		for _, cy := range cycles {
			if len(cy.Homes) > 0 && cy.Homes[0] == r.Home {
				return cy.From, cy.Reset, cy.Account
			}
		}
	case view.SpendCustom:
		f, err1 := time.ParseInLocation(time.DateOnly, r.From, time.Local)
		t, err2 := time.ParseInLocation(time.DateOnly, r.To, time.Local)
		if err1 == nil && err2 == nil && !t.Before(f) {
			return f, t.AddDate(0, 0, 1), ""
		}
	}
	return end.AddDate(0, 0, -30), end, ""
}

// spendCycles are the agent's accounts with a window of a day or more, by
// the usage the status bar reads (ADR-0111): its longest such window.
func spendCycles(entries map[usageKey]proto.AgentUsage, agent, home string, now time.Time) []view.SpendCycle {
	if agent == "" || len(entries) == 0 {
		return nil
	}
	var cycles []view.SpendCycle
	for _, sec := range usagePage(entries, nil, home, true).Sections {
		if sec.Agent != agent {
			continue
		}
		for _, u := range sec.Accounts {
			var best *view.UsageLimit
			for i, l := range u.Limits {
				if l.Window >= 24*time.Hour && l.ResetsAt.After(now) && (best == nil || l.Window > best.Window) {
					best = &u.Limits[i]
				}
			}
			if best != nil && len(u.Homes) > 0 {
				cycles = append(cycles, view.SpendCycle{Homes: u.Homes, Account: u.Account, From: best.ResetsAt.Add(-best.Window), Reset: best.ResetsAt})
			}
		}
	}
	return cycles
}

// readSpend asks for the page's numbers: one read at a time, the next
// once it ends. UI thread.
func (a *App) readSpend(q spendQuery, scan bool) {
	c := a.current
	if c == nil || c != a.spend.conn || !a.live(c) || c.chatQueue == nil || a.spend.off {
		return
	}
	if a.spend.busy {
		a.spend.again, a.spend.scan = true, a.spend.scan || scan
		return
	}
	if a.spend.poll != nil {
		a.spend.poll()
		a.spend.poll = nil
	}
	p := &a.m.SpendPage
	a.spend.busy, a.spend.asked = true, q
	p.Busy = true
	_, offset := a.now().Zone()
	in := spendInput{q: q, scan: scan, offset: offset / 60, projects: a.spendProjects(), last: p.Agent}
	serve := c.chatQueue.serve
	a.worker(func() {
		ctx, cancel := context.WithTimeout(c.ctx, spendTimeout)
		defer cancel()
		res, err := spendFetch(ctx, serve, in)
		if err != nil {
			a.logf("stats.summary failed (%s)", codeReason(err))
		}
		a.o.Platform.Post(func() { a.spendRead(c, q, res, err) })
	})
}

// spendRead takes a read's answers to the page. UI thread.
func (a *App) spendRead(c *connection, q spendQuery, res spendResult, err error) {
	if a.spend.conn != c {
		return
	}
	a.spend.busy = false
	p := &a.m.SpendPage
	p.Busy = false
	defer a.o.Platform.Post(func() {})
	if e, ok := proto.AsError(err); ok && (e.Code == proto.CodeMethodNotFound || e.Code == proto.CodeUnsupported) {
		a.spend.off = true
		return
	}
	if err == nil {
		a.spend.empty = len(res.agents) == 0
		if p.Agent != res.agent && res.agent != "" {
			p.Agent = res.agent
		}
		q.agent = res.agent
		a.spend.asked = q
	}
	if again := a.spend.again; again || q != spendQueryOf(p, a.now()) {
		a.spend.again = false
		scan := a.spend.scan
		a.spend.scan = false
		a.readSpend(spendQueryOf(p, a.now()), scan)
		return
	}
	if err != nil {
		p.Err = spendReason(err)
	} else {
		p.Err = ""
		a.applySpend(q, res)
	}
	if a.spendPageShown() {
		a.spend.poll = a.after(spendPoll, func() {
			a.spend.poll = nil
			if a.spendPageShown() {
				a.readSpend(spendQueryOf(&a.m.SpendPage, a.now()), true)
			}
		})
	}
}

// spendReason is why a read failed, as the page says it.
func spendReason(err error) string {
	var pe *proto.Error
	if errors.As(err, &pe) && pe.Message != "" {
		return pe.Message
	}
	return codeReason(err)
}

// spendProjects are the projects' directories, as stats.summary takes them.
// UI thread.
func (a *App) spendProjects() []string {
	dirs := []string{}
	for _, pr := range a.projects.List {
		d := path.Clean(pr.Dir)
		if path.IsAbs(d) && !slices.Contains(dirs, d) && len(dirs) < proto.MaxStatsSummaryProjects {
			dirs = append(dirs, d)
		}
	}
	return dirs
}

// spendProjectName is what the sidebar calls the project dir is in, "" for
// none. UI thread.
func (a *App) spendProjectName(dir string) string {
	i := projectIndex(a.projects.List, dir)
	if i < 0 {
		return ""
	}
	pr := a.projects.List[i]
	return cmp.Or(pr.Label, proto.SessionFolder(pr.Dir, a.serverHome))
}

// spendCaller is the call the reads make, a fake in tests.
type spendCaller interface {
	StatsSummary(ctx context.Context, p proto.StatsSummaryParams) (proto.StatsSummaryResult, error)
}

// spendInput is what a read asks with.
type spendInput struct {
	q        spendQuery
	scan     bool
	offset   int // minutes east of UTC
	projects []string
	last     string // the harness shown before
}

// spendResult is a read's answers.
type spendResult struct {
	agent    string
	agents   []string
	overview proto.StatsSummaryResult // by harness
	chart    []proto.StatsSummaryRow  // by day or month and the dimension
	origins  []proto.StatsSummaryRow  // by origin
	ranking  proto.StatsSummaryResult // a page of sessions
	parts    []proto.StatsSummaryRow  // the open row's, by the dimension
}

// spendFetch runs a read's queries (protocol §6.37): the harnesses first,
// scanning when asked, then the chosen one's chart, origins, ranking and
// open row, on the ledger the first one read.
func spendFetch(ctx context.Context, call spendCaller, in spendInput) (spendResult, error) {
	q := in.q
	no := false
	ask := func(filter map[string]string, by ...string) proto.StatsSummaryParams {
		p := proto.StatsSummaryParams{From: q.from.UTC().Format(time.RFC3339), To: q.to.UTC().Format(time.RFC3339), By: by, UTCOffset: in.offset, Scan: &no, Filter: filter}
		// The folders in no project are an empty value, so a filter uses
		// project when it has the key.
		if _, scoped := filter[proto.StatsByProject]; scoped || slices.Contains(by, proto.StatsByProject) {
			p.Projects = in.projects
		}
		return p
	}
	var res spendResult
	first := ask(nil, proto.StatsByAgent)
	if q.account != "" {
		first.Filter = map[string]string{proto.StatsByAccount: q.account}
	}
	if in.scan {
		first.Scan = nil
	}
	var err error
	if res.overview, err = call.StatsSummary(ctx, first); err != nil {
		return res, err
	}
	res.agents = spendAgents(res.overview)
	if len(res.agents) == 0 {
		return res, nil
	}
	res.agent = spendDefault(res.overview, res.agents, q.agent, in.last)
	filter := map[string]string{proto.StatsByAgent: res.agent}
	if q.account != "" {
		filter[proto.StatsByAccount] = q.account
	}
	dim := spendDims[q.dim]
	bucket := proto.StatsByDay
	if q.monthly {
		bucket = proto.StatsByMonth
	}
	chart, err := call.StatsSummary(ctx, ask(filter, bucket, dim))
	if err != nil {
		return res, err
	}
	res.chart = chart.Rows
	origins, err := call.StatsSummary(ctx, ask(filter, proto.StatsByOrigin))
	if err != nil {
		return res, err
	}
	res.origins = origins.Rows
	order := proto.StatsOrderCost
	if row, ok := spendRow(res.overview.Rows, proto.StatsByAgent, res.agent); q.tokens || !ok || row.Cost == nil {
		order = proto.StatsOrderTokens
	}
	ranked := maps.Clone(filter)
	if q.focusing {
		ranked[dim] = q.focus
	}
	page := ask(ranked, proto.StatsBySession)
	limit, offset := min(q.pages*view.SpendPageSize, view.SpendMostRows), 0
	page.Order, page.Limit, page.Offset = order, &limit, &offset
	if res.ranking, err = call.StatsSummary(ctx, page); err != nil {
		return res, err
	}
	if q.open != "" {
		of := maps.Clone(filter)
		of[proto.StatsBySession] = q.open
		parts, err := call.StatsSummary(ctx, ask(of, dim))
		if err != nil {
			return res, err
		}
		res.parts = parts.Rows
	}
	return res, nil
}

// spendAgents are the harnesses the ledger has: those with record folders
// and those with rows, in proto.Agents' order.
func spendAgents(r proto.StatsSummaryResult) []string {
	var agents []string
	for _, spec := range proto.Agents {
		_, rooted := r.Roots[spec.Kind]
		if rooted || slices.ContainsFunc(r.Rows, func(row proto.StatsSummaryRow) bool { return row.Key[proto.StatsByAgent] == spec.Kind }) {
			agents = append(agents, spec.Kind)
		}
	}
	return agents
}

// spendDefault is the harness to show: the one asked for or shown before
// where the ledger has it, else the one that spent the most, by cost then
// tokens.
func spendDefault(r proto.StatsSummaryResult, agents []string, asked, last string) string {
	for _, want := range []string{asked, last} {
		if want != "" && slices.Contains(agents, want) {
			return want
		}
	}
	best, bestCost, bestTokens := agents[0], int64(-1), int64(-1)
	for _, row := range r.Rows {
		kind := row.Key[proto.StatsByAgent]
		if !slices.Contains(agents, kind) {
			continue
		}
		cost, tokens := int64(0), spendTokens(row.StatsTokenCounts)
		if row.Cost != nil {
			cost = *row.Cost
		}
		if cost > bestCost || cost == bestCost && tokens > bestTokens {
			best, bestCost, bestTokens = kind, cost, tokens
		}
	}
	return best
}

func spendTokens(n proto.StatsTokenCounts) int64 {
	return n.Input + n.CacheRead + n.CacheWrite5m + n.CacheWrite1h + n.CacheWrite + n.Output
}

// spendRow is the row whose key's dim is value.
func spendRow(rows []proto.StatsSummaryRow, dim, value string) (proto.StatsSummaryRow, bool) {
	for _, row := range rows {
		if v, ok := row.Key[dim]; ok && v == value {
			return row, true
		}
	}
	return proto.StatsSummaryRow{}, false
}

// applySpend puts a read's answers on the page. UI thread.
func (a *App) applySpend(q spendQuery, res spendResult) {
	p := &a.m.SpendPage
	if a.spend.slots == nil {
		a.spend.slots = make(map[string]map[string]int)
	}
	slotKey := res.agent + "\x00" + spendDims[q.dim]
	if a.spend.slots[slotKey] == nil {
		a.spend.slots[slotKey] = make(map[string]int)
	}
	fillSpend(p, q, res, a.spend.slots[slotKey], a.spendProjectName, func(dir string) string { return homePath(a.serverHome, dir) })
}

// fillSpend fills the page's numbers from a read: slots are the dimension's
// colors, kept across reads; projectName names a directory's project, home
// writes a folder with "~".
func fillSpend(p *view.SpendPage, q spendQuery, res spendResult, slots map[string]int, projectName, home func(string) string) {
	p.Agents, p.Loaded = res.agents, true
	p.From, p.To, p.Monthly = q.from, q.to, q.monthly
	row, _ := spendRow(res.overview.Rows, proto.StatsByAgent, res.agent)
	p.Totals, p.Sessions = row.StatsTotals, row.Sessions
	p.Delegated = 0
	if d, ok := spendRow(res.origins, proto.StatsByOrigin, proto.StatsOriginDelegated); ok {
		p.Delegated = d.Sessions
	}
	p.Roots = nil
	for _, r := range res.overview.Roots[res.agent] {
		p.Roots = append(p.Roots, home(r))
	}
	p.ScannedAt, _ = time.Parse(time.RFC3339Nano, res.overview.ScannedAt)
	p.PriceFileError = res.overview.PriceFileError
	p.NoOTel, p.GapEnd = false, time.Time{}
	if spec, ok := proto.LookupAgent(res.agent); ok && spec.StatsOTel {
		for _, g := range res.overview.Gaps {
			from, _ := time.Parse(time.RFC3339Nano, g.From)
			to, _ := time.Parse(time.RFC3339Nano, g.To)
			if !from.After(q.from) && !to.Before(q.to) {
				p.NoOTel = true
			}
			if to.After(p.GapEnd) {
				p.GapEnd = to
			}
		}
	}
	tokens := q.tokens || row.Cost == nil
	dim := spendDims[q.dim]
	p.Series = spendSeriesOf(res.chart, dim, tokens, theme.SeriesCount, slots, projectName, true)
	index := make(map[string]int, len(p.Series))
	other := -1
	for i, s := range p.Series {
		if s.Other {
			other = i
		} else {
			index[s.Key] = i
		}
	}
	p.Buckets = spendBuckets(q.from, q.to, q.monthly)
	bucketOf := make(map[string]int, len(p.Buckets))
	for i, b := range p.Buckets {
		bucketOf[spendBucketKey(b.Start, q.monthly)] = i
		p.Buckets[i].Cost, p.Buckets[i].Tokens = make([]int64, len(p.Series)), make([]int64, len(p.Series))
	}
	bucketDim := proto.StatsByDay
	if q.monthly {
		bucketDim = proto.StatsByMonth
	}
	for _, r := range res.chart {
		b, ok := bucketOf[r.Key[bucketDim]]
		if !ok {
			continue
		}
		s, ok := index[r.Key[dim]]
		if !ok {
			if s = other; s < 0 {
				continue
			}
		}
		p.Buckets[b].Cost[s] += spendCost(r.StatsTotals)
		p.Buckets[b].Tokens[s] += spendTokens(r.StatsTokenCounts)
	}
	p.Ranking = p.Ranking[:0]
	for _, r := range res.ranking.Rows {
		s := view.SpendSession{Key: r.Key[proto.StatsBySession], Totals: r.StatsTotals}
		s.First, _ = time.Parse(time.RFC3339Nano, r.First)
		s.Last, _ = time.Parse(time.RFC3339Nano, r.Last)
		if r.Session != nil {
			s.Title, s.DelegatedBy = r.Session.Title, r.Session.DelegatedBy
			if r.Session.CWD != "" {
				s.Project = projectName(r.Session.CWD)
			}
		}
		p.Ranking = append(p.Ranking, s)
	}
	p.RankTotal = len(p.Ranking)
	if res.ranking.Total != nil {
		p.RankTotal = *res.ranking.Total
	}
	p.Parts, p.PartsOf = nil, ""
	if q.open != "" {
		p.Parts, p.PartsOf = spendSeriesOf(res.parts, dim, tokens, spendMostParts, slots, projectName, false), q.open
	}
	if p.Focusing && !slices.ContainsFunc(p.Series, func(s view.SpendSeries) bool { return !s.Other && s.Key == p.Focus }) {
		p.Focusing = false
	}
}

func spendCost(t proto.StatsTotals) int64 {
	if t.Cost == nil {
		return 0
	}
	return *t.Cost
}

// spendSeriesOf sums rows by the dimension, the biggest first, at most most
// of them named and the rest folded into one. assign gives the named their
// colors, taking slots for new ones; else only those with slots have them.
func spendSeriesOf(rows []proto.StatsSummaryRow, dim string, tokens bool, most int, slots map[string]int, projectName func(string) string, assign bool) []view.SpendSeries {
	sums := make(map[string]*view.SpendSeries)
	var keys []string
	for _, r := range rows {
		k := r.Key[dim]
		s := sums[k]
		if s == nil {
			s = &view.SpendSeries{Key: k, Slot: -1}
			sums[k] = s
			keys = append(keys, k)
		}
		s.Cost += spendCost(r.StatsTotals)
		s.Tokens += spendTokens(r.StatsTokenCounts)
	}
	value := func(s *view.SpendSeries) int64 {
		if tokens {
			return s.Tokens
		}
		return s.Cost
	}
	slices.SortFunc(keys, func(a, b string) int {
		return cmp.Or(cmp.Compare(value(sums[b]), value(sums[a])), cmp.Compare(sums[b].Tokens, sums[a].Tokens), strings.Compare(a, b))
	})
	var out []view.SpendSeries
	var rest *view.SpendSeries
	for _, k := range keys {
		s := sums[k]
		if value(s) <= 0 && s.Tokens <= 0 {
			continue
		}
		if len(out) >= most {
			if rest == nil {
				rest = &view.SpendSeries{Other: true, Slot: -1}
			}
			rest.Cost += s.Cost
			rest.Tokens += s.Tokens
			continue
		}
		if dim == proto.StatsByProject && k != "" {
			s.Name = projectName(k)
		}
		out = append(out, *s)
	}
	// The sessions in no project stay grey (§11.9).
	colored := make([]string, 0, len(out))
	for _, s := range out {
		if !(dim == proto.StatsByProject && s.Key == "") {
			colored = append(colored, s.Key)
		}
	}
	if assign {
		spendAssignSlots(slots, colored)
	}
	for i := range out {
		if slot, ok := slots[out[i].Key]; ok && slices.Contains(colored, out[i].Key) {
			out[i].Slot = slot
		}
	}
	if rest != nil {
		out = append(out, *rest)
	}
	return out
}

// spendAssignSlots gives each of keys without a color one (DESIGN §5.6), in
// their order: a slot no one holds, else one held by a value not shown now.
// A value keeps its slot while the page is open.
func spendAssignSlots(slots map[string]int, keys []string) {
	held := make(map[int]string, len(slots))
	for k, s := range slots {
		held[s] = k
	}
	for _, k := range keys {
		if _, ok := slots[k]; ok {
			continue
		}
		slot := -1
		for s := range theme.SeriesCount {
			if _, taken := held[s]; !taken {
				slot = s
				break
			}
		}
		if slot < 0 {
			for s := range theme.SeriesCount {
				if !slices.Contains(keys, held[s]) {
					delete(slots, held[s])
					slot = s
					break
				}
			}
		}
		if slot < 0 {
			continue
		}
		slots[k], held[slot] = slot, k
	}
}

// spendBuckets are the chart's bars from from to to: days, or months.
func spendBuckets(from, to time.Time, monthly bool) []view.SpendBucket {
	from, to = from.Local(), to.Local()
	y, m, d := from.Date()
	start := time.Date(y, m, d, 0, 0, 0, 0, time.Local)
	if monthly {
		start = time.Date(y, m, 1, 0, 0, 0, 0, time.Local)
	}
	var out []view.SpendBucket
	for s := start; s.Before(to) && len(out) < 400; {
		out = append(out, view.SpendBucket{Start: s})
		if monthly {
			s = s.AddDate(0, 1, 0)
		} else {
			s = s.AddDate(0, 0, 1)
		}
	}
	return out
}

// spendBucketKey is a bar's key as stats.summary writes it.
func spendBucketKey(start time.Time, monthly bool) string {
	if monthly {
		return start.Format("2006-01")
	}
	return start.Format(time.DateOnly)
}
