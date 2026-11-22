package chanb

import (
	"context"
	"slices"

	"phroura/internal/proto"
)

// UsageRead reads account usage for display, filtering untrusted entries.
func (c *Client) UsageRead(ctx context.Context, p proto.UsageReadParams) ([]proto.AgentUsage, error) {
	conn, err := c.current()
	if err != nil {
		return nil, err
	}
	var r proto.UsageReadResult
	if err := call(ctx, conn, proto.MethodUsageRead, p, &r); err != nil {
		return nil, err
	}
	result := make([]proto.AgentUsage, 0, min(len(r.Usage), proto.MaxUsageEntries))
	seen := make(map[[2]string]bool)
	for _, u := range r.Usage {
		key := [2]string{u.Agent, u.Home}
		// agy's come only when asked (usage.probe, §6.33).
		if !u.Valid() || !slices.Contains(proto.UsageAgents, u.Agent) || seen[key] {
			continue
		}
		seen[key] = true
		result = append(result, u)
		if len(result) == proto.MaxUsageEntries {
			break
		}
	}
	return result, nil
}

// UsageProbe asks kind's own command on the server for its account's usage
// (§6.33, ADR-0096). Its response may come after those of later calls. A
// result that is not valid for kind reads as failed.
func (c *Client) UsageProbe(ctx context.Context, kind string) (proto.UsageProbeResult, error) {
	conn, err := c.current()
	if err != nil {
		return proto.UsageProbeResult{}, err
	}
	var r proto.UsageProbeResult
	if err := call(ctx, conn, proto.MethodUsageProbe, proto.UsageProbeParams{Agent: kind}, &r); err != nil {
		return proto.UsageProbeResult{}, err
	}
	if !r.Valid(kind) {
		return proto.UsageProbeResult{Reason: proto.UsageProbeFailed}, nil
	}
	return r, nil
}
