package helper

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"path"
	"slices"
	"strings"
	"time"

	"phroura/internal/delegation"
	"phroura/internal/proto"
	"phroura/internal/textsafe"
)

func (c *cli) reviewChecks(record reviewRecord, current map[string]proto.SpawnMeta) ([]string, error) {
	if record.Checks != nil {
		return record.Checks, nil
	}
	var checks []string
	for _, block := range record.Blocks {
		m := current[block.Name]
		if block.ID == "" {
			continue
		}
		if m.ID != block.ID {
			root, err := spawnDirectory(c.env, block.ID)
			if err != nil {
				continue
			}
			valid := spawnJSON(root, proto.SpawnMetaFile, &m) && m.ID == block.ID && m.Name == block.Name && spawnCaller(c.env).isParentOf(c.env, m)
			root.Close()
			if !valid {
				continue
			}
		}
		for _, check := range m.Checks {
			if !slices.Contains(checks, check) {
				checks = append(checks, check)
			}
		}
	}
	if len(checks) > proto.MaxDelegationChecks {
		return nil, fmt.Errorf("more than %d combined checks; set check in the review brief", proto.MaxDelegationChecks)
	}
	return checks, nil
}

var reviewAfterAnnouncing func() // used by tests to interrupt before publishing launch.json

func (c *cli) launchReview(record reviewRecord, current map[string]proto.SpawnMeta, included []reviewReadyBlock, excluded []delegation.ReviewExcludedBlock, wait int) (*reviewLaunchFailure, string, *proto.PendingResult) {
	var tree delegation.ReviewLaunchTree
	fail := func(reason string, code int) (*reviewLaunchFailure, string, *proto.PendingResult) {
		failure, _ := c.voidReview(record, tree, reason, code)
		for _, block := range included {
			failure.blocks = append(failure.blocks, block.env)
		}
		return &failure, "", nil
	}
	unconfirmed := func(err error) (*reviewLaunchFailure, string, *proto.PendingResult) {
		reason := textsafe.Line(c.redactDelegateBrief(err.Error()), 600)
		return &reviewLaunchFailure{name: record.Name, round: record.Round, reason: reason, code: proto.ExitError, unconfirmed: true}, "", nil
	}
	for _, block := range included {
		if dir, err := spawnPath(c.env, block.meta.ID); err == nil {
			caller := delegation.Caller{Review: record.Name, At: record.launched.At}
			_, _ = delegation.Claim(dir, c.delegationCallerSafe(caller))
			c.saveDelegateResult(block.env)
		}
	}
	if reviewAfterAnnouncing != nil {
		reviewAfterAnnouncing()
	}
	if len(included) == 0 {
		var reasons []string
		for _, block := range excluded {
			reasons = append(reasons, block.Name+" "+block.Reason)
		}
		return fail("no block to review: "+strings.Join(reasons, ", "), proto.ExitError)
	}
	checks, err := c.reviewChecks(record, current)
	if err != nil {
		return fail(err.Error(), proto.ExitError)
	}
	var previous delegation.ReviewRound
	var previousTree delegation.ReviewLaunchTree
	pastVerdict := map[string]string{}
	resume := ""
	if record.Prev != "" {
		m, ok := c.reviewRoundMeta(record.Prev, record.Name, record.Round-1)
		if !ok || current[record.Name].ID != m.ID {
			return fail("previous review round no longer current", proto.ExitError)
		}
		obs, ok := c.observeDelegation(m, spawnProbe{})
		if !ok || obs.spawn.AgentSessionID == "" {
			return fail("previous agent session id unavailable", proto.ExitError)
		}
		resume = obs.spawn.AgentSessionID
		previous, ok = c.reviewRound(m)
		if !ok {
			return fail("previous review record is unavailable", proto.ExitError)
		}
		previousTree = c.lastReviewTree(m, previous)
		env, _ := c.delegateEnvelope(obs, false, false, false, false)
		if env.Review != nil {
			for _, b := range env.Review.Blocks {
				pastVerdict[b.Name] = b.Verdict
			}
		}
	}

	launch, facts, err := c.prepareReviewLaunch(record, included, excluded, previous, previousTree, pastVerdict)
	tree = launch.Integration
	if err != nil {
		return fail(err.Error(), proto.ExitError)
	}
	safe, err := redactReviewRecord(c, launch)
	if err != nil {
		return fail("cannot redact review launch", proto.ExitError)
	}
	if err := delegation.WriteReviewLaunch(record.dir, safe); err != nil {
		return fail(err.Error(), proto.ExitError)
	}
	if len(facts) > delegation.ReviewFactsInlineBytes {
		if err := delegation.WriteReviewFacts(record.dir, facts); err != nil {
			return fail(err.Error(), proto.ExitError)
		}
		facts = delegation.ReviewFactsReference(path.Join(record.dir, delegation.ReviewFactsFile), len(facts))
	}
	prompt := c.redactDelegateBrief(delegation.ReviewPrompt(record.Name, record.Round, record.Body, facts, len(launch.Reviewed)))
	cwd := tree.Path
	if tree.Error != "" {
		cwd, checks = launch.Blocks[0].Root, nil
	}
	child := proto.AgentSpawnChild{Kind: record.Kind, Preset: record.Preset, Name: record.Name, CWD: cwd, Prompt: prompt,
		Resume: resume, Round: record.Round, Prev: record.Prev, MsgKey: record.MsgKey, Checks: checks}
	params := proto.AgentSpawnParams{Wait: wait, Children: []proto.AgentSpawnChild{child}}
	if e := params.Validate(); e != nil {
		return fail(e.Message, proto.ExitError)
	}

	c.quietPending = true
	c.delegatePending = &delegatePendingProgress{}
	c.delegatePending.set(params.Children)
	handoff := delegateReviewHandoff{ID: record.ID}
	saveHandoff := func(id string) {
		c.saveDelegateHandoff(id, params.Children, []string{record.Body}, handoff)
	}
	c.delegatePending.handoff = saveHandoff
	s, err := c.connectSpawn()
	if err != nil {
		return fail(err.Error(), proto.ExitError)
	}
	raw, err, resumed := c.callApproval(s, proto.MethodAgentSpawn, params, "", wait, wait+previewBaseTimeout)
	s.close()
	if err != nil {
		if e, ok := proto.AsError(err); ok {
			switch e.Code {
			case proto.CodeDenied, proto.CodeExpired, proto.CodePolicyDenied, proto.CodeCancelled:
				return fail(reviewApprovalReason(e), proto.ExitDenied)
			}
		}
		if id := c.delegatePending.requestID(); delegateRequestID(id) || delegateRequestID(resumed) {
			if !delegateRequestID(id) {
				id = resumed
			}
			saveHandoff(id)
			return nil, "", &proto.PendingResult{Pending: true, RequestID: id}
		}
		var link *linkError
		var timeout *timeoutError
		if errors.Is(err, errConnectionLost) || errors.As(err, &link) || errors.As(err, &timeout) {
			// Preserve the launch snapshot and integration: the terminal may
			// already have started a reviewer and lost its acknowledgement.
			return unconfirmed(err)
		}
		return fail(err.Error(), proto.ExitError)
	}
	var pending proto.PendingResult
	if json.Unmarshal(raw, &pending) == nil && pending.Pending && delegateRequestID(pending.RequestID) {
		saveHandoff(pending.RequestID)
		return nil, "", &pending
	}
	var result proto.AgentSpawnResult
	if json.Unmarshal(raw, &result) != nil || len(result.Children) != 1 || result.Children[0].Name != "" && result.Children[0].Name != record.Name {
		return unconfirmed(errBadAnswer)
	}
	spawned := result.Children[0]
	if spawned.Error != nil {
		reason := spawned.Error.Message
		if reason == "" {
			reason = spawned.Error.Reason
		}
		return fail(reason, proto.ExitError)
	}
	if !proto.ValidSpawnID(spawned.ID) || !proto.ValidSessionName(spawned.Session) ||
		spawned.Mode != proto.SpawnModeExec && spawned.Mode != proto.SpawnModeTUI {
		return unconfirmed(errBadAnswer)
	}
	m := proto.SpawnMeta{ID: spawned.ID, Name: record.Name, Round: record.Round, Prev: record.Prev, Session: spawned.Session, Kind: record.Kind, Preset: record.Preset, PresetFp: spawned.PresetFp, Model: spawned.Model, Effort: spawned.Effort, CWD: cwd}
	c.finishReviewLaunch(record, safe, m, result.Wait)
	return nil, record.Name, nil
}

func reviewApprovalReason(err *proto.Error) string {
	if cause, _ := err.Data["cause"].(string); cause == proto.SpawnCauseUnattended {
		return cause
	}
	return err.Error()
}

func (c *cli) voidReview(record reviewRecord, tree delegation.ReviewLaunchTree, reason string, code int) (reviewLaunchFailure, bool) {
	reason = textsafe.Line(c.redactDelegateBrief(reason), 600)
	if strings.TrimSpace(reason) == "" {
		reason = "spawn failed"
	}
	written, err := delegation.WriteReviewVoid(record.dir, delegation.ReviewVoid{Reason: reason, At: c.env.now().UTC().Format(time.RFC3339Nano)})
	saved := written
	if written {
		// Only the writer removes the tree. A later wait can see the same
		// terminal error after another review has reused this path.
		c.removeReviewTree(record.Name, tree)
	} else if err == nil {
		_, saved = delegation.ReadReviewVoid(record.dir)
	}
	return reviewLaunchFailure{name: record.Name, round: record.Round, reason: reason, code: code}, saved
}

func (c *cli) finishReviewLaunch(reg reviewRecord, launch delegation.ReviewLaunch, m proto.SpawnMeta, wait string) bool {
	dir, err := spawnPath(c.env, m.ID)
	if err != nil {
		return false
	}
	_, err = c.writeReviewRound(dir, delegation.ReviewRound{Registration: reg.ID, ReviewLaunch: launch})
	receiptCaller := delegation.Caller{}
	if reg.Caller != nil {
		receiptCaller = *reg.Caller
	}
	saved := c.saveDelegateReceipt(m, wait, receiptCaller)
	brief := c.saveDelegateBrief(m, reg.Body)
	var names []string
	for _, block := range launch.Blocks {
		names = append(names, block.Name)
	}
	c.delegateProgress("phroura: %s started in %s (reviewing %s); if this command is killed: phroura await %s\n",
		m.Name, m.Session, strings.Join(names, ", "), m.Name)
	if changes := c.delegatePresetChanges(m); len(changes) > 0 {
		c.delegateProgress("phroura: %s: %s\n", m.Name, delegatePresetText(changes))
	}
	return err == nil && saved && brief
}

func (c *cli) prepareReviewLaunch(reg reviewRecord, included []reviewReadyBlock, excluded []delegation.ReviewExcludedBlock, previous delegation.ReviewRound, previousTree delegation.ReviewLaunchTree, pastVerdict map[string]string) (delegation.ReviewLaunch, string, error) {
	ctx, cancel := context.WithTimeout(context.Background(), reviewGitTimeout)
	defer cancel()
	g := delegationGit(c.env)
	plan := reg.Plan()
	launch := delegation.ReviewLaunch{Excluded: excluded, Order: plan.Order}
	var inputs []delegation.ReviewBlock
	for _, block := range included {
		inputs = append(inputs, delegation.ReviewBlock{Name: block.meta.Name, Worktree: canonicalWorktreePath(block.base.Root), Start: block.base.Head})
	}
	built := c.buildReviewIntegration(ctx, reg.Name, inputs, previousTree)
	built.Error = c.redactDelegateBrief(built.Error)
	launch.Integration = delegation.ReviewLaunchTree{ReviewIntegration: proto.ReviewIntegration{Path: built.Path, Start: built.Start, Applied: built.Applied, Error: built.Error}, Fingerprint: built.Fingerprint, Mark: built.Mark}

	before, after := map[string]string{}, map[string]string{}
	prior := map[string]delegation.ReviewLaunchBlock{}
	for _, b := range previous.Blocks {
		before[b.Name], prior[b.Name] = b.Fingerprint, b
	}
	for _, b := range inputs {
		fp, ok := built.BlockFingerprints[b.Name]
		if !ok {
			fp, _ = g.ReviewFingerprint(ctx, b.Worktree)
		}
		after[b.Name] = fp.String()
	}
	plan = delegation.PromoteReviewBlocks(plan, before, after)
	callerRoot, _ := g.Toplevel(ctx, c.env.getwd())
	budget := delegation.MaxReviewFactsFileBytes
	var factBlocks []delegation.ReviewFactBlock
	for i, block := range included {
		input := inputs[i]
		gitFacts := block.env.Facts.Git
		// Keep what was measured for the block at its own settlement and
		// refresh attribution against the trees as they stand at launch.
		if ctx.Err() == nil {
			now := c.env.now()
			end := g.Snapshot(ctx, block.meta.CWD, now)
			if measured, err := g.Compare(ctx, block.base, end, block.meta.CWD, block.meta.Writes); err == nil {
				gitFacts = measured
			}
		}
		shared := callerRoot != "" && canonicalWorktreePath(callerRoot) == input.Worktree
		overlap := sharedDelegations(c.env, block.meta, block.base, proto.FactsSnapshot{At: c.env.now().UTC().Format(time.RFC3339Nano)})
		var others []string
		if gitFacts != nil {
			// Launch-time attribution must not change the block's own result.
			attributed := *gitFacts
			attributed.Shared = attributed.Shared || shared
			delegation.AttributeWrites(&attributed, block.base.Root, block.meta.CWD, block.meta.Writes, overlap)
			gitFacts = &attributed
			shared, others = attributed.Shared, attributed.OthersWrites
		} else {
			shared = shared || len(overlap) > 0
		}
		row := delegation.ReviewLaunchBlock{Name: input.Name, ID: block.meta.ID, Round: block.meta.Round, Root: input.Worktree,
			Start: input.Start, Verdict: block.env.Verdict, Shared: shared, OthersWrites: others, Fingerprint: after[input.Name]}
		if row.Start == "" {
			row.Start = "unborn"
		}
		if past, ok := prior[row.Name]; ok {
			row.Since = reg.Round - 1
			if past.Carried {
				row.Since = past.Since
			}
			if slices.Contains(plan.Carried, row.Name) && pastVerdict[row.Name] != "" {
				row.Carried, row.Prior = true, pastVerdict[row.Name]
			}
		}
		launch.Blocks = append(launch.Blocks, row)
		checks := slices.Clone(block.env.Facts.Checks)
		for i := range checks {
			checks[i].Cmd = c.redactDelegateBrief(checks[i].Cmd)
			checks[i].Tail = c.redactDelegateBrief(checks[i].Tail)
		}
		fact := delegation.ReviewFactBlock{ReviewLaunchBlock: row, Git: gitFacts, GitError: block.env.Facts.GitError, Checks: checks}
		if !row.Carried {
			launch.Reviewed = append(launch.Reviewed, row.Name)
			var err error
			fact.Briefs, err = c.reviewRequirements(block.meta, &budget)
			if err != nil {
				return launch, "", err
			}
			if row.Since > 0 {
				fact.SinceChanges, fact.SinceMore = reviewChanges(ctx, g, row.Root, before[row.Name], row.Fingerprint)
			}
		}
		factBlocks = append(factBlocks, fact)
	}
	facts := c.redactDelegateBrief(delegation.ReviewFacts(factBlocks, launch.Integration.ReviewIntegration))
	return launch, facts, nil
}

func (c *cli) reviewRequirements(m proto.SpawnMeta, budget *int) ([]delegation.ReviewRequirement, error) {
	var briefs []delegation.ReviewRequirement
	for {
		if root, err := spawnDirectory(c.env, m.ID); err == nil {
			body, err := spawnRead(root, "brief.md", proto.MaxSpawnPromptBytes+1)
			root.Close()
			if err == nil && len(body) <= proto.MaxSpawnPromptBytes {
				safe := c.redactDelegateBrief(string(body))
				*budget -= len(safe)
				if *budget < 0 {
					return nil, errors.New("review facts are too large")
				}
				briefs = append(briefs, delegation.ReviewRequirement{Round: m.Round, Body: safe})
			}
		}
		if m.Prev == "" {
			break
		}
		var ok bool
		m, ok = c.reviewRoundMeta(m.Prev, m.Name, m.Round-1)
		if !ok {
			break
		}
	}
	return briefs, nil
}

func reviewChanges(ctx context.Context, g delegation.Git, worktree, before, after string) ([]proto.DelegationChange, int) {
	a, ae := delegation.ParseReviewFingerprint(before)
	b, be := delegation.ParseReviewFingerprint(after)
	if ae != nil || be != nil || a.Tree == b.Tree {
		return nil, 0
	}
	changes, more, err := g.ReviewTreeChanges(ctx, worktree, a.Tree, b.Tree)
	if err != nil {
		return nil, 0
	}
	result := make([]proto.DelegationChange, 0, len(changes))
	for _, change := range changes {
		filename := change.Path
		if change.OldPath != "" {
			filename = change.OldPath + " -> " + filename
		}
		result = append(result, proto.DelegationChange{Path: filename, Status: change.Status})
	}
	return result, more
}
