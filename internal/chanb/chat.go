package chanb

import (
	"context"
	"encoding/json"

	"phroura/internal/proto"
)

// ChatSubscribe starts one ordered transcript stream. It is not restored
// automatically: on a ready channel, the caller resubscribes with the last
// received end as after and the corresponding file identity.
func (c *Client) ChatSubscribe(ctx context.Context, p proto.ChatSubscribeParams) error {
	conn, err := c.current()
	if err != nil {
		return err
	}
	return call(ctx, conn, proto.MethodChatSubscribe, p, nil)
}
func (c *Client) ChatUnsubscribe(ctx context.Context, id string) error {
	conn, err := c.current()
	if err != nil {
		return err
	}
	return call(ctx, conn, proto.MethodChatUnsubscribe, proto.ChatUnsubscribeParams{SubscriptionID: id}, nil)
}
func (c *Client) ChatHistory(ctx context.Context, p proto.ChatHistoryParams) (proto.ChatHistoryResult, error) {
	conn, err := c.current()
	if err != nil {
		return proto.ChatHistoryResult{}, err
	}
	var result proto.ChatHistoryResult
	err = call(ctx, conn, proto.MethodChatHistory, p, &result)
	return result, err
}
func (c *Client) chatRows(raw json.RawMessage) {
	var p proto.ChatRowsParams
	err := json.Unmarshal(raw, &p)
	if err != nil || p.Validate() != nil {
		if c.opts.Logf != nil {
			c.opts.Logf("channel B: invalid chat.rows params")
		}
		return
	}
	if c.opts.OnChatRows != nil {
		c.opts.OnChatRows(p)
	}
}
