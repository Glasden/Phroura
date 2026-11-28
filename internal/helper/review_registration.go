package helper

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path"
	"slices"
	"strings"
	"time"

	"phroura/internal/delegation"
	"phroura/internal/proto"
)

const reviewGitTimeout = 8 * time.Second

type reviewRecord struct {
	delegation.ReviewRegistration
	dir      string
	pending  bool
	launched delegation.ReviewLaunched
	void     bool
}

func openReviewRegistrations(e Env, create bool) (*os.Root, error) {
	base, err := spawnBase(e, create)
	if err != nil {
		return nil, err
	}
	defer base.Close()
	if create {
		if err := base.Mkdir(delegation.ReviewRegistrationsDir, 0700); err != nil && !errors.Is(err, os.ErrExist) {
			return nil, err
		}
	}
	return openCleanupRoot(base, delegation.ReviewRegistrationsDir)
}

func reviewRecords(e Env) []reviewRecord {
	root, err := openReviewRegistrations(e, false)
	if err != nil {
		return nil
	}
	defer root.Close()
	return readReviewRecords(e, root)
}

func readReviewRecords(e Env, root *os.Root) []reviewRecord {
	parent := delegateHandoffParentOf(e)
	var records []reviewRecord
	dirFile, err := root.Open(".")
	if err != nil {
		return nil
	}
	defer dirFile.Close()
	entries, _ := dirFile.ReadDir(-1)
	for _, entry := range entries {
		if !entry.IsDir() || !delegation.ValidReviewID(entry.Name()) {
			continue
		}
		dir := path.Join(root.Name(), entry.Name())
		reg, ok := delegation.ReadReviewRegistration(dir)
		if !ok || reg.ParentSocket != parent.ParentSocket || reg.Parent != parent.Parent || reg.ServerPid != parent.ServerPid ||
			reg.ServerStart != "" && parent.ServerStart != "" && reg.ServerStart != parent.ServerStart {
			continue
		}
		_, pending := delegation.PendingReview(dir)
		launched, _ := delegation.ReadReviewLaunched(dir)
		_, void := delegation.ReadReviewVoid(dir)
		records = append(records, reviewRecord{reg, dir, pending, launched, void})
	}
	slices.SortFunc(records, func(a, b reviewRecord) int {
		if n := strings.Compare(a.Created, b.Created); n != 0 {
			return n
		}
		return strings.Compare(a.ID, b.ID)
	})
	return records
}

func (c *cli) newReviewRegistration(b delegation.Brief, names []string) (delegation.ReviewRegistration, error) {
	id, err := delegation.NewReviewID()
	if err != nil {
		return delegation.ReviewRegistration{}, err
	}
	parent := delegateHandoffParentOf(c.env)
	if !path.IsAbs(parent.ParentSocket) || !proto.ValidTmuxSessionID(parent.Parent) || parent.ServerPid <= 0 {
		return delegation.ReviewRegistration{}, errors.New("review registration requires a parent tmux session")
	}
	caller := c.delegationCallerSafe(c.delegationCaller())
	reg := delegation.ReviewRegistration{
		ID: id, Name: b.Name, Round: 1, ParentSocket: parent.ParentSocket, Parent: parent.Parent,
		ServerPid: parent.ServerPid, ServerStart: parent.ServerStart, Body: c.redactDelegateBrief(b.Body),
		Checks: b.Checks, Created: c.env.now().UTC().Format(time.RFC3339Nano),
	}
	if caller != (delegation.Caller{}) {
		reg.Caller = &caller
	}
	for _, name := range names {
		reg.Blocks = append(reg.Blocks, delegation.ReviewRegistrationBlock{Name: name})
	}
	return reg, nil
}

func reviewBriefProblems(b delegation.Brief, f *delegateFlags, label string) usageProblems {
	var problems usageProblems
	for _, field := range []struct {
		name string
		set  bool
	}{{"writes", b.WritesSet}, {"cwd", b.CWD != ""}, {"worktree", b.Worktree != ""}} {
		_, flag := f.values[field.name]
		if field.set || flag {
			problems = append(problems, label+": a review cannot set "+field.name)
		}
	}
	if slices.Contains(b.Reviews, b.Name) {
		problems = append(problems, label+": a review cannot include itself")
	}
	return problems
}

func (c *cli) prepareBatchReview(file string, briefs []delegation.Brief, cwds, wtNames []string) (delegation.Brief, usageProblems) {
	// Block flags must not override the review's headers.
	f := &delegateFlags{parsedArgs: &parsedArgs{}}
	b, problems := c.delegateBrief(file, f)
	var names []string
	for _, block := range briefs {
		names = append(names, block.Name)
	}
	if len(problems) == 0 {
		if b.Name == "" {
			b.Name = delegation.DefaultName(b.Body, file)
		}
		label := briefLabel(file)
		problems = append(problems, reviewBriefProblems(b, f, label)...)
		if b.Preset == "" {
			problems = append(problems, label+": preset is required")
		}
		if slices.Contains(names, b.Name) && !slices.Contains(b.Reviews, b.Name) {
			problems = append(problems, label+": a review cannot include itself")
		}
		if len(b.Reviews) > 0 && (len(b.Reviews) != len(names) || slices.ContainsFunc(b.Reviews, func(name string) bool {
			return !slices.Contains(names, name)
		})) {
			problems = append(problems, label+": reviews must name exactly the blocks in this batch")
		}
	}
	b.Reviews = names
	ctx, cancel := context.WithTimeout(context.Background(), reviewGitTimeout)
	defer cancel()
	g := delegationGit(c.env)
	callerRoot, err := g.Toplevel(ctx, c.env.getwd())
	if err == nil {
		callerRoot = canonicalWorktreePath(callerRoot)
	}
	roots := map[string]string{}
	var repo managedWorktreeRepo
	for i, block := range briefs {
		if block.Name == "" {
			continue // malformed brief already reported
		}
		if len(block.Writes) == 0 {
			problems = append(problems, block.Name+": a review block must declare writes")
		}
		var root string
		if wtNames[i] != "" {
			if repo.mainRoot == "" {
				repo, _ = resolveWorktreeRepo(ctx, c.env, c.env.getwd())
			}
			if repo.mainRoot != "" {
				root = path.Join(canonicalWorktreePath(repo.mainRoot), managedWorktreeRelDir, wtNames[i])
			}
		} else {
			root, _ = g.Toplevel(ctx, cwds[i])
		}
		if root != "" {
			root = canonicalWorktreePath(root)
		}
		problems = append(problems, reviewBlockRootProblems(block.Name, root, callerRoot, roots)...)
	}
	return b, problems
}

func reviewBlockRootProblems(name, root, callerRoot string, roots map[string]string) usageProblems {
	switch {
	case root == "" || root == callerRoot:
		return usageProblems{name + ": a review block must have a worktree separate from the caller"}
	case roots[root] != "":
		return usageProblems{name + ": shares a worktree with " + roots[root]}
	default:
		roots[root] = name
		return nil
	}
}

func reviewBase(e Env, id string) proto.FactsSnapshot {
	root, err := spawnDirectory(e, id)
	if err != nil {
		return proto.FactsSnapshot{}
	}
	defer root.Close()
	var base proto.FactsSnapshot
	delegateReadJSON(root, proto.SpawnBaseFile, &base)
	return base
}

func (c *cli) validateReviewBlocks(names []string, current map[string]proto.SpawnMeta) (roots []string, problems usageProblems, missing bool) {
	ctx, cancel := context.WithTimeout(context.Background(), reviewGitTimeout)
	defer cancel()
	callerRoot, err := delegationGit(c.env).Toplevel(ctx, c.env.getwd())
	if err == nil {
		callerRoot = canonicalWorktreePath(callerRoot)
	}
	seen := map[string]string{}
	for _, name := range names {
		m, ok := current[name]
		if !ok {
			problems = append(problems, name+": delegation not found")
			missing = true
			continue
		}
		var issues []string
		if len(m.Writes) == 0 {
			issues = append(issues, "a review block must declare writes")
		}
		base := reviewBase(c.env, m.ID)
		root := ""
		if path.IsAbs(base.Root) {
			root = canonicalWorktreePath(base.Root)
			roots = append(roots, root)
		}
		if p := reviewBlockRootProblems(name, root, callerRoot, seen); len(p) > 0 {
			issues = append(issues, strings.TrimPrefix(p[0], name+": "))
		}
		if len(issues) != 0 {
			problems = append(problems, name+": "+strings.Join(issues, ", "))
		}
	}
	return roots, problems, missing
}

func (c *cli) reviewValidationFailure(problems usageProblems, missing bool, usage string) int {
	if !missing {
		return c.usageErrors(problems, usage)
	}
	for _, problem := range problems {
		c.stderr.printf("phroura: %s\n", problem)
	}
	fmt.Fprintln(c.stdout, "next: phroura show")
	return 1
}

func (c *cli) reviewNameConflict(reg delegation.ReviewRegistration, current map[string]proto.SpawnMeta, records []reviewRecord) string {
	if m, ok := current[reg.Name]; ok && m.ID != reg.Prev && !c.delegationClosed(m) {
		return "review name is in use: " + reg.Name
	}
	for _, record := range records {
		if record.Name == reg.Name && record.ID != reg.ID && (record.pending || reviewStarting(record, current)) {
			return "review name is in use: " + reg.Name
		}
	}
	return ""
}

func reviewStarting(record reviewRecord, current map[string]proto.SpawnMeta) bool {
	m := current[record.Name]
	if record.void || record.launched.PID <= 0 || m.Round > record.Round || record.matches(m) {
		return false
	}
	unlock, err := record.tryLaunchLock()
	if err == nil {
		unlock()
	}
	return errors.Is(err, context.Canceled)
}

func (r reviewRecord) tryLaunchLock() (func(), error) {
	root, err := os.OpenRoot(r.dir)
	if err != nil {
		return nil, err
	}
	defer root.Close()
	// The round lock tries flock once before observing cancellation.
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	return delegateCheckLock(ctx, root)
}

func (r reviewRecord) matches(m proto.SpawnMeta) bool {
	if r.Name != m.Name || r.Kind != m.Kind || r.Preset != m.Preset ||
		r.Round != m.Round || r.Prev != m.Prev || r.MsgKey != m.MsgKey {
		return false
	}
	// The registration is immutable. Do not recover an older use of this name.
	created, ce := time.Parse(time.RFC3339Nano, m.Created)
	registered, re := time.Parse(time.RFC3339Nano, r.Created)
	return ce == nil && re == nil && created.Unix() >= registered.Unix()
}

func reviewPendingConflicts(reg delegation.ReviewRegistration, records []reviewRecord) usageProblems {
	var problems usageProblems
	for _, block := range reg.Blocks {
		for _, other := range records {
			if !other.pending || other.ID == reg.ID {
				continue
			}
			if slices.ContainsFunc(other.Blocks, func(b delegation.ReviewRegistrationBlock) bool { return b.Name == block.Name }) {
				problems = append(problems, block.Name+": already in pending review "+other.Name)
				break
			}
		}
	}
	return problems
}

func (c *cli) registerReview(reg delegation.ReviewRegistration, usage string) (delegation.ReviewRegistration, int) {
	root, err := openReviewRegistrations(c.env, true)
	if err != nil {
		return reg, c.delegationFailure("cannot open review registrations", "phroura show")
	}
	defer root.Close()
	ctx, cancel := context.WithTimeout(context.Background(), reviewGitTimeout)
	defer cancel()
	unlock, err := delegateCheckLock(ctx, root)
	if err != nil {
		return reg, c.delegationFailure("cannot lock review registrations", "phroura show")
	}
	defer unlock()
	records := readReviewRecords(c.env, root)
	for _, existing := range records {
		if existing.ID == reg.ID || reg.MsgKey != "" && existing.Name == reg.Name && existing.Round == reg.Round && existing.MsgKey == reg.MsgKey {
			return existing.ReviewRegistration, 0
		}
	}
	if conflict := c.reviewNameConflict(reg, delegationCurrent(c.env), records); conflict != "" {
		return reg, c.delegationFailure(conflict, "phroura show")
	}
	if problems := reviewPendingConflicts(reg, records); len(problems) > 0 {
		return reg, c.usageErrors(problems, usage)
	}
	safe, err := redactReviewRecord(c, reg)
	if err != nil {
		return reg, c.delegationFailure("cannot redact review registration", "phroura show")
	}
	dir := path.Join(root.Name(), reg.ID)
	written, err := delegation.WriteReviewRegistration(dir, safe)
	if err != nil {
		return reg, c.delegationFailure("cannot save review registration: "+err.Error(), "phroura show")
	}
	if !written {
		return reg, c.delegationFailure("review registration already exists", "phroura show")
	}
	return safe, 0
}

func reviewBatchRegistration(reg delegation.ReviewRegistration, metas []proto.SpawnMeta) delegation.ReviewRegistration {
	reg.Blocks = slices.Clone(reg.Blocks)
	for i := range reg.Blocks {
		for _, m := range metas {
			if m.Name == reg.Blocks[i].Name {
				reg.Blocks[i].ID = m.ID
				break
			}
		}
	}
	return reg
}

func (c *cli) reviewRegistrationReceipt(reg delegation.ReviewRegistration, wait string, f *delegateFlags) int {
	if wait == proto.WaitBackground {
		return c.waitDelegations(delegateWaitOptions{names: []string{reg.Name}, timeout: f.timeout, noCheck: f.bools["no-check"], asJSON: f.bools["json"], approvalWait: &f.wait})
	}
	m := proto.SpawnMeta{Name: reg.Name, Round: reg.Round, Kind: reg.Kind, Preset: reg.Preset}
	return c.pollDelegationReceipt([]proto.SpawnMeta{m}, nil, f.bools["json"])
}

func (c *cli) reviewPresetFailure(code int) int {
	if code == 2 {
		return c.usageError("review preset is invalid or ambiguous; use kind/name", usageDelegate)
	}
	return c.delegationFailure("review preset not found", "phroura presets")
}

func (c *cli) delegateReview(b delegation.Brief, f *delegateFlags, current map[string]proto.SpawnMeta, records []reviewRecord) int {
	reg, err := c.newReviewRegistration(b, b.Reviews)
	if err != nil {
		return c.delegationFailure(err.Error(), "phroura show")
	}
	roots, problems, missing := c.validateReviewBlocks(b.Reviews, current)
	problems = append(problems, reviewPendingConflicts(reg, records)...)
	if len(problems) > 0 {
		return c.reviewValidationFailure(problems, missing, usageDelegate)
	}
	if conflict := c.reviewNameConflict(reg, current, records); conflict != "" {
		return c.delegationFailure(conflict, "phroura show")
	}
	if err := c.checkReviewPath(roots[0], reg.Name, delegation.ReviewLaunchTree{}); err != nil {
		return c.delegationFailure("review integration path: "+err.Error(), "phroura show")
	}
	s, err := c.connectSpawn()
	if err != nil {
		return c.fail(err)
	}
	raw, err := s.call(proto.MethodAgentPresets, struct{}{}, pingTimeout)
	s.close()
	if err != nil {
		return c.delegateCallError(err, "")
	}
	var presets proto.AgentPresetsResult
	if json.Unmarshal(raw, &presets) != nil {
		return c.fail(errBadAnswer)
	}
	preset, code := resolveDelegatePreset(b.Preset, presets.Presets)
	if code != 0 {
		return c.reviewPresetFailure(code)
	}
	reg.Kind, reg.Preset = preset.Kind, preset.Name
	for i := range reg.Blocks {
		reg.Blocks[i].ID = current[reg.Blocks[i].Name].ID
	}
	reg, code = c.registerReview(reg, usageDelegate)
	if code != 0 {
		return code
	}
	return c.reviewRegistrationReceipt(reg, proto.CoordinatorWaitOf(c.envCallerKind()), f)
}

func (c *cli) envCallerKind() string {
	if agent := DetectOrigin(c.env).Agent; agent != nil {
		return agent.Kind
	}
	return ""
}

func (c *cli) sendReview(m proto.SpawnMeta, review delegation.ReviewRound, b delegation.Brief, f *delegateFlags, caller spawnCallerSession) int {
	key := delegation.MsgKey(caller.socket, caller.server, caller.id, m.Name, m.Round, b.Body)
	records := reviewRecords(c.env)
	for _, existing := range records {
		if existing.Name == m.Name && existing.Round == m.Round+1 && existing.MsgKey == key {
			if void, ok := delegation.ReadReviewVoid(existing.dir); ok {
				code := proto.ExitError
				switch reason, _, _ := strings.Cut(void.Reason, ":"); reason {
				case "denied", "expired", "policy_denied", "cancelled", "unattended":
					code = proto.ExitDenied
				}
				failure := reviewLaunchFailure{name: existing.Name, round: existing.Round, reason: void.Reason, code: code}
				c.printDelegationResults(nil, nil, nil, f.bools["json"], failure)
				return code
			}
			return c.reviewRegistrationReceipt(existing.ReviewRegistration, c.delegateReceiptWait(m), f)
		}
	}
	obs, ok := c.observeDelegation(m, spawnProbe{})
	if !ok {
		return c.delegationFailure("delegation round not found", "phroura show")
	}
	if !delegationSettled(obs.verdict) {
		c.printDelegationResults(nil, []string{m.Name}, []string{"phroura await " + m.Name}, f.bools["json"])
		return 5
	}
	if obs.spawn.AgentSessionID == "" {
		return c.delegationFailure("agent session id unavailable; install the agent's hooks and approve them in /hooks when required", "phroura show "+m.Name)
	}
	env, _ := c.delegateEnvelope(obs, false, false, false, false)
	current := delegationCurrent(c.env)
	rounds := make(map[string]int, len(current))
	for name, m := range current {
		rounds[name] = m.Round
	}
	if env.Review == nil {
		return c.delegationFailure("review result is unavailable", "phroura show "+m.Name)
	}
	plan := delegation.PlanReview(*env.Review, b.Reviews, rounds)
	if len(plan.Order) > proto.MaxReviewBlocks {
		return c.usageError(fmt.Sprintf("a review can include at most %d blocks", proto.MaxReviewBlocks), usageSend)
	}
	if len(plan.Order) == 0 {
		return c.usageError("no blocks to register; use --reviews to choose blocks", usageSend)
	}
	b.Name = m.Name
	reg, err := c.newReviewRegistration(b, plan.Order)
	if err != nil {
		return c.delegationFailure(err.Error(), "phroura show")
	}
	reg.Prev, reg.Round, reg.MsgKey = m.ID, m.Round+1, key
	reg.Kind, reg.Preset, reg.Carried = m.Kind, m.Preset, plan.Carried
	roots, problems, missing := c.validateReviewBlocks(plan.Order, current)
	problems = append(problems, reviewPendingConflicts(reg, records)...)
	if len(problems) > 0 {
		return c.reviewValidationFailure(problems, missing, usageSend)
	}
	if err := c.checkReviewPath(roots[0], reg.Name, c.lastReviewTree(m, review)); err != nil {
		return c.delegationFailure("review integration path: "+err.Error(), "phroura show")
	}
	for i := range reg.Blocks {
		reg.Blocks[i].ID = current[reg.Blocks[i].Name].ID
	}
	reg, code := c.registerReview(reg, usageSend)
	if code != 0 {
		return code
	}
	return c.reviewRegistrationReceipt(reg, c.delegateReceiptWait(m), f)
}
