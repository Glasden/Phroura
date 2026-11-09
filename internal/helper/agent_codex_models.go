package helper

import (
	"cmp"
	"context"
	"encoding/json"
	"io"
	"os"
	"os/exec"
	"path"
	"slices"
	"strconv"
	"strings"
	"time"
	"unicode/utf8"

	"phroura/internal/proto"
)

const maxCodexModelCatalogBytes = 4 << 20

func (codexAgent) ChatModelOptions(ctx context.Context, env Env, pid int, root string) []proto.ChatModelOption {
	if models := parseCodexModelCatalog(readCodexModelCache(env, root)); len(models) > 0 {
		return models
	}
	return parseCodexModelCatalog(bundledCodexModelCatalog(ctx, env, pid))
}

func readCodexModelCache(env Env, root string) []byte {
	if root == "" {
		return nil
	}
	// The same no-follow, nonblocking, owned-regular-file policy as rollouts.
	f, _, _, err := openChatFile(path.Join(root, "models_cache.json"), env)
	if err != nil {
		return nil
	}
	defer f.Close()
	data, err := io.ReadAll(io.LimitReader(f, maxCodexModelCatalogBytes+1))
	if err != nil || len(data) > maxCodexModelCatalogBytes {
		return nil
	}
	return data
}

func bundledCodexModelCatalog(ctx context.Context, env Env, pid int) []byte {
	executable := codexCatalogExecutable(env, pid)
	if executable == "" {
		return nil
	}
	dir, err := os.MkdirTemp("", "phroura-codex-models-")
	if err != nil {
		return nil
	}
	defer os.RemoveAll(dir)
	ctx, cancel := context.WithTimeout(ctx, 2*time.Second)
	defer cancel()
	cmd := exec.CommandContext(ctx, executable, "debug", "models", "--bundled")
	cmd.Dir = dir
	cmd.Env = []string{"CODEX_HOME=" + dir, "HOME=" + dir, "XDG_CONFIG_HOME=" + dir, "XDG_DATA_HOME=" + dir}
	cmd.WaitDelay = 150 * time.Millisecond
	output := commandOutput{limit: maxCodexModelCatalogBytes}
	cmd.Stdout = &output
	if err := cmd.Run(); err != nil || output.overflow {
		return nil
	}
	return output.buffer.Bytes()
}

// Match a trusted lookup path to the active executable. A matching process
// name alone does not authorize executing a binary discovered via /proc.
func codexCatalogExecutable(env Env, pid int) string {
	live, err := os.Stat(path.Join(env.ProcRoot, strconv.Itoa(pid), "exe"))
	if err != nil || !live.Mode().IsRegular() {
		return ""
	}
	executable, _ := findExecutable(env, "codex")
	home, _ := env.homeDir()
	candidates := []string{executable}
	if path.IsAbs(home) {
		candidates = append(candidates, path.Join(home, ".local/bin/codex"))
	}
	for _, name := range candidates {
		if !path.IsAbs(name) {
			continue
		}
		if info, err := os.Stat(name); err == nil && os.SameFile(live, info) {
			return name
		}
	}
	return ""
}

type codexCatalogModel struct {
	ID            string `json:"slug"`
	Name          string `json:"display_name"`
	Visibility    string `json:"visibility"`
	Priority      int    `json:"priority"`
	DefaultEffort string `json:"default_reasoning_level"`
	Efforts       []struct {
		Effort string `json:"effort"`
	} `json:"supported_reasoning_levels"`
}

func parseCodexModelCatalog(data []byte) []proto.ChatModelOption {
	var raw struct {
		Models []json.RawMessage `json:"models"`
	}
	if json.Unmarshal(data, &raw) != nil {
		return nil
	}
	var models []codexCatalogModel
	for _, row := range raw.Models {
		var model codexCatalogModel
		if utf8.Valid(row) && json.Unmarshal(row, &model) == nil && model.Visibility == "list" && proto.ValidCodexChatModelID(model.ID) {
			models = append(models, model)
		}
	}
	slices.SortStableFunc(models, func(a, b codexCatalogModel) int { return cmp.Compare(a.Priority, b.Priority) })
	var result []proto.ChatModelOption
	seen := make(map[string]bool)
	for _, model := range models {
		if seen[model.ID] {
			continue
		}
		option := proto.ChatModelOption{ID: model.ID}
		if name := strings.TrimSpace(model.Name); proto.ValidChatModelName(name) {
			option.Name = name
		}
		for _, level := range model.Efforts {
			if proto.ValidCodexChatEffort(level.Effort) && !slices.Contains(option.Efforts, level.Effort) {
				option.Efforts = append(option.Efforts, level.Effort)
			}
		}
		if len(option.Efforts) == 0 {
			continue
		}
		if slices.Contains(option.Efforts, model.DefaultEffort) {
			option.DefaultEffort = model.DefaultEffort
		}
		seen[model.ID] = true
		result = append(result, option)
		if len(result) == proto.MaxChatModels {
			break
		}
	}
	return result
}
