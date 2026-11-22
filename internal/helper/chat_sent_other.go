//go:build !linux

package helper

func (*serveState) recordChatSent(int, string) {}
func (*serveState) chatSentTexts(int) []string { return nil }
