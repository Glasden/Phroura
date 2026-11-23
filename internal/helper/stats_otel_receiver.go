package helper

import (
	"context"
	"io"
	"log"
	"net"
	"net/http"
	"os"
	"path"
	"sync"
	"sync/atomic"
	"time"

	"phroura/internal/proto"
)

const (
	statsOTelRetry            = 5 * time.Second
	statsOTelCoverageInterval = 5 * time.Minute
	statsOTelCoverageTimeout  = time.Second
	statsOTelMaxConnections   = 16
)

// All lifecycle methods run on the process's event loop. The published
// status and the HTTP handlers can be read concurrently by their peers.
type statsOTelReceiver struct {
	serve       *serveState
	dir         *statsDirectory
	state       *atomic.Pointer[proto.StatsHelloOTel]
	file        os.FileInfo
	config      proto.StatsOTelConfig
	server      *http.Server
	listener    net.Listener
	serverDone  chan struct{}
	writes      *statsOTelWrites
	retry       *time.Timer
	retryC      <-chan time.Time
	pulse       *time.Ticker
	pulseC      <-chan time.Time
	bindLogged  bool
	limitLogged sync.Once
	drain       sync.WaitGroup
}

func (r *statsOTelReceiver) refresh() {
	name := path.Base(proto.StatsOTelFile)
	info, err := os.Lstat(path.Join(r.dir.name(), name))
	if err != nil && r.file == nil {
		return
	}
	if info != nil && r.file != nil && os.SameFile(r.file, info) &&
		r.file.ModTime().Equal(info.ModTime()) && r.file.Mode() == info.Mode() &&
		processOwnedBy(r.file, r.serve.cli.env) == processOwnedBy(info, r.serve.cli.env) {
		return
	}
	r.stopServer()
	r.stopRetry()
	r.file, r.config, r.bindLogged = info, proto.StatsOTelConfig{}, false
	r.state.Store(nil)
	if err != nil {
		return
	}
	var config proto.StatsOTelConfig
	if err := statsReadJSON(r.dir, name, statsOTelConfigLimit, &config); err != nil || config.Validate() != nil {
		r.serve.statsLog("stats receiver configuration is invalid")
		return
	}
	r.config = config
	r.start()
}

func (r *statsOTelReceiver) start() {
	if r.config.Port == 0 {
		return
	}
	tcp, err := listenLoopback(r.config.Port)
	if err != nil {
		if !r.bindLogged {
			r.serve.statsLog("stats receiver could not bind its loopback port")
			r.bindLogged = true
		}
		r.state.Store(&proto.StatsHelloOTel{Port: r.config.Port})
		r.scheduleRetry()
		return
	}
	r.bindLogged = false
	listener := &statsOTelListener{
		Listener: tcp,
		open:     make(chan struct{}, statsOTelMaxConnections),
		closed:   make(chan struct{}),
	}
	writeCtx, cancelWrites := context.WithCancel(context.Background())
	writes := &statsOTelWrites{
		write:  writeStatsOTel(writeCtx, r.dir, r.serve.statsLog, &r.limitLogged),
		cancel: cancelWrites,
	}
	server := &http.Server{
		Handler:           statsOTelHandler(r.config.Token, writes.append),
		ReadHeaderTimeout: statsOTelTimeout,
		ReadTimeout:       statsOTelTimeout,
		WriteTimeout:      statsOTelTimeout,
		IdleTimeout:       statsOTelTimeout,
		ErrorLog:          log.New(io.Discard, "", 0),
	}
	done := make(chan struct{})
	r.server, r.listener, r.serverDone, r.writes = server, listener, done, writes
	r.state.Store(&proto.StatsHelloOTel{Port: r.config.Port, Listening: true})
	go func() {
		defer close(done)
		_ = server.Serve(listener)
	}()
	r.mark(true)
	r.pulse = time.NewTicker(statsOTelCoverageInterval)
	r.pulseC = r.pulse.C
}

func (r *statsOTelReceiver) mark(up bool) {
	ctx, cancel := context.WithTimeout(context.Background(), statsOTelCoverageTimeout)
	defer cancel()
	if err := appendStatsCoverage(ctx, r.dir, r.serve.cli.env.now(), up); err != nil {
		if !up {
			r.serve.statsLog("stats receiver could not write offline coverage")
			return
		}
		r.serve.statsLog("stats receiver could not write coverage")
	}
}

func (r *statsOTelReceiver) scheduleRetry() {
	r.stopRetry()
	r.retry = time.NewTimer(statsOTelRetry)
	r.retryC = r.retry.C
}

func (r *statsOTelReceiver) stopRetry() {
	if r.retry != nil {
		r.retry.Stop()
		r.retry, r.retryC = nil, nil
	}
}

func (r *statsOTelReceiver) exited() <-chan struct{} { return r.serverDone }

func (r *statsOTelReceiver) stopServer() {
	if r.server == nil {
		return
	}
	r.pulse.Stop()
	r.pulse, r.pulseC = nil, nil
	server, listener, done, writes := r.server, r.listener, r.serverDone, r.writes
	r.server, r.listener, r.serverDone, r.writes = nil, nil, nil, nil
	listener.Close()
	// Close keep-alive connections as well. A handler that already holds
	// the ledger lock can finish, but a waiting handler must give it up.
	_ = server.Close()
	writes.cancel()
	r.state.Store(&proto.StatsHelloOTel{Port: r.config.Port})
	r.mark(false)
	r.drain.Go(func() {
		<-done
		writes.stop()
	})
}

func (r *statsOTelReceiver) stop() {
	r.stopRetry()
	r.stopServer()
	r.drain.Wait()
}

// Wait for writes that have entered the ledger before closing the directory.
type statsOTelWrites struct {
	cancel  context.CancelFunc
	write   func([]proto.StatsLedgerLine)
	mu      sync.Mutex
	stopped bool
	work    sync.WaitGroup
}

// When all slots are occupied, leave subsequent connections in the TCP
// accept queue. Closing the listener also wakes an Accept waiting for a slot.
type statsOTelListener struct {
	net.Listener
	open, closed chan struct{}
	closeOnce    sync.Once
}

func (l *statsOTelListener) Accept() (net.Conn, error) {
	select {
	case l.open <- struct{}{}:
	case <-l.closed:
		return nil, net.ErrClosed
	}
	conn, err := l.Listener.Accept()
	if err != nil {
		<-l.open
		return nil, err
	}
	return &statsOTelConn{Conn: conn, release: sync.OnceFunc(func() { <-l.open })}, nil
}

func (l *statsOTelListener) Close() error {
	var err error
	l.closeOnce.Do(func() {
		close(l.closed)
		err = l.Listener.Close()
	})
	return err
}

type statsOTelConn struct {
	net.Conn
	release func()
}

func (c *statsOTelConn) Close() error {
	err := c.Conn.Close()
	c.release()
	return err
}

func (w *statsOTelWrites) append(rows []proto.StatsLedgerLine) {
	w.mu.Lock()
	if w.stopped {
		w.mu.Unlock()
		return
	}
	w.work.Add(1)
	w.mu.Unlock()
	defer w.work.Done()
	w.write(rows)
}

func (w *statsOTelWrites) stop() {
	w.mu.Lock()
	w.stopped = true
	w.mu.Unlock()
	w.work.Wait()
}
