package chanb

import (
	"context"
	"phroura/internal/proto"
)

// AgentCheckCwd checks a child's directory. Error semantics match NewSession.
func (c *Client) AgentCheckCwd(ctx context.Context, p proto.AgentCheckCwdParams) (proto.AgentCheckCwdResult, error) {
	conn, err := c.current()
	if err != nil {
		return proto.AgentCheckCwdResult{}, err
	}
	var result proto.AgentCheckCwdResult
	err = call(ctx, conn, proto.MethodAgentCheckCwd, p, &result)
	return result, err
}

// AgentLaunch forwards a local preset and private prompt without logging either.
// Error semantics match NewSession.
func (c *Client) AgentLaunch(ctx context.Context, p proto.AgentLaunchParams) (proto.AgentLaunchResult, error) {
	conn, err := c.current()
	if err != nil {
		return proto.AgentLaunchResult{}, err
	}
	var result proto.AgentLaunchResult
	err = call(ctx, conn, proto.MethodAgentLaunch, p, &result)
	return result, err
}
