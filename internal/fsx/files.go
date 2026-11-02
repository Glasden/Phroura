package fsx

import (
	"context"
	"errors"
	"io"
	"io/fs"
	"path"
	"strings"
	"time"
)

// ext4 and XFS directory sizes grow with entry count. 8 MiB typically covers
// hundreds of thousands of entries; reject larger directories before the SFTP
// library materializes their entire listing (it has no public paged API).
// This is a heuristic: a server may report a smaller or meaningless size.
const maxDirectorySize = 8 << 20

// Bound listings even on filesystems whose directory size is not informative.
const readDirTimeout = 10 * time.Second

type Kind int

const (
	File Kind = iota
	Dir
	Symlink
	FIFO
	Device
	Socket
	Other
)

type Info struct {
	Name       string
	Path       string
	Kind       Kind
	Size       int64
	Mode       fs.FileMode
	ModTime    time.Time
	Target     string
	TargetKind Kind
	TargetErr  error
}

func kind(mode fs.FileMode) Kind {
	switch {
	case mode.IsRegular():
		return File
	case mode.IsDir():
		return Dir
	case mode&fs.ModeSymlink != 0:
		return Symlink
	case mode&fs.ModeNamedPipe != 0:
		return FIFO
	case mode&fs.ModeDevice != 0:
		return Device
	case mode&fs.ModeSocket != 0:
		return Socket
	default:
		return Other
	}
}

func fileInfo(p string, fi fs.FileInfo) Info {
	return Info{Name: path.Base(p), Path: p, Kind: kind(fi.Mode()), Size: fi.Size(), Mode: fi.Mode(), ModTime: fi.ModTime(), TargetKind: Other}
}

func absolute(p string) (string, error) {
	if !path.IsAbs(p) {
		return p, fs.ErrInvalid
	}
	return path.Clean(p), nil
}

func linkInfo(s *session, info Info) Info {
	if info.Kind != Symlink {
		return info
	}
	var err error
	info.Target, err = s.sc.ReadLink(info.Path)
	if err == nil {
		var target fs.FileInfo
		target, err = s.sc.Stat(info.Path)
		if err == nil {
			info.TargetKind = kind(target.Mode())
		}
	}
	info.TargetErr = pathError("stat target", info.Path, err)
	return info
}

// Stat describes the entry itself, and follows its target only for a symlink.
func (c *Client) Stat(ctx context.Context, p string) (Info, error) {
	p, err := absolute(p)
	if err != nil {
		return Info{}, pathError("lstat", p, err)
	}
	info, err := run(ctx, c, func(s *session) (Info, error) {
		fi, err := s.sc.Lstat(p)
		if err != nil {
			return Info{}, err
		}
		info := linkInfo(s, fileInfo(p, fi))
		if errors.Is(info.TargetErr, ErrClosed) {
			return Info{}, ErrClosed
		}
		return info, nil
	})
	return info, pathError("lstat", p, err)
}

func (c *Client) ReadDir(ctx context.Context, dir string, limit int) ([]Info, int, error) {
	dir, err := absolute(dir)
	if err != nil {
		return nil, 0, pathError("readdir", dir, err)
	}
	if limit <= 0 {
		limit = 2000
	}
	ctx, cancel := context.WithTimeout(ctx, readDirTimeout)
	defer cancel()
	type listing struct {
		entries []Info
		total   int
	}
	list, err := run(ctx, c, func(s *session) (listing, error) {
		fi, err := s.sc.Stat(dir)
		if err != nil {
			return listing{}, err
		}
		if fi.Size() > maxDirectorySize {
			return listing{}, ErrTooLarge
		}
		all, err := s.sc.ReadDirContext(ctx, dir)
		if err != nil {
			return listing{}, err
		}
		n := min(limit, len(all))
		list := listing{entries: make([]Info, 0, n)}
		for _, fi := range all {
			if err := ctx.Err(); err != nil {
				return listing{}, err
			}
			name := fi.Name()
			// SFTP normalizes names with path.Base after filtering raw dot
			// entries. Validate again before joining or following any link.
			if name == "" || name == "." || name == ".." || strings.ContainsAny(name, "/\x00") {
				continue
			}
			list.total++
			if len(list.entries) == limit {
				continue
			}
			info := linkInfo(s, fileInfo(path.Join(dir, name), fi))
			if errors.Is(info.TargetErr, ErrClosed) {
				return listing{}, ErrClosed
			}
			list.entries = append(list.entries, info)
		}
		return list, nil
	})
	return list.entries, list.total, pathError("readdir", dir, err)
}

type ReadOptions struct {
	Max  int64 // Required, greater than zero.
	Tail bool
}

type Content struct {
	Info      Info
	Data      []byte
	Truncated bool
}

func (c *Client) ReadFile(ctx context.Context, p string, o ReadOptions) (Content, error) {
	p, err := absolute(p)
	if err == nil && o.Max <= 0 {
		err = fs.ErrInvalid
	}
	if err != nil {
		return Content{}, pathError("read", p, err)
	}
	content, err := run(ctx, c, func(s *session) (Content, error) {
		fi, err := s.sc.Stat(p)
		if err != nil {
			return Content{}, err
		}
		if !fi.Mode().IsRegular() {
			return Content{}, &NotRegularError{Kind: kind(fi.Mode())}
		}
		// A path can still be replaced by a FIFO between stat and open. The
		// caller's context deadline closes the session if that open blocks.
		f, err := s.sc.Open(p)
		if err != nil {
			return Content{}, err
		}
		defer f.Close()
		fi, err = f.Stat()
		if err != nil {
			return Content{}, err
		}
		if !fi.Mode().IsRegular() {
			return Content{}, &NotRegularError{Kind: kind(fi.Mode())}
		}
		out := Content{Info: fileInfo(p, fi)}
		if o.Tail && fi.Size() > o.Max {
			if _, err := f.Seek(fi.Size()-o.Max, io.SeekStart); err != nil {
				return Content{}, err
			}
			out.Truncated = true
		}
		// LimitReader prevents read-ahead, and incremental allocation avoids
		// allocating Max bytes for a small file with an enormous requested cap.
		out.Data, err = io.ReadAll(io.LimitReader(f, o.Max))
		if err != nil {
			return Content{}, err
		}
		if !out.Truncated && int64(len(out.Data)) == o.Max {
			var extra [1]byte
			n, err := f.Read(extra[:])
			if err != nil && err != io.EOF {
				return Content{}, err
			}
			out.Truncated = n != 0
		}
		return out, nil
	})
	return content, pathError("read", p, err)
}

// Home caches RealPath(".") for the lifetime of the current SFTP session.
func (c *Client) Home(ctx context.Context) (string, error) {
	home, err := run(ctx, c, func(s *session) (string, error) {
		s.homeMu.Lock()
		defer s.homeMu.Unlock()
		if s.home != "" {
			return s.home, nil
		}
		home, err := s.sc.RealPath(".")
		if err != nil {
			return "", err
		}
		home, err = absolute(home)
		if err == nil {
			s.home = home
		}
		return home, err
	})
	return home, pathError("realpath", ".", err)
}
