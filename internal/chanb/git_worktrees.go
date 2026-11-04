package chanb

import (
	"context"

	"phroura/internal/proto"
)

// GitWorktrees 查询工作区及其改动；返回路径是不可信的服务器数据。
// 调用期限至少取 CallTimeout；取消会重启共用的 serve 连接。
func (c *Client) GitWorktrees(ctx context.Context, p proto.GitWorktreesParams) (proto.GitWorktreesResult, error) {
	var r proto.GitWorktreesResult
	if err := p.Validate(); err != nil {
		return r, err
	}
	conn, err := c.current()
	if err == nil {
		err = call(ctx, conn, proto.MethodGitWorktrees, p, &r)
	}
	return r, err
}
