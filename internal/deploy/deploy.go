// Package deploy installs and verifies the terminal's embedded helper.
package deploy

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"path" // Server paths are POSIX (AGENTS.md invariant 1).
	"strings"
	"time"

	"github.com/pkg/sftp"
	"golang.org/x/crypto/ssh"

	"phroura/internal/fsx"
	"phroura/internal/proto"
	"phroura/internal/textsafe"
	"phroura/internal/version"
)

// Options selects the embedded builds and an installation directory under home.
// Progress runs on the calling goroutine. Builds missing the remote GOARCH
// permit verification of an existing helper only.
type Options struct {
	Builds   map[string][]byte
	BinDir   string
	Progress func(Progress)
	Logf     func(format string, args ...any)
}

// Progress reports bytes sent, with a final Total only after acknowledgement.
type Progress struct {
	Arch, Version string
	Sent, Total   int64
}

// Result describes the helper whose version command completed successfully.
type Result struct {
	Arch     string
	Version  string
	Protocol int
	Deployed bool
	Path     string
}

// UnsupportedError identifies systems for which no helper can run.
type UnsupportedError struct{ System string }

func (e *UnsupportedError) Error() string {
	return "unsupported helper system: " + textsafe.Line(e.System, 80)
}

// UnavailableError means a development build could not use an existing helper.
type UnavailableError struct{ Err error }

func (e *UnavailableError) Error() string { return "no embedded build and no usable remote helper" }
func (e *UnavailableError) Unwrap() error { return e.Err }

// MismatchError identifies an incompatible helper version or protocol.
type MismatchError struct {
	Version  string
	Protocol int
}

func (e *MismatchError) Error() string {
	return fmt.Sprintf("helper hash/version/protocol mismatch (%s, %d)", textsafe.Line(e.Version, 80), e.Protocol)
}

// OpError identifies failed I/O without exposing arbitrary server diagnostics.
type OpError struct {
	Op  string
	Err error
}

func (e *OpError) Error() string { return fmt.Sprintf("helper %s failed (%T)", e.Op, e.Err) }
func (e *OpError) Unwrap() error { return e.Err }

func binDirOf(rel string) (string, error) {
	if rel == "" {
		rel = proto.BinDir
	}
	clean := path.Clean(rel)
	if path.IsAbs(clean) || clean == "." || clean == ".." || strings.HasPrefix(clean, "../") || strings.ContainsRune(clean, 0) {
		return "", errors.New("helper BinDir must be a directory inside home")
	}
	return clean, nil
}

type executor interface {
	Run(context.Context, string, int) ([]byte, error)
}
type openSFTP func(context.Context) (*sftp.Client, func(), error)

// Ensure checks, installs if necessary, and executes the remote helper.
func Ensure(ctx context.Context, client *ssh.Client, o Options) (Result, error) {
	return ensure(ctx, sshExecutor{client}, func(ctx context.Context) (*sftp.Client, func(), error) {
		return fsx.Connect(ctx, client)
	}, o)
}

// Timeouts are variables so tests can exercise stalled peers promptly.
var (
	unameTimeout     = 10 * time.Second
	sftpSetupTimeout = 15 * time.Second
	versionTimeout   = 10 * time.Second
	idleTimeout      = 30 * time.Second
)

func ensure(parent context.Context, ex executor, open openSFTP, o Options) (r Result, err error) {
	ctx, cancel := context.WithCancelCause(parent)
	defer cancel(nil)
	defer func() {
		if cause := context.Cause(ctx); cause != nil {
			err = cause
		}
	}()
	rel, err := binDirOf(o.BinDir)
	if err != nil {
		return r, err
	}
	if err := ctx.Err(); err != nil {
		return r, err
	}
	unameCtx, unameCancel := context.WithTimeout(ctx, unameTimeout)
	out, err := ex.Run(unameCtx, "uname -s -m", 256)
	unameCancel()
	if err != nil {
		return r, &OpError{"uname exec", err}
	}
	switch strings.Join(strings.Fields(string(out)), " ") {
	case "Linux x86_64", "Linux amd64":
		r.Arch = "amd64"
	case "Linux aarch64", "Linux arm64":
		r.Arch = "arm64"
	default:
		return r, &UnsupportedError{textsafe.Line(string(out), 80)}
	}
	setupCtx, setupCancel := context.WithTimeout(ctx, sftpSetupTimeout)
	sc, closeSFTP, err := open(setupCtx)
	setupCancel()
	if err != nil {
		return r, &OpError{"sftp setup", err}
	}
	defer closeSFTP()
	stop := context.AfterFunc(ctx, closeSFTP)
	defer stop()
	watch := newIdleWatchdog(idleTimeout, func() { cancel(context.DeadlineExceeded) })
	defer watch.pause()
	watch.touch()
	home, err := sc.RealPath(".")
	watch.pause()
	if err != nil {
		return r, &OpError{"sftp home", err}
	}
	dir := path.Join(home, rel)
	r.Path = path.Join(dir, proto.HelperName)
	build, embedded := o.Builds[r.Arch]
	sum := sha256.Sum256(build)
	want := hex.EncodeToString(sum[:])
	verify := func() error {
		checkCtx, checkCancel := context.WithTimeout(ctx, versionTimeout)
		defer checkCancel()
		out, err := ex.Run(checkCtx, shellQuote(r.Path)+" version --json", 4096)
		if err != nil {
			return &OpError{"version exec", err}
		}
		var v struct {
			Version  string `json:"version"`
			Protocol int    `json:"protocol"`
			SHA256   string `json:"sha256"`
		}
		if json.Unmarshal(out, &v) != nil {
			return &OpError{"version JSON", errors.New("invalid version response")}
		}
		if v.Protocol != proto.Version || embedded && (v.Version != version.Version || v.SHA256 != want) {
			return &MismatchError{v.Version, v.Protocol}
		}
		r.Version, r.Protocol = v.Version, v.Protocol
		return nil
	}
	err = verify()
	if err == nil {
		return r, nil
	}
	if ctx.Err() != nil {
		return r, context.Cause(ctx)
	}
	if !embedded {
		return r, &UnavailableError{err}
	}
	watch.touch()
	if err := upload(ctx, sc, home, dir, build, r.Arch, o, watch.touch); err != nil {
		return r, &OpError{"sftp upload", err}
	}
	watch.pause()
	r.Deployed = true
	return r, verify()
}

var errFileTooLarge = errors.New("remote file exceeds size limit")

func readLimited(sc *sftp.Client, name string, limit int64) ([]byte, error) {
	f, err := sc.Open(name)
	if err != nil {
		return nil, err
	}
	defer f.Close()
	b, err := io.ReadAll(io.LimitReader(f, limit+1))
	if err == nil && int64(len(b)) > limit {
		return nil, errFileTooLarge
	}
	return b, err
}

func shellQuote(s string) string { return "'" + strings.ReplaceAll(s, "'", "'\\''") + "'" }
