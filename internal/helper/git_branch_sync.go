package helper

import (
	"context"
	"errors"
	"os/exec"
	"path"
	"strconv"
	"strings"

	"phroura/internal/proto"
)

func runGitBranchJob(ctx context.Context, g gitRunner, p proto.GitRunParams, event *proto.GitJob, output *gitTail, run func([]string, string) bool) bool {
	g, err := g.withReadView(ctx, g.repo)
	if err != nil {
		return false
	}
	defer g.releaseView()

	ref := "refs/heads/" + p.Branch
	if p.Op == proto.GitRunSwitch && !g.branchExists(ctx, p.Branch) {
		event.Reason = proto.GitJobChanged
		return false
	}
	if (p.Op == proto.GitRunSwitch || p.Switch) && !gitJobCanChangeCheckout(ctx, g, event) {
		return false
	}

	var argv []string
	var hash string
	switch p.Op {
	case proto.GitRunSwitch:
		argv = gitRunArgv(p.Op, "", false, "<分支>", p.Branch)
	case proto.GitRunBranchCreate:
		var err error
		base := p.Base
		if base == "" {
			base = "HEAD"
		}
		if p.Track {
			base = "refs/remotes/" + base
			_, err = g.run(ctx, "show-ref", "--verify", "--quiet", base)
		} else {
			base, err = g.revision(ctx, base)
		}
		if err != nil {
			event.Reason = proto.GitJobChanged
			return false
		}
		form := ""
		if p.Switch {
			form = "switch"
		}
		argv = gitRunArgv(p.Op, form, p.Track, "<分支>", p.Branch, "<基准的哈希>", base, "refs/remotes/<基准>", base)
	case proto.GitRunBranchDelete:
		hash = gitExactRefHash(ctx, g, ref)
		if hash == "" || !worktreeHeadMatches(hash, p.Head) {
			event.Reason = proto.GitJobChanged
			return false
		}
		argv = gitRunArgv(p.Op, "", p.Force, "<分支>", p.Branch)
	}
	g.releaseView()
	if !run(argv, "") {
		if p.Op == proto.GitRunBranchDelete && !p.Force && event.Exit != nil && ctx.Err() == nil {
			if fresh, err := g.withReadView(ctx, g.repo); err == nil {
				defer fresh.closeView()
				if gitBranchUnmerged(ctx, fresh, p.Branch, ref, hash) {
					event.Reason = proto.GitJobUnmerged
				}
			}
		}
		return false
	}
	if p.Op == proto.GitRunSwitch || p.Op == proto.GitRunBranchCreate {
		fresh, err := g.withReadView(ctx, g.repo)
		if err != nil {
			return true
		}
		defer fresh.closeView()
		if p.Op == proto.GitRunSwitch {
			hash, _ = fresh.revision(ctx, "HEAD")
		} else {
			hash = gitExactRefHash(ctx, fresh, ref)
		}
	}
	if p.Op == proto.GitRunBranchDelete {
		text, _ := output.result()
		hash = gitDeletedBranchHash(ctx, g, p.Branch, hash, text)
	}
	if hash != "" {
		event.Branch = &proto.GitJobBranch{Name: p.Branch, Hash: hash}
	}
	return true
}

func gitDeletedBranchHash(ctx context.Context, g gitRunner, branch, expected, output string) string {
	prefix := "Deleted branch " + branch + " (was "
	short := ""
	for line := range strings.Lines(output) {
		value, ok := strings.CutPrefix(strings.TrimSuffix(line, "\n"), prefix)
		if ok {
			if abbrev, ok := strings.CutSuffix(value, ")."); ok && len(abbrev) >= 4 &&
				len(abbrev) <= 64 && strings.Trim(abbrev, "0123456789abcdef") == "" {
				// The last one: git prints its own after the reference
				// transaction's hooks, whose output shares the stream.
				short = abbrev
			}
		}
	}
	if short == "" || strings.HasPrefix(expected, short) {
		return expected
	}

	fresh, err := g.withReadView(ctx, g.repo)
	if err != nil {
		return ""
	}
	defer fresh.closeView()
	// Resolve object IDs only, and reject prefixes shared by any objects.
	// A ref named like the abbreviation must not affect recovery.
	out, err := fresh.run(ctx, "rev-parse", "--disambiguate="+short)
	hash := strings.TrimSuffix(string(out), "\n")
	if err != nil || !fullGitObjectID(hash) || !strings.HasPrefix(hash, short) {
		return ""
	}
	return hash
}

func gitExactRefHash(ctx context.Context, g gitRunner, ref string) string {
	out, err := g.run(ctx, "show-ref", "--verify", "--hash", ref)
	if err != nil {
		return ""
	}
	return strings.TrimSuffix(string(out), "\n")
}

func gitJobCanChangeCheckout(ctx context.Context, g gitRunner, event *proto.GitJob) bool {
	out, err := g.layout(ctx, "rev-parse", "--absolute-git-dir")
	if err != nil {
		return false
	}
	if gitOperation(strings.TrimSuffix(string(out), "\n")) != "" {
		event.Reason = proto.GitJobOperation
		return false
	}
	return true
}

type gitUpstream struct {
	localRef, remote, remoteRef string
}

func (g gitRunner) upstream(ctx context.Context, ref string) (gitUpstream, error) {
	out, err := g.run(ctx, "for-each-ref", "--format=%(refname)%00%(upstream)%00%(upstream:remotename)%00%(upstream:remoteref)", ref)
	if err != nil {
		return gitUpstream{}, err
	}
	for _, line := range strings.Split(string(out), "\n") {
		fields := strings.Split(line, "\x00")
		if len(fields) == 4 && fields[0] == ref {
			return gitUpstream{localRef: fields[1], remote: fields[2], remoteRef: fields[3]}, nil
		}
	}
	return gitUpstream{}, nil
}

func gitBranchUnmerged(ctx context.Context, g gitRunner, branch, ref, hash string) bool {
	upstream, err := g.upstream(ctx, ref)
	if err != nil {
		return false
	}
	base := "HEAD"
	if upstream.localRef != "" {
		if upstreamHash := gitExactRefHash(ctx, g, upstream.localRef); upstreamHash != "" {
			base = upstreamHash
		}
	}
	merged, err := g.isAncestor(ctx, hash, base)
	if err != nil || merged {
		return false
	}
	// Git rejects an in-use branch before it checks ancestry. Avoid asking
	// the user to force-delete a branch that Git will still refuse to delete.
	out, err := g.layout(ctx, "rev-parse", "--git-common-dir")
	if err != nil {
		return false
	}
	common := strings.TrimSuffix(string(out), "\n")
	if !path.IsAbs(common) {
		common = path.Join(g.repo, common)
	}
	inUse, err := worktreeBranchInUse(ctx, g, common, branch)
	return err == nil && !inUse
}

func runGitSyncJob(ctx context.Context, g gitRunner, p proto.GitRunParams, event *proto.GitJob, run func([]string, string) bool) bool {
	if p.Op == proto.GitRunFetch {
		return run(gitRunArgv(p.Op, "", false), "")
	}
	g, err := g.withReadView(ctx, g.repo)
	if err != nil {
		return false
	}
	defer g.releaseView()
	write := func(argv []string) bool {
		g.releaseView()
		return run(argv, "")
	}
	out, err := g.run(ctx, "symbolic-ref", "-q", "HEAD")
	if err != nil {
		var exit *exec.ExitError
		if errors.As(err, &exit) && exit.ExitCode() == 1 {
			event.Reason = proto.GitJobDetached
		}
		return false
	}
	ref := strings.TrimSuffix(string(out), "\n")
	branch, ok := strings.CutPrefix(ref, "refs/heads/")
	if !ok || branch == "" {
		return false
	}
	if p.Op == proto.GitRunPush && p.Remote != "" {
		names, err := g.remoteNames(ctx)
		if err != nil {
			return false
		}
		for _, name := range names {
			if name == p.Remote {
				event.Push = &proto.GitJobPush{Remote: name, Branch: branch, Ref: ref, SetUpstream: true}
				return write(gitRunArgv(p.Op, "remote", false, "<远端>", name, "<分支>", branch))
			}
		}
		event.Reason = proto.GitJobChanged
		return false
	}
	upstream, err := g.upstream(ctx, ref)
	if err != nil {
		return false
	}
	if upstream.remote == "" || upstream.remote == "." || upstream.remoteRef == "" {
		event.Reason = proto.GitJobUpstream
		return false
	}
	if p.Op == proto.GitRunPush {
		// A remote name in the event must not be a URL with credentials, and
		// a push goes to a branch, never a tag or another kind of ref.
		if !proto.ValidGitBranch(upstream.remote) || !strings.HasPrefix(upstream.remoteRef, "refs/heads/") {
			event.Reason = proto.GitJobUpstream
			return false
		}
		event.Push = &proto.GitJobPush{Remote: upstream.remote, Branch: branch, Ref: upstream.remoteRef}
		return write(gitRunArgv(p.Op, "", false, "<远端>", upstream.remote, "<分支>", branch, "<远端的引用>", upstream.remoteRef))
	}
	if !gitJobCanChangeCheckout(ctx, g, event) {
		return false
	}
	if !write(gitRunArgv(p.Op, "", false)) {
		if event.Exit != nil && ctx.Err() == nil {
			if fresh, err := g.withReadView(ctx, g.repo); err == nil {
				defer fresh.closeView()
				if gitPullDiverged(ctx, fresh) {
					event.Reason = proto.GitJobDiverged
				}
			}
		}
		return false
	}
	return true
}

func gitPullDiverged(ctx context.Context, g gitRunner) bool {
	out, err := g.run(ctx, "rev-list", "--left-right", "--count", "HEAD...@{u}", "--")
	counts := strings.Fields(string(out))
	if err != nil || len(counts) != 2 {
		return false
	}
	ahead, aheadErr := strconv.Atoi(counts[0])
	behind, behindErr := strconv.Atoi(counts[1])
	return aheadErr == nil && behindErr == nil && ahead > 0 && behind > 0
}

func gitSyncAuthFailure(output string) bool {
	for _, marker := range []string{
		"Permission denied (publickey",
		"Permission denied (keyboard-interactive",
		"Host key verification failed",
		"read_passphrase: can't open /dev/tty",
		"incorrect passphrase",
		"terminal prompts disabled",
		"could not read Username",
		"could not read Password",
		"Authentication failed",
	} {
		if strings.Contains(output, marker) {
			return true
		}
	}
	return false
}
