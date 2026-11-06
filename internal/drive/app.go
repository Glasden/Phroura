package drive

import (
	"bufio"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync"
	"time"
)

// Options configures a fresh application process.
type Options struct {
	Args    []string
	Env     []string
	Dir     string
	LogPath string
	// Ready is the time allowed for the socket and a window; zero means 30s.
	Ready time.Duration
}

// App owns a process, its automation client and its collected output.
type App struct {
	cmd    *exec.Cmd
	client *Client
	dir    string
	exited chan struct{}

	mu       sync.Mutex
	lines    []string
	changed  chan struct{}
	waitErr  error
	logErr   error
	closeMu  sync.Mutex
	closed   bool
	closeErr error
}

// Start launches exe with a private automation socket and waits for a window.
// A failed start cleans up the process and includes its last output lines.
func Start(exe string, opt Options) (*App, error) {
	if opt.Ready == 0 {
		opt.Ready = 30 * time.Second
	}
	dir, err := os.MkdirTemp("", "drive-")
	if err != nil {
		return nil, err
	}
	sock := filepath.Join(dir, "a.sock")
	a := &App{dir: dir, exited: make(chan struct{}), changed: make(chan struct{})}
	var log *os.File
	if opt.LogPath != "" {
		log, err = os.Create(opt.LogPath)
		if err != nil {
			os.RemoveAll(dir)
			return nil, err
		}
	}
	r, w, err := os.Pipe()
	if err != nil {
		if log != nil {
			log.Close()
		}
		os.RemoveAll(dir)
		return nil, err
	}
	a.cmd = exec.Command(exe, opt.Args...)
	a.cmd.Dir = opt.Dir
	// Filter both inherited and supplied variables. Windows environment names
	// are case insensitive; EqualFold also handles mixed-case inherited names.
	for _, entry := range append(os.Environ(), opt.Env...) {
		name, _, _ := strings.Cut(entry, "=")
		if !strings.EqualFold(name, "MYGO_AUTOMATION") {
			a.cmd.Env = append(a.cmd.Env, entry)
		}
	}
	a.cmd.Env = append(a.cmd.Env, "MYGO_AUTOMATION="+sock)
	// Both streams use the same OS pipe, preserving the order of their writes.
	a.cmd.Stdout, a.cmd.Stderr = w, w
	if err := a.cmd.Start(); err != nil {
		r.Close()
		w.Close()
		if log != nil {
			log.Close()
		}
		os.RemoveAll(dir)
		return nil, err
	}
	w.Close()
	outputDone := make(chan struct{})
	go func() {
		defer close(outputDone)
		defer r.Close()
		reader := bufio.NewReader(r)
		for {
			line, readErr := reader.ReadString('\n')
			if len(line) > 0 {
				if log != nil {
					if _, err := io.WriteString(log, line); err != nil && a.logErr == nil {
						a.logErr = err
					}
				}
				a.mu.Lock()
				a.lines = append(a.lines, strings.TrimSuffix(strings.TrimSuffix(line, "\n"), "\r"))
				close(a.changed)
				a.changed = make(chan struct{})
				a.mu.Unlock()
			}
			if readErr != nil {
				break
			}
		}
		if log != nil {
			if err := log.Close(); a.logErr == nil {
				a.logErr = err
			}
		}
	}()
	go func() {
		a.waitErr = a.cmd.Wait()
		// A descendant may inherit the output pipe. Drain final output, but do
		// not let a descendant keep Exited or Close blocked indefinitely.
		drain := time.AfterFunc(time.Second, func() { r.Close() })
		<-outputDone
		drain.Stop()
		close(a.exited)
	}()

	deadline := time.Now().Add(opt.Ready)
	c, err := dialUntil(sock, deadline, a.exited)
	if err == nil {
		a.client = c
		// windows can block before mygo's main loop is ready. Bound that RPC
		// too, and interrupt it immediately if the process exits.
		c.conn.SetDeadline(deadline)
		readyDone := make(chan struct{})
		go func() {
			select {
			case <-a.exited:
				c.Close()
			case <-readyDone:
			}
		}()
		err = a.waitWindow(deadline)
		close(readyDone)
		if err == nil {
			err = c.conn.SetDeadline(time.Time{})
		}
	}
	if err != nil {
		cleanupErr := a.Close(time.Second)
		lines := a.Lines()
		return nil, fmt.Errorf("start %s: %w; cleanup: %v; last output: %q", exe, err, cleanupErr, lines[max(0, len(lines)-10):])
	}
	return a, nil
}

func (a *App) waitWindow(deadline time.Time) error {
	for {
		windows, err := a.client.Windows()
		if err == nil && len(windows) > 0 {
			return nil
		}
		var protocolError *Error
		if err != nil && !errors.As(err, &protocolError) {
			return err
		}
		if !time.Now().Before(deadline) {
			return errors.New("timeout waiting for an automation window")
		}
		timer := time.NewTimer(min(100*time.Millisecond, time.Until(deadline)))
		select {
		case <-a.exited:
			timer.Stop()
			return errors.New("app exited before opening an automation window")
		case <-timer.C:
		}
	}
}

// Client returns the application's automation client.
func (a *App) Client() *Client { return a.client }

// Lines returns a copy of the combined stdout and stderr lines seen so far.
func (a *App) Lines() []string {
	a.mu.Lock()
	defer a.mu.Unlock()
	return append([]string(nil), a.lines...)
}

// Mark returns the next line index, for use as WaitLog's since argument.
func (a *App) Mark() int {
	a.mu.Lock()
	defer a.mu.Unlock()
	return len(a.lines)
}

// WaitLog finds the first line at or after since containing substr. It wakes
// on new output, and fails early once the process and its output have ended.
func (a *App) WaitLog(since int, substr string, timeout time.Duration) (string, error) {
	if since < 0 {
		return "", fmt.Errorf("negative log index %d", since)
	}
	timer := time.NewTimer(timeout)
	defer timer.Stop()
	for {
		a.mu.Lock()
		for since < len(a.lines) {
			line := a.lines[since]
			since++
			if strings.Contains(line, substr) {
				a.mu.Unlock()
				return line, nil
			}
		}
		changed := a.changed
		a.mu.Unlock()
		select {
		case <-a.exited:
			// Recheck after observing exit so final lines cannot be missed.
			lines := a.Lines()
			for ; since < len(lines); since++ {
				if strings.Contains(lines[since], substr) {
					return lines[since], nil
				}
			}
			return "", fmt.Errorf("app exited while waiting for log %q (exit: %v); last output: %q", substr, a.waitErr, lines[max(0, len(lines)-10):])
		case <-timer.C:
			return "", fmt.Errorf("timeout waiting for log %q after %v", substr, timeout)
		case <-changed:
		}
	}
}

// Exited closes after the process exits and its final output is collected.
func (a *App) Exited() <-chan struct{} { return a.exited }

// RequestClose asks the process's showing windows to close, as their close
// button does, and does not wait: they may ask the user first, or refuse.
func (a *App) RequestClose() error { return closeProcess(a.cmd.Process) }

// Close requests a graceful shutdown, then kills the process if timeout
// elapses. Any exit code counts as a normal exit. Repeated calls return the
// original result; the client and private socket directory are cleaned up.
func (a *App) Close(timeout time.Duration) error {
	a.closeMu.Lock()
	defer a.closeMu.Unlock()
	if a.closed {
		return a.closeErr
	}
	a.closed = true
	select {
	case <-a.exited:
	default:
		signalErr := closeProcess(a.cmd.Process)
		timer := time.NewTimer(timeout)
		select {
		case <-a.exited:
			timer.Stop()
		case <-timer.C:
			// Prefer an exit that raced the timer to reporting a forced kill.
			select {
			case <-a.exited:
			default:
				killErr := a.cmd.Process.Kill()
				if !errors.Is(killErr, os.ErrProcessDone) {
					a.closeErr = fmt.Errorf("app did not exit within %v; killed (close: %v, kill: %v)", timeout, signalErr, killErr)
				}
				<-a.exited
			}
		}
	}
	if a.client != nil {
		a.client.Close()
	}
	a.closeErr = errors.Join(a.closeErr, a.logErr, os.RemoveAll(a.dir))
	return a.closeErr
}
