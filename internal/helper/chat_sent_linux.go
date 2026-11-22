package helper

import (
	"io"
	"strconv"
)

// recordChatSent adds text to run/chat/<pane_pid>.sent (§6.20, ADR-0098). The
// caller holds the pane's .lock; a failed write only costs the full text later.
func (s *serveState) recordChatSent(pid int, text string) {
	dir, err := s.chatLockDir(true)
	if err != nil {
		return
	}
	defer dir.Close()
	file, err := openChatPaneLock(dir, strconv.Itoa(pid)+".sent", true)
	if err != nil {
		return
	}
	defer file.Close()
	out := appendChatSent(readChatSent(file), text, s.chatTime().UnixNano())
	if file.Truncate(0) == nil {
		_, _ = file.WriteAt(out, 0)
	}
}

// chatSentTexts is what serve sent to the pane with the chord, oldest first.
// A file another serve is writing just now reads as none.
func (s *serveState) chatSentTexts(pid int) []string {
	dir, err := s.chatLockDir(false)
	if err != nil {
		return nil
	}
	defer dir.Close()
	file, err := openChatPaneLock(dir, strconv.Itoa(pid)+".sent", false)
	if err != nil {
		return nil
	}
	defer file.Close()
	return decodeChatSent(readChatSent(file))
}

func readChatSent(file *chatPaneLock) []byte {
	data, err := io.ReadAll(io.NewSectionReader(file, 0, maxChatSentBytes+1))
	if err != nil || len(data) > maxChatSentBytes {
		return nil
	}
	return data
}
