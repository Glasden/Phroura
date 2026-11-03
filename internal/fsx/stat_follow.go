package fsx

import "context"

// StatFollow returns the final target's type and size, following symbolic links.
// Download uses the same SFTP stat before opening a regular file.
func (c *Client) StatFollow(ctx context.Context, p string) (Info, error) {
	p, err := absolute(p)
	if err != nil {
		return Info{}, pathError("stat", p, err)
	}
	info, err := run(ctx, c, func(s *session) (Info, error) {
		fi, err := s.sc.Stat(p)
		if err != nil {
			return Info{}, err
		}
		return fileInfo(p, fi), nil
	})
	return info, pathError("stat", p, err)
}
