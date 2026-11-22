package helper

import (
	"context"
	"net"
	"os"
	"sync"
	"sync/atomic"
	"time"

	"phroura/internal/proto"
)

const (
	phoneTokenName       = "phone.token"
	phoneSocketName      = "phone.sock"
	unattendedTokenName  = "unattended.token"
	unattendedSocketName = "unattended.sock"
	standinIdle          = 5 * time.Second
	standinSweep         = 2 * time.Second
	standinRequestTTL    = 10 * time.Minute
	maxStandinConns      = 64
)

type standinSocket struct {
	listener  *net.UnixListener
	name      string
	tokenName string
	info      os.FileInfo
	dir       *os.File
	token     string
}

func (sock *standinSocket) current() bool {
	info, err := os.Lstat(sock.name)
	return err == nil && os.SameFile(sock.info, info)
}

type standin struct {
	serve      *serveState
	socket     *standinSocket
	ctx        context.Context // cancelled when this stand-in stops or channel B closes
	cancel     context.CancelFunc
	chanB      context.Context // notifications still reach the phone after a stop
	notify     *proto.Request
	stopped    chan struct{}
	unattended bool
	closing    atomic.Bool // an unattended stand-in on its way out refuses hellos

	mu          sync.Mutex
	accept      proto.SpawnsAcceptParams
	requests    map[string]*standinRequest
	presetReads map[standinSource][]time.Time
	// Route serialization prevents a stale snapshot from retiring a launch reservation.
	route chan struct{}
}

func (s *serveState) spawnsAccept(ctx context.Context, req *proto.Request, p proto.SpawnsAcceptParams) (any, error) {
	if err := p.Validate(); err != nil {
		return nil, err
	}
	tokens := s.cli.publishedChannelTokens()
	if tokens.contains(standinJSON(p)) {
		return nil, proto.Errorf(proto.CodeInvalidParams, "spawn settings contain protected channel data")
	}
	s.standinMu.Lock()
	defer s.standinMu.Unlock()
	if previous := s.standin; previous != nil {
		previous.mu.Lock()
		owned := previous.socket.current()
		if owned {
			previous.accept = p
		}
		previous.mu.Unlock()
		if owned {
			return proto.SpawnsAcceptResult{Listening: true}, nil
		}
		s.stopStandinLocked(previous, "replaced")
	}
	st, err := s.openStandinLocked(ctx, req, false)
	if err != nil {
		return nil, proto.Errorf(proto.CodeInternalError, "could not listen for phone spawns")
	}
	st.accept = p
	ready := make(chan struct{})
	req.AfterReply(func() { close(ready) })
	if !s.worker(ctx, func() { st.run(ready) }) {
		s.stopStandinLocked(st, "")
		return nil, proto.ErrClosed
	}
	return proto.SpawnsAcceptResult{Listening: true}, nil
}

func (s *serveState) openStandinLocked(ctx context.Context, notify *proto.Request, unattended bool) (*standin, error) {
	socketName, tokenName := phoneSocketName, phoneTokenName
	if unattended {
		socketName, tokenName = unattendedSocketName, unattendedTokenName
	}
	socket, err := s.cli.openStandinSocket(socketName, tokenName)
	if err != nil {
		return nil, err
	}
	if s.standinRoute == nil {
		s.standinRoute = make(chan struct{}, 1)
	}
	standinCtx, cancel := context.WithCancel(ctx)
	st := &standin{
		serve: s, socket: socket, ctx: standinCtx, cancel: cancel, chanB: ctx, notify: notify, stopped: make(chan struct{}), unattended: unattended,
		requests: make(map[string]*standinRequest), presetReads: make(map[standinSource][]time.Time), route: s.standinRoute,
	}
	s.standin = st
	return st, nil
}

func (s *serveState) spawnsStop(_ context.Context, _ *proto.Request, _ proto.SpawnsStopParams) (any, error) {
	s.stopStandin(nil, "")
	return proto.SpawnsStopResult{}, nil
}

// expected limits asynchronous cleanup to the listener that initiated it.
func (s *serveState) stopStandin(expected *standin, reason string) {
	s.standinMu.Lock()
	defer s.standinMu.Unlock()
	if current := s.standin; current != nil && (expected == nil || expected == current) {
		s.stopStandinLocked(current, reason)
	}
}

func (s *serveState) stopStandinLocked(st *standin, reason string) {
	st.mu.Lock()
	defer st.mu.Unlock()
	s.standin = nil
	// Cancel first: a launch that has not started yet must not start.
	close(st.stopped)
	st.cancel()
	st.socket.close()
	st.accept = proto.SpawnsAcceptParams{}
	for _, r := range st.requests {
		if r.waiting() {
			st.finishLocked(r, nil, cancelledSpawn("cancelled"), proto.SpawnEndedReasonCancelled)
		}
	}
	if reason != "" && st.notify != nil && st.chanB.Err() == nil {
		_ = st.notify.Notify(proto.NotifySpawnsState, proto.SpawnsStateParams{Reason: reason})
	}
}

func (st *standin) run(ready <-chan struct{}) {
	if ready != nil {
		select {
		case <-st.ctx.Done():
			st.serve.stopStandin(st, "")
			return
		case <-st.stopped:
			return
		case <-ready:
		}
	}
	if !st.unattended {
		st.serve.cli.cleanSpawnClaims()
	}
	acceptDone := make(chan struct{})
	go func() {
		defer close(acceptDone)
		open := make(chan struct{}, maxStandinConns)
		for {
			nc, err := st.socket.listener.AcceptUnix()
			if err != nil {
				return
			}
			select {
			case open <- struct{}{}:
			default:
				nc.Close()
				continue
			}
			if !st.serve.worker(st.ctx, func() {
				defer func() { <-open }()
				st.serveConn(nc)
			}) {
				nc.Close()
				return
			}
		}
	}()
	defer func() { <-acceptDone }()
	ticker := time.NewTicker(standinSweep)
	defer ticker.Stop()
	for {
		select {
		case <-st.ctx.Done():
			st.serve.stopStandin(st, "")
			return
		case <-st.stopped:
			return
		case <-acceptDone:
			st.serve.stopStandin(st, "failed")
			return
		case <-ticker.C:
			if !st.socket.current() {
				st.serve.stopStandin(st, "replaced")
				return
			}
			if !st.unattended {
				st.reconcileRequests()
			} else if st.turnedOff() {
				// Turned off while it ran, or just before it listened: the
				// serve that removed the socket may have run first (§5.9).
				st.serve.stopStandin(st, "")
				return
			}
		}
	}
}
