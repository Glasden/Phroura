package helper

import (
	"context"
	"errors"
	"io"
	"net"
	"os"
	"os/exec"
	"os/signal"
	"path"
	"strings"
	"sync"
	"sync/atomic"
	"syscall"
	"time"

	"phroura/internal/proto"
	"phroura/internal/version"
)

const statsCheckTimeout = 10 * time.Second

func (s *serveState) serveStats() int {
	ctx, stop := signal.NotifyContext(context.Background(), syscall.SIGHUP, syscall.SIGTERM, syscall.SIGINT)
	defer stop()
	return s.runStats(ctx)
}

func (s *serveState) runStats(ctx context.Context) int {
	run, err := s.cli.standinRunDir(true)
	if err != nil {
		s.statsLog("stats run directory is unavailable")
		return proto.ExitError
	}
	run.Close()
	dir, err := s.cli.openStatsDir(true)
	if err != nil {
		s.statsLog("stats directory is unavailable")
		return proto.ExitError
	}
	defer dir.Close()
	socket, err := s.cli.publishStandinSocket(path.Base(proto.StatsSocketFile), path.Base(proto.StatsTokenFile), func() bool {
		probe, cancel := context.WithTimeout(ctx, statsCheckTimeout)
		defer cancel()
		return s.cli.statsPeerCurrent(probe) || ctx.Err() != nil
	})
	if err != nil {
		s.statsLog("could not listen on the stats socket")
		return proto.ExitError
	}
	if socket == nil {
		return proto.ExitOK
	}
	ctx, cancel := context.WithCancel(ctx)
	proc := &statsProcess{ctx: ctx, socket: socket}
	proc.scanner = statsScanner{ctx: ctx, serve: s, dir: dir, compact: make(chan struct{}, 1)}
	compactDone := make(chan struct{})
	go func() {
		defer close(compactDone)
		for {
			select {
			case <-ctx.Done():
				return
			case <-proc.scanner.compact:
				if err := compactStatsMonths(ctx, dir, s.cli.env.now()); err != nil && ctx.Err() == nil {
					s.statsLog("stats could not compress a past month")
				}
			}
		}
	}()
	receiver := statsOTelReceiver{serve: s, dir: dir, state: &proc.otel}

	acceptDone := make(chan struct{})
	var peers sync.WaitGroup
	go func() {
		defer close(acceptDone)
		open := make(chan struct{}, maxStandinConns)
		for {
			nc, err := socket.listener.AcceptUnix()
			if err != nil {
				return
			}
			select {
			case open <- struct{}{}:
				peers.Go(func() {
					defer func() { <-open }()
					proc.serveConn(nc)
				})
			default:
				nc.Close()
			}
		}
	}()

	sweep := time.NewTicker(standinSweep)
	defer sweep.Stop()
	scans := time.NewTicker(statsScanInterval)
	defer scans.Stop()
	proc.scanner.trigger()
	exit := proto.ExitOK
	defer func() {
		cancel()
		receiver.stop()
		socket.close()
		<-acceptDone
		peers.Wait()
		proc.scanner.stop()
		<-compactDone
	}()
	receiver.refresh()
	for {
		select {
		case <-ctx.Done():
			return exit
		case <-acceptDone:
			if ctx.Err() == nil {
				s.statsLog("stats socket stopped accepting connections")
				exit = proto.ExitError
			}
			return exit
		case <-sweep.C:
			if !socket.current() {
				return exit
			}
			receiver.refresh()
		case <-receiver.retryC:
			receiver.retryC = nil
			receiver.start()
		case <-receiver.exited():
			receiver.stopServer()
			s.statsLog("stats receiver stopped listening")
			receiver.scheduleRetry()
		case <-scans.C:
			proc.scanner.trigger()
		case <-receiver.pulseC:
			if receiver.server != nil {
				receiver.mark(true)
			}
		}
	}
}

type statsProcess struct {
	ctx     context.Context
	socket  *standinSocket
	scanner statsScanner
	otel    atomic.Pointer[proto.StatsHelloOTel]
}

func (p *statsProcess) serveConn(nc *net.UnixConn) {
	defer nc.Close()
	stop := context.AfterFunc(p.ctx, func() { nc.Close() })
	defer stop()
	_ = nc.SetReadDeadline(time.Now().Add(standinIdle))
	helloed := false
	conn := proto.NewConn(standinStream{nc}, proto.ConnOptions{
		First: proto.MethodHello,
		Handler: func(ctx context.Context, req *proto.Request) (any, error) {
			if p.ctx.Err() != nil || ctx.Err() != nil {
				return nil, proto.ErrClosed
			}
			_ = nc.SetReadDeadline(time.Time{})
			defer func() { _ = nc.SetReadDeadline(time.Now().Add(standinIdle)) }()
			if !helloed && req.Method != proto.MethodHello {
				req.CloseAfterReply()
				return nil, proto.Errorf(proto.CodeUnauthorized, "send hello first")
			}
			switch req.Method {
			case proto.MethodHello:
				if helloed {
					return nil, proto.Errorf(proto.CodeInvalidRequest, "hello was already sent")
				}
				var hello proto.StatsHelloParams
				if err := req.Decode(&hello); err != nil {
					req.CloseAfterReply()
					return nil, proto.Errorf(proto.CodeInvalidParams, "invalid stats hello")
				}
				if !statsTokenMatches(hello.Token, p.socket.token) {
					req.CloseAfterReply()
					return nil, proto.Errorf(proto.CodeUnauthorized, "bad token")
				}
				if hello.Protocol != proto.Version {
					req.CloseAfterReply()
					return nil, proto.Errorf(proto.CodeProtocolMismatch, "incompatible protocol version").With("expected", proto.Version)
				}
				if err := hello.Validate(); err != nil {
					req.CloseAfterReply()
					return nil, err
				}
				helloed = true
				return proto.StatsHelloResult{Protocol: proto.Version, Helper: version.Version, OTel: p.otel.Load()}, nil
			case proto.MethodStatsScan:
				var params proto.StatsScanParams
				if err := req.Decode(&params); err != nil {
					return nil, proto.Errorf(proto.CodeInvalidParams, "invalid stats scan parameters")
				}
				if run := p.scanner.trigger(); run != nil {
					wait, cancel := context.WithTimeout(ctx, statsScanTimeout)
					defer cancel()
					select {
					case <-run.done:
						if run.err == nil {
							return run.result, nil
						}
					case <-wait.Done():
					}
				}
				return nil, proto.Errorf(proto.CodeNotReady, "stats scan has not completed")
			default:
				return nil, proto.Errorf(proto.CodeMethodNotFound, "unknown method")
			}
		},
	})
	_ = conn.Run()
}

func (s *serveState) scheduleStatsCheck() {
	if s.cli.env.startStats == nil {
		return
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.closed || s.statsChecking {
		return
	}
	s.statsChecking = true
	s.workers.Go(func() {
		defer func() {
			s.mu.Lock()
			s.statsChecking = false
			s.mu.Unlock()
		}()
		ctx, cancel := context.WithTimeout(context.Background(), statsCheckTimeout)
		defer cancel()
		if s.cli.statsPeerCurrent(ctx) {
			return
		}
		if err := s.cli.env.startStats(s.cli.env); err != nil {
			s.statsLog("could not start stats serve")
		}
	})
}

var errStatsUnavailable = errors.New("stats process is unavailable")

func (c *cli) statsPeerCurrent(ctx context.Context) bool {
	peer, hello, err := c.connectStats(ctx)
	if err != nil {
		return false
	}
	peer.Close()
	return hello.Helper == version.Version
}

func (c *cli) connectStats(ctx context.Context) (*proto.Conn, proto.StatsHelloResult, error) {
	var hello proto.StatsHelloResult
	dir, err := c.standinRunDir(false)
	if err != nil {
		return nil, hello, errStatsUnavailable
	}
	defer dir.Close()
	f, err := dir.open(path.Base(proto.StatsTokenFile))
	if err != nil {
		return nil, hello, errStatsUnavailable
	}
	b, err := io.ReadAll(io.LimitReader(f, proto.StatsOTelTokenLen+1))
	f.Close()
	if err != nil || len(b) != proto.StatsOTelTokenLen {
		return nil, hello, errStatsUnavailable
	}
	name := path.Join(fdPath(dir.File), path.Base(proto.StatsSocketFile))
	info, err := os.Lstat(name)
	if err != nil || info.Mode() != os.ModeSocket|0600 || !processOwnedBy(info, c.env) {
		return nil, hello, errStatsUnavailable
	}
	nc, err := (&net.Dialer{}).DialContext(ctx, "unix", name)
	if err != nil {
		return nil, hello, errStatsUnavailable
	}
	conn := proto.NewConn(nc, proto.ConnOptions{})
	go func() { _ = conn.Run() }()
	stop := context.AfterFunc(ctx, func() { conn.Close() })
	defer stop()
	params := proto.StatsHelloParams{Protocol: proto.Version, Helper: version.Version, Token: string(b)}
	if err := conn.Call(ctx, proto.MethodHello, params, &hello); err != nil || hello.Validate() != nil || hello.Protocol != proto.Version {
		conn.Close()
		return nil, proto.StatsHelloResult{}, errStatsUnavailable
	}
	return conn, hello, nil
}

func startStats(env Env) error {
	// Main is also used by the test re-exec harness. Run's normal test
	// environment has no launcher, and a go test binary must never launch itself.
	if strings.HasSuffix(os.Args[0], ".test") {
		return errors.ErrUnsupported
	}
	cmd := exec.Command("/proc/self/exe", "serve", proto.ServeStats)
	cmd.SysProcAttr = &syscall.SysProcAttr{Setsid: true}
	if env.Environ != nil {
		cmd.Env = env.Environ()
	}
	devNull, err := os.OpenFile(os.DevNull, os.O_RDWR, 0)
	if err != nil {
		return err
	}
	defer devNull.Close()
	cmd.Stdin, cmd.Stdout, cmd.Stderr = devNull, devNull, devNull
	if err := cmd.Start(); err != nil {
		return err
	}
	go func() { _ = cmd.Wait() }()
	return nil
}
