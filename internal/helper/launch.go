package helper

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io"
	"os"
	"os/exec"
	"path"
	"slices"
	"strings"
	"time"
	"unicode/utf8"

	"phroura/internal/proto"
)

const (
	maxLaunchFile   = 256 << 10
	launchFile      = "launch.json"
	coordinatorFile = "coordinator.md"
)

type launchRecord struct {
	Version     int               `json:"version"`
	At          string            `json:"at"`
	Agents      []json.RawMessage `json:"agents"`
	Order       []string          `json:"order"`
	Coordinator json.RawMessage   `json:"coordinator"`
}

// Invalid agent entries are decoded separately: an older or damaged entry must
// not discard valid settings published for the other kinds.
func readLaunchRecord(r io.Reader) *launchRecord {
	b, err := io.ReadAll(io.LimitReader(r, maxLaunchFile+1))
	var record launchRecord
	if err != nil || len(b) > maxLaunchFile || json.Unmarshal(b, &record) != nil || record.Version != 1 {
		return nil
	}
	return &record
}

func (s *serveState) readLaunchSettings() *launchRecord {
	dir, err := s.cli.launchDir(false)
	if err != nil {
		return nil
	}
	defer dir.Close()
	f, err := dir.open(launchFile)
	if err != nil {
		return nil
	}
	defer f.Close()
	return readLaunchRecord(f)
}

func (s *serveState) launchGet() proto.LaunchGetResult {
	return effectiveLaunch(s.readLaunchSettings())
}

func (record *launchRecord) coordinatorSystem() string {
	if record != nil {
		var settings proto.LaunchCoordinator
		if utf8.Valid(record.Coordinator) && json.Unmarshal(record.Coordinator, &settings) == nil && proto.ValidCoordinatorSystem(settings.System) {
			return settings.System
		}
	}
	return ""
}

func effectiveLaunch(record *launchRecord) proto.LaunchGetResult {
	settings := make(map[string]proto.LaunchAgent)
	for _, agent := range proto.Agents {
		if defaults, ok := proto.DefaultLaunch(agent.Kind); ok {
			settings[agent.Kind] = proto.LaunchAgent{LaunchConfig: defaults, Source: "default"}
		}
	}
	terminal := false
	if record != nil {
		// Duplicate kinds are ambiguous: fall back for that kind only.
		seen := make(map[string]bool)
		duplicates := make(map[string]bool)
		for _, raw := range record.Agents {
			var a proto.LaunchConfig
			if json.Unmarshal(raw, &a) != nil || a.Validate() != nil {
				continue
			}
			if seen[a.Kind] {
				duplicates[a.Kind] = true
				continue
			}
			seen[a.Kind] = true
			if len(a.Roots) == 0 {
				d, _ := proto.DefaultLaunch(a.Kind)
				a.Roots = d.Roots
			}
			settings[a.Kind] = proto.LaunchAgent{LaunchConfig: a, Source: "terminal"}
		}
		for kind := range duplicates {
			d, _ := proto.DefaultLaunch(kind)
			settings[kind] = proto.LaunchAgent{LaunchConfig: d, Source: "default"}
		}
	}
	result := proto.LaunchGetResult{Agents: []proto.LaunchAgent{}, Order: []string{}}
	appendKind := func(kind string) {
		if a, ok := settings[kind]; ok {
			a.Roles = proto.LaunchRoles(kind)
			result.Order = append(result.Order, kind)
			result.Agents = append(result.Agents, a)
			terminal = terminal || a.Source == "terminal"
			delete(settings, kind)
		}
	}
	if record != nil {
		for _, kind := range record.Order {
			appendKind(kind)
		}
	}
	for _, a := range proto.Agents {
		appendKind(a.Kind)
	}
	if terminal {
		result.At = record.At
	}
	return result
}

func (s *serveState) launchSet(p proto.LaunchSetParams) (proto.LaunchSetResult, error) {
	if err := p.Validate(); err != nil {
		return proto.LaunchSetResult{}, err
	}
	if p.Coordinator != nil && s.cli.publishedChannelTokens().contains(p.Coordinator.System) {
		return proto.LaunchSetResult{}, proto.Errorf(proto.CodeInvalidParams, "coordinator text contains protected channel data")
	}
	record := struct {
		Version     int                      `json:"version"`
		At          string                   `json:"at"`
		Agents      []proto.LaunchConfig     `json:"agents"`
		Order       []string                 `json:"order"`
		Coordinator *proto.LaunchCoordinator `json:"coordinator,omitempty"`
	}{1, s.cli.env.now().UTC().Format(time.RFC3339), p.Agents, p.Order, p.Coordinator}
	b, err := json.Marshal(record)
	if err != nil {
		return proto.LaunchSetResult{}, proto.Errorf(proto.CodeInvalidParams, "launch settings encoding failed")
	}
	if len(b)+1 > maxLaunchFile {
		return proto.LaunchSetResult{}, proto.Errorf(proto.CodeInvalidParams, "launch settings are too large")
	}
	dir, err := s.cli.launchDir(true)
	if err != nil {
		return proto.LaunchSetResult{}, proto.Errorf(proto.CodeInternalError, "launch settings are unavailable")
	}
	defer dir.Close()
	// The directory lock serializes separate serve processes as well as requests.
	if err := dir.lock(); err != nil {
		return proto.LaunchSetResult{}, proto.Errorf(proto.CodeInternalError, "launch settings lock failed")
	}
	if f, err := dir.open(launchFile); err == nil {
		record := readLaunchRecord(f)
		f.Close()
		if record != nil {
			var agents []proto.LaunchConfig
			b, _ := json.Marshal(record.Agents)
			if json.Unmarshal(b, &agents) == nil && slices.EqualFunc(agents, p.Agents, func(a, b proto.LaunchConfig) bool {
				return a.Kind == b.Kind && a.Command == b.Command && a.Resume == b.Resume && slices.Equal(a.Roots, b.Roots)
			}) && slices.Equal(record.Order, p.Order) && sameLaunchCoordinator(record, p.Coordinator) {
				return proto.LaunchSetResult{Changed: false}, nil
			}
		}
	} else if !os.IsNotExist(err) {
		return proto.LaunchSetResult{}, proto.Errorf(proto.CodeInternalError, "launch settings are unsafe")
	}
	if err := dir.write(launchFile, append(b, '\n')); err != nil {
		return proto.LaunchSetResult{}, proto.Errorf(proto.CodeInternalError, "launch settings write failed")
	}
	return proto.LaunchSetResult{Changed: true}, nil
}

func sameLaunchCoordinator(record *launchRecord, coordinator *proto.LaunchCoordinator) bool {
	if coordinator == nil {
		return len(record.Coordinator) == 0
	}
	return record.coordinatorSystem() == coordinator.System
}

func (s *serveState) launchStart(ctx context.Context, p proto.LaunchStartParams) (any, error) {
	if err := p.Validate(); err != nil {
		return nil, err
	}
	if p.Role != "" && p.Resume != "" && s.roles.current(s.cli.env)[roleKey{p.Agent, p.Resume}] != p.Role {
		return nil, proto.Errorf(proto.CodeInvalidParams, "resume conversation has no coordinator role")
	}
	if _, err := findExecutable(s.tmux.env, "tmux"); err != nil {
		return nil, proto.Errorf(proto.CodeUnsupported, "tmux is unavailable")
	}
	command := ""
	record := s.readLaunchSettings()
	for _, a := range effectiveLaunch(record).Agents {
		if a.Kind != p.Agent {
			continue
		}
		command = a.Command
		if p.Resume != "" {
			if a.Resume == "" {
				return nil, proto.Errorf(proto.CodeInvalidParams, "agent has no resume command")
			}
			command = strings.ReplaceAll(a.Resume, "{id}", p.Resume)
		}
		break
	}
	if command == "" || !proto.ValidInputLine(command) {
		return nil, proto.Errorf(proto.CodeInvalidParams, "invalid launch command")
	}
	home, _ := s.tmux.env.homeDir()
	cwd := p.CWD
	if cwd == "~" || strings.HasPrefix(cwd, "~/") {
		if home == "" {
			return nil, proto.Errorf(proto.CodeNotFound, "home directory is unavailable")
		}
		cwd = path.Join(home, strings.TrimPrefix(cwd, "~"))
	}
	cwd = path.Clean(cwd)
	folder := proto.SessionFolder(cwd, home)
	options := map[string]string{"status": "off"}
	if p.Role != "" {
		var err error
		command, err = s.coordinatorLine(ctx, record, p.Agent, command)
		if err != nil {
			return nil, err
		}
		options[roleOption] = p.Role
	}
	return startLaunchSession(ctx, s.tmux, folder, proto.TmuxNewSessionParams{CWD: cwd, Input: command, Options: options, Cols: p.Cols, Rows: p.Rows})
}

func (s *serveState) coordinatorLine(ctx context.Context, record *launchRecord, kind, command string) (string, error) {
	system := record.coordinatorSystem()
	if system == "" {
		system = proto.DefaultCoordinatorSystem
	}
	if s.cli.publishedChannelTokens().contains(system) {
		return "", proto.Errorf(proto.CodeInvalidParams, "coordinator text contains protected channel data")
	}
	home, _ := s.cli.env.homeDir()
	// Keep the same traversal as opening HOME, including any symlink before "..".
	filename := strings.TrimRight(home, "/") + "/.phroura/" + coordinatorFile
	if !path.IsAbs(home) || strings.ContainsAny(filename, "'\\") || !proto.ValidInputLine(filename) {
		return "", proto.Errorf(proto.CodeInternalError, "coordinator file path is invalid")
	}
	if err := writeCoordinator(s.cli.env, system); err != nil {
		return "", proto.Errorf(proto.CodeInternalError, "coordinator file write failed")
	}
	spec, _ := proto.LookupAgent(kind)
	line := command + " " + spec.CoordinatorFlag + " \"$(cat '" + filename + "')\""
	if err := s.tmux.checkCoordinatorLine(ctx, line); err != nil {
		return "", err
	}
	return line, nil
}

func writeCoordinator(env Env, system string) error {
	dir, err := openLaunchDirectory(env, true)
	if err != nil {
		return err
	}
	defer dir.Close()
	if err := dir.lock(); err != nil {
		return err
	}
	body := []byte(system)
	if f, err := dir.open(coordinatorFile); err == nil {
		info, statErr := f.Stat()
		old, err := io.ReadAll(io.LimitReader(f, int64(len(body)+1)))
		f.Close()
		if statErr != nil {
			return statErr
		}
		if err != nil {
			return err
		}
		if info.Mode() == 0600 && bytes.Equal(old, body) {
			return nil
		}
	} else if !os.IsNotExist(err) {
		return err
	}
	return dir.write(coordinatorFile, body)
}

func (t tmuxRunner) checkCoordinatorLine(ctx context.Context, line string) error {
	// start-server allows the lookup to read tmux's configuration even when
	// this will be the first session. An empty server normally exits on its own.
	out, err := t.runEscaped(ctx, "start-server", ";", "show-options", "-gv", "default-shell", ";", "show-options", "-gv", "default-command")
	shell, command, found := strings.Cut(string(out), "\n")
	if err != nil || !found {
		return proto.Errorf(proto.CodeInternalError, "shell lookup failed")
	}
	shell = launchShellPath(shell, command)
	if err := validateLaunchShell(ctx, shell, "coordinator sessions require fish 3.4 or later"); err != nil {
		return err
	}
	return validateLaunchLine(ctx, shell, line, "launch line failed shell syntax check")
}

func launchShellPath(shell, command string) string {
	if fields := strings.Fields(command); len(fields) > 0 {
		return strings.Trim(fields[0], "'\"")
	}
	return strings.TrimSpace(shell)
}

// fishVersionError is empty for launch lines that do not use prompt files.
func validateLaunchShell(ctx context.Context, shell, fishVersionError string) error {
	switch path.Base(shell) {
	case "sh", "bash", "dash", "zsh", "ksh":
	case "fish":
		if fishVersionError != "" {
			check, cancel := context.WithTimeout(ctx, 2*time.Second)
			version, err := exec.CommandContext(check, shell, "--version").Output()
			cancel()
			if err == nil && spawnOldFish(string(version)) {
				return proto.Errorf(proto.CodeUnsupported, "%s", fishVersionError)
			}
		}
	default:
		return proto.Errorf(proto.CodeUnsupported, "shell is unsupported")
	}
	return nil
}

func validateLaunchLine(ctx context.Context, shell, line, syntaxError string) error {
	if len(line) > proto.MaxSpawnLineBytes {
		return proto.Errorf(proto.CodeInvalidParams, "launch line is too long")
	}
	if !proto.ValidInputLine(line) {
		return proto.Errorf(proto.CodeInvalidParams, "launch line is invalid")
	}
	args := []string{"-n", "-c", line}
	switch path.Base(shell) {
	case "zsh":
		args = append([]string{"-f"}, args...)
	case "fish":
		args = append([]string{"--no-config"}, args...)
	}
	check, cancel := context.WithTimeout(ctx, 2*time.Second)
	defer cancel()
	// Discard diagnostics, which may echo private parts of the command.
	err := exec.CommandContext(check, shell, args...).Run()
	var exit *exec.ExitError
	if errors.As(err, &exit) && check.Err() == nil {
		return proto.Errorf(proto.CodeInvalidParams, "%s", syntaxError)
	}
	return nil // missing shell/timeouts are optional checks
}

// Keep the naming/retry loop independent of file access, so concurrent-name
// collisions can be reproduced without depending on scheduler timing.
type launchSessionRunner interface {
	exists(context.Context, string) (bool, error)
	newSession(context.Context, proto.TmuxNewSessionParams) (any, error)
}

func startLaunchSession(ctx context.Context, runner launchSessionRunner, folder string, params proto.TmuxNewSessionParams) (any, error) {
	rejected := make(map[string]bool)
	for attempt := 0; attempt < 16; attempt++ {
		var lookupErr error
		params.Name = proto.SessionName(folder, func(name string) bool {
			if rejected[name] {
				return true
			}
			exists, err := runner.exists(ctx, name)
			if err != nil {
				lookupErr = err
				return false
			}
			return exists
		})
		if lookupErr != nil {
			return nil, lookupErr
		}
		if !proto.ValidNewSessionName(params.Name) {
			return nil, proto.Errorf(proto.CodeInvalidParams, "invalid launch session name")
		}
		_, err := runner.newSession(ctx, params)
		if err == nil {
			return proto.LaunchStartResult{Name: params.Name}, nil
		}
		e, ok := proto.AsError(err)
		if !ok {
			return nil, err
		}
		collision := e.Code == proto.CodeInvalidParams && e.Message == "session already exists"
		// newSession's initial lookup can lose a race to another creator.
		// Older implementations report that creation failure generically;
		// only retry it when the exact name is now demonstrably occupied.
		if e.Code == proto.CodeInternalError && e.Message == "tmux session creation failed" {
			taken, lookupErr := runner.exists(ctx, params.Name)
			collision = lookupErr == nil && taken
		}
		if !collision {
			return nil, err
		}
		rejected[params.Name] = true
	}
	return nil, proto.Errorf(proto.CodeInternalError, "launch session name retries exhausted")
}
