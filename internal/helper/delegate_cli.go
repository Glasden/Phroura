package helper

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path"
	"slices"
	"sort"
	"strings"
	"sync"
	"time"

	"phroura/internal/delegation"
	"phroura/internal/proto"
	"phroura/internal/textsafe"
)

const (
	usageDelegate = "usage: phroura delegate <brief>... [--preset P] [--name N] [--writes G] [--check C]... [--cwd D] [--worktree W] [--review R] [--wait S] [--timeout S] [--no-check] [--json]"
	usageSend     = "usage: phroura send <name> <brief> [--writes G] [--check C]... [--changes] [--reviews B] [--wait S] [--timeout S] [--no-check] [--json]"
	usageAwait    = "usage: phroura await [<name>...] [--timeout S] [--no-check] [--recheck] [--json]"
	usageShow     = "usage: phroura show [<name>] [--turn N] [--json]"
	delegateHelp  = `

Start 1 to 8 briefs. Brief: preset/name/writes/check/cwd/worktree/reviews,
then --- and body. Flags override headers. --name requires one brief.
--review R registers a read-only review. R sets its own preset. Each block
needs writes and a separate worktree. A lone brief with reviews registers
a review of existing delegations. --worktree auto can name a tree per block.
writes: up to 32 globs. check: up to 16 shell commands, 1 KiB per line.
--wait waits for approval (default 600 s). --timeout limits result waiting
(omitted: unlimited, 0: one look). --no-check skips checks.
--json prints facts and untrusted claims. Full report: phroura show <name>.
Quiet background work may return exit 5 after 30m. Follow next or await again.
`
	sendHelp = `

Start the next round in the same agent conversation after it ends.
Name, cwd and preset stay the same. --writes and --check are inherited
unless supplied. --changes adds paths changed since the previous round.
For a review, choose blocks with --reviews a,b or the reviews header.
A review rejects --writes and --changes.
--wait waits for approval (default 600 s). --timeout limits result waiting
(omitted: unlimited, 0: one look). --no-check skips checks run in cwd.
--json prints facts and untrusted claims. A running round returns exit 5.
Retry an identical undelivered brief to recover its receipt without resending.
Quiet background work may return exit 5 after 30m. Follow next or await again.
`
	awaitHelp = `

Wait for any named delegation, or all delegations in this parent session.
Named finished results print even if already read; other unread results may
come along. With no running or unread results, return immediately.
--timeout limits waiting (omitted: unlimited, 0: one look).
Background work may return exit 5 once per 30m quiet period. Await again.
--no-check skips acceptance checks; otherwise cached check results are reused.
--recheck requires names and cannot combine with --no-check: run checks again
once per named finished round and atomically replace its cached results.
Checks run as you in cwd. Incidental results are not rechecked.
--json prints facts and untrusted claims as JSON. Works with terminal offline.
`
	showHelp = `

Inspect without blocking, claiming results or running checks.
Without a name, list current rounds in this parent session; unread marks
finished results that have not been claimed. With a name, print the current
round's facts and full untrusted reply (up to 256 KiB). The roster lists
pending reviews and the blocks held for them. Show a review by name to read
its combined verdict and full reply.
--turn N requires a name and selects reply N within the current round,
including turns entered by the user in its pane; exec mode has only turn 1.
--json prints the roster or full result as JSON. Works with terminal offline.
`
	delegationExitHelp = `

Exit codes: 0 result (including failed/question/needs_user), 1 action failed,
2 usage or bad brief, 3 not connected or blocked by a sandbox, 4 denied,
expired, sub-agents turned off or recursion forbidden, 5 no result yet or a
pending approval. On 4 tell the user; do not retry another way. On 5 follow
next (phroura await <name>, or phroura wait rq_... for a pending card).
Only the user can answer a dialog in a delegation's pane (needs_user): tell
them which session to check.
`
)

// Installed before connect starts its reader. Preset resolution happens after
// connect, so both publishing children and reading them must take the lock.
type delegatePendingProgress struct {
	mu       sync.Mutex
	children []proto.AgentSpawnChild
	claimIDs []string
	claimed  string // the request the claims were tied to
	handoff  func(string)
}

func (p *delegatePendingProgress) setClaims(ids []string) {
	p.mu.Lock()
	defer p.mu.Unlock()
	p.claimIDs = slices.Clone(ids)
}

// requestID is the approval request the terminal said it is waiting on.
func (p *delegatePendingProgress) requestID() string {
	p.mu.Lock()
	defer p.mu.Unlock()
	return p.claimed
}

func (p *delegatePendingProgress) set(children []proto.AgentSpawnChild) {
	p.mu.Lock()
	defer p.mu.Unlock()
	p.children = append([]proto.AgentSpawnChild(nil), children...)
}

func (p *delegatePendingProgress) print(c *cli, requestID string) {
	p.printAt(c, requestID, "")
}

func (p *delegatePendingProgress) printAt(c *cli, requestID, location string) {
	p.mu.Lock()
	defer p.mu.Unlock()
	// The card can outlive this command (the agent's timeout kills it, the
	// user follows the hint below): hand the claims to the request before
	// saying so. The wait is short, this is the connection's reader.
	if delegateRequestID(requestID) && p.claimed != requestID {
		p.claimed = requestID
		if p.handoff != nil {
			p.handoff(requestID)
		}
		if len(p.claimIDs) > 0 && !c.convertWorktreeClaims(p.claimIDs, requestID, 2*time.Second) {
			c.stderr.printf("phroura: warning: worktree claims could not be tied to %s yet\n", requestID)
		}
	}
	suffix := ""
	if delegateRequestID(requestID) {
		suffix = "; if this command is killed: phroura wait " + requestID
	}
	for _, child := range p.children {
		c.delegateProgress("phroura: %s: waiting for the user's approval (%s/%s)%s%s\n", child.Name, child.Kind, child.Preset, location, suffix)
	}
}

type delegateFlags struct {
	*parsedArgs
	checks    []string
	checksSet bool
	writes    []string
	writesSet bool
	briefs    []string
	timeout   *time.Duration
	wait      int
	// claimIDs are this command's worktree claims; claimsKept means a
	// pending approval took them over and they outlive the command.
	claimIDs   []string
	claimsKept bool
	review     *delegation.ReviewRegistration
}

// Preserve repeated --check values without changing the shared flag parser.
func parseDelegateFlags(args []string, spec flagSpec) (*delegateFlags, error) {
	var rest, checks []string
	checksSet := false
	for i := 0; i < len(args); i++ {
		arg := args[i]
		if arg == "--" {
			rest = append(rest, args[i:]...)
			break
		}
		if strings.HasPrefix(arg, "--") {
			key, value, given := strings.Cut(arg[2:], "=")
			if key == "check" && spec[key] {
				checksSet = true
				if !given {
					i++
					if i >= len(args) {
						return nil, errors.New("--check needs a value")
					}
					value = args[i]
				}
				if problem := proto.CheckCommandProblem(value); problem != "" {
					return nil, errors.New("invalid --check: " + problem)
				}
				if len(checks) >= proto.MaxDelegationChecks {
					return nil, fmt.Errorf("more than %d --check values", proto.MaxDelegationChecks)
				}
				checks = append(checks, value)
				continue
			}
			if spec[key] && !given {
				rest = append(rest, arg)
				i++
				if i >= len(args) {
					return nil, errors.New("flag needs a value")
				}
				rest = append(rest, args[i])
				continue
			}
		}
		rest = append(rest, arg)
	}
	f, err := parseArgs(rest, spec)
	if err != nil {
		return nil, err
	}
	var writes []string
	v, writesSet := f.values["writes"]
	if writesSet {
		if writes, err = delegation.ParseWrites(v); err != nil {
			var problems usageProblems
			for _, be := range err.(delegation.BriefErrors) {
				problems = append(problems, "--writes: "+be.Msg)
			}
			return nil, problems
		}
	}
	timeout, err := spawnTimeout(f)
	if err != nil {
		return nil, err
	}
	wait, given, err := f.seconds("wait", proto.MaxWait)
	if err != nil {
		return nil, err
	}
	if !given {
		wait = proto.MaxWait
	}
	return &delegateFlags{parsedArgs: f, checks: checks, checksSet: checksSet, writes: writes, writesSet: writesSet, timeout: timeout, wait: wait}, nil
}

// usageProblems are several usage errors, printed one per line so that a
// parent agent fixes them all in one go.
type usageProblems []string

func (p usageProblems) Error() string { return strings.Join(p, "\n") }

// usageErrors prints each of err's problems, then the synopsis once.
func (c *cli) usageErrors(err error, synopsis string) int {
	var problems usageProblems
	if !errors.As(err, &problems) {
		problems = usageProblems{err.Error()}
	}
	for _, p := range problems {
		c.stderr.printf("phroura: usage: %s\n", p)
	}
	c.stderr.printf("%s\n", synopsis)
	return proto.ExitUsage
}

// briefLabel names a brief in a usage error.
func briefLabel(file string) string {
	if file == "-" {
		return "stdin"
	}
	return textsafe.Line(file, 256)
}

// delegateBrief reads and parses one brief and applies the flags. Its problems
// name the brief and, for a header, the line.
func (c *cli) delegateBrief(file string, f *delegateFlags) (delegation.Brief, usageProblems) {
	label := briefLabel(file)
	data, err := c.spawnInput(file, proto.MaxSpawnPromptBytes+(64<<10)+1)
	if err != nil || len(data) > proto.MaxSpawnPromptBytes+(64<<10) {
		return delegation.Brief{}, usageProblems{label + ": brief is unavailable or too large"}
	}
	b, err := delegation.ParseBrief(data)
	if err != nil {
		var problems usageProblems
		for _, be := range err.(delegation.BriefErrors) {
			problems = append(problems, fmt.Sprintf("%s line %d: %s", label, be.Line, be.Msg))
		}
		return b, problems
	}
	if v, ok := f.values["preset"]; ok && len(b.Reviews) == 0 {
		b.Preset = v
	}
	if v, ok := f.values["name"]; ok {
		b.Name = v
	}
	if v, ok := f.values["cwd"]; ok {
		if b.Worktree != "" {
			return b, usageProblems{label + ": cannot combine --cwd with brief worktree"}
		}
		b.CWD = v
	}
	if v, ok := f.values["worktree"]; ok {
		if b.CWD != "" {
			return b, usageProblems{label + ": cannot combine --worktree with brief cwd"}
		}
		b.Worktree = v
	}
	if f.writesSet {
		b.Writes, b.WritesSet = slices.Clone(f.writes), true
	}
	if f.checksSet {
		b.Checks = append([]string{}, f.checks...)
	}
	return b, nil
}

func (c *cli) delegationFailure(message string, next ...string) int {
	c.stderr.printf("phroura: %s\n", textsafe.Line(message, 600))
	if len(next) > 0 {
		fmt.Fprint(c.stdout, delegation.FormatTail(nil, next))
	}
	return 1
}

func delegationNewer(a, b proto.SpawnMeta) bool {
	ta, ea := time.Parse(time.RFC3339Nano, a.Created)
	tb, eb := time.Parse(time.RFC3339Nano, b.Created)
	if ea == nil && eb == nil && !ta.Equal(tb) {
		return ta.After(tb)
	}
	if (ea != nil || eb != nil) && a.Created != b.Created {
		return a.Created > b.Created
	}
	return a.Round > b.Round || a.Round == b.Round && a.ID > b.ID
}
func delegationCurrent(e Env) map[string]proto.SpawnMeta {
	current := map[string]proto.SpawnMeta{}
	caller := spawnCaller(e)
	for _, m := range spawnMetas(e) {
		if m.Round < 1 || !proto.ValidDelegationName(m.Name) || !caller.isParentOf(e, m) {
			continue
		}
		if old, ok := current[m.Name]; !ok || delegationNewer(m, old) {
			current[m.Name] = m
		}
	}
	return current
}
func delegationNames(current map[string]proto.SpawnMeta) []string {
	names := make([]string, 0, len(current))
	for name := range current {
		names = append(names, name)
	}
	sort.Strings(names)
	return names
}
func (c *cli) delegationClosed(m proto.SpawnMeta) bool {
	root, err := spawnDirectory(c.env, m.ID)
	if err != nil {
		return true
	}
	defer root.Close()
	r := spawnEvaluate(c.env, root, m, spawnProbe{})
	switch r.State {
	case proto.SpawnStateClosed, proto.SpawnStateExited, proto.SpawnStateFailed:
		return true
	}
	return r.ProcessState == proto.SpawnStateClosed || r.ProcessState == proto.SpawnStateExited || r.ProcessState == proto.SpawnStateFailed
}

func resolveDelegatePreset(value string, presets []proto.AgentPreset) (proto.AgentPreset, int) {
	parts := strings.Split(value, "/")
	if len(parts) > 2 {
		return proto.AgentPreset{}, 2
	}
	for _, part := range parts {
		if !proto.ValidSpawnName(part) {
			return proto.AgentPreset{}, 2
		}
	}
	var found []proto.AgentPreset
	for _, preset := range presets {
		if preset.Name == parts[len(parts)-1] && (len(parts) == 1 || preset.Kind == parts[0]) {
			found = append(found, preset)
		}
	}
	if len(found) == 0 {
		return proto.AgentPreset{}, 1
	}
	if len(found) > 1 {
		return proto.AgentPreset{}, 2
	}
	return found[0], 0
}

type createdWorktreeRollback struct {
	repoCWD       string
	wtPath        string
	initialBranch string
	initialHead   string
	createdBranch string // what was passed to -b, if anything
	createdHash   string // the commit it was created at
	// dotGit is the .git file git wrote into the worktree this command
	// created. A worktree removed and made again at the same path while the
	// approval waited has a new one; inode numbers alone get reused at once,
	// so the write time is compared as well.
	dotGit  os.FileInfo
	claimID string
}

const (
	worktreeClaimDir    = "worktree-claims"
	worktreeClaimMaxAge = 2 * time.Hour
)

type worktreeClaim struct {
	ID        string `json:"id"`
	CWD       string `json:"cwd"`
	PID       int    `json:"pid"`
	ProcStart string `json:"procStart,omitempty"`
	Created   string `json:"created"`
	// Pending is the approval request that took the claim over when its
	// command exited; such a claim lasts as long as a handoff record.
	Pending string `json:"pending,omitempty"`
}

func openWorktreeClaims(e Env, create bool) (*os.Root, error) {
	base, err := spawnBase(e, create)
	if err != nil {
		return nil, err
	}
	defer base.Close()
	if create {
		if err := base.Mkdir(worktreeClaimDir, 0o700); err != nil && !os.IsExist(err) {
			return nil, err
		}
	}
	return openCleanupRoot(base, worktreeClaimDir)
}

var worktreeClaimLockWait = time.Minute

// acquireWorktreeClaimLock flocks the claims directory itself: the kernel
// drops the lock when its holder exits, so a crash leaves nothing stale, and
// releasing it needs no other handle. The holder may be creating a worktree.
func acquireWorktreeClaimLock(root *os.Root) (func(), error) {
	return acquireWorktreeClaimLockWithin(root, worktreeClaimLockWait)
}

func acquireWorktreeClaimLockWithin(root *os.Root, wait time.Duration) (func(), error) {
	if root == nil {
		return nil, errors.New("worktree claims are unavailable")
	}
	ctx, cancel := context.WithTimeout(context.Background(), wait)
	defer cancel()
	unlock, err := delegateCheckLock(ctx, root)
	if err != nil {
		return nil, errors.New("cannot lock worktree claims")
	}
	return unlock, nil
}

// pathInWorktree reports whether dir is wtPath or lies under it.
func pathInWorktree(dir, wtPath string) bool {
	if dir == "" || wtPath == "" {
		return false
	}
	within := func(d, w string) bool {
		return d == w || strings.HasPrefix(d, strings.TrimSuffix(w, "/")+"/")
	}
	return within(path.Clean(dir), path.Clean(wtPath)) || within(canonicalWorktreePath(dir), canonicalWorktreePath(wtPath))
}

func worktreeClaimFilename(id string) string {
	return "claim-" + id + ".json"
}

func (c *cli) releaseWorktreeClaims(ids []string) {
	if len(ids) == 0 {
		return
	}
	root, err := openWorktreeClaims(c.env, false)
	if err != nil {
		return
	}
	defer root.Close()
	for _, id := range ids {
		if id != "" {
			_ = root.Remove(worktreeClaimFilename(id))
		}
	}
}

// validWorktreeClaim: a claim whose owner and directory are both known.
func validWorktreeClaim(name string, cl worktreeClaim) bool {
	return cl.ID != "" && name == worktreeClaimFilename(cl.ID) && path.IsAbs(cl.CWD)
}

// worktreeClaimEnded reports whether a claim's owner is known to be gone:
// past its age, or its process has exited.
func worktreeClaimEnded(e Env, cl worktreeClaim) bool {
	maxAge := worktreeClaimMaxAge
	if cl.Pending != "" {
		maxAge = delegateHandoffMaxAge
	}
	if ts, err := time.Parse(time.RFC3339Nano, cl.Created); err == nil && e.now().Sub(ts) > maxAge {
		return true
	}
	if e.ProcRoot != "" && cl.PID > 0 {
		p, err := spawnStat(e, cl.PID)
		if errors.Is(err, os.ErrNotExist) || (err == nil && (p.State == "Z" || (cl.ProcStart != "" && p.Start != cl.ProcStart))) {
			return true
		}
	}
	return false
}

// worktreeClaimed reports whether a delegation that has not started yet
// claims wtPath or a directory below it, for an ordinary remove. A claim
// that cannot be read counts. It takes no lock and removes nothing.
func worktreeClaimed(e Env, wtPath string) (bool, error) {
	root, err := openWorktreeClaims(e, false)
	if errors.Is(err, os.ErrNotExist) {
		return false, nil
	}
	if err != nil {
		return false, err
	}
	defer root.Close()
	dir, err := root.Open(".")
	if err != nil {
		return false, err
	}
	names, err := dir.Readdirnames(-1)
	_ = dir.Close()
	if err != nil {
		return false, err
	}
	for _, name := range names {
		if !strings.HasPrefix(name, "claim-") || !strings.HasSuffix(name, ".json") {
			continue
		}
		var cl worktreeClaim
		if !spawnJSON(root, name, &cl) || !validWorktreeClaim(name, cl) {
			return true, nil
		}
		if !worktreeClaimEnded(e, cl) && pathInWorktree(cl.CWD, wtPath) {
			return true, nil
		}
	}
	return false, nil
}

// worktreeUsers names what besides the claims in self may be working in
// wtPath or below it: a claim of a running or pending delegate command, a
// handoff waiting for approval, or an open delegation. "" means nothing.
// Whatever cannot be read, or does not say where it works, counts as a
// user, so a rollback keeps the worktree. The caller holds the claims lock.
func (c *cli) worktreeUsers(root *os.Root, wtPath string, self []string) string {
	const unreadable = "delegation records cannot be read completely"
	if wtPath == "" {
		return ""
	}
	if root == nil {
		return "worktree claims are unavailable"
	}
	dir, err := root.Open(".")
	if err != nil {
		return "worktree claims are unavailable"
	}
	names, err := dir.Readdirnames(-1)
	_ = dir.Close()
	if err != nil {
		return "worktree claims are unavailable"
	}
	for _, name := range names {
		if !strings.HasPrefix(name, "claim-") || !strings.HasSuffix(name, ".json") {
			continue
		}
		var cl worktreeClaim
		if !spawnJSON(root, name, &cl) || !validWorktreeClaim(name, cl) {
			// Its directory is unknown, and age alone does not prove it ended.
			return unreadable
		}
		if slices.Contains(self, cl.ID) {
			continue
		}
		if worktreeClaimEnded(c.env, cl) {
			_ = root.Remove(name)
			continue
		}
		if pathInWorktree(cl.CWD, wtPath) {
			if cl.Pending != "" {
				return "a delegation waiting for approval uses it"
			}
			return "another delegate command uses it"
		}
	}
	hRoot, err := openDelegateHandoffs(c.env, false)
	if err != nil && !errors.Is(err, os.ErrNotExist) {
		return unreadable
	}
	if err == nil {
		defer hRoot.Close()
		dir, err := hRoot.Open(".")
		if err != nil {
			return unreadable
		}
		names, err := dir.Readdirnames(-1)
		_ = dir.Close()
		if err != nil {
			return unreadable
		}
		oldest := c.env.now().Add(-delegateHandoffMaxAge)
		for _, name := range names {
			if !strings.HasSuffix(name, ".json") {
				continue
			}
			data, info, err := readDelegateHandoff(hRoot, name)
			if err != nil {
				if st, statErr := hRoot.Lstat(name); statErr == nil && st.ModTime().Before(oldest) {
					continue
				}
				return unreadable
			}
			if info.ModTime().Before(oldest) {
				continue
			}
			var handoff delegateHandoff
			if json.Unmarshal(data, &handoff) != nil || len(handoff.Briefs) == 0 {
				return unreadable
			}
			for _, b := range handoff.Briefs {
				if !path.IsAbs(b.CWD) {
					return unreadable
				}
				if pathInWorktree(b.CWD, wtPath) {
					return "a delegation waiting for approval uses it"
				}
			}
		}
	}
	metas, complete := spawnMetasComplete(c.env)
	if !complete {
		return unreadable
	}
	for _, m := range metas {
		// delegationClosed reads a directory it cannot open as closed.
		dir, err := spawnDirectory(c.env, m.ID)
		if err != nil {
			return unreadable
		}
		dir.Close()
		if c.delegationClosed(m) {
			continue
		}
		if !path.IsAbs(m.CWD) {
			return unreadable
		}
		if pathInWorktree(m.CWD, wtPath) {
			return "an open delegation uses it"
		}
	}
	return ""
}

// spawnMetasComplete is spawnMetas for decisions that delete: it also
// reports whether every delegation record that exists could be read.
// A directory without a meta file yet is skipped, as spawnMetas does.
func spawnMetasComplete(e Env) ([]proto.SpawnMeta, bool) {
	base, err := spawnBase(e, false)
	if errors.Is(err, os.ErrNotExist) {
		return nil, true
	}
	if err != nil {
		return nil, false
	}
	defer base.Close()
	f, err := base.Open(".")
	if err != nil {
		return nil, false
	}
	entries, err := f.ReadDir(-1)
	f.Close()
	if err != nil {
		return nil, false
	}
	var metas []proto.SpawnMeta
	for _, entry := range entries {
		id := entry.Name()
		if !proto.ValidSpawnID(id) {
			continue
		}
		dir, err := openCleanupRoot(base, id)
		if err != nil {
			return nil, false
		}
		_, statErr := dir.Lstat(proto.SpawnMetaFile)
		var meta proto.SpawnMeta
		ok := spawnJSON(dir, proto.SpawnMetaFile, &meta)
		dir.Close()
		switch {
		case errors.Is(statErr, os.ErrNotExist):
			continue
		case !ok || meta.ID != id:
			return nil, false
		}
		metas = append(metas, meta)
	}
	return metas, true
}

// keepWorktreeClaimsPending hands this command's claims to the approval
// request it leaves behind, so they keep protecting their directories until
// the request is answered and its delegations have metas.
func (c *cli) keepWorktreeClaimsPending(f *delegateFlags, requestID string) {
	if len(f.claimIDs) == 0 {
		return
	}
	// If they cannot be rewritten they stay as they are: written by this
	// process, they count only until it is seen to have exited.
	if !c.convertWorktreeClaims(f.claimIDs, requestID, worktreeClaimLockWait) {
		c.stderr.printf("phroura: warning: worktree claims could not be tied to %s; another delegation's cleanup may remove its worktree once this command exits\n", requestID)
	}
	f.claimsKept = true
}

// convertWorktreeClaims ties claims to an approval request instead of this
// process, so they outlive it if it is killed while the card waits. The
// command that wrote them still releases them when the request is answered.
func (c *cli) convertWorktreeClaims(ids []string, requestID string, wait time.Duration) bool {
	root, err := openWorktreeClaims(c.env, false)
	if err != nil {
		return false
	}
	defer root.Close()
	unlock, err := acquireWorktreeClaimLockWithin(root, wait)
	if err != nil {
		return false
	}
	defer unlock()
	ok := true
	for _, id := range ids {
		var cl worktreeClaim
		if !spawnJSON(root, worktreeClaimFilename(id), &cl) || cl.ID != id {
			continue // released already
		}
		if cl.Pending == requestID {
			continue
		}
		cl.PID, cl.ProcStart, cl.Pending = 0, "", requestID
		cl.Created = c.env.now().UTC().Format(time.RFC3339Nano)
		if spawnWriteJSON(root, worktreeClaimFilename(id), cl) != nil {
			ok = false
		}
	}
	return ok
}

// releasePendingWorktreeClaims drops the claims a pending request took over
// once its delegations are recorded.
func (c *cli) releasePendingWorktreeClaims(requestID string) {
	if !delegateRequestID(requestID) {
		return // a wait without an ID, say: it owns no pending claims
	}
	root, err := openWorktreeClaims(c.env, false)
	if err != nil {
		return
	}
	defer root.Close()
	unlock, err := acquireWorktreeClaimLock(root)
	if err != nil {
		return
	}
	defer unlock()
	dir, err := root.Open(".")
	if err != nil {
		return
	}
	names, _ := dir.Readdirnames(-1)
	_ = dir.Close()
	for _, name := range names {
		var cl worktreeClaim
		if strings.HasPrefix(name, "claim-") && spawnJSON(root, name, &cl) && cl.Pending == requestID {
			_ = root.Remove(name)
		}
	}
}

// claimWorktreeDirs records, under the claims lock, the directory of each
// child that is not covered by a claim yet.
func (c *cli) claimWorktreeDirs(f *delegateFlags, dirs []string) error {
	root, err := openWorktreeClaims(c.env, true)
	if err != nil {
		return errors.New("cannot open worktree claims")
	}
	defer root.Close()
	unlock, err := acquireWorktreeClaimLock(root)
	if err != nil {
		return err
	}
	defer unlock()
	for i, dir := range dirs {
		id, err := c.writeWorktreeClaim(root, i, dir)
		if err != nil {
			return err
		}
		f.claimIDs = append(f.claimIDs, id)
	}
	return nil
}

// writeWorktreeClaim records, under the claims lock, that this command is
// about to work in cwd, so a concurrent rollback of a worktree it reuses or
// lies in keeps it until the delegation's handoff or meta exists.
func (c *cli) writeWorktreeClaim(root *os.Root, i int, cwd string) (string, error) {
	id := spawnEventID()
	if id == "" {
		id = fmt.Sprintf("%d-%d-%d", os.Getpid(), i, c.env.now().UnixNano())
	}
	procStart := ""
	if sp, err := spawnStat(c.env, os.Getpid()); err == nil {
		procStart = sp.Start
	}
	cl := worktreeClaim{
		ID:        id,
		CWD:       cwd,
		PID:       os.Getpid(),
		ProcStart: procStart,
		Created:   c.env.now().UTC().Format(time.RFC3339Nano),
	}
	if err := spawnWriteJSON(root, worktreeClaimFilename(id), cl); err != nil {
		return "", errors.New("cannot record worktree claim")
	}
	return id, nil
}

func (c *cli) delegate(args []string) int {
	defer c.captureSensitiveOutput()()
	f, err := parseDelegateFlags(args, flagSpec{"preset": true, "name": true, "writes": true, "check": true, "cwd": true, "worktree": true, "review": true, "wait": true, "timeout": true, "no-check": false, "json": false})
	if err != nil {
		return c.usageErrors(err, usageDelegate)
	}
	if f.help {
		fmt.Fprint(c.stdout, usageDelegate+delegateHelp+delegationExitHelp)
		return 0
	}
	if len(f.args) < 1 || len(f.args) > proto.MaxSpawnChildren {
		return c.usageError("provide 1 to 8 briefs", usageDelegate)
	}
	if _, ok := f.values["name"]; ok && len(f.args) > 1 {
		return c.usageError("--name requires a single brief", usageDelegate)
	}
	_, hasCWDFlag := f.values["cwd"]
	wtFlag, hasWTFlag := f.values["worktree"]
	if hasCWDFlag && hasWTFlag {
		return c.usageError("cannot set both --cwd and --worktree", usageDelegate)
	}
	if hasWTFlag {
		if wtFlag != "auto" && !proto.ValidWorktreeName(wtFlag) {
			return c.usageError("invalid worktree name", usageDelegate)
		}
		if len(f.args) > 1 && wtFlag != "auto" {
			return c.usageError("--worktree requires a single brief unless set to auto", usageDelegate)
		}
	}
	var children []proto.AgentSpawnChild
	var presetNames []string
	briefs := make([]delegation.Brief, len(f.args))
	cwds := make([]string, len(f.args))
	wtNames := make([]string, len(f.args))
	used := map[string]bool{}
	usedWorktrees := map[string]bool{}
	workDir, workDirRead := "", false
	// Check every brief before acting on any, and report all their problems.
	var problems usageProblems
	reviewFile, batchReview := f.values["review"]
	for i, file := range f.args {
		b, briefProblems := c.delegateBrief(file, f)
		if len(briefProblems) > 0 {
			problems = append(problems, briefProblems...)
			continue
		}
		label := briefLabel(file)
		problem := func(msg string) { problems = append(problems, label+": "+msg) }
		if b.Name == "" {
			b.Name = delegation.DefaultName(b.Body, file)
		}
		if !proto.ValidDelegationName(b.Name) || used[b.Name] {
			problem("provide a usable, unique delegation name")
		}
		used[b.Name] = true
		if len(b.Reviews) > 0 {
			problems = append(problems, reviewBriefProblems(b, f, label)...)
			if len(f.args) != 1 || batchReview {
				problem("a brief with reviews must be supplied alone; use --review to review a batch")
			}
		}
		if b.Preset == "" {
			problem("preset is required")
		} else if _, code := resolveDelegatePreset(b.Preset, nil); code == 2 {
			problem("invalid preset")
		}
		briefs[i] = b
		if len(b.Reviews) > 0 {
			continue
		}
		if len(delegation.Prompt(b.Name, 1, b.Body, "", b.Writes)) > proto.MaxSpawnPromptBytes {
			problem("prompt is too large")
		}
		wtName := b.Worktree
		if wtName == "auto" {
			wtName = b.Name
		}
		switch {
		case wtName == "":
			if cwds[i], err = c.spawnCwd(b.CWD); err != nil {
				problem("cwd is unavailable")
			}
		case !proto.ValidWorktreeName(wtName):
			problem("invalid worktree name")
		case usedWorktrees[wtName]:
			problem("duplicate worktree in batch")
		default:
			usedWorktrees[wtName] = true
			wtNames[i] = wtName
			if !workDirRead {
				workDir, workDirRead = c.env.getwd(), true
				if !path.IsAbs(workDir) {
					problem("cwd is unavailable")
				}
			}
		}
	}
	var reviewBrief delegation.Brief
	if batchReview {
		var reviewProblems usageProblems
		reviewBrief, reviewProblems = c.prepareBatchReview(reviewFile, briefs, cwds, wtNames)
		problems = append(problems, reviewProblems...)
	}
	if len(problems) > 0 {
		return c.usageErrors(problems, usageDelegate)
	}
	current := delegationCurrent(c.env)
	records := reviewRecords(c.env)
	if len(briefs[0].Reviews) > 0 {
		return c.delegateReview(briefs[0], f, current, records)
	}
	if batchReview {
		reg, err := c.newReviewRegistration(reviewBrief, reviewBrief.Reviews)
		if err != nil {
			return c.delegationFailure(err.Error(), "phroura show")
		}
		if conflict := c.reviewNameConflict(reg, current, records); conflict != "" {
			return c.delegationFailure(conflict, "phroura show")
		}
		if problems := reviewPendingConflicts(reg, records); len(problems) > 0 {
			return c.usageErrors(problems, usageDelegate)
		}
		f.review = &reg
	}
	for i, b := range briefs {
		for _, record := range records {
			if record.Name == b.Name && (record.pending || reviewStarting(record, current)) {
				return c.delegationFailure("review name is in use: "+b.Name, "phroura show")
			}
		}
		if old, ok := current[b.Name]; ok {
			if !c.delegationClosed(old) {
				return c.delegationFailure("delegation name is in use: "+b.Name, "phroura send "+b.Name+" <brief>")
			}
			c.stderr.printf("phroura: replacing closed delegation %s\n", b.Name)
		}
		children = append(children, proto.AgentSpawnChild{Name: b.Name, CWD: cwds[i], Round: 1, Writes: b.Writes, Checks: b.Checks, Prompt: delegation.Prompt(b.Name, 1, b.Body, "", b.Writes)})
		presetNames = append(presetNames, b.Preset)
		f.briefs = append(f.briefs, b.Body)
	}
	if f.review != nil {
		repoDir := children[0].CWD
		if wtNames[0] != "" {
			repoDir = workDir
		}
		if slices.Contains(wtNames, f.review.Name) {
			return c.delegationFailure("review integration path is occupied: "+f.review.Name, "phroura show")
		}
		if err := c.checkReviewPath(repoDir, f.review.Name, delegation.ReviewLaunchTree{}); err != nil {
			return c.delegationFailure("review integration path: "+err.Error(), "phroura show")
		}
	}
	c.quietPending = true
	c.delegatePending = &delegatePendingProgress{}
	s, err := c.connectSpawn()
	if err != nil {
		return c.fail(err)
	}
	defer s.close()
	raw, err := s.call(proto.MethodAgentPresets, struct{}{}, pingTimeout)
	if err != nil {
		return c.delegateCallError(err, "")
	}
	var presets proto.AgentPresetsResult
	if json.Unmarshal(raw, &presets) != nil {
		return c.fail(errBadAnswer)
	}
	for i, value := range presetNames {
		preset, code := resolveDelegatePreset(value, presets.Presets)
		if code == 1 {
			return c.delegationFailure("spawn preset not found", "phroura presets")
		}
		if code == 2 {
			return c.usageError("preset is invalid or ambiguous; use kind/name", usageDelegate)
		}
		children[i].Kind, children[i].Preset = preset.Kind, preset.Name
	}
	if f.review != nil {
		preset, code := resolveDelegatePreset(reviewBrief.Preset, presets.Presets)
		if code != 0 {
			return c.reviewPresetFailure(code)
		}
		f.review.Kind, f.review.Preset = preset.Kind, preset.Name
	}
	rollbacks := make([]*createdWorktreeRollback, len(children))
	defer func() {
		if !f.claimsKept {
			c.releaseWorktreeClaims(f.claimIDs)
		}
	}()
	rollbackAll := func() {
		for _, rb := range rollbacks {
			c.rollbackManagedWorktree(rb, f.claimIDs)
		}
	}
	claimRoot, err := openWorktreeClaims(c.env, true)
	if err != nil {
		return c.fail(errors.New("cannot open worktree claims"))
	}
	defer claimRoot.Close()
	for i := range children {
		unlock, err := acquireWorktreeClaimLock(claimRoot)
		if err != nil {
			rollbackAll()
			return c.fail(err)
		}
		if wtName := wtNames[i]; wtName != "" {
			ctx, cancel := context.WithTimeout(context.Background(), 30*second)
			res, err := createManagedWorktree(ctx, c.env, workDir, worktreeCreateOptions{
				Name:           wtName,
				Reuse:          true,
				PickFreeBranch: true,
			})
			cancel()
			if err != nil {
				unlock()
				rollbackAll()
				return c.fail(err)
			}
			children[i].CWD = res.Path
			if res.Warning != "" {
				c.stderr.printf("phroura: warning: %s\n", res.Warning)
			}
			if !res.Reused {
				rollbacks[i] = &createdWorktreeRollback{
					repoCWD:       workDir,
					wtPath:        res.Path,
					initialBranch: res.Branch,
					initialHead:   res.Head,
					createdBranch: res.CreatedBranch,
					createdHash:   res.CreatedHash,
				}
				if info, err := os.Lstat(path.Join(res.Path, ".git")); err == nil {
					rollbacks[i].dotGit = info
				}
			}
		}
		claimID, err := c.writeWorktreeClaim(claimRoot, i, children[i].CWD)
		unlock()
		if err != nil {
			rollbackAll()
			return c.fail(err)
		}
		f.claimIDs = append(f.claimIDs, claimID)
		if rollbacks[i] != nil {
			rollbacks[i].claimID = claimID
		}
	}
	p := proto.AgentSpawnParams{Children: children, Wait: f.wait}
	if err := p.Validate(); err != nil {
		rollbackAll()
		return c.usageError(err.Message, usageDelegate)
	}
	return c.launchDelegations(s, p, f, rollbacks...)
}

// rollbackManagedWorktree removes a worktree this command created only while
// it holds the claims lock and has read every claim; anything less keeps it.
func (c *cli) rollbackManagedWorktree(rb *createdWorktreeRollback, self []string) {
	if rb == nil {
		return
	}
	keep := func(why string) {
		c.stderr.printf("phroura: kept worktree %s (%s)\n", rb.wtPath, why)
	}
	claimRoot, err := openWorktreeClaims(c.env, false)
	if err != nil {
		keep("worktree claims are unavailable")
		return
	}
	defer claimRoot.Close()
	unlock, err := acquireWorktreeClaimLock(claimRoot)
	if err != nil {
		keep(err.Error())
		return
	}
	defer unlock()
	if now, err := os.Lstat(path.Join(rb.wtPath, ".git")); err != nil || rb.dotGit == nil ||
		!os.SameFile(now, rb.dotGit) || !now.ModTime().Equal(rb.dotGit.ModTime()) {
		keep("it is not the worktree this command created")
		return
	}
	if why := c.worktreeUsers(claimRoot, rb.wtPath, append(slices.Clone(self), rb.claimID)); why != "" {
		keep(why)
		return
	}
	ctx, cancel := context.WithTimeout(context.Background(), 30*second)
	defer cancel()
	// Only the empty tree this command made is cleaned up automatically
	// (ADR-0091); a plain remove would also delete ignored files.
	_, err = removeManagedWorktree(ctx, c.env, rb.repoCWD, rb.wtPath, worktreeRemoveOptions{
		Force:               false,
		DeleteBranch:        false,
		IgnoreSessions:      false,
		ExpectedBranch:      rb.initialBranch,
		ExpectedHead:        rb.initialHead,
		CheckExpectedBranch: true,
		RollbackBaseHead:    rb.initialHead,
		ClaimsChecked:       true,
		RefuseLocalFiles:    true,
		ExpectDotGit:        rb.dotGit,
	})
	if err != nil {
		keep(err.Error())
		return
	}
	if rb.createdBranch == "" || rb.createdHash == "" {
		return
	}
	keepBranch := func(why string) {
		c.stderr.printf("phroura: removed worktree %s, kept branch %s (%s)\n", rb.wtPath, rb.createdBranch, why)
	}
	repo, err := resolveWorktreeRepo(ctx, c.env, rb.repoCWD)
	if err != nil {
		keepBranch("repository lookup failed")
		return
	}
	err = deleteWorktreeBranch(ctx, repo, rb.createdBranch, rb.createdHash, func(ctx context.Context, a []string) error {
		return runWorktreeGitCLI(ctx, c.env, repo.g.executable, repo.mainRoot, a...)
	})
	var lost *worktreeBranchLostError
	switch {
	case errors.As(err, &lost):
		c.stderr.printf("phroura: removed worktree %s, but %s\n", rb.wtPath, err)
	case err != nil:
		keepBranch(err.Error())
	}
}

// worktreeHasLocalFiles reports whether dir holds anything git status lists,
// ignored files included, or index entries whose changes status does not
// look at (assume-unchanged, skip-worktree).
func worktreeHasLocalFiles(ctx context.Context, env Env, dir string) (bool, error) {
	g, err := newGitRunner(env, dir)
	if err != nil {
		return false, err
	}
	g, err = g.forWorktree(ctx, dir)
	if err != nil {
		return false, err
	}
	out, err := g.run(ctx, "status", "--porcelain=v1", "-z", "--untracked-files=all", "--ignored", "--")
	if err != nil {
		return false, err
	}
	if len(out) > 0 {
		return true, nil
	}
	// ls-files -v tags assume-unchanged entries in lower case, skip-worktree
	// ones with S.
	out, err = g.run(ctx, "ls-files", "-v", "-z", "--")
	if err != nil {
		return false, err
	}
	for _, rec := range bytes.Split(out, []byte{0}) {
		if len(rec) > 0 && (rec[0] == 'S' || rec[0] >= 'a' && rec[0] <= 'z') {
			return true, nil
		}
	}
	return false, nil
}

func shouldRollbackWorktreeSpawnError(err error) bool {
	e, ok := proto.AsError(err)
	if !ok {
		return false
	}
	switch e.Code {
	case proto.CodeDenied, proto.CodeExpired, proto.CodePolicyDenied, proto.CodeInvalidParams, proto.CodeNotFound, proto.CodeUnsupported, proto.CodeLimitReached:
		return true
	default:
		return false
	}
}

func (c *cli) delegateCallError(err error, name string) int {
	if e, ok := proto.AsError(err); ok {
		if e.Code == proto.CodeExpired {
			return c.fail(&exitError{e.Error(), 4})
		}
		if e.Code == proto.CodeNotFound {
			return c.delegationFailure("spawn preset not found; run phroura presets", "phroura presets")
		}
		if e.Code == proto.CodeInvalidParams && name != "" {
			return c.delegationFailure("delegation could not start: "+name, "phroura send "+name+" <brief>")
		}
		if e.Code == proto.CodeBusy {
			c.stderr.printf("phroura: another request of this session is waiting for the user; retry after it is answered; do not fall back to running the agent directly\n")
		}
	}
	return c.fail(err)
}

func (c *cli) launchDelegations(s *session, p proto.AgentSpawnParams, f *delegateFlags, rollbacks ...*createdWorktreeRollback) int {
	c.delegatePending.set(p.Children)
	c.delegatePending.setClaims(f.claimIDs)
	if f.review != nil {
		c.delegatePending.mu.Lock()
		c.delegatePending.handoff = func(id string) {
			c.saveDelegateHandoff(id, p.Children, f.briefs, delegateReviewHandoff{Registration: f.review})
		}
		c.delegatePending.mu.Unlock()
	}
	raw, err, resumed := c.callApproval(s, proto.MethodAgentSpawn, p, "", f.wait, f.wait+previewBaseTimeout)
	if busy, ok := proto.AsError(err); ok && busy.Code == proto.CodeBusy {
		if id, ok := busy.Data["requestId"].(string); resumed == "" && ok && delegateRequestID(id) {
			_, _ = s.call(proto.MethodRequestWait, proto.RequestWaitParams{RequestID: id, Timeout: &f.wait}, f.wait+pingTimeout)
			raw, err, resumed = c.callApproval(s, proto.MethodAgentSpawn, p, "", f.wait, f.wait+previewBaseTimeout)
		}
	}
	if err != nil {
		if resumed != "" {
			if e, ok := proto.AsError(err); ok && e.Code == proto.CodeNotFound {
				// A missing phone result cannot establish that the batch did
				// not launch. Keep the claims and preserve the error text.
				err = &exitError{e.Error(), proto.ExitError}
			}
		}
		if shouldRollbackWorktreeSpawnError(err) {
			for _, rb := range rollbacks {
				c.rollbackManagedWorktree(rb, f.claimIDs)
			}
		} else {
			rq := c.delegatePending.requestID()
			if rq == "" {
				rq = resumed
			}
			if rq != "" {
				// The card can outlive a connection failure; its claims stay with it.
				c.keepWorktreeClaimsPending(f, rq)
			}
			var link *linkError
			var timeout *timeoutError
			if resumed != "" || errors.Is(err, errConnectionLost) || errors.As(err, &link) || errors.As(err, &timeout) {
				c.reportRetainedDelegationWorktrees(rollbacks)
			}
		}
		return c.delegateCallError(err, p.Children[0].Name)
	}
	var pending proto.PendingResult
	if json.Unmarshal(raw, &pending) == nil && pending.Pending {
		if !delegateRequestID(pending.RequestID) {
			return c.fail(errBadAnswer)
		}
		c.saveDelegateHandoff(pending.RequestID, p.Children, f.briefs, delegateReviewHandoff{Registration: f.review})
		c.keepWorktreeClaimsPending(f, pending.RequestID)
		if f.bools["json"] {
			c.printRaw(raw)
		} else {
			fmt.Fprintf(c.stdout, "pending %s\nnext: phroura wait %s\n", pending.RequestID, pending.RequestID)
		}
		return 5
	}
	var result proto.AgentSpawnResult
	if json.Unmarshal(raw, &result) != nil || len(result.Children) != len(p.Children) {
		return c.fail(errBadAnswer)
	}
	var owned []string
	var failures []proto.DelegationEnvelope
	metas := make([]proto.SpawnMeta, 0, len(result.Children))
	caller := c.delegationCaller()
	for i, child := range result.Children {
		original := p.Children[i]
		if child.Name != "" && child.Name != original.Name {
			return c.fail(errBadAnswer)
		}
		m := proto.SpawnMeta{ID: child.ID, Name: original.Name, Kind: original.Kind, Preset: original.Preset, Mode: child.Mode, CWD: original.CWD, Round: original.Round, Prev: original.Prev, Session: child.Session, PresetFp: child.PresetFp, Model: child.Model, Effort: child.Effort, Writes: original.Writes, Checks: original.Checks, Created: c.env.now().UTC().Format(time.RFC3339Nano)}
		if child.Error != nil {
			if i < len(rollbacks) && child.Session == "" {
				c.rollbackManagedWorktree(rollbacks[i], f.claimIDs)
			}
			failures = append(failures, c.delegateLaunchFailure(m, child.Error))
			continue
		}
		if !proto.ValidSpawnID(child.ID) || !proto.ValidSessionName(child.Session) || child.Mode != proto.SpawnModeExec && child.Mode != proto.SpawnModeTUI {
			return c.fail(errBadAnswer)
		}
		if root, err := spawnDirectory(c.env, m.ID); err == nil {
			var actual proto.SpawnMeta
			if spawnJSON(root, proto.SpawnMetaFile, &actual) && actual.ID == m.ID {
				m = actual
			}
			root.Close()
		}
		// These are the settings the terminal just compiled, including removals.
		m.PresetFp, m.Model, m.Effort = child.PresetFp, child.Model, child.Effort
		c.delegateProgress("phroura: %s started in %s; if this command is killed: phroura await %s\n", m.Name, m.Session, m.Name)
		if changes := c.delegatePresetChanges(m); len(changes) > 0 {
			c.delegateProgress("phroura: %s: %s\n", m.Name, delegatePresetText(changes))
		}
		c.saveDelegateReceipt(m, result.Wait, caller)
		if i < len(f.briefs) {
			c.saveDelegateBrief(m, f.briefs[i])
		}
		owned = append(owned, m.Name)
		metas = append(metas, m)
	}
	s.close()
	var reviewName string
	if f.review != nil && len(metas) > 0 {
		reg, code := c.registerReview(reviewBatchRegistration(*f.review, metas), usageDelegate)
		if code != 0 {
			return code
		}
		reviewName = reg.Name
		owned = append(owned, reg.Name)
	}
	if len(owned) == 0 || result.Wait != proto.WaitBackground {
		return c.pollDelegationReceipt(metas, failures, f.bools["json"], reviewName)
	}
	// A continuation is a send to a named delegation. Its result is wanted
	// even if a review has already claimed the round.
	return c.waitDelegations(delegateWaitOptions{names: owned, explicit: p.Children[0].Prev != "", timeout: f.timeout, noCheck: f.bools["no-check"], asJSON: f.bools["json"], initial: failures, approvalWait: &f.wait})
}

func (c *cli) reportRetainedDelegationWorktrees(rollbacks []*createdWorktreeRollback) {
	for _, rb := range rollbacks {
		if rb == nil {
			continue
		}
		branch := ""
		if rb.createdBranch != "" {
			branch = " (created branch " + textsafe.Line(rb.createdBranch, 0) + ")"
		} else if rb.initialBranch != "" {
			branch = " (branch " + textsafe.Line(rb.initialBranch, 0) + ")"
		}
		c.stderr.printf("phroura: kept worktree %s%s; after checking that it is no longer in use, run: phroura worktree remove %s --delete-branch\n",
			textsafe.Line(rb.wtPath, 0), branch, path.Base(rb.wtPath))
	}
}

func (c *cli) delegateLaunchFailure(m proto.SpawnMeta, failure *proto.SpawnChildError) proto.DelegationEnvelope {
	c.stderr.printf("phroura: %s: child failed to launch (%s)\n", textsafe.Line(m.Name, 32), textsafe.Line(failure.Reason, 80))
	env := delegateBasicEnvelope(m)
	env.Verdict = proto.VerdictCrashed
	if proto.ValidDelegationName(m.Name) {
		env.Next = delegation.Next(env)
	}
	return env
}

func (c *cli) sendDelegation(args []string) int {
	defer c.captureSensitiveOutput()()
	f, err := parseDelegateFlags(args, flagSpec{"writes": true, "check": true, "changes": false, "reviews": true, "wait": true, "timeout": true, "no-check": false, "json": false})
	if err != nil {
		return c.usageErrors(err, usageSend)
	}
	if f.help {
		fmt.Fprint(c.stdout, usageSend+sendHelp+delegationExitHelp)
		return 0
	}
	if len(f.args) != 2 || !proto.ValidDelegationName(f.args[0]) {
		return c.usageError("provide a delegation name and brief", usageSend)
	}
	m, ok := delegationCurrent(c.env)[f.args[0]]
	if !ok {
		return c.delegationFailure("delegation not found", "phroura show")
	}
	b, problems := c.delegateBrief(f.args[1], f)
	if len(problems) > 0 {
		return c.usageErrors(problems, usageSend)
	}
	if value, ok := f.values["reviews"]; ok {
		b.Reviews, err = delegation.ParseReviews(value)
		if err != nil {
			var problems usageProblems
			for _, problem := range err.(delegation.BriefErrors) {
				problems = append(problems, "--reviews: "+problem.Msg)
			}
			return c.usageErrors(problems, usageSend)
		}
	}
	review, isReview := c.reviewRound(m)
	if !isReview && len(b.Reviews) > 0 {
		return c.usageError("--reviews requires a review delegation", usageSend)
	}
	if isReview {
		var problems usageProblems
		reviewBrief := b
		reviewBrief.Name = m.Name
		problems = append(problems, reviewBriefProblems(reviewBrief, f, briefLabel(f.args[1]))...)
		if f.bools["changes"] {
			problems = append(problems, "a review cannot use --changes")
		}
		if len(problems) > 0 {
			return c.usageErrors(problems, usageSend)
		}
	}
	if b.Name != "" || b.CWD != "" || b.Worktree != "" || b.Preset != "" && b.Preset != m.Preset && b.Preset != m.Kind+"/"+m.Preset {
		return c.usageError("send must keep the name, cwd, worktree and preset", usageSend)
	}
	caller := spawnCaller(c.env)
	// A retry may already see the round it launched as current. Compare its key
	// using its predecessor's round before rejecting a still-running current round.
	for _, candidate := range spawnMetas(c.env) {
		if candidate.Name != m.Name || !caller.isParentOf(c.env, candidate) || candidate.MsgKey == "" {
			continue
		}
		prevRound := m.Round
		if candidate.ID == m.ID && candidate.Prev != "" && candidate.Round > 1 {
			dir, err := spawnPath(c.env, candidate.ID)
			if err != nil || delegation.Claimed(dir) {
				continue
			}
			prevRound = candidate.Round - 1
		} else if candidate.Prev != m.ID {
			continue
		}
		key := delegation.MsgKey(caller.socket, caller.server, caller.id, m.Name, prevRound, b.Body)
		if key == candidate.MsgKey {
			c.delegateProgress("phroura: %s started in %s; if this command is killed: phroura await %s\n", candidate.Name, candidate.Session, candidate.Name)
			if changes := c.delegatePresetChanges(candidate); len(changes) > 0 {
				c.delegateProgress("phroura: %s: %s\n", candidate.Name, delegatePresetText(changes))
			}
			if c.delegateReceiptWait(candidate) != proto.WaitBackground {
				return c.pollDelegationReceipt([]proto.SpawnMeta{candidate}, nil, f.bools["json"])
			}
			return c.waitDelegations(delegateWaitOptions{names: []string{candidate.Name}, explicit: true, timeout: f.timeout, noCheck: f.bools["no-check"], asJSON: f.bools["json"]})
		}
	}
	if isReview {
		return c.sendReview(m, review, b, f, caller)
	}
	root, err := spawnDirectory(c.env, m.ID)
	if err != nil {
		return c.delegationFailure("delegation not found", "phroura show")
	}
	o, r := delegationOutcome(c.env, root, m, spawnProbe{})
	if o.Exit == 6 {
		root.Close()
		return c.delegationFailure("delegation round not found", "phroura show")
	}
	if !delegationSettled(delegation.Verdict(o, nil, c.env.now())) {
		root.Close()
		c.printDelegationResults(nil, []string{m.Name}, []string{"phroura await " + m.Name}, f.bools["json"])
		return 5
	}
	if r.AgentSessionID == "" {
		root.Close()
		return c.delegationFailure("agent session id unavailable; install the agent's hooks and approve them in /hooks when required", "phroura show "+m.Name)
	}
	changes := ""
	if f.bools["changes"] {
		end, ok := readDelegationEnd(root)
		if !ok {
			root.Close()
			return c.delegationFailure("cannot compute changes without end.json", "phroura show "+m.Name)
		}
		current := delegationGit(c.env).Snapshot(context.Background(), m.CWD, c.env.now())
		facts, err := delegationGit(c.env).Compare(context.Background(), end, current, m.CWD, m.Writes)
		if err != nil {
			root.Close()
			return c.delegationFailure("cannot compute changes: "+err.Error(), "phroura show "+m.Name)
		}
		changes = delegation.Changes(m.Round, facts.Changed)
	}
	root.Close()
	writes, checks := m.Writes, m.Checks
	if b.WritesSet {
		writes = b.Writes
	}
	if b.Checks != nil || f.checksSet {
		checks = b.Checks
	}
	p := proto.AgentSpawnParams{Wait: f.wait, Children: []proto.AgentSpawnChild{{Kind: m.Kind, Preset: m.Preset, CWD: m.CWD, Name: m.Name, Resume: r.AgentSessionID, Round: m.Round + 1, Prev: m.ID, MsgKey: delegation.MsgKey(caller.socket, caller.server, caller.id, m.Name, m.Round, b.Body), Writes: writes, Checks: checks, Prompt: delegation.Prompt(m.Name, m.Round+1, b.Body, changes, writes)}}}
	if err := p.Validate(); err != nil {
		return c.usageError(err.Message, usageSend)
	}
	if err := c.claimWorktreeDirs(f, []string{m.CWD}); err != nil {
		return c.fail(err)
	}
	defer func() {
		if !f.claimsKept {
			c.releaseWorktreeClaims(f.claimIDs)
		}
	}()
	c.quietPending = true
	c.delegatePending = &delegatePendingProgress{}
	s, err := c.connectSpawn()
	if err != nil {
		return c.fail(err)
	}
	defer s.close()
	f.briefs = []string{b.Body}
	return c.launchDelegations(s, p, f)
}

func (c *cli) awaitDelegations(args []string) int {
	defer c.captureSensitiveOutput()()
	f, err := parseDelegateFlags(args, flagSpec{"timeout": true, "no-check": false, "recheck": false, "json": false})
	if err != nil {
		return c.usageError(err.Error(), usageAwait)
	}
	if f.help {
		fmt.Fprint(c.stdout, usageAwait+awaitHelp+delegationExitHelp)
		return 0
	}
	if f.bools["recheck"] && (len(f.args) == 0 || f.bools["no-check"]) {
		return c.usageError("--recheck requires names and cannot combine with --no-check", usageAwait)
	}
	for _, name := range f.args {
		if !proto.ValidDelegationName(name) {
			return c.usageError("invalid delegation name", usageAwait)
		}
	}
	return c.waitDelegations(delegateWaitOptions{names: f.args, explicit: len(f.args) > 0, timeout: f.timeout, recheck: f.bools["recheck"], noCheck: f.bools["no-check"], asJSON: f.bools["json"]})
}

func delegatePresetText(changes []proto.PresetChange) string {
	var fields []string
	for _, v := range changes {
		if v.Field == "other" {
			fields = append(fields, "other preset settings")
		} else {
			fields = append(fields, v.Field+" "+textsafe.Line(v.From, 128)+" -> "+textsafe.Line(v.To, 128))
		}
	}
	return "preset changed: " + strings.Join(fields, ", ")
}
func (c *cli) delegatePresetChanges(m proto.SpawnMeta) []proto.PresetChange {
	if m.Prev == "" {
		return nil
	}
	root, err := spawnDirectory(c.env, m.Prev)
	if err != nil {
		return nil
	}
	defer root.Close()
	var prev proto.SpawnMeta
	if !spawnJSON(root, proto.SpawnMetaFile, &prev) || !spawnCaller(c.env).isParentOf(c.env, prev) {
		return nil
	}
	var changes []proto.PresetChange
	if prev.Model != m.Model {
		changes = append(changes, proto.PresetChange{Field: "model", From: prev.Model, To: m.Model})
	}
	if prev.Effort != m.Effort {
		changes = append(changes, proto.PresetChange{Field: "effort", From: prev.Effort, To: m.Effort})
	}
	if len(changes) == 0 && prev.PresetFp != m.PresetFp {
		changes = append(changes, proto.PresetChange{Field: "other"})
	}
	return changes
}

func delegateRequestID(id string) bool {
	suffix, ok := strings.CutPrefix(id, "rq_")
	return ok && suffix != "" && len(id) <= 128 && strings.IndexFunc(suffix, func(r rune) bool {
		return !(r >= 'a' && r <= 'z' || r >= 'A' && r <= 'Z' || r >= '0' && r <= '9' || r == '_' || r == '-')
	}) == -1
}

// Receipt delivery is CLI-local recovery state, never a source of facts. It is
// separate from serve's immutable meta.json; old/sandboxed rounds fall back to
// the caller's capability, conservatively polling when it cannot be detected.
const delegateReceiptFile = "delegate-receipt.json"

type delegateReceipt struct {
	Wait   string             `json:"wait"`
	Caller *delegation.Caller `json:"caller,omitempty"`
}

// saveDelegateReceipt writes the round's receipt once, and reports whether it is
// there: written now or before.
func (c *cli) saveDelegateReceipt(m proto.SpawnMeta, wait string, caller delegation.Caller) bool {
	dir, err := spawnPath(c.env, m.ID)
	if err != nil {
		return false
	}
	receipt := delegateReceipt{Wait: wait}
	if caller = c.delegationCallerSafe(caller); caller != (delegation.Caller{}) {
		receipt.Caller = &caller
	}
	data, _ := json.Marshal(receipt)
	if !delegateWroteOnce(dir, delegateReceiptFile, data) {
		c.stderr.printf("phroura: cannot save launch receipt here; a retry may use polling\n")
		return false
	}
	return true
}

// delegateWroteOnce writes a round's file once and reports whether it is there as
// a file, written now or before: a directory of that name is not.
func delegateWroteOnce(dir, name string, data []byte) bool {
	wrote, err := delegation.WriteOnce(dir, name, data)
	if err != nil {
		return false
	}
	if !wrote {
		info, err := os.Lstat(path.Join(dir, name))
		return err == nil && info.Mode().IsRegular()
	}
	return true
}

// delegationCallerSafe drops a caller that carries the channel's token in any
// field: it goes into files an agent can read (invariant 3).
func (c *cli) delegationCallerSafe(caller delegation.Caller) delegation.Caller {
	data, _ := json.Marshal(caller)
	if s := string(data); c.redactDelegateBrief(s) != s {
		return delegation.Caller{}
	}
	return caller
}
func (c *cli) delegateReceiptWait(m proto.SpawnMeta) string {
	if root, err := spawnDirectory(c.env, m.ID); err == nil {
		var receipt delegateReceipt
		ok := delegateReadJSON(root, delegateReceiptFile, &receipt)
		root.Close()
		if ok {
			if receipt.Wait == proto.WaitBackground {
				return proto.WaitBackground
			}
			return proto.WaitPoll
		}
	}
	origin := DetectOrigin(c.env)
	if origin.Agent != nil {
		return proto.CoordinatorWaitOf(origin.Agent.Kind)
	}
	return proto.WaitPoll
}
func (c *cli) pollDelegationReceipt(metas []proto.SpawnMeta, failures []proto.DelegationEnvelope, asJSON bool, review ...string) int {
	var envelopes []proto.DelegationEnvelope
	for _, m := range metas {
		env := delegateBasicEnvelope(m)
		env.Verdict = proto.VerdictWorking
		env.Facts.GitError = "not collected in launch receipt"
		env.Delegate.PresetChanged = c.delegatePresetChanges(m)
		name := m.Name
		if len(review) > 0 && review[0] != "" {
			name = review[0]
		}
		env.Next = []string{"phroura await " + name}
		envelopes = append(envelopes, env)
	}
	envelopes = append(envelopes, failures...)
	current := delegationCurrent(c.env)
	active := map[string]bool{}
	for name, m := range current {
		if obs, ok := c.observeDelegation(m, spawnProbe{}); ok && !delegationSettled(obs.verdict) {
			active[name] = true
		}
	}
	for _, record := range reviewRecords(c.env) {
		if record.pending || reviewStarting(record, current) {
			active[record.Name] = true
		}
	}
	for _, m := range metas {
		if round, ok := current[m.Name]; !ok || round.ID != m.ID {
			active[m.Name] = true
		}
	}
	working := make([]string, 0, len(active))
	for name := range active {
		working = append(working, name)
	}
	sort.Strings(working)
	// Nothing started: the roster still names the parent's other delegations (§7.8).
	if len(metas) == 0 {
		c.printDelegationResults(failures, working, nil, asJSON)
		return 1
	}
	if asJSON {
		c.printDelegationResults(envelopes, working, nil, true)
		return 0
	}
	var next []string
	for _, env := range envelopes {
		fmt.Fprint(c.stdout, delegation.FormatResult(env))
		next = append(next, env.Next...)
	}
	// A next line is a command to run as is, so the advice is a line of its own.
	fmt.Fprintln(c.stdout, "results: run the await below when you need them; each wait costs a model turn")
	fmt.Fprint(c.stdout, delegation.FormatTail(working, next))
	return 0
}

// These optional display files must never affect CLI delivery or diagnostics. It
// reports whether the brief is there, written now or before.
func (c *cli) saveDelegateBrief(m proto.SpawnMeta, body string) bool {
	dir, err := spawnPath(c.env, m.ID)
	if err != nil {
		return false
	}
	return delegateWroteOnce(dir, "brief.md", []byte(chatCut(c.redactDelegateBrief(body), 64<<10)))
}

func (c *cli) redactDelegateBrief(body string) string {
	if capture, ok := c.stdout.(*delegateOutputCapture); ok {
		return capture.redact(body)
	}
	return redactCommandOutput(body, c.commandOutputTokens()...)
}
func (c *cli) saveDelegateResult(env proto.DelegationEnvelope) {
	root, err := spawnDirectory(c.env, env.ID)
	if err != nil {
		return
	}
	defer root.Close()
	env.Claim.Reply = ""
	data, err := json.Marshal(env)
	if err != nil {
		return
	}
	var fields map[string]json.RawMessage
	if json.Unmarshal(data, &fields) != nil {
		return
	}
	delete(fields, "next")
	data, err = json.Marshal(fields)
	if err == nil {
		if capture, ok := c.stdout.(*delegateOutputCapture); ok {
			data = []byte(capture.redact(string(data)))
		} else {
			data = []byte(c.redactDelegateBrief(string(data)))
		}
		_ = delegation.Replace(root, "result.json", data)
	}
}
