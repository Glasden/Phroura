package helper

import (
	"encoding/json"
	"maps"
	"reflect"
	"slices"
	"strings"

	"phroura/internal/proto"
)

func statsChangeBaseline(event proto.StatsChangedParams) proto.StatsChangedParams {
	return proto.StatsChangedParams{SubscriptionID: event.SubscriptionID, OTel: event.OTel, Totals: event.Totals}
}

func statsSummaryChanges(previous *proto.StatsChangedParams, snapshot proto.StatsChangedParams, summary proto.StatsSummary, reset bool) (proto.StatsChangedParams, bool) {
	next := statsChangeBaseline(snapshot)
	next.Summary = &summary
	next.Reset = reset || previous == nil
	return next, next.Reset || *previous.Summary != summary || previous.OTel != next.OTel ||
		!reflect.DeepEqual(previous.Totals, next.Totals)
}

func statsChanges(previous *proto.StatsChangedParams, next proto.StatsChangedParams, reset bool) (proto.StatsChangedParams, bool) {
	if previous == nil || reset {
		next.Reset = true
		return next, true
	}
	delta := statsChangeBaseline(next)
	var removedRequest, removedTurn, removedCompaction bool
	delta.Requests, removedRequest = statsChangedItems(previous.Requests, next.Requests, func(r proto.StatsRequest) string { return r.ID })
	delta.Turns, removedTurn = statsChangedItems(previous.Turns, next.Turns, func(t proto.StatsTurn) int64 { return t.N })
	delta.Compactions, removedCompaction = statsChangedItems(previous.Compactions, next.Compactions, func(c proto.StatsCompaction) string { return c.At })
	// An upsert cannot remove an OTel-only request after a match, nor evict
	// entries which have fallen out of the retained window.
	if removedRequest || removedTurn || removedCompaction || previous.Window != 0 && next.Window == 0 ||
		previous.Dropped != 0 && next.Dropped == 0 || statsSyntheticIDsMoved(previous.Requests, delta.Requests) {
		next.Reset = true
		return next, true
	}

	changed := len(delta.Requests)+len(delta.Turns)+len(delta.Compactions) != 0 ||
		previous.OTel != next.OTel || !reflect.DeepEqual(previous.Totals, next.Totals)
	if !reflect.DeepEqual(previous.Prices, next.Prices) {
		delta.Prices = next.Prices
		if delta.Prices == nil {
			delta.Prices = map[string]proto.StatsPrice{}
		}
		changed = true
	}
	if !reflect.DeepEqual(previous.PriceFileError, next.PriceFileError) {
		value := next.PriceFileError != nil && *next.PriceFileError
		delta.PriceFileError = &value
		changed = true
	}
	if !reflect.DeepEqual(previous.Live, next.Live) {
		delta.Live = proto.StatsLiveUpdate{Present: true, Request: next.Live.Request}
		changed = true
	}
	if previous.Window != next.Window {
		delta.Window = next.Window
		changed = true
	}
	if previous.Dropped != next.Dropped {
		delta.Dropped = next.Dropped
		changed = true
	}
	return delta, changed
}

// Multiple ID-less events can have the same end. Matching one of them can
// shift the display IDs of the others, even if new telemetry in the same
// poll fills every ID previously shown. Rebuild that list as a reset.
func statsSyntheticIDsMoved(previous, changed []proto.StatsRequest) bool {
	if len(changed) == 0 {
		return false
	}
	old := make(map[string]proto.StatsRequest)
	for _, request := range previous {
		if request.From == proto.StatsFromOTel && strings.HasPrefix(request.ID, "otel:") {
			old[request.ID] = request
		}
	}
	for _, request := range changed {
		if before, ok := old[request.ID]; ok && (!reflect.DeepEqual(before.StatsRequestData, request.StatsRequestData) ||
			!reflect.DeepEqual(before.Error, request.Error)) {
			return true
		}
	}
	return false
}

func statsChangedItems[T any, K comparable](previous, next []T, key func(T) K) ([]T, bool) {
	old := make(map[K]T, len(previous))
	for _, item := range previous {
		old[key(item)] = item
	}
	var changed []T
	for _, item := range next {
		k := key(item)
		if before, found := old[k]; !found || !reflect.DeepEqual(before, item) {
			changed = append(changed, item)
		}
		delete(old, k)
	}
	return changed, len(old) != 0
}

// Conn marshals notification params with json.Marshal before writing them.
// The length below includes the entire JSON-RPC envelope, excluding newline.
const statsNotifyEnvelope = len(`{"jsonrpc":"2.0","method":"stats.changed","params":}`)
const statsNotifyPayload = proto.MaxMessageSize - statsNotifyEnvelope

func statsNotifications(snapshot, delta proto.StatsChangedParams) ([]proto.StatsChangedParams, error) {
	b, err := json.Marshal(delta)
	if err != nil {
		return nil, err
	}
	if len(b) <= statsNotifyPayload {
		return []proto.StatsChangedParams{delta}, nil
	}
	// An oversized delta is sent as a complete reset. The client applies
	// the whole batch only after the part without more arrives.
	return batchStatsReset(snapshot)
}

func statsRequestFits(event proto.StatsChangedParams, request proto.StatsRequest) (bool, error) {
	// All other request fields have bounded sizes; iteration lists can make
	// an individual request larger than the transport permits.
	if len(request.Iterations) < 256 {
		return true, nil
	}
	base := statsChangeBaseline(event)
	base.Requests, base.More = []proto.StatsRequest{request}, true
	// Reserve room for additional digits as the remaining totals are added.
	b, err := json.Marshal(base)
	return len(b) <= statsNotifyPayload-1024, err
}

type statsBatchBuilder struct {
	base   proto.StatsChangedParams
	part   proto.StatsChangedParams
	parts  []proto.StatsChangedParams
	bytes  int
	fields map[string]bool
}

func batchStatsReset(snapshot proto.StatsChangedParams) ([]proto.StatsChangedParams, error) {
	base := statsChangeBaseline(snapshot)
	base.More = true
	first := snapshot
	first.Reset, first.More = true, true
	first.Prices, first.Requests, first.Turns, first.Compactions = nil, nil, nil, nil
	b := statsBatchBuilder{base: base}
	if err := b.start(first); err != nil {
		return nil, err
	}
	for _, model := range slices.Sorted(maps.Keys(snapshot.Prices)) {
		name, err := json.Marshal(model)
		if err != nil {
			return nil, err
		}
		price := snapshot.Prices[model]
		if err := b.reserve("prices", price, len(name)+1); err != nil {
			return nil, err
		}
		if b.part.Prices == nil {
			b.part.Prices = make(map[string]proto.StatsPrice)
		}
		b.part.Prices[model] = price
	}
	for _, item := range snapshot.Requests {
		if err := b.reserve("requests", item, 0); err != nil {
			return nil, err
		}
		b.part.Requests = append(b.part.Requests, item)
	}
	for _, item := range snapshot.Turns {
		if err := b.reserve("turns", item, 0); err != nil {
			return nil, err
		}
		b.part.Turns = append(b.part.Turns, item)
	}
	for _, item := range snapshot.Compactions {
		if err := b.reserve("compactions", item, 0); err != nil {
			return nil, err
		}
		b.part.Compactions = append(b.part.Compactions, item)
	}
	b.part.More = false
	return append(b.parts, b.part), nil
}

func (b *statsBatchBuilder) start(part proto.StatsChangedParams) error {
	wire, err := json.Marshal(part)
	if err != nil {
		return err
	}
	b.part, b.bytes = part, len(wire)
	b.fields = make(map[string]bool)
	return nil
}

func (b *statsBatchBuilder) reserve(field string, value any, extra int) error {
	wire, err := json.Marshal(value)
	if err != nil {
		return err
	}
	// A new list or map adds ,"name":[] or ,"name":{}. Otherwise the
	// only overhead besides the value (and a map's key) is a comma.
	size := len(wire) + extra + len(field) + 6
	if b.fields[field] {
		size = len(wire) + extra + 1
	}
	if b.bytes+size > statsNotifyPayload {
		b.parts = append(b.parts, b.part)
		if err := b.start(b.base); err != nil {
			return err
		}
		size = len(wire) + extra + len(field) + 6
		if b.bytes+size > statsNotifyPayload {
			return proto.ErrTooLarge
		}
	}
	b.bytes += size
	b.fields[field] = true
	return nil
}
