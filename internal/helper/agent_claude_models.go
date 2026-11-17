package helper

import (
	"context"
	"encoding/json"
	"path"
	"unicode/utf8"

	"phroura/internal/proto"
)

const maxClaudeModelCatalogBytes = 16 << 20

func (claudeAgent) AgentModelOptions(_ context.Context, env Env) []proto.AgentModelOption {
	models := proto.ClaudeModelAliases()
	root := env.getenv("CLAUDE_CONFIG_DIR")
	if !path.IsAbs(root) {
		root, _ = env.homeDir()
	}
	if !path.IsAbs(root) {
		return models
	}
	var raw struct {
		Options []json.RawMessage `json:"additionalModelOptionsCache"`
	}
	if json.Unmarshal(readAgentCatalogFile(env, path.Join(root, ".claude.json"), maxClaudeModelCatalogBytes), &raw) != nil {
		return models
	}
	seen := make(map[string]bool)
	for _, model := range models {
		seen[model.ID] = true
	}
	for _, row := range raw.Options {
		var option struct {
			ID   string `json:"value"`
			Name string `json:"label"`
		}
		if !utf8.Valid(row) || json.Unmarshal(row, &option) != nil || !proto.ValidPresetModel(option.ID) || seen[option.ID] {
			continue
		}
		seen[option.ID] = true
		models = append(models, proto.AgentModelOption{ID: option.ID, Name: agentCatalogName(option.ID, option.Name)})
		if len(models) == proto.MaxAgentModels {
			break
		}
	}
	return models
}
