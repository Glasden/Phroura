package chanb

import (
	"context"
	"phroura/internal/proto"
)

// GitIgnored 查询这一层被忽略的条目；返回名字是不可信的服务器数据。
// 调用期限至少取 CallTimeout；取消会重启共用的 serve 连接。
func (c *Client) GitIgnored(ctx context.Context, p proto.GitIgnoredParams) (proto.GitIgnoredResult, error) {
	var r proto.GitIgnoredResult
	if err := p.Validate(); err != nil {
		return r, err
	}
	conn, err := c.current()
	if err == nil {
		err = call(ctx, conn, proto.MethodGitIgnored, p, &r)
	}
	return r, err
}
