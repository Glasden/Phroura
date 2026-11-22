//go:build !linux

package helper

import "time"

func (*steerConfigCache) codexSteerTimestamp(string, string, Env) time.Time { return time.Time{} }
func setupKeysRealPath(name string) string                                  { return name }
func updateSteerRecord(string, string, string)                              {}
