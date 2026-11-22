//go:build !linux

package helper

// The helper runs on Linux; other platforms retain stderr diagnostics.
func (s *serveState) writeServeLog(message string) {}
func (s *serveState) rotateServeLog()              {}

func (*serveState) logStandinSpawn(string, string, string) {}
