package helper

import (
	"fmt"
	"path"
	"strings"

	"phroura/internal/delegation"
	"phroura/internal/proto"
)

func (c *cli) printPendingReview(row pendingReviewRow) {
	status := "ready; run: phroura await"
	if len(row.Waiting) > 0 {
		status = "waiting: " + strings.Join(row.Waiting, ", ")
	}
	fmt.Fprintf(c.stdout, "%s  review pending  %s\n", row.Name, status)
}

func (c *cli) formatDelegationResult(env proto.DelegationEnvelope) string {
	if env.Review == nil {
		return delegation.FormatResult(env)
	}
	summaries := map[string]string{}
	for _, block := range env.Review.Blocks {
		if block.Carried || block.Verdict == proto.ReviewExcluded {
			continue
		}
		if result, ok := c.reviewBlockResult(block); ok {
			summaries[block.Name] = delegation.ReviewBlockSummary(result)
		}
	}
	mainRoot := ""
	if integration := env.Review.Integration.Path; path.Base(integration) == env.Name &&
		strings.HasSuffix(path.Dir(integration), "/"+managedWorktreeRelDir) {
		mainRoot = path.Dir(path.Dir(path.Dir(integration)))
	}
	return delegation.FormatReview(env, summaries, mainRoot)
}

func (c *cli) reviewBlockResult(block proto.ReviewBlock) (proto.DelegationEnvelope, bool) {
	root, err := spawnDirectory(c.env, block.ID)
	if err != nil {
		return proto.DelegationEnvelope{}, false
	}
	var meta proto.SpawnMeta
	var saved proto.DelegationEnvelope
	valid := spawnJSON(root, proto.SpawnMetaFile, &meta) && meta.ID == block.ID && meta.Name == block.Name &&
		meta.Round == block.Round && spawnCaller(c.env).isParentOf(c.env, meta)
	stored := delegateReadJSON(root, "result.json", &saved) && saved.ID == block.ID && saved.Name == block.Name && saved.Round == block.Round
	root.Close()
	if !valid {
		return proto.DelegationEnvelope{}, false
	}
	if stored {
		return saved, true
	}
	obs, ok := c.observeDelegation(meta, spawnProbe{})
	if !ok {
		return proto.DelegationEnvelope{}, false
	}
	env, _ := c.delegateEnvelope(obs, false, false, false, false)
	return env, true
}
