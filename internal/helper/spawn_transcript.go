package helper

import (
	"bytes"
	"io"
	"os"
	"time"
)

const maxSpawnTranscriptBytes = 1 << 20

// spawnTranscript reads the end of a transcript, and when it last changed.
// Only the final path component is untrusted here. Never block on a FIFO or
// follow a substituted symlink; all errors mean that no conclusion is known.
func spawnTranscript(name string) ([]byte, time.Time) {
	f, err := os.OpenFile(name, os.O_RDONLY|spawnNoFollow, 0)
	if err != nil {
		return nil, time.Time{}
	}
	defer f.Close()
	info, err := f.Stat()
	if err != nil || !info.Mode().IsRegular() {
		return nil, time.Time{}
	}
	offset := max(int64(0), info.Size()-maxSpawnTranscriptBytes)
	if _, err = f.Seek(offset, io.SeekStart); err != nil {
		return nil, time.Time{}
	}
	b, err := io.ReadAll(io.LimitReader(f, maxSpawnTranscriptBytes))
	if err != nil {
		return nil, time.Time{}
	}
	if offset > 0 {
		if i := bytes.IndexByte(b, '\n'); i >= 0 {
			b = b[i+1:]
		} else {
			return nil, time.Time{}
		}
	}
	return b, info.ModTime()
}
