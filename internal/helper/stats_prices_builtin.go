package helper

import (
	_ "embed"

	"phroura/internal/proto"
)

// statsPricesBuiltinJSON is the embedded price table (protocol §6.35), copied by
// hand from the vendors' pricing pages: each segment names its page and the day
// it was copied; no price is written from memory. A model's first segment starts
// on 2024-01-01, before any of these models existed, so that it covers all of
// the model's requests; a later price change adds a segment. Columns a page
// does not define are left out: OpenAI's 30-minute and 12-hour cache writes
// (Codex reports no cache writes), which fall back to the input price.
//
//go:embed stats_prices_builtin.json
var statsPricesBuiltinJSON []byte

var statsBuiltinPrices = mustStatsPrices(statsPricesBuiltinJSON)

// mustStatsPrices parses the embedded table by the user file's rules; the
// tests run it before any build ships.
func mustStatsPrices(b []byte) proto.StatsPrices {
	p, err := proto.ParseStatsPrices(b)
	if err != nil {
		panic("embedded stats price table: " + err.Error())
	}
	return p
}
