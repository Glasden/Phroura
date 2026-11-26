package helper

import (
	"context"
	"errors"
	"path"

	"phroura/internal/gitview"
	"phroura/internal/proto"
)

func gitViewRoot(env Env) string {
	home, err := env.homeDir()
	if err != nil || !path.IsAbs(home) {
		// Keep the view requested even without a usable HOME. Open rejects
		// relative roots, while CLI callers explicitly use an empty root.
		return "."
	}
	return path.Join(home, ".phroura", "run", "gitview")
}

func newServeGitRunner(env Env, repo string) (gitRunner, error) {
	g, err := newGitRunner(env, repo)
	if err == nil {
		g.viewRoot = gitViewRoot(env)
	}
	return g, err
}

// openGitRead resolves the real worktree before isolating its configuration.
// Some callers use a path inside that worktree as Git's -C.
func (s *serveState) openGitRead(ctx context.Context, dir string, keepDir bool, timeoutMessage string) (gitRunner, error) {
	g, err := newServeGitRunner(s.cli.env, dir)
	if err != nil {
		return g, err
	}
	return g.openRead(ctx, keepDir, timeoutMessage)
}

func (g gitRunner) openRead(ctx context.Context, keepDir bool, timeoutMessage string) (gitRunner, error) {
	root, err := g.root(ctx)
	if err != nil {
		if ctx.Err() != nil {
			err = proto.Errorf(proto.CodeInternalError, "%s", timeoutMessage)
		}
		return g, err
	}
	if !keepDir {
		g.repo = root
	}
	return g.withReadView(ctx, root)
}

// Tests use this context key to change the live config between opening a view
// and the first repository content read.
type gitViewReadyKey struct{}

func (g gitRunner) withReadView(ctx context.Context, workTree string) (gitRunner, error) {
	ctx, cancel := context.WithTimeout(ctx, commandTimeout)
	defer cancel()
	v, err := gitview.Open(ctx, g.executable, workTree, g.viewRoot, g.environment())
	if err != nil {
		if errors.Is(err, gitview.ErrFilterLookup) || errors.Is(err, gitview.ErrFilterName) || errors.Is(err, gitview.ErrPartialClone) {
			return g, proto.Errorf(proto.CodeInternalError, "%s", err.Error())
		}
		return g, proto.Errorf(proto.CodeInternalError, "git configuration view failed")
	}
	g.view = v
	g.readFlags = append([]string{"-c", "core.hooksPath=/dev/null", "-c", "core.untrackedCache=false"}, v.ReadFlags()...)
	if after, ok := ctx.Value(gitViewReadyKey{}).(func(gitRunner)); ok {
		after(g)
	}
	return g, nil
}

func (g gitRunner) closeView() {
	if g.view != nil {
		g.view.Close()
	}
}

func (g *gitRunner) releaseView() {
	if g.view != nil {
		g.closeView()
		g.view, g.readFlags = nil, nil
	}
}

// layout reads paths as recorded by Git in the real repository. Keep calls
// here limited to layout queries, which do not read objects or the worktree.
func (g gitRunner) layout(ctx context.Context, args ...string) ([]byte, error) {
	if g.viewRoot != "" {
		g.view, g.readFlags, g.viewRoot = nil, nil, ""
	}
	return g.run(ctx, args...)
}
