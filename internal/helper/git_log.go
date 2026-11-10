package helper

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"sort"
	"strconv"
	"strings"
	"time"
	"unicode/utf8"

	"phroura/internal/proto"
)

func gitLogText(s string, limit int) (string, bool) {
	s = strings.ToValidUTF8(s, "\uFFFD")
	if len(s) <= limit {
		return s, false
	}
	end := limit
	for end > 0 && !utf8.RuneStart(s[end]) {
		end--
	}
	return s[:end], true
}

func parseGitLog(out []byte, body bool) ([]proto.GitCommit, error) {
	fields := strings.Split(string(out), "\x00")
	commits := []proto.GitCommit{}
	for len(fields) > 1 {
		if len(fields) < 6 {
			return nil, proto.Errorf(proto.CodeInternalError, "invalid git log output")
		}
		stamp, err := strconv.ParseInt(fields[3], 10, 64)
		if err != nil {
			return nil, proto.Errorf(proto.CodeInternalError, "invalid git log time")
		}
		subject, rest, _ := strings.Cut(fields[4], "\n")
		subject, _ = gitLogText(subject, proto.MaxGitSubject)
		author, _ := gitLogText(fields[2], proto.MaxGitAuthor)
		c := proto.GitCommit{Hash: fields[0], Parents: strings.Fields(fields[1]), Subject: subject, Author: author, Time: time.Unix(stamp, 0).UTC().Format(time.RFC3339), Refs: []proto.GitRef{}}
		if c.Parents == nil {
			c.Parents = []string{}
		}
		if body {
			// Without the blank line after the subject and the newline the
			// message ends with.
			text, truncated := gitLogText(strings.Trim(rest, "\n"), proto.MaxGitBody)
			c.Body = &text
			c.BodyTruncated = truncated
		}
		commits = append(commits, c)
		fields = fields[5:]
	}
	return commits, nil
}

func limitGitLog(r *proto.GitLogResult) {
	encoded, _ := json.Marshal(r)
	if len(encoded) <= maxGitResultSize {
		return
	}
	r.More = true
	low, high := 0, len(r.Commits)
	for low < high {
		mid := (low + high + 1) / 2
		candidate := *r
		candidate.Commits = r.Commits[:mid]
		b, _ := json.Marshal(candidate)
		if len(b) <= maxGitResultSize {
			low = mid
		} else {
			high = mid - 1
		}
	}
	r.Commits = r.Commits[:low]
}

func (s *serveState) gitLog(ctx context.Context, p proto.GitLogParams) (any, error) {
	ctx, cancel := context.WithTimeout(ctx, commandTimeout)
	defer cancel()
	g, err := newGitRunner(s.cli.env, p.Repo)
	if err != nil {
		return nil, err
	}
	root, err := g.root(ctx)
	if err != nil {
		if ctx.Err() != nil {
			return nil, proto.Errorf(proto.CodeInternalError, "git log timed out")
		}
		return nil, err
	}
	g.repo = root
	refs, err := g.namedRefs(ctx, true)
	if err != nil {
		return nil, err
	}
	starts := []string{}
	if p.All {
		for _, r := range refs {
			if r.kind != proto.GitRefTag {
				starts = append(starts, r.hash)
			}
		}
		heads, _, e := g.historyWorktrees(ctx)
		if e != nil {
			return nil, e
		}
		starts = append(starts, heads...)
		// Both ref enumeration and worktree porcelain provide full object IDs.
	} else {
		h, e := g.revision(ctx, p.Revision())
		if e != nil {
			if ctx.Err() != nil {
				return nil, proto.Errorf(proto.CodeInternalError, "git log timed out")
			}
			if p.Rev != "" {
				return nil, e
			}
			_, head, e := g.baseRevision(ctx, "HEAD")
			if e != nil || head != nil {
				return nil, proto.Errorf(proto.CodeInternalError, "git log lookup failed")
			}
		} else {
			starts = append(starts, h)
		}
	}
	sort.Strings(starts)
	unique := starts[:0]
	for _, h := range starts {
		if len(unique) == 0 || unique[len(unique)-1] != h {
			unique = append(unique, h)
		}
	}
	starts = unique
	digest := sha256.Sum256([]byte(strings.Join(starts, "\n")))
	result := proto.GitLogResult{Commits: []proto.GitCommit{}, State: hex.EncodeToString(digest[:])}
	if len(starts) == 0 {
		return result, nil
	}
	input := strings.Join(starts, "\n") + "\n"
	out, err := g.runInput(ctx, strings.NewReader(input), "-c", "i18n.logOutputEncoding=UTF-8", "log", "--no-show-signature", "--no-use-mailmap", "--encoding=UTF-8", "--date-order", "-z", "--format=%H%x00%P%x00%an%x00%ct%x00%B", "--skip="+strconv.Itoa(p.Skip), "--max-count="+strconv.Itoa(p.PageSize()+1), "--stdin")
	if err != nil {
		return nil, proto.Errorf(proto.CodeInternalError, "git log failed")
	}
	result.Commits, err = parseGitLog(out, p.Body)
	if err != nil {
		return nil, err
	}
	if len(result.Commits) > p.PageSize() {
		result.More = true
		result.Commits = result.Commits[:p.PageSize()]
	}
	head, _ := g.run(ctx, "symbolic-ref", "-q", "HEAD")
	headName := strings.TrimPrefix(strings.TrimSuffix(string(head), "\n"), "refs/heads/")
	sort.Slice(refs, func(i, j int) bool {
		rank := func(r gitNamedRef) int {
			if r.kind == proto.GitRefBranch {
				if r.name == headName {
					return 0
				}
				return 1
			}
			if r.kind == proto.GitRefRemote {
				return 2
			}
			return 3
		}
		a, b := rank(refs[i]), rank(refs[j])
		if a != b {
			return a < b
		}
		return refs[i].name < refs[j].name
	})
	byHash := map[string][]proto.GitRef{}
	var remoteHashes []string
	for _, r := range refs {
		byHash[r.hash] = append(byHash[r.hash], proto.GitRef{Name: r.name, Kind: r.kind, Head: r.kind == proto.GitRefBranch && r.name == headName})
		if r.kind == proto.GitRefRemote {
			remoteHashes = append(remoteHashes, r.hash)
		}
	}
	local := map[string]bool{}
	if len(remoteHashes) > 0 {
		localInput := input
		for _, h := range remoteHashes {
			localInput += "^" + h + "\n"
		}
		out, e := g.runInput(ctx, strings.NewReader(localInput), "rev-list", "--max-count="+strconv.Itoa(proto.MaxGitLocalCommits+1), "--stdin")
		if e != nil {
			return nil, proto.Errorf(proto.CodeInternalError, "git local commit lookup failed")
		}
		hashes := strings.Fields(string(out))
		if len(hashes) > proto.MaxGitLocalCommits {
			result.LocalTruncated = true
			hashes = hashes[:proto.MaxGitLocalCommits]
		}
		for _, h := range hashes {
			local[h] = true
		}
	}
	for i := range result.Commits {
		c := &result.Commits[i]
		if rr := byHash[c.Hash]; len(rr) > 0 {
			c.Refs = rr
			if len(c.Refs) > proto.MaxGitCommitRefs {
				c.Refs = c.Refs[:proto.MaxGitCommitRefs]
				c.RefsTruncated = true
			}
		}
		c.Local = local[c.Hash]
	}
	if ctx.Err() != nil {
		return nil, proto.Errorf(proto.CodeInternalError, "git log timed out")
	}
	limitGitLog(&result)
	return result, nil
}
