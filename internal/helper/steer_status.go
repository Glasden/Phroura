package helper

import (
	"bufio"
	"io"
	"math"
	"os"
	"path"
	"strconv"
	"strings"
	"sync"
	"time"
	"unicode/utf8"

	"phroura/internal/proto"
)

// agentSteerState is what serve reads from an agent process's key configuration
// (§6.5 steer, §6.34, ADR-0098).
type agentSteerState struct {
	// Steer is proto.SteerReady, SteerRestart or SteerSetup; "" for an agent
	// without ChatSteer.
	Steer string
	// SendNow and Withdraw report whether the keys used by each action retain
	// their default behavior. They are independent of the submit chords.
	SendNow  bool
	Withdraw bool
	// PromptClearRebound: Ctrl+U has another action, so a prompt's own field is
	// not cleared with it (§6.20 step 8). Only agy reads this from its file.
	PromptClearRebound bool
}

// agentSteer reads the configuration the agent process with this PID uses.
func (s *serveState) agentSteer(kind string, agentPID int) agentSteerState {
	if s.steerFor != nil {
		return s.steerFor(kind, agentPID)
	}
	return readAgentSteer(s.cli.env, &s.selfStates.steer, kind, agentPID)
}

type steerConfigEntry struct {
	info  os.FileInfo
	state agentSteerState
	real  string
}

type steerConfigCache struct {
	mu          sync.Mutex
	files       map[string]steerConfigEntry
	steerRecord struct {
		name    string
		info    os.FileInfo
		entries map[string]string
	}
}

func readAgentSteer(env Env, cache *steerConfigCache, kind string, pid int) agentSteerState {
	spec, ok := proto.LookupAgent(kind)
	reader, canSteer := lookupAdapter(kind).(steerConfigReader)
	if !ok || !spec.ChatSteer || !canSteer {
		return agentSteerState{}
	}
	unavailable := agentSteerState{Steer: proto.SteerSetup}
	if pid <= 0 {
		return unavailable
	}
	proc := path.Join(env.ProcRoot, strconv.Itoa(pid))
	config := steerProcessConfig(env, proc, spec)
	if config == "" {
		return unavailable
	}
	name := proto.LookupSetupFile(kind, proto.SetupKeys).Name
	if spec.ChatSteerDefaultKey {
		source, ok := reader.(interface{ DefaultSteerConfigFile() string })
		if !ok {
			return unavailable
		}
		name = source.DefaultSteerConfigFile()
	}
	if name == "" {
		return unavailable
	}
	return reader.ReadSteerConfig(env, cache, path.Join(config, name), pid)
}

func steerProcessConfig(env Env, proc string, spec proto.AgentSpec) string {
	data := readSelfStateFile(env, path.Join(proc, "environ"), maxCmdlineSize)
	if len(data) == 0 || data[len(data)-1] != 0 {
		return ""
	}
	var config, home string
	for field := range strings.SplitSeq(string(data), "\x00") {
		key, value, _ := strings.Cut(field, "=")
		if key == "HOME" {
			home = value
		} else if key != "" && key == spec.SetupEnv {
			config = value
		}
	}
	if config == "" && path.IsAbs(home) {
		config = path.Join(home, spec.SetupDefault)
	}
	if !path.IsAbs(config) || !utf8.ValidString(config) {
		return ""
	}
	return config
}

type steerConfigSource struct {
	parse           func([]byte) agentSteerState
	missingDefaults bool
	resolvePath     bool
}

func (c *steerConfigCache) read(name, kind string, source steerConfigSource) steerConfigEntry {
	entry := steerConfigEntry{state: agentSteerState{Steer: proto.SteerSetup}, real: name}
	info, err := os.Stat(name)
	if err != nil {
		if source.missingDefaults && os.IsNotExist(err) {
			_, linkErr := os.Lstat(name)
			entry.state.SendNow = os.IsNotExist(linkErr)
			entry.state.Withdraw = entry.state.SendNow
		}
		return entry
	}
	if !info.Mode().IsRegular() || info.Size() > tmuxSetupLimit {
		return entry
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	key := kind + "\x00" + name
	if old, ok := c.files[key]; ok && sameSteerFile(old.info, info) {
		return old
	}
	file, err := openRegularFile(name)
	if err != nil {
		return entry
	}
	defer file.Close()
	opened, err := file.Stat()
	if err != nil || !sameSteerFile(info, opened) {
		return entry
	}
	if source.resolvePath {
		if real, err := os.Readlink("/proc/self/fd/" + strconv.FormatUint(uint64(file.Fd()), 10)); err == nil {
			entry.real = real
		}
	}
	data, err := io.ReadAll(io.LimitReader(file, tmuxSetupLimit+1))
	if err != nil || len(data) > tmuxSetupLimit {
		return entry
	}
	after, err := file.Stat()
	if err != nil || !sameSteerFile(info, after) {
		return entry
	}
	entry.info = info
	entry.state = source.parse(data)
	if len(c.files) >= 64 {
		clear(c.files)
	}
	if c.files == nil {
		c.files = make(map[string]steerConfigEntry)
	}
	c.files[key] = entry
	return entry
}

func sameSteerFile(a, b os.FileInfo) bool {
	return os.SameFile(a, b) && a.Size() == b.Size() && a.ModTime().Equal(b.ModTime()) && a.Mode() == b.Mode()
}

func steerProcessStartedAt(env Env, pid int) (time.Time, bool) {
	if env.ProcRoot == "" || pid <= 0 {
		return time.Time{}, false
	}
	proc := path.Join(env.ProcRoot, strconv.Itoa(pid))
	ticks, err := strconv.ParseUint(processStartTicks(env, proc, pid), 10, 64)
	if err != nil {
		return time.Time{}, false
	}
	file, err := openRegularFile(path.Join(env.ProcRoot, "stat"))
	if err != nil {
		return time.Time{}, false
	}
	defer file.Close()
	scanner := bufio.NewScanner(io.LimitReader(file, tmuxSetupLimit))
	scanner.Buffer(make([]byte, 4096), tmuxSetupLimit)
	for scanner.Scan() {
		at, ok := strings.CutPrefix(scanner.Text(), "btime ")
		if !ok {
			continue
		}
		boot, err := strconv.ParseInt(strings.TrimSpace(at), 10, 64)
		if err != nil || boot <= 0 {
			return time.Time{}, false
		}
		// Linux exposes procfs starttime in USER_HZ (100 ticks per
		// second on both helper architectures, amd64 and arm64).
		const userHz = 100
		seconds := int64(ticks / userHz)
		if boot > math.MaxInt64-seconds {
			return time.Time{}, false
		}
		return time.Unix(boot+seconds, 0), true
	}
	return time.Time{}, false
}
