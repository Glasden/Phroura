package helper

import (
	"context"
	"hash/maphash"
	"os"
	"path"
	"slices"

	"phroura/internal/proto"
)

type statsSummaryPrices struct {
	file      statsSummaryFile
	pricer    proto.StatsPricer
	fileError bool
}

var statsSummaryBuiltin = &statsSummaryPrices{pricer: statsBuiltinPrices.Pricer()}

func (q *statsSummaryQueue) loadPrices(home string) *statsSummaryPrices {
	name := path.Join(home, proto.StatsPricesFile)
	info, err := os.Stat(name)
	if os.IsNotExist(err) {
		q.prices = statsSummaryBuiltin
		return q.prices
	}
	file := statsSummaryFileOf(info)
	if err == nil && q.prices != nil && q.prices.file == file {
		return q.prices
	}
	table, bad := loadStatsPrices(home)
	loaded := &statsSummaryPrices{file, table.Pricer(), bad}
	after, afterErr := os.Stat(name)
	if err == nil && afterErr == nil && statsSummaryFileOf(after) == file {
		q.prices = loaded
	}
	return loaded
}

type statsSummaryPriceKey struct {
	model, speed, end string
	tokens            proto.StatsTokenCounts
	iterations        uint64
}

var statsSummaryPriceSeed = maphash.MakeSeed()

func statsSummaryPriceKeyOf(row *statsMergedRequest) statsSummaryPriceKey {
	key := statsSummaryPriceKey{model: row.Model, speed: row.Speed, end: row.End, tokens: row.StatsTokenCounts}
	if len(row.Iterations) != 0 {
		var h maphash.Hash
		h.SetSeed(statsSummaryPriceSeed)
		for _, iteration := range row.Iterations {
			maphash.WriteComparable(&h, iteration)
		}
		key.iterations = h.Sum64()
	}
	return key
}

type statsSummaryOldPrice struct {
	row   *statsMergedRequest
	price statsRowPrice
}

func priceStatsSummary(ctx context.Context, rows []statsMergedRequest, table *statsSummaryPrices, previous map[statsSummarySpan]*statsSummaryMerged) ([]statsRowPrice, error) {
	var reuse map[statsSummaryPriceKey]statsSummaryOldPrice
	for _, entry := range previous {
		if entry.table != table {
			continue
		}
		if reuse == nil {
			reuse = make(map[statsSummaryPriceKey]statsSummaryOldPrice, len(entry.rows))
		}
		for i := range entry.rows {
			if err := ctx.Err(); err != nil {
				return nil, err
			}
			row := &entry.rows[i]
			if row.Error != nil {
				continue
			}
			reuse[statsSummaryPriceKeyOf(row)] = statsSummaryOldPrice{row, entry.prices[i]}
		}
	}
	prices := make([]statsRowPrice, len(rows))
	for i := range rows {
		if err := ctx.Err(); err != nil {
			return nil, err
		}
		row := &rows[i]
		if row.Error != nil {
			continue
		}
		if reuse != nil {
			// Check iteration values as well as the hash before sharing a price.
			if candidate, ok := reuse[statsSummaryPriceKeyOf(row)]; ok && slices.Equal(row.Iterations, candidate.row.Iterations) {
				prices[i] = candidate.price
				continue
			}
		}
		cost, err := table.pricer.Cost(row.StatsRequestData, false)
		prices[i] = statsRowPrice{cost, err}
	}
	return prices, nil
}
