package chanb

import (
	"context"
	"encoding/json"

	"phroura/internal/proto"
)

// TurnsSubscribe asks for the turns of the tmux panes tracked by this serve (§6.22).
func (s *ChatCalls) TurnsSubscribe(ctx context.Context, p proto.TurnsSubscribeParams) (proto.TurnsSubscribeResult, error) {
	var result proto.TurnsSubscribeResult
	err := call(ctx, s.conn, proto.MethodTurnsSubscribe, p, &result)
	return result, err
}

// TurnsUnsubscribe stops this serve's turn snapshots.
func (s *ChatCalls) TurnsUnsubscribe(ctx context.Context) error {
	return call(ctx, s.conn, proto.MethodTurnsUnsubscribe, proto.TurnsUnsubscribeParams{}, nil)
}

func (c *Client) turnsChanged(raw json.RawMessage) {
	if c.opts.OnTurns == nil {
		return
	}
	var p proto.TurnsChangedParams
	if err := json.Unmarshal(raw, &p); err != nil || p.Panes == nil && p.Gone == nil {
		if c.opts.Logf != nil {
			c.opts.Logf("channel B: invalid turns.changed params")
		}
		return
	}
	c.opts.OnTurns(p)
}
