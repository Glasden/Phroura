package chanb

import (
	"context"

	"phroura/internal/proto"
)

// PresetsSet publishes compiled settings as soon as serve has answered hello.
func (c *Client) PresetsSet(ctx context.Context, p proto.PresetsSetParams) (proto.PresetsSetResult, error) {
	conn, err := c.afterHello()
	if err != nil {
		return proto.PresetsSetResult{}, err
	}
	var result proto.PresetsSetResult
	err = call(ctx, conn, proto.MethodPresetsSet, p, &result)
	return result, err
}

func (c *Client) TmuxLastInput(ctx context.Context, p proto.TmuxLastInputParams) (proto.TmuxLastInputResult, error) {
	return spawnCall[proto.TmuxLastInputResult](ctx, c, proto.MethodTmuxLastInput, p)
}

// TmuxNoteInput reports typing in a session (§6.31). Its timeout gives the
// report up without restarting serve (callNoClose).
func (c *Client) TmuxNoteInput(ctx context.Context, p proto.TmuxNoteInputParams) error {
	conn, err := c.current()
	if err != nil {
		return err
	}
	return callNoClose(ctx, conn, proto.MethodTmuxNoteInput, p)
}

func (c *Client) SpawnsOffer(ctx context.Context, p proto.SpawnsOfferParams) (proto.SpawnsOfferResult, error) {
	return spawnCall[proto.SpawnsOfferResult](ctx, c, proto.MethodSpawnsOffer, p)
}

// SpawnsWait is a long poll. It may take the rest of the card's ten-minute lifetime.
func (c *Client) SpawnsWait(ctx context.Context, p proto.SpawnsWaitParams) (proto.SpawnsOfferResult, error) {
	return spawnCall[proto.SpawnsOfferResult](ctx, c, proto.MethodSpawnsWait, p)
}

func (c *Client) SpawnsDecide(ctx context.Context, p proto.SpawnsDecideParams) (proto.SpawnsDecideResult, error) {
	return spawnCall[proto.SpawnsDecideResult](ctx, c, proto.MethodSpawnsDecide, p)
}

func spawnCall[R any](ctx context.Context, c *Client, method string, params any) (R, error) {
	var result R
	conn, err := c.current()
	if err == nil {
		err = call(ctx, conn, method, params, &result)
	}
	return result, err
}
