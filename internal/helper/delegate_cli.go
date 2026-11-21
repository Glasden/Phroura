package helper

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path"
	"sort"
	"strings"
	"sync"
	"time"

	"phroura/internal/delegation"
	"phroura/internal/proto"
	"phroura/internal/textsafe"
)

const (
	usageDelegate = "usage: phroura delegate <brief>... [--preset P] [--name N] [--writes G] [--check C]... [--cwd D] [--worktree W] [--wait S] [--timeout S] [--no-check] [--json]"
	usageSend     = "usage: phroura send <name> <brief> [--writes G] [--check C]... [--changes] [--wait S] [--timeout S] [--no-check] [--json]"
	usageAwait    = "usage: phroura await [<name>...] [--timeout S] [--no-check] [--recheck] [--json]"
	usageShow     = "usage: phroura show [<name>] [--turn N] [--json]"
	delegateHelp  = `

Start 1 to 8 briefs; --name requires one. Brief: preset (required),
name/writes/check/cwd/worktree, then --- and body. Flags override headers.
Omit writes for read-only work; repeated --check replaces all brief checks.
--wait waits for approval (default 600 seconds); --cwd sets the directory;
--worktree uses .phroura/worktrees/<name> (or auto), never with --cwd.
--timeout limits waiting (omitted: unlimited, 0: one look); --no-check skips
checks (which run as you in cwd). --json prints facts and untrusted claims;
text prints up to 16 KiB if read-only or not done; full: phroura show <name>.
For background waiting, run in background and end turn; otherwise follow next.
If killed, recover with phroura await <name>.
`
	sendHelp = `

Start the next round in the same agent conversation after its current round
ends; a running round returns exit 5. Name, cwd and preset stay the same.
Provide a brief for an answer, correction or more work. --writes replaces
allowed paths; repeated --check replaces checks. Otherwise both are inherited.
--changes appends measured paths changed since the previous end.json snapshot.
--wait waits for approval (default 600 seconds). --timeout limits result
waiting (omitted: unlimited, 0: one look). --no-check skips acceptance checks.
Checks run as you in cwd; --json prints facts and untrusted claims as JSON.
Retrying an undelivered identical brief recovers its receipt without resending.
If killed, recover with phroura await <name>.
`
	awaitHelp = `

Wait for any named delegation, or all delegations in this parent session.
Named finished results print even if already read; other unread results may
come along. With no running or unread results, return immediately.
--timeout limits waiting (omitted: unlimited, 0: one look).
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
round's facts and full untrusted reply (up to 256 KiB).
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
}

func (p *delegatePendingProgress) set(children []proto.AgentSpawnChild) {
	p.mu.Lock()
	defer p.mu.Unlock()
	p.children = append([]proto.AgentSpawnChild(nil), children...)
}

func (p *delegatePendingProgress) print(c *cli, requestID string) {
	p.mu.Lock()
	defer p.mu.Unlock()
	suffix := ""
	if delegateRequestID(requestID) {
		suffix = "; if this command is killed: phroura wait " + requestID
	}
	for _, child := range p.children {
		c.delegateProgress("phroura: %s: waiting for the user's approval (%s/%s)%s\n", child.Name, child.Kind, child.Preset, suffix)
	}
}

type delegateFlags struct {
	*parsedArgs
	checks    []string
	checksSet bool
	briefs    []string
	timeout   *time.Duration
	wait      int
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
				if !proto.ValidCheckCommand(value) || len(checks) >= proto.MaxDelegationChecks {
					return nil, errors.New("invalid or too many check commands")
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
	return &delegateFlags{parsedArgs: f, checks: checks, checksSet: checksSet, timeout: timeout, wait: wait}, nil
}

func (c *cli) delegateBrief(file string, f *delegateFlags) (delegation.Brief, error) {
	data, err := c.spawnInput(file, proto.MaxSpawnPromptBytes+(64<<10)+1)
	if err != nil || len(data) > proto.MaxSpawnPromptBytes+(64<<10) {
		return delegation.Brief{}, errors.New("brief is unavailable or too large")
	}
	b, err := delegation.ParseBrief(data)
	if err != nil {
		return b, err
	}
	if v, ok := f.values["preset"]; ok {
		b.Preset = v
	}
	if v, ok := f.values["name"]; ok {
		b.Name = v
	}
	if v, ok := f.values["cwd"]; ok {
		if b.Worktree != "" {
			return b, errors.New("cannot combine --cwd with brief worktree")
		}
		b.CWD = v
	}
	if v, ok := f.values["worktree"]; ok {
		if b.CWD != "" {
			return b, errors.New("cannot combine --worktree with brief cwd")
		}
		b.Worktree = v
	}
	if v, ok := f.values["writes"]; ok {
		b.Writes, err = delegation.ParseWrites(v)
		if err != nil {
			return b, err
		}
		b.WritesSet = true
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
	createdBranch bool
	claimID       string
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

func acquireWorktreeClaimLock(root *os.Root) (func(), error) {
	if root == nil {
		return func() {}, nil
	}
	for range 200 {
		f, err := root.OpenFile("lock", os.O_WRONLY|os.O_CREATE|os.O_EXCL|spawnNoFollow, 0o600)
		if err == nil {
			_ = f.Close()
			return func() { _ = root.Remove("lock") }, nil
		}
		if !errors.Is(err, os.ErrExist) {
			return nil, err
		}
		if info, statErr := root.Lstat("lock"); statErr == nil && time.Since(info.ModTime()) > 30*time.Second {
			_ = root.Remove("lock")
			continue
		}
		time.Sleep(10 * time.Millisecond)
	}
	return nil, errors.New("timed out waiting for worktree claim lock")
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

func (c *cli) hasOtherWorktreeUsers(wtPath, selfClaimID string) bool {
	if wtPath == "" {
		return false
	}
	if root, err := openWorktreeClaims(c.env, false); err == nil {
		defer root.Close()
		if dir, err := root.Open("."); err == nil {
			names, _ := dir.Readdirnames(-1)
			_ = dir.Close()
			for _, name := range names {
				if !strings.HasPrefix(name, "claim-") || !strings.HasSuffix(name, ".json") {
					continue
				}
				var cl worktreeClaim
				if !spawnJSON(root, name, &cl) || cl.ID == "" || cl.ID == selfClaimID {
					continue
				}
				if ts, err := time.Parse(time.RFC3339Nano, cl.Created); err == nil && c.env.now().Sub(ts) > worktreeClaimMaxAge {
					_ = root.Remove(name)
					continue
				}
				if c.env.ProcRoot != "" && cl.PID > 0 {
					if p, err := spawnStat(c.env, cl.PID); errors.Is(err, os.ErrNotExist) ||
						(err == nil && (p.State == "Z" || (cl.ProcStart != "" && p.Start != cl.ProcStart))) {
						_ = root.Remove(name)
						continue
					}
				}
				if sameWorktreePath(cl.CWD, wtPath) {
					return true
				}
			}
		}
	}
	if hRoot, err := openDelegateHandoffs(c.env, false); err == nil {
		defer hRoot.Close()
		if dir, err := hRoot.Open("."); err == nil {
			names, _ := dir.Readdirnames(-1)
			_ = dir.Close()
			oldest := c.env.now().Add(-delegateHandoffMaxAge)
			for _, name := range names {
				if !strings.HasSuffix(name, ".json") {
					continue
				}
				data, info, err := readDelegateHandoff(hRoot, name)
				if err != nil || info.ModTime().Before(oldest) {
					continue
				}
				var handoff delegateHandoff
				if json.Unmarshal(data, &handoff) != nil {
					continue
				}
				for _, b := range handoff.Briefs {
					if b.CWD != "" && sameWorktreePath(b.CWD, wtPath) {
						return true
					}
				}
			}
		}
	}
	for _, m := range spawnMetas(c.env) {
		if m.CWD != "" && sameWorktreePath(m.CWD, wtPath) && !c.delegationClosed(m) {
			return true
		}
	}
	return false
}

func (c *cli) delegate(args []string) int {
	defer c.captureSensitiveOutput()()
	f, err := parseDelegateFlags(args, flagSpec{"preset": true, "name": true, "writes": true, "check": true, "cwd": true, "worktree": true, "wait": true, "timeout": true, "no-check": false, "json": false})
	if err != nil {
		return c.usageError(err.Error(), usageDelegate)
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
	wtNames := make([]string, len(f.args))
	used := map[string]bool{}
	usedWorktrees := map[string]bool{}
	current := delegationCurrent(c.env)
	workDir := ""
	for i, file := range f.args {
		b, err := c.delegateBrief(file, f)
		if err != nil {
			return c.usageError(err.Error(), usageDelegate)
		}
		if b.Name == "" {
			b.Name = delegation.DefaultName(b.Body, file)
		}
		if !proto.ValidDelegationName(b.Name) || used[b.Name] {
			return c.usageError("provide a usable, unique delegation name", usageDelegate)
		}
		used[b.Name] = true
		if b.Preset == "" {
			return c.usageError("preset is required", usageDelegate)
		}
		if _, code := resolveDelegatePreset(b.Preset, nil); code == 2 {
			return c.usageError("invalid preset", usageDelegate)
		}
		if len(delegation.Prompt(b.Name, 1, b.Body, "", b.Writes)) > proto.MaxSpawnPromptBytes {
			return c.usageError("prompt is too large", usageDelegate)
		}

		wtName := b.Worktree
		if wtName == "auto" {
			wtName = b.Name
		}
		cwd := ""
		if wtName != "" {
			if !proto.ValidWorktreeName(wtName) {
				return c.usageError("invalid worktree name", usageDelegate)
			}
			if usedWorktrees[wtName] {
				return c.usageError("duplicate worktree in batch", usageDelegate)
			}
			usedWorktrees[wtName] = true
			wtNames[i] = wtName
			if workDir == "" {
				workDir = c.env.getwd()
				if !path.IsAbs(workDir) {
					return c.usageError("cwd is unavailable", usageDelegate)
				}
			}
		} else {
			cwd, err = c.spawnCwd(b.CWD)
			if err != nil {
				return c.usageError("cwd is unavailable", usageDelegate)
			}
		}
		if old, ok := current[b.Name]; ok {
			if !c.delegationClosed(old) {
				return c.delegationFailure("delegation name is in use: "+b.Name, "phroura send "+b.Name+" <brief>")
			}
			c.stderr.printf("phroura: replacing closed delegation %s\n", b.Name)
		}
		children = append(children, proto.AgentSpawnChild{Name: b.Name, CWD: cwd, Round: 1, Writes: b.Writes, Checks: b.Checks, Prompt: delegation.Prompt(b.Name, 1, b.Body, "", b.Writes)})
		presetNames = append(presetNames, b.Preset)
		f.briefs = append(f.briefs, b.Body)
	}
	c.quietPending = true
	c.delegatePending = &delegatePendingProgress{}
	s, err := c.connect()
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
	rollbacks := make([]*createdWorktreeRollback, len(children))
	var claimIDs []string
	defer func() {
		c.releaseWorktreeClaims(claimIDs)
	}()
	rollbackAll := func() {
		for _, rb := range rollbacks {
			c.rollbackManagedWorktree(rb)
		}
	}
	claimRoot, _ := openWorktreeClaims(c.env, true)
	if claimRoot != nil {
		defer claimRoot.Close()
	}
	for i, wtName := range wtNames {
		if wtName == "" {
			continue
		}
		unlockClaim := func() {}
		if claimRoot != nil {
			if ul, lockErr := acquireWorktreeClaimLock(claimRoot); lockErr == nil {
				unlockClaim = ul
			}
		}
		ctx, cancel := context.WithTimeout(context.Background(), 30*second)
		res, err := createManagedWorktree(ctx, c.env, workDir, worktreeCreateOptions{
			Name:           wtName,
			Reuse:          true,
			PickFreeBranch: true,
		})
		cancel()
		claimID := ""
		if err == nil && claimRoot != nil {
			claimID = spawnEventID()
			if claimID == "" {
				claimID = fmt.Sprintf("%d-%d-%d", os.Getpid(), i, c.env.now().UnixNano())
			}
			procStart := ""
			if sp, spErr := spawnStat(c.env, os.Getpid()); spErr == nil {
				procStart = sp.Start
			}
			cl := worktreeClaim{
				ID:        claimID,
				CWD:       res.Path,
				PID:       os.Getpid(),
				ProcStart: procStart,
				Created:   c.env.now().UTC().Format(time.RFC3339Nano),
			}
			if spawnWriteJSON(claimRoot, worktreeClaimFilename(claimID), cl) == nil {
				claimIDs = append(claimIDs, claimID)
			} else {
				claimID = ""
			}
		}
		unlockClaim()
		if err != nil {
			rollbackAll()
			return c.fail(err)
		}
		children[i].CWD = res.Path
		if !res.Reused {
			rollbacks[i] = &createdWorktreeRollback{
				repoCWD:       workDir,
				wtPath:        res.Path,
				initialBranch: res.Branch,
				initialHead:   res.Head,
				createdBranch: res.CreatedBranch,
				claimID:       claimID,
			}
		}
	}
	p := proto.AgentSpawnParams{Children: children, Wait: f.wait}
	if err := p.Validate(); err != nil {
		rollbackAll()
		return c.usageError(err.Message, usageDelegate)
	}
	return c.launchDelegations(s, p, f, rollbacks...)
}

func (c *cli) rollbackManagedWorktree(rb *createdWorktreeRollback) {
	if rb == nil {
		return
	}
	if claimRoot, err := openWorktreeClaims(c.env, false); err == nil {
		if unlock, lockErr := acquireWorktreeClaimLock(claimRoot); lockErr == nil {
			defer unlock()
		}
		defer claimRoot.Close()
	}
	if c.hasOtherWorktreeUsers(rb.wtPath, rb.claimID) {
		return
	}
	ctx, cancel := context.WithTimeout(context.Background(), 30*second)
	defer cancel()
	_, err := removeManagedWorktree(ctx, c.env, rb.repoCWD, rb.wtPath, worktreeRemoveOptions{
		Force:               false,
		DeleteBranch:        false,
		IgnoreSessions:      false,
		ExpectedBranch:      rb.initialBranch,
		ExpectedHead:        rb.initialHead,
		CheckExpectedBranch: true,
		RollbackBaseHead:    rb.initialHead,
	})
	if err != nil || !rb.createdBranch || rb.initialBranch == "" || rb.initialHead == "" {
		return
	}
	repo, err := resolveWorktreeRepo(ctx, c.env, rb.repoCWD)
	if err != nil {
		return
	}
	_ = runWorktreeGitCLI(ctx, c.env, repo.g.executable, repo.mainRoot, "update-ref", "-d", "refs/heads/"+rb.initialBranch, rb.initialHead)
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
	raw, err := s.call(proto.MethodAgentSpawn, p, f.wait+previewBaseTimeout)
	if busy, ok := proto.AsError(err); ok && busy.Code == proto.CodeBusy {
		if id, ok := busy.Data["requestId"].(string); ok && delegateRequestID(id) {
			_, _ = s.call(proto.MethodRequestWait, proto.RequestWaitParams{RequestID: id, Timeout: &f.wait}, f.wait+pingTimeout)
			raw, err = s.call(proto.MethodAgentSpawn, p, f.wait+previewBaseTimeout)
		}
	}
	if err != nil {
		if shouldRollbackWorktreeSpawnError(err) {
			for _, rb := range rollbacks {
				c.rollbackManagedWorktree(rb)
			}
		}
		return c.delegateCallError(err, p.Children[0].Name)
	}
	var pending proto.PendingResult
	if json.Unmarshal(raw, &pending) == nil && pending.Pending {
		if !delegateRequestID(pending.RequestID) {
			return c.fail(errBadAnswer)
		}
		c.saveDelegateHandoff(pending.RequestID, p.Children, f.briefs)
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
				c.rollbackManagedWorktree(rollbacks[i])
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
	if len(owned) == 0 || result.Wait != proto.WaitBackground {
		return c.pollDelegationReceipt(metas, failures, f.bools["json"])
	}
	return c.waitDelegations(delegateWaitOptions{names: owned, timeout: f.timeout, noCheck: f.bools["no-check"], asJSON: f.bools["json"], initial: failures})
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
	f, err := parseDelegateFlags(args, flagSpec{"writes": true, "check": true, "changes": false, "wait": true, "timeout": true, "no-check": false, "json": false})
	if err != nil {
		return c.usageError(err.Error(), usageSend)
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
	b, err := c.delegateBrief(f.args[1], f)
	if err != nil {
		return c.usageError(err.Error(), usageSend)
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
			return c.waitDelegations(delegateWaitOptions{names: []string{candidate.Name}, timeout: f.timeout, noCheck: f.bools["no-check"], asJSON: f.bools["json"]})
		}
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
		var end proto.FactsSnapshot
		if !delegateReadJSON(root, proto.SpawnEndFile, &end) {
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
	c.quietPending = true
	c.delegatePending = &delegatePendingProgress{}
	s, err := c.connect()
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
func (c *cli) pollDelegationReceipt(metas []proto.SpawnMeta, failures []proto.DelegationEnvelope, asJSON bool) int {
	var envelopes []proto.DelegationEnvelope
	for _, m := range metas {
		env := delegateBasicEnvelope(m)
		env.Verdict = proto.VerdictWorking
		env.Facts.GitError = "not collected in launch receipt"
		env.Delegate.PresetChanged = c.delegatePresetChanges(m)
		env.Next = []string{"phroura await " + m.Name}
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
	return redactCommandOutput(body, outputToken(c.env), c.authToken)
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
			data = []byte(redactCommandOutput(string(data), outputToken(c.env)))
		}
		_ = delegation.Replace(root, "result.json", data)
	}
}
