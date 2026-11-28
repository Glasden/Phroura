package helper

import (
	"context"
	"errors"
	"os"
	"path"
	"time"

	"phroura/internal/delegation"
	"phroura/internal/proto"
)

func (c *cli) reviewIntegrationPath(ctx context.Context, worktree, name string, create bool) (string, func(), error) {
	if !proto.ValidDelegationName(name) || name == "." || name == ".." {
		return "", nil, delegation.ErrReviewPathOccupied
	}
	repo, err := resolveWorktreeRepo(ctx, c.env, worktree)
	if err != nil {
		return "", nil, err
	}
	main, err := spawnRealDir(repo.mainRoot)
	if err != nil {
		return "", nil, err
	}
	target := path.Join(main, managedWorktreeRelDir, name)
	_, fd, parent, cleanup, err := openManagedWorktreesRoot(main, create)
	if !create && errors.Is(err, os.ErrNotExist) {
		return target, func() {}, nil
	}
	if err != nil {
		return "", nil, err
	}
	if create {
		if err := ensurePhrouraGitExclude(repo.commonDir); err != nil {
			cleanup()
			return "", nil, err
		}
	}
	if err := worktreeVerifyFdPath(fd, parent); err != nil {
		cleanup()
		return "", nil, err
	}
	return path.Join(parent, name), cleanup, nil
}

func (c *cli) checkReviewPath(worktree, name string, previous delegation.ReviewLaunchTree) error {
	ctx, cancel := context.WithTimeout(context.Background(), reviewGitTimeout)
	defer cancel()
	g := delegationGit(c.env)
	if g.Path == "" {
		return nil // launch will use the block trees without git
	}
	root, err := g.Toplevel(ctx, worktree)
	if err != nil {
		return err
	}
	target, cleanup, err := c.reviewIntegrationPath(ctx, root, name, false)
	if err != nil {
		return err
	}
	defer cleanup()
	fp := previousReviewFingerprint(target, previous)
	return g.CheckReviewIntegrationPath(ctx, root, target, fp, previous.Mark)
}

func previousReviewFingerprint(target string, previous delegation.ReviewLaunchTree) delegation.ReviewFingerprint {
	if target != previous.Path || previous.Error != "" {
		return delegation.ReviewFingerprint{}
	}
	fp, _ := delegation.ParseReviewFingerprint(previous.Fingerprint)
	return fp
}

func (c *cli) buildReviewIntegration(ctx context.Context, name string, blocks []delegation.ReviewBlock, previous delegation.ReviewLaunchTree) delegation.ReviewIntegration {
	target, cleanup, err := c.reviewIntegrationPath(ctx, blocks[0].Worktree, name, true)
	if err != nil {
		return delegation.ReviewIntegration{Error: c.redactDelegateBrief(err.Error())}
	}
	defer cleanup()
	return delegationGit(c.env).BuildReviewIntegration(ctx, target, blocks, previousReviewFingerprint(target, previous), previous.Mark)
}

func (c *cli) writeReviewRound(dir string, review delegation.ReviewRound) (bool, error) {
	safe, err := redactReviewRecord(c, review)
	if err != nil {
		return false, err
	}
	return delegation.WriteReviewRound(dir, safe)
}

func (c *cli) reviewRound(m proto.SpawnMeta) (delegation.ReviewRound, bool) {
	if m.Round < 1 || len(m.Writes) > 0 {
		return delegation.ReviewRound{}, false
	}
	dir, err := spawnPath(c.env, m.ID)
	if err != nil {
		return delegation.ReviewRound{}, false
	}
	if review, ok := delegation.ReadReviewRound(dir); ok && review.CWD() == m.CWD {
		return review, true
	}
	for _, reg := range reviewRecords(c.env) {
		if reg.launched.PID == 0 || reg.void || !reg.matches(m) {
			continue
		}
		if launch, ok := delegation.ReadReviewLaunch(reg.dir); ok {
			if m.CWD != launch.CWD() {
				continue
			}
			review := delegation.ReviewRound{Registration: reg.ID, ReviewLaunch: launch}
			if _, err := c.writeReviewRound(dir, review); err == nil {
				if published, ok := delegation.ReadReviewRound(dir); ok && published.CWD() == m.CWD {
					return published, true
				}
			}
			return review, true
		}
	}
	return delegation.ReviewRound{}, false
}

func (c *cli) reviewEnd(dir string, review delegation.ReviewRound, publish bool) delegation.ReviewEnd {
	if end, ok := delegation.ReadReviewEnd(dir); ok {
		return end
	}
	end := delegation.ReviewEnd{At: c.env.now().UTC().Format(time.RFC3339Nano), Fingerprints: map[string]string{}}
	ctx, cancel := context.WithTimeout(context.Background(), reviewGitTimeout)
	defer cancel()
	g := delegationGit(c.env)
	for _, tree := range review.TreePaths() {
		fp, err := g.ReviewFingerprint(ctx, tree)
		if err == nil {
			end.Fingerprints[tree] = fp.String()
		}
	}
	if publish {
		_, _ = delegation.WriteReviewEnd(dir, end)
		if saved, ok := delegation.ReadReviewEnd(dir); ok {
			return saved
		}
	}
	return end
}

func (c *cli) lastReviewTree(m proto.SpawnMeta, review delegation.ReviewRound) delegation.ReviewLaunchTree {
	for {
		tree := review.Integration
		if tree.Path != "" && tree.Error == "" {
			dir, _ := spawnPath(c.env, m.ID)
			if end, ok := delegation.ReadReviewEnd(dir); ok {
				tree.Fingerprint = end.Fingerprints[tree.Path]
			}
			return tree
		}
		if m.Prev == "" {
			return delegation.ReviewLaunchTree{}
		}
		var ok bool
		m, ok = c.reviewRoundMeta(m.Prev, m.Name, m.Round-1)
		if !ok {
			return delegation.ReviewLaunchTree{}
		}
		review, ok = c.reviewRound(m)
		if !ok {
			return delegation.ReviewLaunchTree{}
		}
	}
}

func (c *cli) reviewRoundMeta(id, name string, round int) (proto.SpawnMeta, bool) {
	root, err := spawnDirectory(c.env, id)
	if err != nil {
		return proto.SpawnMeta{}, false
	}
	defer root.Close()
	var m proto.SpawnMeta
	ok := spawnJSON(root, proto.SpawnMetaFile, &m) && m.ID == id && m.Name == name && m.Round > 0 &&
		(round == 0 || m.Round == round) && spawnCaller(c.env).isParentOf(c.env, m)
	return m, ok
}

func (c *cli) removeReviewTree(name string, tree delegation.ReviewLaunchTree) {
	if tree.Path == "" || tree.Error != "" {
		return
	}
	if _, err := os.Lstat(tree.Path); errors.Is(err, os.ErrNotExist) {
		return
	}
	ctx, cancel := context.WithTimeout(context.Background(), reviewGitTimeout)
	defer cancel()
	keep := func() { c.stderr.printf("phroura: kept %s: changed since the review\n", tree.Path) }
	target, cleanup, err := c.reviewIntegrationPath(ctx, tree.Path, name, false)
	if err != nil {
		keep()
		return
	}
	defer cleanup()
	if target != tree.Path {
		keep()
		return
	}
	fp := previousReviewFingerprint(target, tree)
	if removed, _ := delegationGit(c.env).RemoveReviewIntegration(ctx, target, fp, tree.Mark); !removed {
		keep()
	}
}
