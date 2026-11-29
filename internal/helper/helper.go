// Package helper is the server side of Phroura: the "phroura" CLI that
// coding agents run on the server to use the terminal over channel A,
// and the stdio server the terminal calls over channel B (docs/protocol.md
// §5–7). It is built for linux/amd64 and linux/arm64
// with CGO_ENABLED=0 and depends on nothing but the standard library and
// /proc (AGENTS.md invariant 7).
package helper

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"os/user"
	"sync"
	"time"

	"phroura/internal/proto"
	"phroura/internal/version"
)

// Env is the environment the CLI runs in: Run reads the process's
// environment only through it, so tests can fake it. A nil function acts
// as if its value were unavailable: Getenv returns "", directory and
// system information lookups fail, and process IDs return 0. A nil Stdin
// is EOF. An empty ProcRoot turns agent detection off.
type Env struct {
	// Stdin carries channel B requests for serve.
	Stdin io.Reader
	// Environ supplies the environment for child commands.
	Environ func() []string
	// Getuid, Username, Hostname and LookPath supply serve system information.
	Getuid   func() int
	Username func() (string, error)
	Hostname func() (string, error)
	LookPath func(string) (string, error)
	// Getenv returns an environment variable, "" when it is unset.
	Getenv func(string) string
	// Getwd returns the working directory.
	Getwd func() (string, error)
	// Getppid returns the process ID of the parent.
	Getppid func() int
	// ProcRoot is where procfs is mounted, normally "/proc".
	ProcRoot string
	// ShmRoot overrides /dev/shm; tests must supply a private directory.
	ShmRoot string
	// Now controls timestamps and expiration; nil uses time.Now.
	Now func() time.Time
	// HomeDir returns the home directory, asked when $HOME is unset.
	HomeDir func() (string, error)
	// Exec replaces the process with program, as execve; it returns only
	// on failure. phroura browser runs agent-browser with it (§7.9).
	Exec func(program string, argv, env []string) error
	// startUnattended launches a detached stand-in. Run callers may inject it.
	startUnattended func(Env, string) error
	// startStats launches a detached stats process. Tests may inject it.
	startStats func(Env) error
	// shellHistoryKey lets tests simulate a slow .git lookup.
	shellHistoryKey func(string) string
}

func (e Env) getenv(key string) string {
	if e.Getenv == nil {
		return ""
	}
	return e.Getenv(key)
}

// getwd returns the working directory, "" when it is unknown.
func (e Env) getwd() string {
	if e.Getwd == nil {
		return ""
	}
	dir, err := e.Getwd()
	if err != nil {
		return ""
	}
	return dir
}

func (e Env) getppid() int {
	if e.Getppid == nil {
		return 0
	}
	return e.Getppid()
}

// errNoHome is returned by homeDir when no home directory is known.
var errNoHome = errors.New("no home directory")

// homeDir returns $HOME, or else what HomeDir returns.
func (e Env) homeDir() (string, error) {
	if home := e.getenv("HOME"); home != "" {
		return home, nil
	}
	if e.HomeDir == nil {
		return "", errNoHome
	}
	home, err := e.HomeDir()
	if err != nil || home == "" {
		return "", errNoHome
	}
	return home, nil
}

// Main runs the CLI in the process's real environment with args, the
// command line without the program name, and returns the exit code
// (§7.3) for os.Exit.
func Main(args []string, stdout, stderr io.Writer) int {
	env := osEnv()
	env.startUnattended = startUnattended
	env.startStats = startStats
	return Run(env, args, stdout, stderr)
}

// osEnv returns the process's real environment.
func osEnv() Env {
	return Env{
		Stdin:   os.Stdin,
		Environ: os.Environ,
		Getuid:  os.Getuid,
		Username: func() (string, error) {
			u, err := user.Current()
			if err != nil {
				return "", err
			}
			return u.Username, nil
		},
		Hostname: os.Hostname,
		LookPath: exec.LookPath,
		Getenv:   os.Getenv,
		Getwd:    os.Getwd,
		Getppid:  os.Getppid,
		ProcRoot: "/proc",
		Now:      time.Now,
		HomeDir: func() (string, error) {
			u, err := user.Current() // reads /etc/passwd when built without cgo
			if err != nil {
				return "", err
			}
			return u.HomeDir, nil
		},
		Exec: execProgram,
	}
}

// Run runs the CLI in env with args, the command line without the program
// name, writing results to stdout and messages to stderr, and returns the
// exit code (§7.3). Writers that have a Flush method are flushed after
// every message on stderr and before Run returns.
func Run(env Env, args []string, stdout, stderr io.Writer) int {
	c := &cli{env: env, stdout: stdout, stderr: &syncWriter{w: stderr}, started: env.now()}
	defer flush(stderr)
	defer flush(stdout)
	return c.run(args)
}

// cli is one run of the CLI.
type cli struct {
	env                 Env
	stdout              io.Writer                // serve writes only through proto.Conn
	stderr              *syncWriter              // also written by the connection's reader goroutine
	quietPending        bool                     // fixed before connect starts the notification reader
	delegatePending     *delegatePendingProgress // also fixed before connect; contents synchronized
	started             time.Time                // when the command started, for a delegation's caller
	authToken           string                   // the token connect said hello with, redacted with the file's
	phoneAuthToken      string                   // kept separately if a desktop connection is replaced
	unattendedAuthToken string                   // the token used by unattended CLI fallback
	spawnRelays         *spawnRelays             // initialized once for serve and shared by copies of cli
}

// Synopses of the commands, printed after a usage error.
const (
	usageMain    = `usage: phroura <command> [arguments]; run "phroura help" for the commands`
	usagePing    = "usage: phroura ping [--json]"
	usagePreview = "usage: phroura preview <port|URL> [--title T] [--port-wait S] [--wait S] [--no-reload] [--json]"
	usageVersion = "usage: phroura version [--json]"
)

// previewFlagsHelp describes the flags of preview.
const previewFlagsHelp = `    --title T       title of the preview tab, at most 40 characters
    --port-wait S   wait up to S seconds (0-300) for the port to listen
    --wait S        wait up to S seconds (0-600) for the user when phroura
                    asks them to confirm, as for a page that is not on
                    this server (default 60)
    --no-reload     switch to an open preview of the URL, do not reload it
    --json          print the raw result as JSON
`

// helpText is printed by "phroura help".
const helpText = `phroura lets coding agents on this server use the phroura terminal.

usage: phroura <command> [arguments]

commands:
  ping                check that phroura is connected (exit code 3 if not)
  preview <port|URL>  open a web page in phroura's preview pane; pages on
                      this server go through a tunnel
` + previewFlagsHelp + `  open <path[:line[:column]]> [--json]
                      show a server file or directory
  diff [path] [--base REV] [--staged] [--json]
                      show repository changes
  download <path> [--open] [--wait S] [--json]
                      save to the local Downloads folder after confirmation
  screenshot [port|URL|previewId] [--delay MS] [--out PATH] [--wait S] [--json]
                      save a preview screenshot on this server
  tunnel open|list|close
                      manage tunnels to this server; see tunnel --help
  pick --why "reason" [--multiple] [--accept .png,.jpg] [--dest DIR] [--wait S] [--json]
                      ask the user for local files to upload
  copy [text] [--label L] [--wait S] [--json]
                      offer text on a copy card in the terminal; the user
                      clicks Copy to write the clipboard; read stdin if text
                      is omitted; --wait defaults to 0 seconds (0-600)
  notify <body>... [--title T] [--level L] [--json]
                      notify the user when a task completes or fails
  browser <agent-browser arguments>...
                      run agent-browser on a browser tab in phroura's pane
                      (needs agent-browser; run outside the sandbox)
  handoff --why "reason" [--wait S] [--json]
                      ask the user to take over the browser tab, e.g. to
                      sign in; returns when they hand it back
  version [--json]    print the version
  wait [requestId] [--timeout S] [--json]
                      wait for a pending request (default 60 seconds)
  cancel [requestId] [--json]
                      cancel a pending request
  status <state> [--message M] [--json]
                      report running, waiting, idle, ended or error
  hook <agent>        report an agent hook (claude, codex, pi); always silent and exits 0
  secret request|run|list|path|rm
                      request private input or use locally stored secrets
  spawn <kind>        launch a visible child agent; see spawn --help
  presets [--json]    list agent launch presets
  join <id>           wait for a child reply; see spawn --help
  children [--all]    list children of this tmux session
  delegate <brief>... delegate named work; see delegate --help
  send <name> <brief> continue a delegation in the same conversation
  await [name...]    collect delegation results (works offline)
  show [name]        inspect delegation results without running checks
  close <name|id>... close child tmux sessions
  worktree <subcmd>  manage git worktrees in .phroura/worktrees/; see worktree --help
  setup [options]     install agent hooks and docs locally; see setup --help
  help                print this help

The target of preview is a port (5173, :5173), host:port[/path]
(localhost:5173/admin) or an http(s) URL.
Commands that talk to phroura accept --json to print the raw result.

exit codes: 0 ok, 1 error, 2 usage, 3 not connected, 4 denied,
5 waiting for the user (run: phroura wait <id>), 6 not found
`

// run dispatches to the command.
func (c *cli) run(args []string) int {
	if len(args) == 0 {
		return c.usageError("missing command", usageMain)
	}
	cmd, rest := args[0], args[1:]
	switch cmd {
	case "help", "-h", "--help":
		io.WriteString(c.stdout, helpText)
		return proto.ExitOK
	case "version":
		return c.version(rest)
	case "ping":
		return c.ping(rest)
	case "open", "diff", "download":
		return c.filesCommand(cmd, rest)
	case "secret":
		return c.secret(rest)
	case "preview":
		return c.preview(rest)
	case "screenshot":
		return c.screenshot(rest)
	case "tunnel":
		return c.tunnel(rest)
	case "pick":
		return c.pick(rest)
	case "copy":
		return c.copyText(rest)
	case "notify":
		return c.notify(rest)
	case "wait":
		return c.requests(rest, false)
	case "cancel":
		return c.requests(rest, true)
	case "status":
		return c.status(rest)
	case proto.ServeCommand:
		c.spawnRelays = &spawnRelays{}
		return c.serve(rest)
	case "hook":
		return c.hook(rest)
	case "context":
		return c.contextReport(rest)
	case "commands":
		return c.commandsReport(rest)
	case "statusline":
		if len(rest) > 0 {
			if adapter, ok := lookupAdapter(rest[0]).(statuslineReporter); ok {
				return adapter.Statusline(c, rest[1:])
			}
			return proto.ExitOK
		}
		return c.statusline()
	case "spawn":
		return c.spawn(rest)
	case "delegate":
		return c.delegate(rest)
	case "send":
		return c.sendDelegation(rest)
	case "await":
		return c.awaitDelegations(rest)
	case "show":
		return c.showDelegation(rest)
	case "presets":
		return c.presets(rest)
	case "browser":
		return c.browser(rest)
	case "handoff":
		return c.handoff(rest)
	case "join":
		return c.join(rest)
	case "children":
		return c.children(rest)
	case "close":
		return c.closeSpawn(rest)
	case "worktree":
		return c.worktree(rest)
	case gitEnvCommand:
		return c.dumpGitEnv()
	case proto.SpawnCommand:
		return c.spawnSignal(rest)
	case "setup":
		return c.setup(rest)
	}
	return c.usageError(fmt.Sprintf("unknown command %q", cmd), usageMain)
}

// version prints the version; it works offline.
func (c *cli) version(args []string) int {
	f, err := parseArgs(args, flagSpec{"json": false})
	if err != nil {
		return c.usageError(err.Error(), usageVersion)
	}
	if f.help {
		fmt.Fprintln(c.stdout, usageVersion)
		return proto.ExitOK
	}
	if len(f.args) > 0 {
		return c.usageError("version takes no arguments", usageVersion)
	}
	if f.bools["json"] {
		b, err := json.Marshal(struct {
			Version  string `json:"version"`
			Protocol int    `json:"protocol"`
			SHA256   string `json:"sha256"`
		}{version.Version, proto.Version, executableSHA256()})
		if err != nil {
			return c.fail(err)
		}
		c.stdout.Write(append(b, '\n'))
		return proto.ExitOK
	}
	fmt.Fprintf(c.stdout, "phroura %s (protocol %d)\n", version.Version, proto.Version)
	return proto.ExitOK
}

// executableSHA256 hashes the running inode, even after its path is replaced.
func executableSHA256() string {
	f, err := openRegularFile("/proc/self/exe")
	if err != nil {
		return ""
	}
	defer f.Close()
	h := sha256.New()
	if _, err := io.Copy(h, f); err != nil {
		return ""
	}
	return hex.EncodeToString(h.Sum(nil))
}

// ping checks that the terminal answers.
func (c *cli) ping(args []string) int {
	f, err := parseArgs(args, flagSpec{"json": false})
	if err != nil {
		return c.usageError(err.Error(), usagePing)
	}
	if f.help {
		fmt.Fprintln(c.stdout, usagePing)
		return proto.ExitOK
	}
	if len(f.args) > 0 {
		return c.usageError("ping takes no arguments", usagePing)
	}
	s, err := c.connect()
	if err != nil {
		return c.fail(err)
	}
	defer s.close()
	raw, err := s.call(proto.MethodPing, nil, pingTimeout)
	if err != nil {
		return c.fail(err)
	}
	if code, ok := c.pending(raw, f.bools["json"]); ok {
		return code
	}
	var r proto.PingResult
	if err := json.Unmarshal(raw, &r); err != nil {
		return c.fail(errBadAnswer)
	}
	if f.bools["json"] {
		c.printRaw(raw)
		return proto.ExitOK
	}
	line := "connected to phroura " + s.hello.Terminal
	if s.hello.Session != nil {
		line += " (session " + s.hello.Session.Name + ")"
	}
	fmt.Fprintln(c.stdout, line)
	return proto.ExitOK
}

// pending handles a result that is still waiting for the user (§5.4,
// §7.2): it reports whether raw is one, and the exit code.
func (c *cli) pending(raw json.RawMessage, asJSON bool) (int, bool) {
	var p proto.PendingResult
	if json.Unmarshal(raw, &p) != nil || !p.Pending {
		return 0, false
	}
	if asJSON {
		c.printRaw(raw)
	} else {
		fmt.Fprintf(c.stdout, "pending %s — run: phroura wait %s\n", p.RequestID, p.RequestID)
	}
	return proto.ExitPending, true
}

// printRaw prints a result as the terminal sent it, for --json.
func (c *cli) printRaw(raw json.RawMessage) {
	c.stdout.Write(append(append([]byte(nil), raw...), '\n'))
}

// onNotify hears the terminal's notifications, on the connection's
// reader goroutine.
func (c *cli) onNotify(s *session, method string, params json.RawMessage) {
	if method == proto.NotifyRequestOffered {
		var p proto.RequestOfferedParams
		if json.Unmarshal(params, &p) == nil && p.Validate() == nil && s.noteOffered(p.RequestID) {
			c.delegateProgress("phroura: the card is on the phone too (%s)\n", p.RequestID)
		}
		return
	}
	if method != proto.NotifyRequestPending {
		return
	}
	var p proto.RequestPendingParams
	if json.Unmarshal(params, &p) != nil {
		return
	}
	s.notePending(p.RequestID)
	location := ""
	if s.phone {
		location = " on the phone"
	}
	if c.quietPending {
		if p.Method == proto.MethodAgentSpawn && c.delegatePending != nil {
			if s.phone {
				c.delegatePending.printAt(c, p.RequestID, location)
			} else {
				c.delegatePending.print(c, p.RequestID)
			}
		}
		return
	}
	if p.RequestID == "" {
		return
	}
	// Printed at once, so an agent whose command timeout kills the CLI
	// still finds the ID in the partial output (§5.4).
	format := "phroura: waiting for user%s (%s). If this command is killed by a timeout, run: phroura wait %s\n"
	if _, captured := c.stdout.(*delegateOutputCapture); captured {
		c.delegateProgress(format, location, p.RequestID, p.RequestID)
	} else {
		c.stderr.printf(format, location, p.RequestID, p.RequestID)
	}
}

// exitError is an error the CLI prints after "phroura: ", with its exit
// code. Its message never holds the token (AGENTS.md invariant 3).
type exitError struct {
	msg  string
	code int
}

func (e *exitError) Error() string { return e.msg }

// fail prints err after "phroura: " and returns its exit code: a
// *proto.Error prints as "<reason>: <message>" (§7.2).
func (c *cli) fail(err error) int {
	c.stderr.printf("phroura: %s\n", err.Error())
	if e, ok := proto.AsError(err); ok {
		return e.ExitCode()
	}
	var ee *exitError
	if errors.As(err, &ee) {
		return ee.code
	}
	return proto.ExitError
}

// usageError prints a usage error and the synopsis, and returns the exit
// code of usage errors.
func (c *cli) usageError(problem, synopsis string) int {
	c.stderr.printf("phroura: usage: %s\n%s\n", problem, synopsis)
	return proto.ExitUsage
}

// syncWriter serializes writes to stderr, which both the command and the
// connection's reader goroutine write to, flushing after each message.
type syncWriter struct {
	mu sync.Mutex
	w  io.Writer
}

func (s *syncWriter) printf(format string, args ...any) {
	s.mu.Lock()
	defer s.mu.Unlock()
	fmt.Fprintf(s.w, format, args...)
	flush(s.w)
}

// flush flushes w if it buffers.
func flush(w io.Writer) {
	if f, ok := w.(interface{ Flush() error }); ok {
		f.Flush()
	}
}
