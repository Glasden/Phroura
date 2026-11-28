package helper

import (
	"phroura/internal/delegation"
	"phroura/internal/proto"
)

func (c *cli) finishReviewHandoffDenial(id string, err error, asJSON bool) (int, bool) {
	approval, ok := proto.AsError(err)
	if !ok || !delegateRequestID(id) {
		return 0, false
	}
	switch approval.Code {
	case proto.CodeDenied, proto.CodeExpired, proto.CodePolicyDenied:
	default:
		return 0, false
	}
	root, err := openDelegateHandoffs(c.env, false)
	if err != nil {
		return 0, false
	}
	defer root.Close()
	handoff, filename, info := loadDelegateHandoff(root, id, delegateHandoffParentOf(c.env), c.env.now().Add(-delegateHandoffMaxAge))
	if info == nil || handoff.Review == nil || !delegation.ValidReviewID(handoff.Review.ID) || len(handoff.Briefs) != 1 {
		return 0, false
	}
	for _, record := range reviewRecords(c.env) {
		if record.ID != handoff.Review.ID || record.launched.PID <= 0 {
			continue
		}
		brief, ok := handoff.Briefs[record.Name]
		if !ok || brief.Round != record.Round || brief.Kind != record.Kind || brief.Preset != record.Preset {
			return 0, false
		}
		launch, ok := delegation.ReadReviewLaunch(record.dir)
		if ok && brief.CWD != launch.CWD() {
			return 0, false
		}
		failure, saved := c.voidReview(record, launch.Integration, reviewApprovalReason(approval), proto.ExitDenied)
		failure.blocks = c.reviewHandoffBlockResults(launch, asJSON)
		if saved {
			removeDelegateHandoff(root, filename, info)
		}
		c.printDelegationResults(nil, nil, nil, asJSON, failure)
		return failure.exitCode(), true
	}
	return 0, false
}

func (c *cli) reviewHandoffBlockResults(launch delegation.ReviewLaunch, asJSON bool) []proto.DelegationEnvelope {
	results := make([]proto.DelegationEnvelope, 0, len(launch.Blocks))
	for _, block := range launch.Blocks {
		// Use the registered round even if the worker has been sent more work
		// while the approval card was pending.
		if meta, ok := c.reviewRoundMeta(block.ID, block.Name, block.Round); ok {
			if env, ok := c.reviewBlockEnvelope(meta, asJSON); ok {
				results = append(results, env)
				continue
			}
		}
		env := delegateBasicEnvelope(proto.SpawnMeta{ID: block.ID, Name: block.Name, Round: block.Round, CWD: block.Root})
		env.Verdict = block.Verdict
		env.Facts.GitError = "round not found"
		env.Next = delegation.Next(env)
		results = append(results, env)
	}
	return results
}

func (c *cli) reviewBlockEnvelope(meta proto.SpawnMeta, asJSON bool) (proto.DelegationEnvelope, bool) {
	obs, ok := c.observeDelegation(meta, spawnProbe{})
	if !ok {
		return proto.DelegationEnvelope{}, false
	}
	env, reply := c.delegateEnvelope(obs, false, false, false, false)
	if !asJSON && delegation.InlineReply(meta.Writes, env.Verdict) {
		env.Claim.Reply = reply
	}
	return env, true
}
