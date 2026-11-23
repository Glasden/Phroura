package helper

import (
	"io"
	"os"
	"path"

	"phroura/internal/proto"
)

// loadStatsPrices returns the effective table and whether the user file failed
// to load or validate. A missing user file is normal.
func loadStatsPrices(home string) (prices proto.StatsPrices, priceFileError bool) {
	f, err := openRegularFile(path.Join(home, proto.StatsPricesFile))
	if err != nil {
		return statsBuiltinPrices, !os.IsNotExist(err)
	}
	defer f.Close()
	b, err := io.ReadAll(io.LimitReader(f, proto.MaxStatsPricesBytes+1))
	if err != nil {
		return statsBuiltinPrices, true
	}
	user, bad := proto.ParseStatsPrices(b)
	if bad != nil {
		return statsBuiltinPrices, true
	}
	return proto.MergeStatsPrices(statsBuiltinPrices, user), false
}
