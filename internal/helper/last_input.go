package helper

import (
	"context"
	"slices"
	"strconv"
	"strings"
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

func (s *serveState) lastInputTimes(ctx context.Context, sessions []proto.TmuxSession) map[string]time.Time {
	last := make(map[string]time.Time, len(sessions))
	if len(sessions) == 0 {
		return last
	}
	for _, session := range sessions {
		last[session.Name] = s.lastChatInput(session)
	}
	sep := proto.NewTmuxSep()
	out, err := s.tmux.query(ctx, "list-clients", "-F", "#{client_session}"+sep+"#{client_activity}"+sep)
	if err != nil {
		return last
	}
	for _, line := range strings.Split(proto.TmuxPrinted(string(out), sep), "\n") {
		fields := strings.Split(line, sep)
		if len(fields) != 3 || fields[2] != "" {
			continue
		}
		current, found := last[fields[0]]
		sec, err := strconv.ParseInt(fields[1], 10, 64)
		if err == nil && sec > 0 && found {
			if at := time.Unix(sec, 0); at.After(current) {
				last[fields[0]] = at
			}
		}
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
