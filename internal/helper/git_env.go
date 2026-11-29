package helper

import (
	"bytes"
	"context"
	"crypto/rand"
	"encoding/hex"
	"io"
	"os"
	"os/exec"
	"path"
	"strings"
	"time"

	"phroura/internal/proto"
)

const gitEnvCommand = "__env"
const gitEnvExe = "PHROURA_ENV_EXE"
const gitEnvMark = "PHROURA_ENV_MARK"
const gitEnvResolving = "PHROURA_RESOLVING_ENVIRONMENT"

var loginEnvTimeout = 10 * time.Second
var loginEnvGrace = time.Second

func (c *cli) dumpGitEnv() int {
	var b bytes.Buffer
	b.WriteString("BEGIN:" + c.env.getenv(gitEnvMark) + "\x00")
	if c.env.Environ != nil {
		for _, kv := range c.env.Environ() {
			b.WriteString(kv)
			b.WriteByte(0)
		}
	}
	b.WriteString("END:" + c.env.getenv(gitEnvMark) + "\n")
	_, _ = c.stdout.Write(b.Bytes())
	return proto.ExitOK
}
func cleanLoginEnv(env []string) []string {
	out := make([]string, 0, len(env))
	for _, kv := range env {
		key, _, ok := strings.Cut(kv, "=")
		if !ok || key == "" {
			continue
		}
		switch key {
		case "PWD", "OLDPWD", "SHLVL", "_", gitEnvExe, gitEnvMark, gitEnvResolving:
			continue
		}
		out = append(out, kv)
	}
	return out
}
func gitWriteEnv(env []string) []string {
	out := make([]string, 0, len(env)+3)
	for _, kv := range env {
		key, _, _ := strings.Cut(kv, "=")
		switch key {
		case "GIT_DIR", "GIT_WORK_TREE", "GIT_INDEX_FILE", "GIT_OBJECT_DIRECTORY", "GIT_ALTERNATE_OBJECT_DIRECTORIES", "GIT_COMMON_DIR", "GIT_NAMESPACE", "GIT_CEILING_DIRECTORIES", "GIT_DISCOVERY_ACROSS_FILESYSTEM", "GIT_PREFIX", "GIT_LITERAL_PATHSPECS", "GIT_GLOB_PATHSPECS", "GIT_NOGLOB_PATHSPECS", "GIT_ICASE_PATHSPECS", "GIT_QUARANTINE_PATH", "GIT_CONFIG_PARAMETERS", "GIT_TERMINAL_PROMPT", "GIT_EDITOR", "GIT_SEQUENCE_EDITOR":
			continue
		}
		out = append(out, kv)
	}
	return append(out, "GIT_TERMINAL_PROMPT=0", "GIT_EDITOR=:", "GIT_SEQUENCE_EDITOR=:")
}

// Only fixed diagnostic reasons leave this function; shell output and
// environment values must never become errors or logs.
func resolveLoginEnv(ctx context.Context, e Env, executable string) ([]string, string, string) {
	var base []string
	if e.Environ != nil {
		base = e.Environ()
	}
	fallback := func(reason string) ([]string, string, string) { return cleanLoginEnv(base), proto.GitEnvServe, reason }
	shell := e.getenv("SHELL")
	switch path.Base(shell) {
	case "bash", "zsh", "fish":
	default:
		return fallback("unknown shell")
	}
	var random [24]byte
	if _, err := rand.Read(random[:]); err != nil {
		return fallback("random unavailable")
	}
	mark := hex.EncodeToString(random[:])
	cmd := exec.Command(shell, "-l", "-i", "-c", `"$PHROURA_ENV_EXE" __env`)
	cmd.Env = append(append([]string{}, base...), gitEnvExe+"="+executable, gitEnvMark+"="+mark, gitEnvResolving+"=1")
	cmd.Dir, _ = e.homeDir()
	if !gitSession(cmd) {
		return fallback("unsupported platform")
	}
	// Explicit pipe ownership: Wait must not close stdout before the reader
	// consumes the end marker, nor wait for rc's background children.
	reader, writer, err := os.Pipe()
	if err != nil {
		return fallback("pipe unavailable")
	}
	defer reader.Close()
	cmd.Stdout = writer
	cmd.Stderr = io.Discard
	if err = cmd.Start(); err != nil {
		writer.Close()
		return fallback("shell unavailable")
	}
	writer.Close()
	got := make(chan []string, 1)
	go func() { got <- readLoginEnv(reader, mark) }()
	exited := make(chan error, 1)
	go func() { exited <- cmd.Wait() }()
	timer := time.NewTimer(loginEnvTimeout)
	defer timer.Stop()
	var env []string
	reason := "no output"
	reaped := false
	select {
	case env = <-got:
	case <-exited:
		reaped = true
		// Its final writes are already in the pipe. Drain them, but do not let
		// a background rc process hold an exited shell's probe open.
		_ = reader.SetReadDeadline(time.Now().Add(100 * time.Millisecond))
		select {
		case env = <-got:
		case <-timer.C:
			reason = "timeout"
		case <-ctx.Done():
			reason = "canceled"
		}
	case <-timer.C:
		reason = "timeout"
	case <-ctx.Done():
		reason = "canceled"
	}
	if env != nil && !reaped {
		select {
		case <-exited:
			reaped = true
		case <-time.After(loginEnvGrace):
		case <-ctx.Done():
		}
	}
	gitSignalSession(cmd.Process.Pid, true)
	// Closing the pipe also releases the reader if an escaped daemon holds it.
	reader.Close()
	if !reaped {
		select {
		case <-exited:
		case <-time.After(time.Second):
		}
	}
	if env == nil {
		return fallback(reason)
	}
	return cleanLoginEnv(env), proto.GitEnvLogin, ""
}
func readLoginEnv(r io.Reader, mark string) []string {
	b, err := io.ReadAll(io.LimitReader(&loginEnvReader{r: r, end: []byte("END:" + mark + "\n")}, (1<<20)+1))
	if err != nil || len(b) > 1<<20 {
		return nil
	}
	begin := []byte("BEGIN:" + mark + "\x00")
	i := bytes.Index(b, begin)
	if i < 0 {
		return nil
	}
	rest := b[i+len(begin):]
	j := bytes.Index(rest, []byte("END:"+mark+"\n"))
	if j < 0 {
		return nil
	}
	return strings.Split(string(rest[:j]), "\x00")
}

// Stops at the end marker without waiting for EOF. Keep only the small
// overlap needed to recognize a marker split over reads.
type loginEnvReader struct {
	r            io.Reader
	end, overlap []byte
	done         bool
}

func (r *loginEnvReader) Read(p []byte) (int, error) {
	if r.done {
		return 0, io.EOF
	}
	n, err := r.r.Read(p)
	joined := append(r.overlap, p[:n]...)
	if bytes.Contains(joined, r.end) {
		r.done = true
	}
	keep := min(len(joined), len(r.end)-1)
	r.overlap = append([]byte{}, joined[len(joined)-keep:]...)
	return n, err
}

func (s *serveState) gitEnvironment(connectionCtx, jobCtx context.Context) ([]string, string, bool) {
	env := s.loadLoginEnv(connectionCtx, jobCtx, true)
	if env == nil {
		return nil, "", false
	}
	return gitWriteEnv(env.values), env.source, true
}

type serveLoginEnv struct {
	values []string
	source string
	reason string
}

// Results are immutable and published atomically so completion can use them
// without initiating a probe or waiting for the user's shell startup files.
func (s *serveState) loadLoginEnv(connectionCtx, jobCtx context.Context, forGit bool) *serveLoginEnv {
	s.loginEnvOnce.Do(func() {
		s.loginEnvReady = make(chan struct{})
		if !s.worker(connectionCtx, func() {
			defer close(s.loginEnvReady)
			var env serveLoginEnv
			exe, err := os.Executable()
			if err != nil {
				env.source, env.reason = proto.GitEnvServe, "executable unavailable"
				if s.cli.env.Environ != nil {
					env.values = cleanLoginEnv(s.cli.env.Environ())
				}
			} else {
				env.values, env.source, env.reason = resolveLoginEnv(connectionCtx, s.cli.env, exe)
			}
			if forGit {
				s.logGitEnvFallback(env.reason)
			}
			s.loginEnv.Store(&env)
		}) {
			close(s.loginEnvReady)
		}
	})
	select {
	case <-jobCtx.Done():
		return nil
	case <-s.loginEnvReady:
		env := s.loginEnv.Load()
		if forGit && env != nil {
			s.logGitEnvFallback(env.reason)
		}
		return env
	}
}

func (s *serveState) logGitEnvFallback(reason string) {
	if reason != "" {
		s.gitEnvLogOnce.Do(func() { s.diagnostic("git environment fallback: " + reason) })
	}
}
