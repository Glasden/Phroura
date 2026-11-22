package helper

import (
	"context"
	"os"
	"os/exec"
	"os/signal"
	"syscall"
	"time"

	"phroura/internal/proto"
	"phroura/internal/version"
)

func (s *serveState) serveUnattended() int {
	ctx, stop := signal.NotifyContext(context.Background(), syscall.SIGTERM, syscall.SIGINT)
	defer stop()
	return s.runUnattended(ctx)
}

func (s *serveState) runUnattended(ctx context.Context) int {
	if s.unattendedDisabled() {
		return proto.ExitOK
	}
	s.standinMu.Lock()
	st, err := s.openStandinLocked(ctx, nil, true)
	s.standinMu.Unlock()
	if err != nil {
		s.writeServeLog("could not listen for unattended spawns")
		return proto.ExitError
	}
	st.run(nil)
	s.mu.Lock()
	s.closed = true
	s.mu.Unlock()
	s.workers.Wait()
	return proto.ExitOK
}

// unattendedCheckTimeout bounds one check. It does not follow the request's
// connection: the device that just published may be gone a moment later,
// which is when the stand-in is needed (ADR-0097).
const unattendedCheckTimeout = 10 * time.Second

func (s *serveState) scheduleUnattendedCheck() {
	if s.cli.env.startUnattended == nil {
		return
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.closed {
		return
	}
	if s.unattendedChecking {
		s.unattendedCheckAgain = true
		return
	}
	s.unattendedChecking = true
	s.workers.Add(1)
	go func() {
		defer s.workers.Done()
		for {
			ctx, cancel := context.WithTimeout(context.Background(), unattendedCheckTimeout)
			s.checkUnattended(ctx)
			cancel()
			s.mu.Lock()
			again := s.unattendedCheckAgain && !s.closed
			s.unattendedChecking = again
			s.unattendedCheckAgain = false
			s.mu.Unlock()
			if !again {
				return
			}
		}
	}()
}

func (s *serveState) unattendedDisabled() bool {
	file, err := s.readPublishedPresets()
	return err != nil || unattendedOffIn(file)
}

func (s *serveState) checkUnattended(ctx context.Context) {
	if s.unattendedDisabled() {
		s.removeDisabledUnattended()
		return
	}
	sock, err := defaultSocketPath(s.cli.env, unattendedSocketName)
	if err != nil {
		return // the presets file could not have been read without a home
	}
	if token, err := readToken(unattendedClientTokenPath(sock)); err == nil {
		origin := proto.Origin{PID: os.Getpid(), Via: proto.ViaCLI}
		if peer, err := connectChannelA(ctx, sock, token, origin, false, nil); err == nil {
			same := peer.hello.Terminal == version.Version
			peer.close()
			if same {
				return
			}
		}
	}
	if ctx.Err() != nil {
		return
	}
	if s.unattendedDisabled() {
		s.removeDisabledUnattended()
		return
	}
	if err := s.cli.env.startUnattended(s.cli.env, s.tmux.socket); err != nil {
		s.logMu.Lock()
		defer s.logMu.Unlock()
		s.writeServeLog("could not start unattended serve")
	}
}

func (s *serveState) removeDisabledUnattended() {
	config, err := s.cli.launchDir(false)
	if err != nil {
		return
	}
	defer config.Close()
	// Keep a concurrent presets.set from re-enabling the stand-in mid-removal.
	if err := config.lock(); err != nil || !s.unattendedDisabled() {
		return
	}
	dir, err := s.cli.standinRunDir(false)
	if err != nil {
		return
	}
	defer dir.Close()
	// Serialize with socket publication and inode-checked listener cleanup.
	if err := (&launchDirectory{File: dir.File}).lock(); err != nil {
		return
	}
	_ = syscall.Unlinkat(int(dir.Fd()), unattendedSocketName)
	_ = syscall.Unlinkat(int(dir.Fd()), unattendedTokenName)
}

func startUnattended(env Env, tmuxSocket string) error {
	args := []string{"serve", "--unattended"}
	if tmuxSocket != "" {
		args = append(args, "--tmux-socket", tmuxSocket)
	}
	// This still names the running executable after a helper deployment replaces it.
	cmd := exec.Command("/proc/self/exe", args...)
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
	// The child outlives this SSH connection. Serve must never wait for it to exit.
	go func() { _ = cmd.Wait() }()
	return nil
}
