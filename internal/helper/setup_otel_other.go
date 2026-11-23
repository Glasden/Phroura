//go:build !linux

package helper

import "phroura/internal/proto"

func setupOTelConfig(_ string, create bool) (proto.StatsOTelConfig, error) {
	if create {
		return proto.StatsOTelConfig{}, errSetupOTel
	}
	return proto.StatsOTelConfig{}, nil
}
