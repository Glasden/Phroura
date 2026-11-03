package helper

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"os"
	"os/exec"
	"path"
	"strings"

	"phroura/internal/proto"
)

func (s *serveState) gitIgnored(ctx context.Context, p proto.GitIgnoredParams) (any, error) {
	ctx, cancel := context.WithTimeout(ctx, commandTimeout)
	defer cancel()
	g, err := newGitRunner(s.cli.env, p.Dir)
	if err != nil {
		return nil, err
	}
	if _, err = g.root(ctx); err != nil {
		if ctx.Err() != nil {
			return nil, proto.Errorf(proto.CodeInternalError, "git repository lookup timed out")
		}
		return nil, err
	}
	var input bytes.Buffer
	names := make(map[string]string, len(p.Names))
	for _, name := range p.Names {
		if ctx.Err() != nil {
			return nil, proto.Errorf(proto.CodeInternalError, "git ignore lookup timed out")
		}
		if name == ".git" {
			continue
		}
		info, err := os.Lstat(path.Join(p.Dir, name))
		if err != nil {
			continue
		}
		query := "./" + name
		if info.IsDir() {
			query += "/"
		}
		if _, exists := names[query]; exists {
			continue
		}
		names[query] = name
		input.WriteString(query)
		input.WriteByte(0)
	}
	result := proto.GitIgnoredResult{Ignored: []string{}}
	if input.Len() == 0 {
		return result, nil
	}
	// check-ignore 不接受 --literal-pathspecs；./ 前缀让名字保持字面含义。
	out, err := g.runInput(ctx, &input, "check-ignore", "--stdin", "-z")
	if err != nil {
		var exit *exec.ExitError
		if ctx.Err() != nil || !errors.As(err, &exit) || exit.ExitCode() != 1 {
			if pe, ok := proto.AsError(err); ok {
				return nil, pe
			}
			return nil, proto.Errorf(proto.CodeInternalError, "git ignore lookup failed")
		}
	}
	ignored := make(map[string]bool)
	for _, query := range strings.Split(string(out), "\x00") {
		if name, ok := names[query]; ok {
			ignored[name] = true
		}
	}
	for _, name := range p.Names {
		if ignored[name] {
			result.Ignored = append(result.Ignored, name)
			delete(ignored, name)
		}
	}
	encoded, _ := json.Marshal(result)
	if len(encoded) > maxGitResultSize {
		return nil, proto.Errorf(proto.CodeTooLarge, "git ignore result exceeds limit")
	}
	return result, nil
}
