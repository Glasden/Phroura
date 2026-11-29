package helper

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"runtime"
	"strings"
	"sync"
	"sync/atomic"
	"time"
	"unicode/utf8"

	"phroura/internal/gitview"
	"phroura/internal/proto"
	"phroura/internal/spawnrules"
	"phroura/internal/version"
)

const usageServe = "usage: phroura serve (--stdio | --unattended | --stats) [--tmux-socket PATH]"

// stdioStream closes the streams when the protocol closes the connection.
// In particular, a refused hello must unblock a pending stdin read.
type stdioStream struct {
	io.Reader
	io.Writer
}

func (s stdioStream) Close() error {
	if c, ok := s.Reader.(io.Closer); ok {
		c.Close()
	}
	if c, ok := s.Writer.(io.Closer); ok {
		c.Close()
	}
	return nil
}

func (c *cli) serve(args []string) int {
	f, err := parseArgs(args, flagSpec{"stdio": false, "unattended": false, "stats": false, "tmux-socket": true})
	if err != nil {
		return c.usageError(err.Error(), usageServe)
	}
	if f.help {
		fmt.Fprintln(c.stdout, usageServe)
		return proto.ExitOK
	}
	modes := 0
	for _, option := range []string{"stdio", "unattended", "stats"} {
		if f.bools[option] {
			modes++
		}
	}
	if modes != 1 || len(f.args) != 0 {
		return c.usageError("serve requires one of --stdio, --unattended or --stats and no positional arguments", usageServe)
	}
	if socket, given := f.values["tmux-socket"]; given && (socket == "" || strings.ContainsRune(socket, 0)) {
		return c.usageError("--tmux-socket requires a nonempty path without NUL", usageServe)
	}
	s := &serveState{cli: c, tmux: tmuxRunner{env: c.env, socket: f.values["tmux-socket"]}, tmuxNudge: make(chan struct{}, 1)}
	s.tmux.selfStates = &s.selfStates
	s.tmux.roles = &s.roles
	s.tmux.unsupportedRoleQuery = new(atomic.Pointer[tmuxSnapshotServer])
	if f.bools["unattended"] {
		return s.serveUnattended()
	}
	if f.bools["stats"] {
		if _, given := f.values["tmux-socket"]; given {
			return c.usageError("--stats does not take --tmux-socket", usageServe)
		}
		return s.serveStats()
	}
	gitview.Clean(gitViewRoot(c.env), c.env.now())
	input := c.env.Stdin
	if input == nil {
		input = strings.NewReader("")
	}
	usageProbeCtx, cancelUsageProbes := context.WithCancel(context.Background())
	s.usageProbeCtx = usageProbeCtx
	s.chatSkills.ctx = usageProbeCtx
	conn := proto.NewConn(stdioStream{input, c.stdout}, proto.ConnOptions{
		Handler: s.handle,
		First:   proto.MethodHello,
		Unqueued: func(method string) bool {
			return method == proto.MethodGitChanges || method == proto.MethodGitWorktrees || method == proto.MethodSecretEnvInspect
		},
	})
	err = conn.Run()
	cancelUsageProbes()
	// Mark closed under the same lock used to register workers. Conn also
	// cancels their context, including watches and cleanup, when stdin ends.
	s.mu.Lock()
	s.closed = true
	if s.cancel != nil {
		s.cancel()
	}
	s.mu.Unlock()
	s.stopStandin(nil, "")
	s.stopGitJobs()
	s.stopFSJobs()
	s.stopShellJobs()
	s.workers.Wait()
	if err != nil {
		return c.fail(proto.Errorf(proto.CodeInternalError, "channel B transport failed"))
	}
	return proto.ExitOK
}

// serveState owns the subscriptions and maintenance workers of one connection.
type serveState struct {
	turns          turnsState
	selfStates     agentStateCache
	chatFileLists  chatFilesCache
	roles          roleStore
	chatNow        func() time.Time
	chatDelay      func(context.Context, time.Duration) error
	steerFor       func(kind string, agentPID int) agentSteerState // tests: replaces agentSteer's reading (ADR-0098)
	cli            *cli
	tmux           tmuxRunner
	mu             sync.Mutex
	cancel         context.CancelFunc
	workers        sync.WaitGroup
	closed         bool
	tmuxDone       chan struct{}
	tmuxNudge      chan struct{} // asks the polling goroutine to look now
	portsCancel    context.CancelFunc
	portsDone      chan struct{}
	portsSeen      []proto.Port
	portsFirstSeen map[proto.PortAddress]string
	secretMu       sync.Mutex
	secretEnvMu    sync.Mutex
	logMu          sync.Mutex
	maintenance    bool
	chats          map[string]*chatSubscription
	subagents      map[string]*subagentsSubscription
	swarmBoards    map[string]*swarmBoardSubscription
	statsSubs      map[string]*statsSubscription
	statsSummaries statsSummaryQueue
	watches        map[string]*fileWatch
	nextWatch      int
	sessions       *sessionCache
	standinMu      sync.Mutex
	standin        *standin
	standinSpawns  spawnrules.SpawnState
	standinRoute   chan struct{}
	standinIDs     standinIDs
	spawnMu        sync.Mutex
	spawnProbes    map[string]spawnProbe
	spawnKnown     map[string]proto.SpawnMeta
	spawnLoaded    bool

	unattendedChecking   bool // under mu
	unattendedCheckAgain bool
	statsChecking        bool // under mu

	// Rounds of delegations once settled, and those whose end.json is being
	// written (ADR-0027); under spawnMu.
	delegations      map[string]delegationRound
	delegationEnding map[string]bool
	fsMu             sync.Mutex
	fsJobs           map[string]*fsJob
	fsNext           uint64
	fsConfig         fsRunConfig
	shell            shellJobs
	shellPaths       shellPathCache
	gitMu            sync.Mutex
	gitJobs          map[string]*gitJob
	gitNext          uint64
	loginEnvOnce     sync.Once
	loginEnvReady    chan struct{}
	loginEnv         atomic.Pointer[serveLoginEnv]
	gitEnvLogOnce    sync.Once
	gitWorktreeCache worktreeCache
	gitReads         atomic.Int32
	envGitReads      atomic.Int32
	checkCwds        atomic.Int32
	searchMu         sync.Mutex
	searches         map[string]tmuxSearchCache
	usageProbeCtx    context.Context
	usageProbeMu     sync.Mutex
	usageProbes      map[string]*usageProbeFlight

	chatClaudeCommands chatClaudeCommandCache
	chatSkills         chatSkillCache

	chatSearchLimits     transcriptSearchLimits
	sessionsSearchCancel context.CancelFunc
	sessionsSearchKey    [32]byte
}

func (s *serveState) handle(ctx context.Context, req *proto.Request) (any, error) {
	s.mu.Lock()
	if s.closed {
		s.mu.Unlock()
		return nil, proto.ErrClosed
	}
	s.workers.Add(1)
	s.mu.Unlock()
	defer s.workers.Done()
	switch req.Method {
	case proto.MethodHello:
		var p proto.ServeHelloParams
		if err := req.Decode(&p); err != nil {
			req.CloseAfterReply()
			return nil, err
		}
		if p.Protocol != proto.Version {
			req.CloseAfterReply()
			return nil, proto.Errorf(proto.CodeProtocolMismatch, "incompatible protocol version").With("expected", proto.Version)
		}
		req.AfterReply(func() {
			s.scheduleStatsCheck()
			if !s.maintenance {
				s.startMaintenance(ctx)
				s.startChatInputMaintenance(ctx)
			}
		})
		return s.hello(ctx), nil
	case proto.MethodTmuxSubscribe:
		var p proto.TmuxSubscribeParams
		if err := req.Decode(&p); err != nil {
			return nil, err
		}
		if err := p.Validate(); err != nil {
			return nil, err
		}
		// Retire the old worker before reading the returned baseline.
		s.stopPolling()
		snapshot, err := s.spawnSnapshot(ctx)
		if err != nil {
			return nil, err
		}
		// Polling starts once the snapshot is written, so that no
		// tmux.changed comes before it.
		req.AfterReply(func() {
			s.updateTurns(ctx, snapshot)
			s.startPolling(ctx, req, p.Interval(), snapshot)
		})
		return snapshot, nil
	case proto.MethodLaunchSet:
		var p proto.LaunchSetParams
		if err := decodeMethod(req, &p); err != nil {
			return nil, err
		}
		if p.Coordinator != nil && !utf8.Valid(req.Params) {
			return nil, proto.Errorf(proto.CodeInvalidParams, "invalid coordinator text")
		}
		return s.launchSet(p)
	case proto.MethodLaunchGet:
		var p proto.LaunchGetParams
		if err := decodeMethod(req, &p); err != nil {
			return nil, err
		}
		return s.launchGet(), nil
	case proto.MethodLaunchStart:
		var p proto.LaunchStartParams
		if err := decodeMethod(req, &p); err != nil {
			return nil, err
		}
		result, err := s.launchStart(ctx, p)
		if p.Role != "" {
			outcome := "failed"
			if err == nil {
				outcome = "ok"
			}
			s.logMu.Lock()
			s.writeServeLog(fmt.Sprintf("launch.start agent=%s resume=%t role=%s result=%s", p.Agent, p.Resume != "", p.Role, outcome))
			s.logMu.Unlock()
		}
		if err == nil {
			s.nudgeTmux()
		}
		return result, err
	case proto.MethodTmuxNewSession:
		var p proto.TmuxNewSessionParams
		if err := req.Decode(&p); err != nil {
			return nil, err
		}
		if err := p.Validate(); err != nil {
			return nil, err
		}
		result, err := s.tmux.newSession(ctx, p)
		if err == nil {
			// The agent typed into it reports soon, and the terminal drops a
			// status from a session its snapshot does not hold yet.
			s.nudgeTmux()
		}
		return result, err
	case proto.MethodTmuxKillSession:
		var p proto.TmuxKillSessionParams
		if err := req.Decode(&p); err != nil {
			return nil, err
		}
		if err := p.Validate(); err != nil {
			return nil, err
		}
		if p.ID != "" {
			return nil, s.killSessionIdentity(ctx, p.ID, p.Created)
		}
		return nil, s.tmux.killSession(ctx, p.Name)
	case proto.MethodTmuxRename:
		var p proto.TmuxRenameParams
		if err := req.Decode(&p); err != nil {
			return nil, err
		}
		if err := p.Validate(); err != nil {
			return nil, err
		}
		return s.tmux.renameSession(ctx, p)
	case proto.MethodTmuxSearch:
		var p proto.TmuxSearchParams
		if err := req.Decode(&p); err != nil {
			return nil, err
		}
		if err := p.Validate(); err != nil {
			return nil, err
		}
		return s.tmuxSearch(ctx, p)
	}
	if result, err, handled := s.handleMethods(ctx, req); handled {
		return result, err
	}
	for _, method := range proto.ChannelBMethods {
		if req.Method == method {
			return nil, proto.Errorf(proto.CodeUnsupported, "method is not implemented in this build")
		}
	}
	return nil, proto.Errorf(proto.CodeMethodNotFound, "unknown method")
}

func (s *serveState) stopPolling() {
	s.mu.Lock()
	cancel, done := s.cancel, s.tmuxDone
	s.mu.Unlock()
	if cancel != nil {
		cancel()
	}
	if done != nil {
		<-done
	}
}

func (s *serveState) startPolling(ctx context.Context, req *proto.Request, interval int, initial proto.TmuxSnapshot) {
	s.mu.Lock()
	defer s.mu.Unlock()
	// Conn.Run can finish while a queued handler is still returning.
	if ctx.Err() != nil || s.closed {
		return
	}
	ctx, s.cancel = context.WithCancel(ctx)
	s.workers.Add(1)
	done := make(chan struct{})
	s.tmuxDone = done
	go func() {
		defer s.workers.Done()
		defer close(done)
		last, _ := json.Marshal(initial)
		ticker := time.NewTicker(time.Duration(interval) * time.Millisecond)
		defer ticker.Stop()
		for {
			select {
			case <-ctx.Done():
				return
			case <-ticker.C:
			case <-s.tmuxNudge:
			}
			snapshot, err := s.spawnSnapshot(ctx)
			if ctx.Err() != nil {
				return
			}
			if err != nil {
				s.diagnostic("tmux snapshot failed")
				continue
			}
			next, _ := json.Marshal(snapshot)
			if string(next) != string(last) {
				if err := req.Notify(proto.NotifyTmuxChanged, snapshot); err != nil {
					return
				}
				last = next
			}
			s.updateTurns(ctx, snapshot)
		}
	}()
}

// nudgeTmux makes the polling goroutine look now rather than at its next
// tick. Only that goroutine sends tmux.changed, so that snapshots never go
// back in time. A nudge already waiting is enough, and without a
// subscription this one just waits for it.
func (s *serveState) nudgeTmux() {
	select {
	case s.tmuxNudge <- struct{}{}:
	default:
	}
}

func (s *serveState) hello(ctx context.Context) proto.ServeHelloResult {
	e := s.cli.env
	uid := 0
	if e.Getuid != nil {
		uid = e.Getuid()
	}
	username := e.getenv("USER")
	if e.Username != nil {
		if name, err := e.Username(); err == nil {
			username = name
		}
	}
	hostname := ""
	if e.Hostname != nil {
		hostname, _ = e.Hostname()
	}
	home, _ := e.homeDir()
	tmux := proto.Tool{}
	if out, err := s.tmux.run(ctx, "-V"); err == nil {
		tmux = proto.Tool{Available: true, Version: parseToolVersion(string(out), "tmux ")}
	}
	return proto.ServeHelloResult{
		Protocol: proto.Version, Helper: version.Version, User: username, UID: uid,
		Home: home, Hostname: hostname, Arch: runtime.GOARCH,
		ShmDir: e.shmDir(),
		Tmux:   tmux,
		Git:    toolVersion(ctx, e, "git", "--version", "git version "),
	}
}

func toolVersion(ctx context.Context, e Env, name, arg, prefix string) proto.Tool {
	executable, err := findExecutable(e, name)
	if err != nil {
		return proto.Tool{}
	}
	out, err := runCommand(ctx, executable, arg)
	if err != nil {
		return proto.Tool{}
	}
	return proto.Tool{Available: true, Version: parseToolVersion(string(out), prefix)}
}

func parseToolVersion(output, prefix string) string {
	if !strings.HasPrefix(output, prefix) {
		return ""
	}
	fields := strings.Fields(strings.TrimPrefix(output, prefix))
	if len(fields) == 0 {
		return ""
	}
	return fields[0]
}
