package helper

import (
	"context"
	"io"
	"os"
	"os/exec"
	"path"
	"slices"
	"strings"
	"time"

	"phroura/internal/proto"
)

const maxAgyModelCatalogBytes = 1 << 20

var agyModelEfforts = []string{"low", "medium", "high", "xhigh", "max"}

func (agyAgent) AgentModelOptions(ctx context.Context, env Env) []proto.AgentModelOption {
	executable := agentCatalogExecutable(env, "agy")
	home, _ := env.homeDir()
	if executable == "" || !path.IsAbs(home) {
		return nil
	}
	var environ []string
	if env.Environ != nil {
		environ = env.Environ()
	}
	return runAgyModelCatalog(ctx, executable, home, environ, nil)
}

func runAgyModelCatalog(ctx context.Context, executable, home string, environ []string, pinned *os.File) []proto.AgentModelOption {
	ctx, cancel := context.WithTimeout(ctx, 15*time.Second)
	defer cancel()
	cmd := exec.CommandContext(ctx, executable, "models")
	if pinned != nil {
		// Execute the inode verified against the running TUI even if an
		// updater replaces the installed name before exec.
		cmd.Path = "/proc/self/fd/3"
		cmd.ExtraFiles = []*os.File{pinned}
	}
	cmd.Dir = home
	cmd.Env = append([]string{}, environ...)
	// A nil Stdin is /dev/null. Keep command output out of diagnostics.
	cmd.Stderr = io.Discard
	cmd.WaitDelay = 150 * time.Millisecond
	output := commandOutput{limit: maxAgyModelCatalogBytes}
	cmd.Stdout = &output
	if err := runCatalogCommand(cmd); err != nil || ctx.Err() != nil || output.overflow {
		return nil
	}
	return parseAgyAgentModelCatalog(output.buffer.String())
}

func parseAgyAgentModelCatalog(data string) []proto.AgentModelOption {
	var models []proto.AgentModelOption
	indices := make(map[string]int)
	for line := range strings.Lines(data) {
		line = strings.TrimSuffix(strings.TrimSuffix(line, "\n"), "\r")
		if strings.Count(line, "\t") != 1 {
			continue
		}
		id, name, _ := strings.Cut(line, "\t")
		var effort string
		for _, level := range agyModelEfforts {
			if family, ok := strings.CutSuffix(id, "-"+level); ok && family != "" {
				id, effort = family, level
				break
			}
		}
		if !proto.ValidPresetModel(id) {
			continue
		}
		i, exists := indices[id]
		if !exists {
			if len(models) == proto.MaxAgentModels {
				continue
			}
			// Only a trailing effort annotation is removed. Other parentheses
			// (for example Orchestrator (Argon)) belong to the display name.
			if effort != "" {
				if start := strings.LastIndex(name, " ("); start >= 0 && strings.HasSuffix(name, ")") && slices.Contains(agyModelEfforts, strings.ToLower(name[start+2:len(name)-1])) {
					name = name[:start]
				}
			}
			i = len(models)
			indices[id] = i
			models = append(models, proto.AgentModelOption{ID: id, Name: agentCatalogName(id, name)})
		}
		if effort != "" && !slices.Contains(models[i].Efforts, effort) {
			models[i].Efforts = append(models[i].Efforts, effort)
		}
	}
	for i := range models {
		slices.SortFunc(models[i].Efforts, func(a, b string) int {
			return slices.Index(agyModelEfforts, a) - slices.Index(agyModelEfforts, b)
		})
	}
	return models
}
