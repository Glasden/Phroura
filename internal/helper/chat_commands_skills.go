package helper

import (
	"context"
	"strings"

	"phroura/internal/proto"
)

func fetchChatSkills(ctx context.Context, env Env, src chatSkillSource, key chatSkillKey, home, configHome string) ([]proto.ChatCommand, string) {
	executable := agentCatalogExecutable(env, key.kind)
	if executable == "" {
		return nil, proto.ChatCommandsMissingBinary
	}
	return src.fetch(ctx, executable, key.cwd, home, chatSkillEnviron(env, home, src.configEnv, configHome))
}

// chatSkillEnviron is serve's environment with the agent process's HOME and
// config directory. Serve's own configEnv never stands in for one the agent
// process did not set.
func chatSkillEnviron(env Env, home, configEnv, configHome string) []string {
	environ := []string{"HOME=" + home}
	if configEnv != "" && configHome != "" {
		environ = append(environ, configEnv+"="+configHome)
	}
	if env.Environ != nil {
		for _, entry := range env.Environ() {
			key, _, _ := strings.Cut(entry, "=")
			switch {
			case key == "HOME", key == "TMUX", key == "TMUX_PANE":
				continue
			case configEnv != "" && key == configEnv:
				continue
			}
			environ = append(environ, entry)
		}
	}
	return environ
}
