package chanb

import (
	"context"

	"phroura/internal/proto"
)

// GitWorktrees 查询工作区及其改动；返回路径是不可信的服务器数据。
// serve 不让它排队（§6.8）：请求写出去以后超时或取消，只放弃这一次的回复，
// 不关连接、不重启 serve；连请求都写不出去时照旧重启。
func (c *Client) GitWorktrees(ctx context.Context, p proto.GitWorktreesParams) (proto.GitWorktreesResult, error) {
	var r proto.GitWorktreesResult
	if err := p.Validate(); err != nil {
		return r, err
	}
	conn, err := c.current()
	if err == nil {
		err = callUnqueued(ctx, conn, proto.MethodGitWorktrees, p, &r)
	}
	return r, err
}
