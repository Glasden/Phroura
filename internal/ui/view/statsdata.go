package view

import (
	"cmp"
	"math"
	"slices"
	"time"

	"phroura/internal/proto"
)

// StatsData is what a session's stats subscription told (protocol §6.36), merged
// into one snapshot for its data tab (ADR-0101, DESIGN §9.11.10). The zero value
// is "nothing came yet". All of it is untrusted: texts show as untrusted text.
type StatsData struct {
	// got says that a whole snapshot came: a reset, with its last part. Before
	// then the tab says that it is reading.
	got bool
	// live says that a subscription stands behind it. It is false once that is
	// lost: the snapshot stays as it was last told, and nothing counts the
	// seconds of the request in flight (§9.11.10 "刷新").
	live bool
	// gone says that the server can't read the conversation's record (the
	// subscription failed for good): the tab says that there is no record to
	// read, till the conversation changes.
	gone bool
	// at is when the last event that changed it came.
	at time.Time

	otel           string // proto.StatsOTel*; "" before the first snapshot
	priceFileError bool
	totals         proto.StatsTotals
	prices         map[string]proto.StatsPrice // by model, as the last event that had them told
	window         int                         // Codex's model window; 0 unknown
	dropped        int64                       // requests of the session the snapshot does not hold

	// requests are ordered by End, oldest first (Start, then ID, break ties),
	// one per ID, the latest proto.MaxStatsRequests at most: dropped counts the
	// ones let go to keep to that.
	requests    []proto.StatsRequest
	turns       []proto.StatsTurn       // by N, the latest proto.MaxStatsTurns at most
	compactions []proto.StatsCompaction // by At, the latest proto.MaxStatsCompactions at most
	// current is the request in flight, nil none.
	current *proto.StatsLiveRequest

	// next gathers a reset arriving in parts (more: true) till its last part,
	// which takes the place of the snapshot: nil while none is arriving.
	next *StatsData
}

// Apply merges one stats.changed event (§6.36), as it came: a reset takes the
// place of the whole once its last part came, and the events between resets merge
// into it (requests by ID, turns by N, compactions by At; totals and otel as they
// are; prices, window, priceFileError and live only when the event has them). An
// event before the first reset is dropped. now is when it came. It says that a
// subscription stands behind the snapshot.
func (d *StatsData) Apply(p proto.StatsChangedParams, now time.Time) {
	if p.Reset {
		d.next = &StatsData{dropped: p.Dropped}
	}
	if d.next != nil {
		d.next.merge(p)
		if p.More {
			return
		}
		*d = *d.next
		d.got = true
	} else {
		// A new subscription must start with a reset even if Pause kept a snapshot.
		if !d.live || p.More {
			return
		}
		dropped := d.merge(p)
		d.dropped += min(int64(dropped), math.MaxInt64-d.dropped)
	}
	d.live, d.gone, d.at = true, false, now
}

func (d *StatsData) merge(p proto.StatsChangedParams) (dropped int) {
	d.totals, d.otel = p.Totals, p.OTel
	if p.Prices != nil {
		d.prices = p.Prices
	}
	if p.Window != 0 {
		d.window = p.Window
	}
	if p.PriceFileError != nil {
		d.priceFileError = *p.PriceFileError
	}
	if p.Live.Present {
		d.current = p.Live.Request
	}
	d.requests, dropped = mergeStatsItems(d.requests, p.Requests, proto.MaxStatsRequests,
		func(r proto.StatsRequest) string { return r.ID }, compareStatsRequests)
	d.turns, _ = mergeStatsItems(d.turns, p.Turns, proto.MaxStatsTurns,
		func(t proto.StatsTurn) int64 { return t.N }, func(a, b proto.StatsTurn) int { return cmp.Compare(a.N, b.N) })
	d.compactions, _ = mergeStatsItems(d.compactions, p.Compactions, proto.MaxStatsCompactions,
		func(c proto.StatsCompaction) string { return c.At }, func(a, b proto.StatsCompaction) int {
			if order := compareStatsTime(a.At, b.At); order != 0 {
				return order
			}
			return cmp.Compare(a.At, b.At)
		})
	return dropped
}

func mergeStatsItems[T any, K comparable](items, updates []T, limit int, key func(T) K, compare func(T, T) int) ([]T, int) {
	if len(updates) == 0 {
		return items, 0
	}
	indices := make(map[K]int, len(items)+len(updates))
	for i, item := range items {
		indices[key(item)] = i
	}
	for _, item := range updates {
		k := key(item)
		if i, ok := indices[k]; ok {
			items[i] = item
		} else {
			indices[k] = len(items)
			items = append(items, item)
		}
	}
	slices.SortFunc(items, compare)
	dropped := max(0, len(items)-limit)
	return slices.Delete(items, 0, dropped), dropped
}

func compareStatsRequests(a, b proto.StatsRequest) int {
	if order := compareStatsTime(a.End, b.End); order != 0 {
		return order
	}
	if order := compareStatsTime(a.Start, b.Start); order != 0 {
		return order
	}
	return cmp.Compare(a.ID, b.ID)
}

func compareStatsTime(a, b string) int {
	if a == b {
		return 0
	}
	if a == "" || b == "" {
		return cmp.Compare(a, b)
	}
	// RFC 3339 timestamps may have different fractional precision or UTC suffixes.
	left, _ := time.Parse(time.RFC3339Nano, a)
	right, _ := time.Parse(time.RFC3339Nano, b)
	return left.Compare(right)
}

// Pause says that no subscription stands behind it any more: the tab hid, the
// subscription failed or its serve ended. What it holds stays as it was last told;
// a reset part still arriving is let go.
func (d *StatsData) Pause() {
	d.live, d.next = false, nil
}

// Gone says that the server can't read the conversation's record, for good.
func (d *StatsData) Gone() {
	d.Pause()
	d.gone = true
}

// Forget lets go of everything, as the conversation changes.
func (d *StatsData) Forget() { *d = StatsData{} }

// Got says that a whole snapshot came, for tests and the app.
func (d *StatsData) Got() bool { return d.got }

// Live says that a subscription stands behind it, for tests and the app.
func (d *StatsData) Live() bool { return d.live }
