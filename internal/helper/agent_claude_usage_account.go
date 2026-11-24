package helper

import (
	"encoding/json"
	"path"

	"phroura/internal/proto"
)

const maxClaudeUsageConfig = 16 << 20

func (claudeAgent) ReadUsageAccount(env Env, home string) string {
	config := path.Join(home, ".claude.json")
	if userHome, err := env.homeDir(); err == nil && home == path.Join(userHome, ".claude") {
		config = path.Join(userHome, ".claude.json")
	}
	var data struct {
		OAuthAccount struct {
			AccountUUID string `json:"accountUuid"`
		} `json:"oauthAccount"`
	}
	if json.Unmarshal(readAgentCatalogFile(env, config, maxClaudeUsageConfig), &data) != nil {
		return ""
	}
	return proto.ClaudeStatsAccount(data.OAuthAccount.AccountUUID)
}
