package helper

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"net"
	"os"
	"path"
	"strings"
	"sync"
	"syscall"
	"time"

	"phroura/internal/proto"
	"phroura/internal/version"
)

// Timeouts, in seconds (§5.1). The terminal answers a method that needs
// no user within 5 s; the margins cover a slow SSH link.
const (
	dialTimeout        = 2
	helloTimeout       = 5
	pingTimeout        = 10
	previewBaseTimeout = 20 // plus portWait and wait
	// shotBaseTimeout is what the terminal may take for a screenshot
	// past its delay and wait: 15 s for the page to load, 10 s for
	// another screenshot's capture, 1 s for frames, 5 s for the capture
	// and 10 s for the write (protocol §5.5 preview.screenshot).
	shotBaseTimeout = 41
)

// second is the unit of the timeouts; tests shorten it.
var second = time.Second

// maxTokenFile caps what is read of the token file.
const maxTokenFile = 4 << 10

var (
	// errNotConnected is what an agent sees outside phroura (§5.1); the
	// skill tells it to skip phroura on exit code 3.
	errNotConnected = &exitError{"not connected", proto.ExitNotConnected}
	// errConnectionLost is returned when the terminal hangs up before it
	// answers a command.
	errConnectionLost = &exitError{"connection lost", proto.ExitError}
	// errBadAnswer is returned for a result that does not decode.
	errBadAnswer = &exitError{"invalid answer from phroura", proto.ExitError}
)

// notConnected returns a not-connected error with a short reason, which
// must not hold the token.
func notConnected(reason string) error {
	return &exitError{"not connected: " + reason, proto.ExitNotConnected}
}

// timeoutError is returned when the terminal does not answer a call within
// secs seconds. It exits with code 1.
type timeoutError struct{ secs int }

func (e *timeoutError) Error() string {
	return fmt.Sprintf("timeout: no answer from phroura within %d s", e.secs)
}

// shortReason describes a connection error in a few words, such as the
// errno's text, rather than the whole error with its paths and addresses.
func shortReason(err error) string {
	var errno syscall.Errno
	switch {
	case errors.As(err, &errno):
		return errno.Error()
	case errors.Is(err, io.EOF), errors.Is(err, proto.ErrClosed), errors.Is(err, net.ErrClosed):
		return "connection closed"
	}
	return "connection failed"
}

// socketPath returns the path of channel A's socket: $PHROURA_SOCK, or
// else <home>/.phroura/run/phroura.sock (§5.1).
func socketPath(env Env) (string, error) {
	if sock := env.getenv(proto.SocketEnv); sock != "" {
		return sock, nil
	}
	return defaultSocketPath(env, proto.SocketName)
}

func defaultSocketPath(env Env, name string) (string, error) {
	home, err := env.homeDir()
	if err != nil {
		return "", notConnected("cannot find the home directory")
	}
	return path.Join(home, proto.RunDir, name), nil
}

// tokenPath returns the path of the token file, next to the socket.
func tokenPath(sock string) string { return path.Join(path.Dir(sock), proto.TokenName) }

// readToken reads the token file. The terminal writes it on every
// connection; without it there is no terminal to talk to.
func readToken(name string) (string, error) {
	f, err := openRegularFile(name)
	if errors.Is(err, fs.ErrNotExist) {
		return "", errNotConnected
	}
	if err != nil {
		return "", notConnected("cannot read the token file: " + shortReason(err))
	}
	defer f.Close()
	b, err := io.ReadAll(io.LimitReader(f, maxTokenFile))
	if err != nil {
		return "", notConnected("cannot read the token file: " + shortReason(err))
	}
	token := strings.TrimSpace(string(b))
	if token == "" {
		return "", errNotConnected
	}
	return token, nil
}

// dial connects to the socket. A socket that is missing, refuses or does
// not answer in time means the terminal is not connected (§5.1).
func dial(ctx context.Context, sock string) (net.Conn, error) {
	conn, err := (&net.Dialer{Timeout: dialTimeout * second}).DialContext(ctx, "unix", sock)
	if err == nil {
		return conn, nil
	}
	return nil, dialError(err)
}

// errBlocked is a connect refused by a sandbox: Codex's seccomp filter
// answers EPERM even for a Unix socket (spikes/03-agent-sandbox), where
// file modes give EACCES. It keeps exit code 3, but tells the agent the
// terminal may well be there, so that it runs the command outside the
// sandbox instead of skipping phroura (protocol appendix C).
var errBlocked = notConnected("socket blocked (operation not permitted), probably by a sandbox: run phroura outside the sandbox")

// dialError maps a failed connect to what the CLI reports.
func dialError(err error) error {
	var ne net.Error
	switch {
	case errors.Is(err, syscall.ENOENT) || errors.Is(err, syscall.ECONNREFUSED) ||
		errors.Is(err, os.ErrDeadlineExceeded) || (errors.As(err, &ne) && ne.Timeout()):
		return errNotConnected
	case errors.Is(err, syscall.EPERM):
		return errBlocked
	}
	return notConnected(shortReason(err))
}

// session is a connection to the terminal that has passed hello.
type session struct {
	conn   *proto.Conn
	socket net.Conn
	done   chan struct{} // closed when the connection's reader returns
	hello  proto.HelloResult
	origin proto.Origin
	phone  bool

	approvalMu sync.Mutex
	approval   *phoneApproval
}

// connect opens channel A and says hello with the token and the origin
// (§5.1, §5.2).
func (c *cli) connect() (*session, error) {
	sock, err := socketPath(c.env)
	if err != nil {
		return nil, err
	}
	token, err := readToken(tokenPath(sock))
	if err != nil {
		return nil, err
	}
	// The file can change or go before what this command writes is redacted.
	c.authToken = token
	return connectChannelA(context.Background(), sock, token, DetectOrigin(c.env), false, c.onNotify)
}

// connectChannelA shares the dial and hello between the CLI and the desktop
// serve's phone relay.
func connectChannelA(ctx context.Context, sock, token string, origin proto.Origin, phone bool, notify func(*session, string, json.RawMessage)) (*session, error) {
	nc, err := dial(ctx, sock)
	if err != nil {
		return nil, err
	}
	s := &session{socket: nc, done: make(chan struct{}), origin: origin, phone: phone}
	opts := proto.ConnOptions{}
	if notify != nil {
		opts.OnNotify = func(method string, raw json.RawMessage) { notify(s, method, raw) }
	}
	s.conn = proto.NewConn(nc, opts)
	go func() {
		defer close(s.done)
		s.conn.Run()
	}()
	params := &proto.HelloParams{
		Protocol: proto.Version,
		Helper:   version.Version,
		Token:    token,
		Origin:   origin,
	}
	raw, err := s.callContext(ctx, proto.MethodHello, params, helloTimeout)
	if err == nil && json.Unmarshal(raw, &s.hello) != nil {
		err = errBadAnswer
	}
	if err != nil {
		s.close()
		var (
			le *linkError
			te *timeoutError
		)
		switch {
		case errors.Is(err, errConnectionLost): // the terminal hung up on hello
			err = fmt.Errorf("%w: connection closed during hello", errNotConnected)
		case errors.As(err, &te):
			// sshd owns the socket and accepts connections for as long as
			// its SSH session lives, even when the terminal behind it is
			// gone (a laptop with its lid closed): no answer to hello is
			// how an unreachable terminal shows, so it exits 3 like a
			// missing socket and agents skip phroura (appendix C).
			err = fmt.Errorf("%w: no answer from phroura within %d s", errNotConnected, te.secs)
		case errors.As(err, &le):
			err = fmt.Errorf("%w: %s", errNotConnected, le.reason)
		}
		return nil, err
	}
	return s, nil
}

// connectHook shares the hook's deadline across dialing, hello and the call.
// The socket deadline also bounds writes, which proto.Conn.Call's context alone
// cannot interrupt. Hooks deliberately install no notification/output callback.
func (c *cli) connectHook(ctx context.Context) (*session, error) {
	sock, err := socketPath(c.env)
	if err != nil {
		return nil, err
	}
	token, err := readToken(tokenPath(sock))
	if err != nil {
		return nil, err
	}
	origin := DetectOrigin(c.env)
	origin.Via = proto.ViaHook
	nc, err := (&net.Dialer{}).DialContext(ctx, "unix", sock)
	if err != nil {
		return nil, errNotConnected
	}
	deadline, _ := ctx.Deadline()
	if err := nc.SetDeadline(deadline); err != nil {
		nc.Close()
		return nil, errNotConnected
	}
	s := &session{conn: proto.NewConn(nc, proto.ConnOptions{}), done: make(chan struct{})}
	go func() {
		defer close(s.done)
		s.conn.Run()
	}()
	var raw json.RawMessage
	err = s.conn.Call(ctx, proto.MethodHello, &proto.HelloParams{
		Protocol: proto.Version, Helper: version.Version, Token: token, Origin: origin,
	}, &raw)
	if err != nil {
		s.close()
		if _, ok := proto.AsError(err); ok {
			return nil, err
		}
		return nil, errNotConnected
	}
	if json.Unmarshal(raw, &s.hello) != nil {
		s.close()
		return nil, errBadAnswer
	}
	return s, nil
}

// call calls a method and returns its raw result, waiting at most secs.
// An error answer returns its *proto.Error, no answer in time a
// *timeoutError, a hang-up errConnectionLost and any other failure a
// *linkError.
func (s *session) call(method string, params any, secs int) (json.RawMessage, error) {
	return s.callContext(context.Background(), method, params, secs)
}

func (s *session) callContext(parent context.Context, method string, params any, secs int) (json.RawMessage, error) {
	ctx, cancel := context.WithTimeout(parent, time.Duration(secs)*second)
	defer cancel()
	// Call observes its context while waiting for a reply. Bound writes
	// too, and unblock them immediately if the owning serve exits.
	stop := context.AfterFunc(parent, func() { s.conn.Close() })
	defer stop()
	deadline, _ := ctx.Deadline()
	if err := s.socket.SetWriteDeadline(deadline); err != nil {
		return nil, errConnectionLost
	}
	defer s.socket.SetWriteDeadline(time.Time{})
	var raw json.RawMessage
	err := s.conn.Call(ctx, method, params, &raw)
	if err == nil {
		return raw, nil
	}
	if _, ok := proto.AsError(err); ok {
		return nil, err
	}
	switch {
	case errors.Is(err, context.DeadlineExceeded), errors.Is(err, os.ErrDeadlineExceeded):
		return nil, &timeoutError{secs}
	case errors.Is(err, proto.ErrClosed):
		return nil, errConnectionLost
	case errors.Is(err, proto.ErrTooLarge):
		return nil, proto.Errorf(proto.CodeTooLarge, "request exceeds the message size limit")
	}
	return nil, &linkError{shortReason(err)}
}

// linkError is a failure of the connection itself, such as a failed
// write, as opposed to an answer. It exits with code 1.
type linkError struct{ reason string }

func (e *linkError) Error() string { return "connection to phroura failed: " + e.reason }

// close closes the connection and waits for its reader, so nothing is
// written to stderr once the command returns.
func (s *session) close() {
	s.conn.Close()
	<-s.done
}
