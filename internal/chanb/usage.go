package chanb

import (
	"context"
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
		if !u.Valid() || seen[key] {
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
