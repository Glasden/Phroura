package helper

import (
	"math"

	"phroura/internal/proto"
)

// addStatsTotal keeps the ledger's request and failure counts separate and
// keeps a priced zero distinguishable from a group with no priced requests.
func addStatsTotal(t *proto.StatsTotals, row statsMergedRequest, prices proto.StatsPrices) (proto.StatsCost, *proto.Error) {
	priced := priceStatsTotal(&row, prices)
	return priced.cost, addPricedStatsTotal(t, &row, priced)
}

type statsRowPrice struct {
	cost proto.StatsCost
	err  *proto.Error
}

func priceStatsTotal(row *statsMergedRequest, prices proto.StatsPrices) statsRowPrice {
	cost, err := prices.Cost(row.StatsRequestData, row.Error != nil)
	return statsRowPrice{cost, err}
}

func addPricedStatsTotal(t *proto.StatsTotals, row *statsMergedRequest, priced statsRowPrice) *proto.Error {
	if row.Error != nil {
		t.Failed++
		return nil
	}
	if priced.err != nil {
		return priced.err
	}
	cost := priced.cost
	counts := [...]struct {
		dst   *int64
		value int64
	}{
		{&t.Requests, 1},
		{&t.Input, row.Input}, {&t.CacheRead, row.CacheRead}, {&t.CacheWrite5m, row.CacheWrite5m},
		{&t.CacheWrite1h, row.CacheWrite1h}, {&t.CacheWrite, row.CacheWrite}, {&t.Output, row.Output},
		{&t.Reasoning, row.Reasoning}, {&t.WebSearch, row.WebSearch}, {&t.Unpriced, cost.Unpriced},
	}
	for _, count := range counts {
		if count.value > math.MaxInt64-*count.dst {
			return statsTotalTooLarge()
		}
		*count.dst += count.value
	}
	if cost.Cost != nil {
		if t.Cost == nil {
			t.Cost, t.NoCacheCost = new(int64), new(int64)
		}
		if *cost.Cost > math.MaxInt64-*t.Cost || *cost.NoCacheCost > math.MaxInt64-*t.NoCacheCost {
			return statsTotalTooLarge()
		}
		*t.Cost += *cost.Cost
		*t.NoCacheCost += *cost.NoCacheCost
	}
	return nil
}

func statsTotalTooLarge() *proto.Error {
	return proto.Errorf(proto.CodeTooLarge, "stats totals exceed integer range")
}
