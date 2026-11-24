package helper

import (
	"context"
	"slices"
	"time"

	"phroura/internal/proto"
)

func (s *serveState) tmuxLastInput(ctx context.Context, _ *proto.Request, p proto.TmuxLastInputParams) (any, error) {
	if err := p.Validate(); err != nil {
		return nil, err
	}
	snapshot, err := s.tmux.snapshot(ctx)
	if err != nil {
		return nil, err
	}
	i := slices.IndexFunc(snapshot.Sessions, func(session proto.TmuxSession) bool {
		return session.ID == p.ID && session.Created == p.Created
	})
	if i < 0 {
		return nil, proto.Errorf(proto.CodeNotFound, "session does not exist")
	}
	last := s.lastInputTimes(ctx, snapshot.Sessions[i:i+1])[snapshot.Sessions[i].Name]
	var result proto.TmuxLastInputResult
	if !last.IsZero() {
		result.At = last.UTC().Format(time.RFC3339Nano)
	}
	return result, nil
}

func (s *serveState) tmuxNoteInput(ctx context.Context, p proto.TmuxNoteInputParams) (any, error) {
	if err := p.Validate(); err != nil {
		return nil, err
	}
	snapshot, err := s.tmux.snapshot(ctx)
	if err != nil {
		return nil, err
	}
	i := slices.IndexFunc(snapshot.Sessions, func(session proto.TmuxSession) bool {
		return session.Name == p.Session
	})
	if i < 0 {
		return nil, proto.Errorf(proto.CodeNotFound, "session does not exist")
	}
	for _, window := range snapshot.Sessions[i].Windows {
		if !window.Active {
			continue
		}
		for _, pane := range window.Panes {
			if pane.Active && pane.PID > 0 {
				if err := s.recordTerminalInput(ctx, pane.PID); err != nil {
					return nil, proto.Errorf(proto.CodeInternalError, "could not record terminal input")
				}
				return proto.TmuxNoteInputResult{}, nil
			}
		}
	}
	return nil, proto.Errorf(proto.CodeNotFound, "active pane does not exist")
}

func (s *serveState) lastInputTimes(_ context.Context, sessions []proto.TmuxSession) map[string]time.Time {
	last := make(map[string]time.Time, len(sessions))
	for _, session := range sessions {
		last[session.Name] = s.lastChatInput(session)
	}
	return last
}

func (s *serveState) startChatInputMaintenance(ctx context.Context) {
	s.worker(ctx, func() {
		ticker := time.NewTicker(10 * time.Minute)
		defer ticker.Stop()
		for {
			s.cleanupChatInputs(ctx, s.cli.env.now())
			select {
			case <-ctx.Done():
				return
			case <-ticker.C:
			}
		}
	})
}
