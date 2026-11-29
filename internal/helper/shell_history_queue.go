package helper

import "context"

type shellHistoryWrite struct {
	entry shellHistoryEntry
	done  chan struct{}
}

func (s *serveState) queueShellHistory(ctx context.Context, entry shellHistoryEntry) {
	jobs := &s.shell
	jobs.mu.Lock()
	done := make(chan struct{})
	jobs.historyDone = done
	jobs.history = append(jobs.history, shellHistoryWrite{entry, done})
	start := !jobs.writingHistory
	jobs.writingHistory = true
	jobs.mu.Unlock()
	if start && !s.worker(ctx, func() { s.writeShellHistory(ctx) }) {
		// The connection already closed, so release the queued entries.
		s.writeShellHistory(ctx)
	}
}

func (s *serveState) writeShellHistory(ctx context.Context) {
	jobs := &s.shell
	for {
		jobs.mu.Lock()
		if len(jobs.history) == 0 || ctx.Err() != nil {
			for _, write := range jobs.history {
				close(write.done)
			}
			jobs.history = nil
			jobs.writingHistory = false
			jobs.mu.Unlock()
			return
		}
		write := jobs.history[0]
		jobs.history[0] = shellHistoryWrite{}
		jobs.history = jobs.history[1:]
		jobs.mu.Unlock()
		key := s.cli.env.shellHistoryKey
		if key == nil {
			key = shellHistoryKey
		}
		write.entry.Dir = key(write.entry.Dir)
		if err := s.appendShellHistory(ctx, write.entry); err != nil && ctx.Err() == nil {
			s.diagnostic("shell history write failed")
		}
		close(write.done)
	}
}
