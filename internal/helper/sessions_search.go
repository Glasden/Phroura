package helper

import (
	"context"
	"crypto/hmac"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"encoding/json"
	"os"
	"strings"
	"time"

	"phroura/internal/proto"
)

const sessionsSearchHits = 3

// sessionsSearchAgents are the kinds whose records it reads, in proto.Agents'
// order.
var sessionsSearchAgents = func() []string {
	var kinds []string
	for _, spec := range proto.Agents {
		if spec.ChatSearch {
			kinds = append(kinds, spec.Kind)
		}
	}
	return kinds
}()

type sessionsSearchPosition struct {
	mtime time.Time
	path  string
}

type sessionsSearchCandidate struct {
	info  os.FileInfo
	value proto.AgentSession
}

func (c sessionsSearchCandidate) position() sessionsSearchPosition {
	return sessionsSearchPosition{mtime: c.info.ModTime(), path: c.value.TranscriptPath}
}

func (s *serveState) sessionsSearch(ctx context.Context, req *proto.Request, p proto.SessionsSearchParams) (any, error) {
	if s.sessionsSearchCancel != nil {
		s.sessionsSearchCancel()
	}
	token := p.Cursor
	p.Cursor = ""
	b, err := json.Marshal(p)
	if err != nil {
		return nil, proto.Errorf(proto.CodeInternalError, "could not prepare sessions search")
	}
	if s.sessionsSearchKey == ([32]byte{}) {
		rand.Read(s.sessionsSearchKey[:])
	}
	cursor := sessionsSearchCursor{key: s.sessionsSearchKey, query: sha256.Sum256(b)}
	var after sessionsSearchPosition
	if token != "" {
		var ok bool
		after, ok = cursor.decode(token)
		if !ok {
			return nil, proto.Errorf(proto.CodeInvalidParams, "invalid sessions search cursor")
		}
	}

	// Discovery reads and updates the same metadata cache as sessions.list.
	// The deferred worker receives only candidate values and file identities.
	candidates := s.sessionsSearchCandidates(ctx, p, after)
	searchCtx, cancel := context.WithCancel(ctx)
	s.sessionsSearchCancel = cancel
	limits := s.chatSearchLimits.defaults()
	env := s.cli.env
	return s.deferSearch(searchCtx, cancel, req, func() (any, error) {
		return searchSessions(searchCtx, env, candidates, p, cursor, limits), nil
	})
}

func (s *serveState) sessionsSearchCandidates(ctx context.Context, p proto.SessionsSearchParams, after sessionsSearchPosition) []sessionsSearchCandidate {
	ctx, cancel := context.WithTimeout(ctx, sessionScanTimeout)
	defer cancel()
	agents := p.Agents
	if len(agents) == 0 {
		agents = sessionsSearchAgents
	}
	scan := s.scanSessions(ctx, proto.SessionsListParams{Agents: agents, Roots: p.Roots}, sessionTime(p.Since))
	defer scan.pruneCache()
	before := sessionTime(p.Before)
	seen := make(map[string]bool)
	var candidates []sessionsSearchCandidate
	for _, candidate := range scan.candidates {
		if ctx.Err() != nil {
			break
		}
		record := scan.transcript(candidate)
		if record.value.ID == "" || ctx.Err() != nil {
			continue
		}
		key := candidate.agent + "\x00" + record.value.ID
		if seen[key] {
			continue
		}
		seen[key] = true
		// The newest copy owns the ID across pages of the interval.
		mtime := candidate.info.ModTime()
		if p.Before != "" && !mtime.Before(before) ||
			after.path != "" && (mtime.After(after.mtime) || mtime.Equal(after.mtime) && candidate.name <= after.path) {
			continue
		}
		scan.describe(candidate, &record.value)
		candidates = append(candidates, sessionsSearchCandidate{info: candidate.info, value: record.value})
	}
	return candidates
}

func searchSessions(ctx context.Context, env Env, candidates []sessionsSearchCandidate, p proto.SessionsSearchParams, cursor sessionsSearchCursor, limits transcriptSearchLimits) proto.SessionsSearchResult {
	result := proto.SessionsSearchResult{Conversations: []proto.SessionsSearchConversation{}}
	// Keep room for the envelope and the longest cursor this page can issue.
	maxPath := 0
	for _, c := range candidates {
		maxPath = max(maxPath, len(c.value.TranscriptPath))
	}
	bytesLeft := proto.MaxMessageSize - 4096 - base64.RawURLEncoding.EncodedLen(sha256.Size+64+maxPath)
	deadline := limits.now().Add(limits.time)
	// The page ends after the candidate before i: the next one continues there.
	stop := func(i int) {
		last := candidates[i-1].position()
		result.Next, result.Reached = cursor.encode(last), sessionStamp(last.mtime)
	}
	for i, candidate := range candidates {
		if ctx.Err() != nil {
			break
		}
		if i > 0 && (len(result.Conversations) == p.ListLimit() || !limits.now().Before(deadline)) {
			stop(i)
			break
		}
		hits := searchSession(ctx, env, candidate, p)
		if len(hits) == 0 {
			continue
		}
		conversation := proto.SessionsSearchConversation{
			AgentSession: candidate.value, Hits: hits[:min(len(hits), sessionsSearchHits)],
			More: len(hits) > sessionsSearchHits,
		}
		encoded, _ := json.Marshal(conversation)
		if i > 0 && len(encoded)+1 > bytesLeft {
			stop(i)
			break
		}
		bytesLeft -= len(encoded) + 1
		result.Conversations = append(result.Conversations, conversation)
	}
	return result
}

func searchSession(ctx context.Context, env Env, candidate sessionsSearchCandidate, p proto.SessionsSearchParams) []proto.ChatSearchHit {
	reader, ok := lookupAdapter(candidate.value.Agent).(chatReader)
	if !ok {
		return nil
	}
	f, info, _, err := openChatFile(candidate.value.TranscriptPath, env)
	if err != nil {
		return nil
	}
	defer f.Close()
	if !os.SameFile(info, candidate.info) || info.Size() < candidate.info.Size() {
		return nil
	}
	end, err := chatSearchEnd(ctx, f, candidate.info.Size(), nil)
	if err != nil {
		return nil
	}
	search := newTranscriptSearch(f, reader, p.Text, p.Scope)
	result, err := search.transcript(ctx, end, sessionsSearchHits+1, 0, nil, false)
	if err != nil {
		return nil
	}
	return result.Hits
}

// Authenticate the position together with the exact search parameters. The key
// stays on this serve connection, so positions can be replayed here without
// a growing cache and cannot be moved to a different query or connection.
type sessionsSearchCursor struct {
	key, query [32]byte
}

func (c sessionsSearchCursor) mac(position []byte) []byte {
	h := hmac.New(sha256.New, c.key[:])
	h.Write(c.query[:])
	h.Write(position)
	return h.Sum(nil)
}

func (c sessionsSearchCursor) encode(position sessionsSearchPosition) string {
	payload := []byte(sessionStamp(position.mtime) + "\x00" + position.path)
	return base64.RawURLEncoding.EncodeToString(append(c.mac(payload), payload...))
}

func (c sessionsSearchCursor) decode(token string) (sessionsSearchPosition, bool) {
	raw, err := base64.RawURLEncoding.Strict().DecodeString(token)
	if err != nil || len(raw) < sha256.Size || base64.RawURLEncoding.EncodeToString(raw) != token {
		return sessionsSearchPosition{}, false
	}
	signature, payload := raw[:sha256.Size], raw[sha256.Size:]
	if !hmac.Equal(signature, c.mac(payload)) {
		return sessionsSearchPosition{}, false
	}
	stamp, name, _ := strings.Cut(string(payload), "\x00")
	mtime, err := time.Parse(time.RFC3339Nano, stamp)
	return sessionsSearchPosition{mtime: mtime, path: name}, err == nil && name != ""
}
