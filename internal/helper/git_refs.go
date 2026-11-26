package helper

import (
	"bytes"
	"context"
	"errors"
	"os"
	"os/exec"
	"sort"
	"strconv"
	"strings"
	"time"

	"phroura/internal/proto"
)

type gitNamedRef struct {
	name, hash, kind string
	timestamp        int64
}

func (g gitRunner) namedRefs(ctx context.Context, tags bool) ([]gitNamedRef, error) {
	args := []string{"for-each-ref", "--format=%(refname)%00%(objectname)%00%(objecttype)%00%(*objectname)%00%(*objecttype)%00%(committerdate:unix)", "refs/heads/", "refs/remotes/"}
	if tags {
		args = append(args, "refs/tags/")
	}
	out, err := g.run(ctx, args...)
	if err != nil {
		return nil, proto.Errorf(proto.CodeInternalError, "git reference listing failed")
	}
	refs := []gitNamedRef{}
	for _, line := range strings.Split(strings.TrimSuffix(string(out), "\n"), "\n") {
		f := strings.Split(line, "\x00")
		if len(f) != 6 {
			continue
		}
		r := gitNamedRef{hash: f[1]}
		r.timestamp, _ = strconv.ParseInt(f[5], 10, 64)
		switch {
		case strings.HasPrefix(f[0], "refs/heads/"):
			r.kind, r.name = proto.GitRefBranch, strings.TrimPrefix(f[0], "refs/heads/")
		case strings.HasPrefix(f[0], "refs/remotes/"):
			r.kind, r.name = proto.GitRefRemote, strings.TrimPrefix(f[0], "refs/remotes/")
			if strings.HasSuffix(r.name, "/HEAD") {
				continue
			}
		case strings.HasPrefix(f[0], "refs/tags/"):
			r.kind, r.name = proto.GitRefTag, strings.TrimPrefix(f[0], "refs/tags/")
			if f[2] == "tag" {
				if f[4] == "commit" {
					r.hash = f[3]
				} else {
					// Tags may themselves point at another annotated tag.
					h, e := g.revision(ctx, f[0])
					if e != nil {
						if ctx.Err() != nil {
							return nil, proto.Errorf(proto.CodeInternalError, "git tag lookup failed")
						}
						continue
					}
					r.hash = h
				}
			}
		}
		if f[2] != "commit" && r.kind != proto.GitRefTag {
			continue
		}
		if r.kind == proto.GitRefTag && f[2] != "commit" && f[2] != "tag" {
			continue
		}
		refs = append(refs, r)
	}
	return refs, nil
}

// Keep all worktree HEADs: git.log's starts and git.refs's associations are
// independent of the display cap on git.worktrees.
func (g gitRunner) historyWorktrees(ctx context.Context) (heads []string, branches map[string]string, err error) {
	out, e := g.layout(ctx, "worktree", "list", "--porcelain", "-z")
	if e != nil && ctx.Err() == nil {
		// Git before 2.36 has no -z, as gitWorktrees allows for: its lines
		// are the same records.
		var exit *exec.ExitError
		if errors.As(e, &exit) {
			if out, e = g.layout(ctx, "worktree", "list", "--porcelain"); e == nil {
				out = bytes.ReplaceAll(out, []byte{'\n'}, []byte{0})
			}
		}
	}
	if e != nil || ctx.Err() != nil {
		return nil, nil, proto.Errorf(proto.CodeInternalError, "git worktree listing failed")
	}
	branches = map[string]string{}
	var dir, head, branch string
	flush := func() {
		if head != "" && strings.Trim(head, "0") != "" {
			heads = append(heads, head)
		}
		if info, e := os.Stat(dir); e == nil && info.IsDir() && branch != "" {
			branches[branch] = dir
		}
		dir, head, branch = "", "", ""
	}
	for _, record := range strings.Split(string(out), "\x00") {
		key, value, _ := strings.Cut(record, " ")
		switch key {
		case "worktree":
			dir = value
		case "HEAD":
			head = value
		case "branch":
			branch = strings.TrimPrefix(value, "refs/heads/")
		case "":
			flush()
		}
	}
	flush()
	return heads, branches, nil
}

func (g gitRunner) remoteNames(ctx context.Context) ([]string, error) {
	out, err := g.run(ctx, "remote")
	if err != nil || len(out) == 0 {
		return nil, err
	}
	return strings.Split(strings.TrimSuffix(string(out), "\n"), "\n"), nil
}

func (g gitRunner) defaultBranch(ctx context.Context, refs []gitNamedRef, remoteNames []string) string {
	remote := ""
	for _, name := range remoteNames {
		if name == "origin" {
			remote = "origin"
			break
		}
	}
	if remote == "" && len(remoteNames) == 1 {
		remote = remoteNames[0]
	}
	if remote != "" {
		out, err := g.run(ctx, "symbolic-ref", "-q", "refs/remotes/"+remote+"/HEAD")
		if err == nil {
			name := strings.TrimPrefix(strings.TrimSuffix(string(out), "\n"), "refs/remotes/")
			for _, ref := range refs {
				if ref.kind == proto.GitRefRemote && ref.name == name {
					return name
				}
			}
		}
	}
	for _, name := range []string{"main", "master"} {
		for _, ref := range refs {
			if ref.kind == proto.GitRefBranch && ref.name == name {
				return name
			}
		}
	}
	return ""
}

func (s *serveState) gitRefs(ctx context.Context, p proto.GitRefsParams) (any, error) {
	ctx, cancel := context.WithTimeout(ctx, commandTimeout)
	defer cancel()
	g, err := s.openGitRead(ctx, p.Repo, false, "git reference lookup timed out")
	if err != nil {
		return nil, err
	}
	defer g.closeView()
	refs, err := g.namedRefs(ctx, false)
	if err != nil {
		return nil, err
	}
	_, worktrees, err := g.historyWorktrees(ctx)
	if err != nil {
		return nil, err
	}
	current, _ := g.run(ctx, "symbolic-ref", "-q", "HEAD")
	currentName := strings.TrimPrefix(strings.TrimSuffix(string(current), "\n"), "refs/heads/")
	sort.Slice(refs, func(i, j int) bool {
		if refs[i].timestamp != refs[j].timestamp {
			return refs[i].timestamp > refs[j].timestamp
		}
		return refs[i].name < refs[j].name
	})
	remoteNames, _ := g.remoteNames(ctx)
	r := proto.GitRefsResult{Default: g.defaultBranch(ctx, refs, remoteNames), Branches: []proto.GitBranch{}, Remotes: []proto.GitBranch{}}
	sort.Strings(remoteNames)
	for _, name := range remoteNames {
		if len(r.RemoteNames) >= proto.MaxGitRemoteNames {
			break
		}
		if proto.ValidGitBranch(name) {
			r.RemoteNames = append(r.RemoteNames, name)
		}
	}
	for _, ref := range refs {
		if ref.kind == proto.GitRefTag {
			continue
		}
		list := &r.Branches
		if ref.kind == proto.GitRefRemote {
			list = &r.Remotes
		}
		if len(*list) >= proto.MaxGitRefs {
			r.Truncated = true
			continue
		}
		b := proto.GitBranch{Name: ref.name, Hash: ref.hash, Time: time.Unix(ref.timestamp, 0).UTC().Format(time.RFC3339)}
		if ref.kind == proto.GitRefBranch {
			b.Head = ref.name == currentName
			b.Worktree = worktrees[ref.name]
			b.Upstream, b.Ahead, b.Behind = g.tracking(ctx, "refs/heads/"+ref.name)
		}
		*list = append(*list, b)
	}
	if ctx.Err() != nil {
		return nil, proto.Errorf(proto.CodeInternalError, "git reference lookup timed out")
	}
	return r, nil
}
