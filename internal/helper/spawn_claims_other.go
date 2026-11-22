//go:build !linux

package helper

import "errors"

func (c *cli) claimSpawn(string, string, bool) (bool, *spawnClaim, error) {
	return false, nil, errors.New("unsupported")
}

func (c *cli) cleanSpawnClaims() {}
