package helper

import (
	"context"
	"errors"
	"io"
	"os"
	"os/exec"
	"path"
	"unicode/utf8"

	"phroura/internal/proto"
)

func (s *serveState) agentModels(ctx context.Context, req *proto.Request, p proto.AgentModelsParams) (any, error) {
	spec, _ := proto.LookupAgent(p.Agent)
	catalog, ok := lookupAdapter(p.Agent).(agentModelCatalog)
	if !spec.ModelCatalog || !ok {
		return nil, proto.Errorf(proto.CodeUnsupported, "agent model catalog is unavailable")
	}
	reply := req.Defer()
	if !s.worker(ctx, func() {
		reply(agentModelsResult(catalog.AgentModelOptions(ctx, s.cli.env)), nil)
	}) {
		return nil, proto.ErrClosed
	}
	return nil, nil
}

func agentModelsResult(models []proto.AgentModelOption) proto.AgentModelsResult {
	result := proto.AgentModelsResult{Models: []proto.AgentModelOption{}}
	seen := make(map[string]bool)
	for _, model := range models {
		if !model.Valid() || seen[model.ID] {
			continue
		}
		seen[model.ID] = true
		result.Models = append(result.Models, model)
		if len(result.Models) == proto.MaxAgentModels {
			break
		}
	}
	return result
}

func agentCatalogName(id, name string) string {
	if name == id || !utf8.ValidString(name) || !proto.ValidChatModelName(name) {
		return ""
	}
	return name
}

// File contents and failures stay internal, including the path. Use the same
// owned regular file, no-follow and nonblocking policy as transcript readers.
func readAgentCatalogFile(env Env, name string, limit int64) []byte {
	f, _, _, err := openChatFile(name, env)
	if err != nil {
		return nil
	}
	defer f.Close()
	data, err := io.ReadAll(io.LimitReader(f, limit+1))
	if err != nil || int64(len(data)) > limit {
		return nil
	}
	return data
}

func agentCatalogExecutable(env Env, name string) string {
	if executable, err := findExecutable(env, name); err == nil && executable != "" {
		return executable
	}
	home, _ := env.homeDir()
	if !path.IsAbs(home) {
		return ""
	}
	candidate := path.Join(home, ".local/bin", name)
	info, err := os.Stat(candidate)
	if err != nil || !info.Mode().IsRegular() {
		return ""
	}
	// An absolute lookup checks execute access without consulting process PATH.
	if executable, err := exec.LookPath(candidate); err == nil {
		return executable
	}
	return ""
}

// runCatalogCommand runs cmd, made with exec.CommandContext, in a session of
// its own, and kills what is left in it when cmd ends or its context does: a
// wrapper such as npm's codex leaves its child running otherwise (§6.27).
func runCatalogCommand(cmd *exec.Cmd) error {
	if !gitSession(cmd) {
		return errors.ErrUnsupported
	}
	cmd.Cancel = func() error {
		gitSignalSession(cmd.Process.Pid, true)
		return nil
	}
	err := cmd.Run()
	if cmd.Process != nil {
		gitSignalSession(cmd.Process.Pid, true)
	}
	return err
}
