package chanb

import (
	"context"
	"encoding/json"

	"phroura/internal/proto"
)

// ChatCalls makes Chat's calls on one serve, the one a Ready's State.Chat came with.
// Subscriptions end with their serve and nothing restores them (protocol §6.13), so
// that the caller subscribes again on the next, from the last end it received. A call
// meant for a serve that has gone fails: on the Client, which goes on to the next
// serve, it would make a subscription there that nobody knows of.
type ChatCalls struct{ conn *proto.Conn }

// Subscribe starts one ordered transcript stream.
func (s *ChatCalls) Subscribe(ctx context.Context, p proto.ChatSubscribeParams) error {
	return call(ctx, s.conn, proto.MethodChatSubscribe, p, nil)
}

// Unsubscribe ends a stream.
func (s *ChatCalls) Unsubscribe(ctx context.Context, id string) error {
	return call(ctx, s.conn, proto.MethodChatUnsubscribe, proto.ChatUnsubscribeParams{SubscriptionID: id}, nil)
}

// History reads the rows before those of a stream.
func (s *ChatCalls) History(ctx context.Context, p proto.ChatHistoryParams) (proto.ChatHistoryResult, error) {
	var result proto.ChatHistoryResult
	err := call(ctx, s.conn, proto.MethodChatHistory, p, &result)
	return result, err
}

// Send submits text through the remote helper.
func (s *ChatCalls) Send(ctx context.Context, p proto.ChatSendParams) (proto.ChatSendResult, error) {
	var result proto.ChatSendResult
	err := call(ctx, s.conn, proto.MethodChatSend, p, &result)
	return result, err
}

// Interrupt stops the current agent turn through the remote helper.
func (s *ChatCalls) Interrupt(ctx context.Context, p proto.ChatInterruptParams) (proto.ChatActionResult, error) {
	var result proto.ChatActionResult
	err := call(ctx, s.conn, proto.MethodChatInterrupt, p, &result)
	return result, err
}

// SendNow asks the agent to submit its pending messages immediately.
func (s *ChatCalls) SendNow(ctx context.Context, p proto.ChatSendNowParams) (proto.ChatActionResult, error) {
	var result proto.ChatActionResult
	err := call(ctx, s.conn, proto.MethodChatSendNow, p, &result)
	return result, err
}

// Withdraw pulls pending messages back from the agent's queue.
func (s *ChatCalls) Withdraw(ctx context.Context, p proto.ChatWithdrawParams) (proto.ChatWithdrawResult, error) {
	var result proto.ChatWithdrawResult
	err := call(ctx, s.conn, proto.MethodChatWithdraw, p, &result)
	return result, err
}

// Prompt locates the agent's prompt in the current tmux pane.
func (s *ChatCalls) Prompt(ctx context.Context, p proto.ChatPromptParams) (proto.ChatPromptResult, error) {
	var result proto.ChatPromptResult
	err := call(ctx, s.conn, proto.MethodChatPrompt, p, &result)
	return result, err
}

// Keys presses the prompt's keys if its screen still matches the token.
func (s *ChatCalls) Keys(ctx context.Context, p proto.ChatKeysParams) (proto.ChatActionResult, error) {
	var result proto.ChatActionResult
	err := call(ctx, s.conn, proto.MethodChatKeys, p, &result)
	return result, err
}

// Fill writes an answer in the prompt's own input field.
func (s *ChatCalls) Fill(ctx context.Context, p proto.ChatFillParams) (proto.ChatSendResult, error) {
	var result proto.ChatSendResult
	err := call(ctx, s.conn, proto.MethodChatFill, p, &result)
	return result, err
}

// Ready checks whether the current tmux pane can deliver input to the agent.
func (s *ChatCalls) Ready(ctx context.Context, p proto.ChatReadyParams) (proto.ChatReadyResult, error) {
	var result proto.ChatReadyResult
	err := call(ctx, s.conn, proto.MethodChatReady, p, &result)
	return result, err
}

// Models reads the model choices or current selection for the Chat's pane.
func (s *ChatCalls) Models(ctx context.Context, p proto.ChatModelsParams) (proto.ChatModelsResult, error) {
	var result proto.ChatModelsResult
	err := call(ctx, s.conn, proto.MethodChatModels, p, &result)
	return result, err
}

// Commands reads the pane's commands and skills (§6.39).
func (s *ChatCalls) Commands(ctx context.Context, p proto.ChatCommandsParams) (proto.ChatCommandsResult, error) {
	var result proto.ChatCommandsResult
	err := call(ctx, s.conn, proto.MethodChatCommands, p, &result)
	return result, chatCompletionError(err)
}

// Files reads the pane's file candidates for a query (§6.40).
func (s *ChatCalls) Files(ctx context.Context, p proto.ChatFilesParams) (proto.ChatFilesResult, error) {
	var result proto.ChatFilesResult
	err := call(ctx, s.conn, proto.MethodChatFiles, p, &result)
	return result, chatCompletionError(err)
}

// Chat completion errors carry only their code, even if the peer echoed input.
func chatCompletionError(err error) error {
	if e, ok := proto.AsError(err); ok {
		return proto.Errorf(e.Code, "chat completion request failed")
	}
	return err
}

// Model changes the selection in the running agent.
func (s *ChatCalls) Model(ctx context.Context, p proto.ChatModelParams) (proto.ChatModelResult, error) {
	var result proto.ChatModelResult
	err := call(ctx, s.conn, proto.MethodChatModel, p, &result)
	return result, err
}

// SubagentsSubscribe starts the snapshots of a conversation's subagents (§6.25).
func (s *ChatCalls) SubagentsSubscribe(ctx context.Context, p proto.SubagentsSubscribeParams) error {
	return call(ctx, s.conn, proto.MethodSubagentsSubscribe, p, nil)
}

// SubagentsUnsubscribe ends them.
func (s *ChatCalls) SubagentsUnsubscribe(ctx context.Context, id string) error {
	return call(ctx, s.conn, proto.MethodSubagentsUnsubscribe, proto.SubagentsUnsubscribeParams{SubscriptionID: id}, nil)
}

// SwarmSubscribe starts the posts of a swarm's message board (§6.38).
func (s *ChatCalls) SwarmSubscribe(ctx context.Context, p proto.SwarmSubscribeParams) error {
	return call(ctx, s.conn, proto.MethodSwarmSubscribe, p, nil)
}

// SwarmUnsubscribe ends them.
func (s *ChatCalls) SwarmUnsubscribe(ctx context.Context, id string) error {
	return call(ctx, s.conn, proto.MethodSwarmUnsubscribe, proto.SwarmUnsubscribeParams{SubscriptionID: id}, nil)
}

// SwarmHistory reads the posts of a board before a seq. A result serve may not send
// fails as invalid.
func (s *ChatCalls) SwarmHistory(ctx context.Context, p proto.SwarmHistoryParams) (proto.SwarmHistoryResult, error) {
	var result proto.SwarmHistoryResult
	if err := call(ctx, s.conn, proto.MethodSwarmHistory, p, &result); err != nil {
		return result, err
	}
	if result.Validate() != nil {
		return proto.SwarmHistoryResult{}, proto.Errorf(proto.CodeInvalidParams, "invalid swarm history result")
	}
	return result, nil
}

// Image reads a piece of an image a tool's result in a stream carries (§6.17). A
// piece serve may not send fails as invalid.
func (s *ChatCalls) Image(ctx context.Context, p proto.ChatImageParams) (proto.ChatImageResult, error) {
	var result proto.ChatImageResult
	if err := call(ctx, s.conn, proto.MethodChatImage, p, &result); err != nil {
		return result, err
	}
	if !result.Valid() || result.From != p.From {
		return proto.ChatImageResult{}, proto.Errorf(proto.CodeInvalidParams, "invalid chat image result")
	}
	return result, nil
}

func (c *Client) subagentsChanged(raw json.RawMessage) {
	var p proto.SubagentsChangedParams
	if err := json.Unmarshal(raw, &p); err != nil || p.Validate() != nil {
		if c.opts.Logf != nil {
			c.opts.Logf("channel B: invalid subagents.changed params")
		}
		return
	}
	if c.opts.OnSubagents != nil {
		c.opts.OnSubagents(p)
	}
}

func (c *Client) swarmPosts(raw json.RawMessage) {
	var p proto.SwarmPostsParams
	if err := json.Unmarshal(raw, &p); err != nil || p.Validate() != nil {
		if c.opts.Logf != nil {
			c.opts.Logf("channel B: invalid swarm.posts params")
		}
		return
	}
	if c.opts.OnSwarmPosts != nil {
		c.opts.OnSwarmPosts(p)
	}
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
