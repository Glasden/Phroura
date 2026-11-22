package helper

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io"
	"os/exec"
	"path"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"time"

	"phroura/internal/proto"
)

const maxAgyUsageOutput = 256 << 10

func (agyAgent) ProbeUsage(ctx context.Context, env Env) proto.UsageProbeResult {
	return probeAgyUsage(ctx, env, 5*time.Second, 30*time.Second)
}

func probeAgyUsage(ctx context.Context, env Env, versionTimeout, queryTimeout time.Duration) proto.UsageProbeResult {
	failed := proto.UsageProbeResult{Reason: proto.UsageProbeFailed}
	executable := agentCatalogExecutable(env, "agy")
	if executable == "" {
		return proto.UsageProbeResult{Reason: proto.UsageProbeMissing}
	}
	home, _ := env.homeDir()
	config := path.Join(home, ".gemini")
	if !proto.ValidUsagePath(config) {
		return failed
	}
	environ := []string{}
	if env.Environ != nil {
		for _, entry := range env.Environ() {
			key, _, _ := strings.Cut(entry, "=")
			if key != "TMUX" && key != "TMUX_PANE" {
				environ = append(environ, entry)
			}
		}
	}
	version, err := runAgyUsageCommand(ctx, versionTimeout, executable, home, environ, "--version")
	if err != nil {
		return failed
	}
	if !agyUsageVersionSupported(version) {
		return proto.UsageProbeResult{Reason: proto.UsageProbeUnsupported}
	}

	creditsDone := make(chan *proto.UsageCredits, 1)
	go func() {
		out, _ := runAgyUsageCommand(ctx, queryTimeout, executable, home, environ, "-p", "/credits", "--output-format", "json")
		creditsDone <- parseAgyUsageCredits(out)
	}()
	out, err := runAgyUsageCommand(ctx, queryTimeout, executable, home, environ, "-p", "/usage", "--output-format", "json")
	credits := <-creditsDone
	if err != nil {
		var exit *exec.ExitError
		if errors.As(err, &exit) && exit.ExitCode() == 2 {
			return proto.UsageProbeResult{Reason: proto.UsageProbeAPIKey}
		}
		return failed
	}
	groups := parseAgyUsageGroups(out)
	if len(groups) == 0 {
		return failed
	}
	return proto.UsageProbeResult{Usage: &proto.AgentUsage{
		Agent: proto.AgentAgy, Home: config, At: proto.UsageTime(env.now()),
		Limits: slices.Clone(groups[0].Limits), Groups: groups, Credits: credits,
	}}
}

// A failed command never yields output to parse, even if it wrote valid JSON.
func runAgyUsageCommand(ctx context.Context, timeout time.Duration, executable, home string, environ []string, args ...string) ([]byte, error) {
	ctx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()
	cmd := exec.CommandContext(ctx, executable, args...)
	cmd.Dir = home
	cmd.Env = environ
	// A nil Stdin is /dev/null. Keep command output out of diagnostics.
	cmd.Stderr = io.Discard
	cmd.WaitDelay = 150 * time.Millisecond
	output := commandOutput{limit: maxAgyUsageOutput}
	cmd.Stdout = &output
	err := runCatalogCommand(cmd)
	if ctx.Err() != nil {
		return nil, ctx.Err()
	}
	if output.overflow {
		return nil, io.ErrShortBuffer
	}
	if err != nil {
		return nil, err
	}
	return output.buffer.Bytes(), nil
}

var agyUsageVersion = regexp.MustCompile(`^([0-9]+)\.([0-9]+)\.([0-9]+)(?:[-+]\S+)?$`)

func agyUsageVersionSupported(out []byte) bool {
	line, _, _ := bytes.Cut(out, []byte("\n"))
	match := agyUsageVersion.FindSubmatch(bytes.TrimSpace(line))
	if match == nil {
		return false
	}
	var version [3]uint64
	for i := range version {
		value, err := strconv.ParseUint(string(match[i+1]), 10, 64)
		if err != nil {
			return false
		}
		version[i] = value
	}
	return slices.Compare(version[:], []uint64{1, 1, 11}) >= 0
}

func agyUsageData(out []byte, command string) map[string]json.RawMessage {
	fields := usageObject(out)
	var numTurns *int
	if claudeModelText(fields["status"]) != "SUCCESS" || json.Unmarshal(fields["num_turns"], &numTurns) != nil || numTurns == nil || *numTurns != 0 {
		return nil
	}
	cmd := usageObject(fields["command"])
	if claudeModelText(cmd["name"]) != command {
		return nil
	}
	return usageObject(cmd["data"])
}

func parseAgyUsageGroups(out []byte) []proto.UsageGroup {
	var rawGroups []json.RawMessage
	if json.Unmarshal(agyUsageData(out, "usage")["groups"], &rawGroups) != nil {
		return nil
	}
	var groups []proto.UsageGroup
	for _, raw := range rawGroups {
		fields := usageObject(raw)
		name := claudeModelText(fields["name"])
		if !proto.ValidUsageGroupName(name) {
			continue
		}
		var buckets []json.RawMessage
		if json.Unmarshal(fields["buckets"], &buckets) != nil {
			continue
		}
		var limits []proto.UsageLimit
		for _, bucket := range buckets {
			l, ok := agyUsageLimit(bucket)
			if ok && !slices.ContainsFunc(limits, func(old proto.UsageLimit) bool { return old.Window == l.Window }) {
				limits = append(limits, l)
			}
		}
		if len(limits) == 0 {
			continue
		}
		slices.SortFunc(limits, func(a, b proto.UsageLimit) int { return a.Window - b.Window })
		groups = append(groups, proto.UsageGroup{Name: name, Limits: limits})
		if len(groups) == proto.MaxUsageGroups {
			break
		}
	}
	return groups
}

func agyUsageLimit(raw json.RawMessage) (proto.UsageLimit, bool) {
	fields := usageObject(raw)
	var window int
	switch claudeModelText(fields["window"]) {
	case "5h":
		window = 300
	case "weekly":
		window = 10080
	default:
		return proto.UsageLimit{}, false
	}
	var remaining *float64
	if json.Unmarshal(fields["remaining_fraction"], &remaining) != nil || remaining == nil || *remaining < 0 || *remaining > 1 {
		return proto.UsageLimit{}, false
	}
	reset, err := time.Parse(time.RFC3339, claudeModelText(fields["reset_time"]))
	if err != nil {
		return proto.UsageLimit{}, false
	}
	l := proto.UsageLimit{Window: window, Used: min(100, max(0, (1-*remaining)*100)), ResetsAt: proto.UsageTime(reset)}
	return l, l.Valid()
}

func parseAgyUsageCredits(out []byte) *proto.UsageCredits {
	var credits proto.UsageCredits
	if json.Unmarshal(agyUsageData(out, "credits")["remaining_credits"], &credits.Balance) != nil || !credits.Valid() {
		return nil
	}
	return &credits
}
