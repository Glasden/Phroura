package helper

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"os/signal"
	"path"
	"strings"
	"syscall"
	"time"
	"unicode/utf8"
	"unsafe"

	"phroura/internal/proto"
)

func (c *cli) localSecret(command string, args []string) int {
	if command != "list" && command != "path" && command != "rm" && command != "run" {
		return c.usageError("unknown secret command", usageSecret)
	}
	if len(args) == 1 && (args[0] == "--help" || args[0] == "-h") {
		fmt.Fprintln(c.stdout, usageSecret)
		return 0
	}
	f, child, err := c.secretLocalArgs(command, args)
	if err != nil {
		return c.usageError(err.Error(), usageSecret)
	}
	if f.help {
		fmt.Fprintln(c.stdout, usageSecret)
		return 0
	}
	s := &serveState{cli: c}
	// Reuse the serve validation, locking and expiry deletion rules locally.
	root, err := s.secretRoot(false)
	if err != nil && !os.IsNotExist(err) {
		return c.fail(s.secretError())
	}
	if root != nil {
		root.Close()
	}
	s.cleanupSecrets(nil)
	raw, err := s.listSecrets()
	if err != nil {
		return c.fail(err)
	}
	metadata := raw.(proto.SecretListResult)
	if command == "list" {
		return printSecretMetadata(c, metadata, f.bools["json"])
	}
	scope, explicit := f.values["scope"]
	known := explicit
	if !explicit {
		// Empty or failed pane resolution triggers the conservative all-scope scan.
		pane := c.env.getenv("TMUX_PANE")
		if pane != "" {
			out, e := (tmuxRunner{env: c.env}).run(context.Background(), "display", "-p", "-t", pane, "#S")
			if e == nil {
				scope = strings.TrimSpace(string(out))
				known = scope != ""
			}
		}
	}
	selected := make([]proto.SecretMetadata, 0, len(f.args))
	for _, name := range f.args {
		m, e := selectSecret(metadata.Secrets, name, scope, known, explicit)
		if e != nil {
			return c.fail(e)
		}
		selected = append(selected, m)
	}
	if command == "rm" {
		result, e := s.deleteSecret(proto.SecretDeleteParams{Scope: selected[0].Scope, Name: selected[0].Name})
		if e != nil {
			return c.fail(e)
		}
		if f.bools["json"] {
			b, _ := json.Marshal(result)
			c.printRaw(b)
		} else {
			fmt.Fprintln(c.stdout, "deleted", selected[0].Name)
		}
		return 0
	}
	values := make(map[string]string, len(selected))
	for _, m := range selected {
		value, e := s.readSecret(m, command == "run")
		if e != nil {
			return c.fail(e)
		}
		values[m.Name] = value
	}
	if command == "path" {
		fmt.Fprintln(c.stdout, path.Join(c.env.shmDir(), "secrets", cleanScope(selected[0].Scope), selected[0].Name))
		return 0
	}
	return c.runWithSecrets(child, values, f.bools["no-redact"])
}
func selectSecret(all []proto.SecretMetadata, name, scope string, known, explicit bool) (proto.SecretMetadata, error) {
	var matches []proto.SecretMetadata
	for _, m := range all {
		if m.Name == name {
			matches = append(matches, m)
		}
	}
	if known {
		for _, m := range matches {
			if m.Scope == scope {
				return m, nil
			}
		}
		if !explicit {
			for _, m := range matches {
				if m.Scope == "global" {
					return m, nil
				}
			}
		}
		return proto.SecretMetadata{}, missingSecret(name)
	}
	if len(matches) > 1 {
		return proto.SecretMetadata{}, proto.Errorf(proto.CodeAmbiguous, "multiple scopes contain this secret; add --scope")
	}
	if len(matches) == 1 {
		return matches[0], nil
	}
	return proto.SecretMetadata{}, missingSecret(name)
}
func (s *serveState) readSecret(m proto.SecretMetadata, readValue bool) (string, error) {
	root, err := s.secretRoot(false)
	if err != nil {
		return "", s.secretError()
	}
	defer root.Close()
	dir, err := s.secretScope(root, m.Scope, false)
	if err != nil {
		return "", s.secretError()
	}
	defer dir.Close()
	current, err := readMetadata(dir, m.Name+".meta.json")
	if err != nil || current.Scope != m.Scope || current.Name != m.Name {
		return "", s.secretError()
	}
	expiry, err := time.Parse(time.RFC3339, current.ExpiresAt)
	if err != nil || !expiry.After(s.cli.env.now()) {
		regularRemove(fdPath(dir), m.Name)
		regularRemove(fdPath(dir), m.Name+".meta.json")
		return "", missingSecret(m.Name)
	}
	if _, err := secretValueInfo(dir, m.Name); os.IsNotExist(err) {
		return "", missingSecret(m.Name)
	} else if err != nil {
		return "", s.secretError()
	}
	fd, err := syscall.Openat(int(dir.Fd()), m.Name, syscall.O_RDONLY|syscall.O_NOFOLLOW|syscall.O_NONBLOCK|syscall.O_CLOEXEC, 0)
	if os.IsNotExist(err) {
		regularRemove(fdPath(dir), m.Name+".meta.json")
		return "", missingSecret(m.Name)
	}
	if err != nil {
		return "", s.secretError()
	}
	f := os.NewFile(uintptr(fd), m.Name)
	defer f.Close()
	info, err := f.Stat()
	if err != nil || !info.Mode().IsRegular() || info.Size() > 4*proto.MaxSecretValueLen || info.Mode().Perm() != 0600 || info.Mode()&(os.ModeSetuid|os.ModeSetgid|os.ModeSticky) != 0 {
		return "", s.secretError()
	}
	if !readValue {
		return "", nil
	}
	b, err := io.ReadAll(io.LimitReader(f, 4*proto.MaxSecretValueLen+1))
	if err != nil || len(b) > 4*proto.MaxSecretValueLen || !utf8.Valid(b) || strings.ContainsRune(string(b), 0) {
		return "", s.secretError()
	}
	value := string(b)
	clear(b)
	return value, nil
}
func tty(w io.Writer) bool {
	f, ok := w.(*os.File)
	if !ok {
		return false
	}
	var term syscall.Termios
	_, _, err := syscall.Syscall(syscall.SYS_IOCTL, f.Fd(), syscall.TCGETS, uintptr(unsafe.Pointer(&term)))
	return err == 0
}
func (c *cli) runWithSecrets(args []string, values map[string]string, noRedact bool) int {
	executable, err := findExecutable(c.env, args[0])
	if err != nil {
		return c.fail(proto.Errorf(proto.CodeNotFound, "command is unavailable"))
	}
	cmd := exec.Command(executable, args[1:]...)
	cmd.Stdin = c.env.Stdin
	if c.env.Environ != nil {
		cmd.Env = c.env.Environ()
	} else {
		cmd.Env = []string{}
	}
	for name, value := range values {
		cmd.Env = append(cmd.Env, name+"="+value)
	}
	cmd.Stdout = c.stdout
	cmd.Stderr = c.stderr.w
	var out, stderr *secretRedactor
	if !noRedact && (!tty(c.stdout) || !tty(c.stderr.w)) {
		out = newSecretRedactor(c.stdout, values)
		stderr = newSecretRedactor(c.stderr.w, values)
		cmd.Stdout = out
		cmd.Stderr = stderr
	}
	signals := make(chan os.Signal, 8)
	signal.Notify(signals, syscall.SIGINT, syscall.SIGTERM, syscall.SIGHUP, syscall.SIGQUIT, syscall.SIGUSR1, syscall.SIGUSR2, syscall.SIGWINCH, syscall.SIGCONT)
	defer signal.Stop(signals)
	if err := cmd.Start(); err != nil {
		return c.fail(proto.Errorf(proto.CodeInternalError, "could not start command"))
	}
	done := make(chan struct{})
	forwarded := make(chan struct{})
	go func() {
		defer close(forwarded)
		for {
			select {
			case sig := <-signals:
				if n, ok := sig.(syscall.Signal); ok {
					_ = cmd.Process.Signal(n)
				}
			case <-done:
				return
			}
		}
	}()
	err = cmd.Wait()
	close(done)
	<-forwarded
	if out != nil {
		if e := out.Flush(); err == nil {
			err = e
		}
		if e := stderr.Flush(); err == nil {
			err = e
		}
	}
	clear(values)
	for i := range cmd.Env {
		cmd.Env[i] = ""
	}
	if err == nil {
		return 0
	}
	var exit *exec.ExitError
	if errors.As(err, &exit) {
		if status, ok := exit.Sys().(syscall.WaitStatus); ok && status.Signaled() {
			return 128 + int(status.Signal())
		}
		return exit.ExitCode()
	}
	return c.fail(proto.Errorf(proto.CodeInternalError, "command output failed"))
}
