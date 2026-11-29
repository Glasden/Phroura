package helper

import (
	"context"
	"encoding/json"
	"os"
	"path"
	"strconv"
	"strings"
	"sync"
	"time"
	"unicode"
	"unicode/utf8"

	"phroura/internal/proto"
)

const chatCommandsFirstWait = 1500 * time.Millisecond

func (s *serveState) chatCommands(ctx context.Context, req *proto.Request, p proto.ChatCommandsParams) (any, error) {
	spec, _ := proto.LookupAgent(p.Agent)
	if spec.ChatCommands == nil {
		return nil, proto.Errorf(proto.CodeUnsupported, "agent command list is unavailable")
	}
	reply := req.Defer()
	if !s.worker(ctx, func() {
		pid, reason, err := s.chatPaneAgentPID(ctx, p.Session, p.Agent)
		if err != nil {
			reply(nil, err)
			return
		}
		result := proto.ChatCommandsResult{Reason: reason}
		if reason == "" {
			result, _ = s.chatCommandList(ctx, p.Agent, pid, false)
		}
		if ctx.Err() != nil {
			return
		}
		if e := result.Validate(); e != nil {
			reply(nil, proto.Errorf(proto.CodeInternalError, "invalid command list"))
			return
		}
		reply(result, nil)
	}) {
		return nil, proto.ErrClosed
	}
	return nil, nil
}

// chatCommandList returns what chat.commands would for the agent process
// agentPID of kind, and whether the part beyond the built-ins could be had.
// first: with nothing cached yet, wait for that fetch to end instead of the
// method's 1.5 s.
func (s *serveState) chatCommandList(ctx context.Context, kind string, agentPID int, first bool) (proto.ChatCommandsResult, bool) {
	agent, _ := proto.LookupAgent(kind)
	spec := agent.ChatCommands
	lister, ok := lookupAdapter(kind).(chatCommandLister)
	if spec == nil || !ok {
		return chatCommandsResult(nil, nil, proto.ChatCommandsMissingUnsupported, ""), false
	}
	return lister.chatCommands(ctx, s, spec, agentPID, first)
}

// chatCommandLister is how an adapter adds to its built-in table what the
// agent process itself has (§6.39); arguments as chatCommandList's.
type chatCommandLister interface {
	agentAdapter
	chatCommands(ctx context.Context, s *serveState, spec *proto.ChatCommandSpec, agentPID int, first bool) (proto.ChatCommandsResult, bool)
}

// chatSkillSource is how serve fetches an agent's skills by running its
// binary as the agent process would: same HOME, config directory and cwd.
type chatSkillSource struct {
	// configEnv names the variable that moves the agent's config directory
	// off HOME, if it has one.
	configEnv string
	// ttl is how long a fetched list is served before it is fetched again.
	ttl time.Duration
	// fetch returns the skills, or a §6.39 missing value.
	fetch func(ctx context.Context, executable, cwd, home string, environ []string) ([]proto.ChatCommand, string)
}

// chatSkillCommands is chatCommandLister.chatCommands for an agent whose
// skills come from src.
func (s *serveState) chatSkillCommands(ctx context.Context, kind string, src chatSkillSource, spec *proto.ChatCommandSpec, agentPID int, first bool) (proto.ChatCommandsResult, bool) {
	key, home, configHome, ok := chatSkillProcess(s.cli.env, kind, src.configEnv, agentPID)
	if !ok {
		return chatCommandsResult(spec, nil, proto.ChatCommandsMissingFailed, ""), false
	}
	return s.chatSkillList(ctx, spec, src, key, home, configHome, first)
}

// chatCommandsResult filters invalid entries before applying the count and JSON
// array limits. The built-in order and the source's ordering are preserved.
func chatCommandsResult(builtins *proto.ChatCommandSpec, extra []proto.ChatCommand, missing, at string) proto.ChatCommandsResult {
	var list []proto.ChatCommand
	if builtins != nil {
		list = make([]proto.ChatCommand, 0, len(builtins.Builtins)+min(len(extra), proto.MaxChatCommands))
		for _, b := range builtins.Builtins {
			list = append(list, b.Command())
		}
	}
	list = append(list, extra...)
	result := proto.ChatCommandsResult{Commands: make([]proto.ChatCommand, 0, min(len(list), proto.MaxChatCommands)), Missing: missing, At: at}
	size := 2 // enclosing brackets
	for _, item := range list {
		if !item.Valid() {
			continue
		}
		data, err := json.Marshal(item)
		if err != nil {
			continue
		}
		size += len(data)
		if len(result.Commands) != 0 {
			size++ // separating comma
		}
		if len(result.Commands) == proto.MaxChatCommands || size > proto.MaxChatCommandsBytes {
			result.Missing = proto.ChatCommandsMissingTruncated
			break
		}
		result.Commands = append(result.Commands, item)
	}
	result.Complete = result.Missing == ""
	return result
}

// chatCommandDetail is a description or hint as §6.39 sends it: one line, each
// run of white space one space and other control characters dropped (a
// skill's YAML description often spans lines), cut to limit bytes at a rune
// boundary.
func chatCommandDetail(s string, limit int) string {
	var b strings.Builder
	space := false
	for _, r := range s {
		if b.Len() > limit {
			break
		}
		switch {
		case unicode.IsSpace(r):
			space = b.Len() > 0
		case unicode.IsControl(r):
		default:
			if space {
				b.WriteByte(' ')
				space = false
			}
			b.WriteRune(r)
		}
	}
	s = b.String()
	if len(s) <= limit {
		return s
	}
	for !utf8.RuneStart(s[limit]) {
		limit--
	}
	return s[:limit]
}

type chatSkillKey struct {
	kind, config, cwd string
}

func chatSkillProcess(env Env, kind, configEnv string, pid int) (key chatSkillKey, home, configHome string, ok bool) {
	if env.ProcRoot == "" || pid <= 0 {
		return
	}
	proc := path.Join(env.ProcRoot, strconv.Itoa(pid))
	cwd, err := os.Readlink(path.Join(proc, "cwd"))
	if err != nil || !path.IsAbs(cwd) || !utf8.ValidString(cwd) {
		return
	}
	data := readSelfStateFile(env, path.Join(proc, "environ"), maxCmdlineSize)
	if len(data) == 0 || data[len(data)-1] != 0 {
		return
	}
	for entry := range strings.SplitSeq(string(data), "\x00") {
		name, value, _ := strings.Cut(entry, "=")
		switch {
		case name == "HOME":
			home = value
		case configEnv != "" && name == configEnv:
			configHome = value
		}
	}
	if !path.IsAbs(home) {
		return
	}
	config := configHome
	if config == "" {
		config = home
	}
	return chatSkillKey{kind, config, cwd}, home, configHome, true
}

type chatSkillCache struct {
	ctx     context.Context // connection lifetime, independent of any waiter
	mu      sync.Mutex
	entries map[chatSkillKey]*chatSkillEntry
}

type chatSkillEntry struct {
	cached *chatSkillFetch
	expiry time.Time
	flight *chatSkillFlight
}

type chatSkillFetch struct {
	result proto.ChatCommandsResult
	listed bool
}

type chatSkillFlight struct {
	done  chan struct{}
	fetch chatSkillFetch // published by closing done
}

func (s *serveState) chatSkillList(ctx context.Context, spec *proto.ChatCommandSpec, src chatSkillSource, key chatSkillKey, home, configHome string, first bool) (proto.ChatCommandsResult, bool) {
	cache := &s.chatSkills
	cache.mu.Lock()
	if cache.entries == nil {
		cache.entries = make(map[chatSkillKey]*chatSkillEntry)
	}
	entry := cache.entries[key]
	if entry == nil {
		entry = &chatSkillEntry{}
		cache.entries[key] = entry
	}
	if ctx.Err() == nil && entry.flight == nil && (entry.cached == nil || !s.cli.env.now().Before(entry.expiry)) {
		s.startChatSkillFetch(spec, src, key, home, configHome, entry)
	}
	cached, flight := entry.cached, entry.flight
	cache.mu.Unlock()

	if cached != nil {
		result := cached.result
		result.Refreshing = flight != nil
		return result, cached.listed
	}
	if flight == nil {
		return chatCommandsResult(spec, nil, proto.ChatCommandsMissingFailed, ""), false
	}
	var timeout <-chan time.Time
	if !first {
		timer := time.NewTimer(chatCommandsFirstWait)
		defer timer.Stop()
		timeout = timer.C
	}
	select {
	case <-flight.done:
		return flight.fetch.result, flight.fetch.listed
	case <-timeout:
	case <-ctx.Done():
	}
	result := chatCommandsResult(spec, nil, proto.ChatCommandsMissingPending, "")
	result.Refreshing = true
	return result, false
}

// Called under the cache lock. Every waiter shares the flight, whose work is
// canceled by serve shutdown rather than by one of its callers.
func (s *serveState) startChatSkillFetch(spec *proto.ChatCommandSpec, src chatSkillSource, key chatSkillKey, home, configHome string, entry *chatSkillEntry) {
	ctx := s.chatSkills.ctx
	if ctx == nil {
		ctx = context.Background()
	}
	flight := &chatSkillFlight{done: make(chan struct{})}
	if !s.worker(ctx, func() {
		extra, missing := fetchChatSkills(ctx, s.cli.env, src, key, home, configHome)
		now := s.cli.env.now()
		var at string
		if missing == "" {
			at = proto.UsageTime(now)
		}
		fetch := chatSkillFetch{chatCommandsResult(spec, extra, missing, at), missing == ""}
		s.chatSkills.mu.Lock()
		flight.fetch = fetch
		entry.cached, entry.expiry, entry.flight = &flight.fetch, now.Add(src.ttl), nil
		close(flight.done)
		s.chatSkills.mu.Unlock()

		outcome := fetch.result.Missing
		if outcome == "" {
			outcome = "ok"
		}
		s.logMu.Lock()
		s.writeServeLog("chat.commands " + key.kind + " " + outcome)
		s.logMu.Unlock()
	}) {
		return
	}
	entry.flight = flight
}
