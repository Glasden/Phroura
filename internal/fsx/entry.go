package fsx

import (
	"context"
	"io/fs"
	"os"
	"path"
	"strings"
	"unicode"
	"unicode/utf8"
)

// ValidName reports whether name can be given to a new or renamed entry.
// It accepts at most 255 bytes of valid UTF-8, excluding empty names, ".", "..",
// slashes, NUL and control characters. It does not trim whitespace.
func ValidName(name string) bool {
	if name == "" || name == "." || name == ".." || len(name) > 255 || !utf8.ValidString(name) {
		return false
	}
	for _, r := range name {
		if r == '/' || unicode.IsControl(r) {
			return false
		}
	}
	return true
}

// entryPath validates the original base name before cleaning, as WriteFile does.
func entryPath(p string) (string, error) {
	_, name := path.Split(p)
	if name == "" || name == "." || name == ".." || strings.ContainsRune(p, '\x00') {
		return "", fs.ErrInvalid
	}
	return absolute(p)
}

// CreateFile creates an empty regular file at p, exclusively. Anything already
// at p, including a dangling symlink, is ErrExists and is left untouched.
// p must be absolute with a base name other than "." or ".."; its parent must
// exist. The server's umask narrows the requested mode 0666 at creation.
func (c *Client) CreateFile(ctx context.Context, p string) error {
	p, err := entryPath(p)
	if err != nil {
		return safeError(err)
	}
	_, err = run(ctx, c, func(s *session) (struct{}, error) {
		file, err := s.sc.OpenFile(umaskCreation+p, os.O_WRONLY|os.O_CREATE|os.O_EXCL)
		if err != nil {
			if uploadConflict(s.sc, p, err) {
				return struct{}{}, ErrExists
			}
			return struct{}{}, err
		}
		return struct{}{}, file.Close()
	})
	return safeError(err)
}

// Mkdir creates the single directory p; its parent must exist. Anything already
// at p is ErrExists. p must be absolute with a base name other than "." or "..".
// The server's umask narrows the requested mode 0777 at creation.
func (c *Client) Mkdir(ctx context.Context, p string) error {
	p, err := entryPath(p)
	if err != nil {
		return safeError(err)
	}
	_, err = run(ctx, c, func(s *session) (struct{}, error) {
		err := s.sc.Mkdir(umaskCreation + p)
		if err != nil && uploadConflict(s.sc, p, err) {
			err = ErrExists
		}
		return struct{}{}, err
	})
	return safeError(err)
}

// MkdirParents creates directory p and the missing ones above it, as
// mkdir -p does: a directory already at p is fine, anything else there is
// ErrNotDir. p must be absolute. The server's umask narrows the requested
// mode 0777 of each directory it creates, as in Mkdir; the ones that were
// there are left alone.
func (c *Client) MkdirParents(ctx context.Context, p string) error {
	if strings.ContainsRune(p, '\x00') {
		return safeError(fs.ErrInvalid)
	}
	p, err := absolute(p)
	if err != nil {
		return safeError(err)
	}
	_, err = run(ctx, c, func(s *session) (struct{}, error) {
		return struct{}{}, mkdirTree(ctx, s.sc, p, umaskCreation)
	})
	return safeError(err)
}

// Rename moves from to to without replacing an existing entry (ErrExists).
// Both paths must be absolute with base names other than "." or "..".
// The source is checked first so a missing source always returns ErrNotFound.
// There is a small window between checking the target and SFTP RENAME: servers
// that replace existing targets can overwrite an entry created in that window.
func (c *Client) Rename(ctx context.Context, from, to string) error {
	from, err := entryPath(from)
	if err != nil {
		return safeError(err)
	}
	to, err = entryPath(to)
	if err != nil {
		return safeError(err)
	}
	_, err = run(ctx, c, func(s *session) (struct{}, error) {
		if _, err := s.sc.Lstat(from); err != nil {
			return struct{}{}, err
		}
		if from == to {
			return struct{}{}, ErrExists
		}
		if _, err := s.sc.Lstat(to); err == nil {
			return struct{}{}, ErrExists
		} else if safeError(err) != ErrNotFound {
			return struct{}{}, err
		}
		err := s.sc.Rename(from, to)
		if err != nil && uploadConflict(s.sc, to, err) {
			err = ErrExists
		}
		return struct{}{}, err
	})
	return safeError(err)
}

// Chmod sets the nine permission bits of p, retaining setuid, setgid and sticky.
// A symlink at p is ErrLink; any bit in perm outside 0777 is fs.ErrInvalid.
// p must be absolute with a base name other than "." or "..".
func (c *Client) Chmod(ctx context.Context, p string, perm fs.FileMode) error {
	p, err := entryPath(p)
	if err != nil || perm & ^fs.ModePerm != 0 {
		return safeError(fs.ErrInvalid)
	}
	_, err = run(ctx, c, func(s *session) (struct{}, error) {
		fi, err := s.sc.Lstat(p)
		if err != nil {
			return struct{}{}, err
		}
		if fi.Mode()&fs.ModeSymlink != 0 {
			return struct{}{}, ErrLink
		}
		const special = fs.ModeSetuid | fs.ModeSetgid | fs.ModeSticky
		return struct{}{}, s.sc.Chmod(p, fi.Mode()&special|perm)
	})
	return safeError(err)
}
