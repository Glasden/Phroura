package helper

import (
	"context"
	"os"
	"path"
	"strconv"
	"strings"
	"time"

	"phroura/internal/proto"
)

// comparison resolves every user revision before it reaches a diff command.
// A nil base in compared is an empty tree; a nil head is the worktree.
func (g gitRunner) comparison(ctx context.Context, p proto.GitChangesParams) (base string, current *string, compared *proto.GitCompared, err error) {
	if p.Head == "" {
		base, current, err = g.baseRevision(ctx, p.Revision())
	} else {
		if h, e := g.revision(ctx, "HEAD"); e == nil {
			current = &h
		}
		var h string
		h, err = g.revision(ctx, p.Head)
		if err != nil {
			return
		}
		compared = &proto.GitCompared{Head: &h}
		if p.Base != "" {
			base, err = g.revision(ctx, p.Base)
		} else {
			out, e := g.run(ctx, "rev-list", "--parents", "-n", "1", h, "--")
			if e != nil {
				err = proto.Errorf(proto.CodeInternalError, "git parent lookup failed")
				return
			}
			parents := strings.Fields(string(out))
			if len(parents) > 1 {
				base = parents[1]
				compared.Base = &base
			} else {
				base, err = g.emptyTree(ctx)
			}
		}
		if err == nil && p.Base != "" {
			compared.Base = &base
		}
	}
	if err != nil {
		return
	}
	if p.MergeBase {
		other := current
		if compared != nil {
			other = compared.Head
		}
		if other == nil {
			err = proto.Errorf(proto.CodeNotFound, "git merge base does not exist")
			return
		}
		out, e := g.run(ctx, "merge-base", base, *other)
		if e != nil || len(strings.Fields(string(out))) == 0 {
			if ctx.Err() != nil {
				err = proto.Errorf(proto.CodeInternalError, "git merge base lookup failed")
			} else {
				err = proto.Errorf(proto.CodeNotFound, "git merge base does not exist")
			}
			return
		}
		base = strings.Fields(string(out))[0]
		if compared == nil {
			compared = &proto.GitCompared{}
		}
		compared.Base = &base
	}
	return
}

func (g gitRunner) emptyTree(ctx context.Context) (string, error) {
	out, err := g.run(ctx, "hash-object", "-t", "tree", "/dev/null")
	if err != nil {
		return "", proto.Errorf(proto.CodeInternalError, "empty git tree lookup failed")
	}
	return strings.TrimSpace(string(out)), nil
}

func (g gitRunner) commitDiff(ctx context.Context, base, head, kind string) ([]byte, error) {
	return g.run(ctx, "diff", "--no-ext-diff", "--no-textconv", "--find-renames", kind, "-z", base, head, "--")
}

// for-each-ref still reports the configured upstream when its ref is gone.
func (g gitRunner) tracking(ctx context.Context, ref string) (string, *int, *int) {
	out, err := g.run(ctx, "for-each-ref", "--format=%(refname)%00%(upstream:short)%00%(upstream)", ref)
	if err != nil {
		return "", nil, nil
	}
	for _, line := range strings.Split(strings.TrimSuffix(string(out), "\n"), "\n") {
		fields := strings.Split(line, "\x00")
		if len(fields) != 3 || fields[0] != ref || fields[1] == "" {
			continue
		}
		counts, e := g.run(ctx, "rev-list", "--left-right", "--count", ref+"..."+fields[2], "--")
		values := strings.Fields(string(counts))
		if e != nil || len(values) != 2 {
			return fields[1], nil, nil
		}
		a, e1 := strconv.Atoi(values[0])
		b, e2 := strconv.Atoi(values[1])
		if e1 != nil || e2 != nil {
			return fields[1], nil, nil
		}
		return fields[1], &a, &b
	}
	return "", nil, nil
}

func (g gitRunner) worktreeState(ctx context.Context, r *proto.GitChangesResult) {
	if ref, err := g.run(ctx, "symbolic-ref", "-q", "HEAD"); err == nil {
		r.Upstream, r.Ahead, r.Behind = g.tracking(ctx, strings.TrimSuffix(string(ref), "\n"))
	}
	var latest time.Time
	var gitdir string
	for _, flag := range []string{"--absolute-git-dir", "--git-common-dir"} {
		out, err := g.layout(ctx, "rev-parse", flag)
		if err != nil {
			continue
		}
		dir := strings.TrimSuffix(string(out), "\n")
		if !path.IsAbs(dir) {
			dir = path.Join(g.repo, dir)
		}
		if flag == "--absolute-git-dir" {
			gitdir = dir
		}
		if info, err := os.Stat(path.Join(dir, "FETCH_HEAD")); err == nil && info.ModTime().After(latest) {
			latest = info.ModTime()
		}
	}
	if !latest.IsZero() {
		r.FetchedAt = latest.UTC().Format(time.RFC3339)
	}
	if gitdir != "" {
		r.Operation = gitOperation(gitdir)
	}
}

func gitOperation(dir string) string {
	exists := func(name string) bool { _, err := os.Stat(path.Join(dir, name)); return err == nil }
	switch {
	case exists("rebase-merge") || exists("rebase-apply") && !exists("rebase-apply/applying"):
		return proto.GitOpRebase
	case exists("rebase-apply/applying"):
		return proto.GitOpAm
	case exists("MERGE_HEAD"):
		return proto.GitOpMerge
	case exists("CHERRY_PICK_HEAD"):
		return proto.GitOpCherryPick
	case exists("REVERT_HEAD"):
		return proto.GitOpRevert
	case exists("BISECT_LOG"):
		return proto.GitOpBisect
	}
	return ""
}
