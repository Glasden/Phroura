package helper

import (
	"context"
	"encoding/json"
	"io"
	"path"
	"slices"
	"strings"
	"time"

	"phroura/internal/proto"
)

const maxLaunchFile = 64 << 10

type launchRecord struct {
	Version int               `json:"version"`
	At      string            `json:"at"`
	Agents  []json.RawMessage `json:"agents"`
	Order   []string          `json:"order"`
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

func (s *serveState) launchGet() proto.LaunchGetResult {
	var record *launchRecord
	if dir, err := s.cli.launchDir(false); err == nil {
		defer dir.Close()
		if f, err := dir.open(); err == nil {
			record = readLaunchRecord(f)
			f.Close()
		}
	}
	return effectiveLaunch(record)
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
	dir, err := s.cli.launchDir(true)
	if err != nil {
		return proto.LaunchSetResult{}, proto.Errorf(proto.CodeInternalError, "launch settings are unavailable")
	}
	defer dir.Close()
	// The directory lock serializes separate serve processes as well as requests.
	if err := dir.lock(); err != nil {
		return proto.LaunchSetResult{}, proto.Errorf(proto.CodeInternalError, "launch settings lock failed")
	}
	if f, err := dir.open(); err == nil {
		record := readLaunchRecord(f)
		f.Close()
		if record != nil {
			var agents []proto.LaunchConfig
			b, _ := json.Marshal(record.Agents)
			if json.Unmarshal(b, &agents) == nil && slices.EqualFunc(agents, p.Agents, func(a, b proto.LaunchConfig) bool {
				return a.Kind == b.Kind && a.Command == b.Command && a.Resume == b.Resume && slices.Equal(a.Roots, b.Roots)
			}) && slices.Equal(record.Order, p.Order) {
				return proto.LaunchSetResult{Changed: false}, nil
			}
		}
	} else if !launchFileMissing(err) {
		return proto.LaunchSetResult{}, proto.Errorf(proto.CodeInternalError, "launch settings are unsafe")
	}
	record := struct {
		Version int                  `json:"version"`
		At      string               `json:"at"`
		Agents  []proto.LaunchConfig `json:"agents"`
		Order   []string             `json:"order"`
	}{1, s.cli.env.now().UTC().Format(time.RFC3339), p.Agents, p.Order}
	b, err := json.Marshal(record)
	if err != nil {
		return proto.LaunchSetResult{}, proto.Errorf(proto.CodeInvalidParams, "launch settings encoding failed")
	}
	// launch.get reads at most maxLaunchFile: a larger file would read back as defaults.
	if len(b)+1 > maxLaunchFile {
		return proto.LaunchSetResult{}, proto.Errorf(proto.CodeInvalidParams, "launch settings are too large")
	}
	if err := dir.write(append(b, '\n')); err != nil {
		return proto.LaunchSetResult{}, proto.Errorf(proto.CodeInternalError, "launch settings write failed")
	}
	return proto.LaunchSetResult{Changed: true}, nil
}

func (s *serveState) launchStart(ctx context.Context, p proto.LaunchStartParams) (any, error) {
	if err := p.Validate(); err != nil {
		return nil, err
	}
	if _, err := findExecutable(s.tmux.env, "tmux"); err != nil {
		return nil, proto.Errorf(proto.CodeUnsupported, "tmux is unavailable")
	}
	command := ""
	for _, a := range s.launchGet().Agents {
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
	return startLaunchSession(ctx, s.tmux, folder, proto.TmuxNewSessionParams{CWD: cwd, Input: command, Options: map[string]string{"status": "off"}, Cols: p.Cols, Rows: p.Rows})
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
