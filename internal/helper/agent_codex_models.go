package helper

import (
	"cmp"
	"context"
	"encoding/json"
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

func (codexAgent) AgentModelOptions(ctx context.Context, env Env) []proto.AgentModelOption {
	root := env.getenv("CODEX_HOME")
	if !path.IsAbs(root) {
		home, _ := env.homeDir()
		if path.IsAbs(home) {
			root = path.Join(home, ".codex")
		} else {
			root = ""
		}
	}
	if models := parseCodexAgentModelCatalog(readCodexModelCache(env, root)); len(models) > 0 {
		return models
	}
	return parseCodexAgentModelCatalog(runBundledCodexModelCatalog(ctx, agentCatalogExecutable(env, "codex")))
}

func parseCodexAgentModelCatalog(data []byte) []proto.AgentModelOption {
	var result []proto.AgentModelOption
	seen := make(map[string]bool)
	for _, model := range decodeCodexModelCatalog(data, proto.ValidPresetModel) {
		if seen[model.ID] {
			continue
		}
		option := proto.AgentModelOption{ID: model.ID, Name: agentCatalogName(model.ID, string(model.Name)), Tiers: model.Tiers.validIDs()}
		for _, level := range model.Efforts {
			if effort := string(level.Effort); proto.ValidPresetEffort(effort) && !slices.Contains(option.Efforts, effort) && len(option.Efforts) < proto.MaxAgentModelEfforts {
				option.Efforts = append(option.Efforts, effort)
			}
		}
		if def := string(model.DefaultEffort); slices.Contains(option.Efforts, def) {
			option.DefaultEffort = def
		}
		seen[model.ID] = true
		result = append(result, option)
		if len(result) == proto.MaxAgentModels {
			break
		}
	}
	return result
}

func (codexAgent) ChatModelOptions(ctx context.Context, env Env, pid int, root string) []proto.ChatModelOption {
	if models := parseCodexModelCatalog(readCodexModelCache(env, root)); len(models) > 0 {
		return models
	}
	return parseCodexModelCatalog(bundledCodexModelCatalog(ctx, env, pid))
}

func codexProcessConfig(env Env, pid int) string {
	data := readSelfStateFile(env, path.Join(env.ProcRoot, strconv.Itoa(pid), "environ"), maxCmdlineSize)
	if len(data) == 0 || data[len(data)-1] != 0 {
		return ""
	}
	var config, home string
	for field := range strings.SplitSeq(string(data), "\x00") {
		key, value, _ := strings.Cut(field, "=")
		switch key {
		case "CODEX_HOME":
			config = value
		case "HOME":
			home = value
		}
	}
	if path.IsAbs(config) {
		return config
	}
	if path.IsAbs(home) {
		return path.Join(home, ".codex")
	}
	return ""
}

func readCodexModelCache(env Env, root string) []byte {
	if root == "" {
		return nil
	}
	return readAgentCatalogFile(env, path.Join(root, "models_cache.json"), maxCodexModelCatalogBytes)
}

func bundledCodexModelCatalog(ctx context.Context, env Env, pid int) []byte {
	return runBundledCodexModelCatalog(ctx, codexCatalogExecutable(env, pid))
}

func runBundledCodexModelCatalog(ctx context.Context, executable string) []byte {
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
	if err := runCatalogCommand(cmd); err != nil || ctx.Err() != nil || output.overflow {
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
	ID            string              `json:"slug"`
	Name          codexText           `json:"display_name"`
	Visibility    string              `json:"visibility"`
	Priority      int                 `json:"priority"`
	DefaultEffort codexText           `json:"default_reasoning_level"`
	Efforts       []codexCatalogLevel `json:"supported_reasoning_levels"`
	// Tiers are the service tiers beyond the standard one, by which Codex
	// decides whether a model takes a configured service_tier: not
	// additional_speed_tiers (ADR-0102).
	Tiers codexCatalogTiers `json:"service_tiers"`
}

// codexText is an optional string of Codex's catalog: any other JSON leaves it
// empty, so that a bad name or level drops itself and not its model (§6.27).
type codexText string

func (t *codexText) UnmarshalJSON(data []byte) error {
	var s string
	if json.Unmarshal(data, &s) == nil {
		*t = codexText(s)
	}
	return nil
}

// codexCatalogLevel is one of a model's reasoning levels; one that is not an
// object leaves Effort empty, which no effort rule takes.
type codexCatalogLevel struct{ Effort codexText }

func (l *codexCatalogLevel) UnmarshalJSON(data []byte) error {
	var v struct {
		Effort codexText `json:"effort"`
	}
	if json.Unmarshal(data, &v) == nil {
		l.Effort = v.Effort
	}
	return nil
}

// codexCatalogTiers are a model's service tiers; anything but an array
// leaves none, and drops the field rather than the model.
type codexCatalogTiers []codexCatalogTier

func (t *codexCatalogTiers) UnmarshalJSON(data []byte) error {
	var v []codexCatalogTier
	if json.Unmarshal(data, &v) == nil {
		*t = v
	}
	return nil
}

func (t codexCatalogTiers) validIDs() []string {
	var ids []string
	for _, tier := range t {
		if id := string(tier.ID); proto.ValidAgentModelTier(id) && !slices.Contains(ids, id) {
			ids = append(ids, id)
			if len(ids) == proto.MaxAgentModelTiers {
				break
			}
		}
	}
	return ids
}

// codexCatalogTier is one of a model's service tiers, like codexCatalogLevel.
type codexCatalogTier struct{ ID codexText }

func (l *codexCatalogTier) UnmarshalJSON(data []byte) error {
	var v struct {
		ID codexText `json:"id"`
	}
	if json.Unmarshal(data, &v) == nil {
		l.ID = v.ID
	}
	return nil
}

// Share decoding and stable ordering, while each capability applies its own
// ID and effort rules (Chat excludes models with no switchable effort).
func decodeCodexModelCatalog(data []byte, validID func(string) bool) []codexCatalogModel {
	var raw struct {
		Models []json.RawMessage `json:"models"`
	}
	if json.Unmarshal(data, &raw) != nil {
		return nil
	}
	var models []codexCatalogModel
	for _, row := range raw.Models {
		var model codexCatalogModel
		if utf8.Valid(row) && json.Unmarshal(row, &model) == nil && model.Visibility == "list" && validID(model.ID) {
			models = append(models, model)
		}
	}
	slices.SortStableFunc(models, func(a, b codexCatalogModel) int { return cmp.Compare(a.Priority, b.Priority) })
	return models
}

func parseCodexModelCatalog(data []byte) []proto.ChatModelOption {
	models := decodeCodexModelCatalog(data, proto.ValidCodexChatModelID)
	var result []proto.ChatModelOption
	seen := make(map[string]bool)
	for _, model := range models {
		if seen[model.ID] {
			continue
		}
		option := proto.ChatModelOption{ID: model.ID}
		if name := strings.TrimSpace(string(model.Name)); proto.ValidChatModelName(name) {
			option.Name = name
		}
		for _, level := range model.Efforts {
			if effort := string(level.Effort); proto.ValidCodexChatEffort(effort) && !slices.Contains(option.Efforts, effort) {
				option.Efforts = append(option.Efforts, effort)
			}
		}
		if len(option.Efforts) == 0 {
			continue
		}
		option.Tiers = model.Tiers.validIDs()
		if def := string(model.DefaultEffort); slices.Contains(option.Efforts, def) {
			option.DefaultEffort = def
		}
		seen[model.ID] = true
		result = append(result, option)
		if len(result) == proto.MaxChatModels {
			break
		}
	}
	return result
}
