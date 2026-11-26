package helper

import (
	"context"
	"encoding/binary"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path"
	"strings"
	"syscall"

	"phroura/internal/proto"
)

type inotifyWatch struct {
	fd           int
	p            proto.FSWatchParams
	dirs         map[int]string
	polling      bool
	ctx          context.Context
	viewPath     string
	hideViewRoot bool
}

var inotifyAddWatch = syscall.InotifyAddWatch

func watchDirectoryIdentity(info os.FileInfo) string {
	if stat, ok := info.Sys().(*syscall.Stat_t); ok {
		return fmt.Sprintf("%d:%d", stat.Dev, stat.Ino)
	}
	return ""
}

func newWatchBackend(ctx context.Context, p proto.FSWatchParams, viewRoots ...string) (watchBackend, error) {
	fd, err := syscall.InotifyInit1(syscall.IN_NONBLOCK | syscall.IN_CLOEXEC)
	if err != nil {
		return nil, proto.Errorf(proto.CodeUnsupported, "inotify is unavailable")
	}
	w := &inotifyWatch{fd: fd, p: p, ctx: ctx, dirs: map[int]string{}}
	if p.IsRecursive() && len(viewRoots) > 0 {
		w.viewPath, w.hideViewRoot = watchViewPath(p.Path, viewRoots[0])
	}
	if err = w.addTree(""); err != nil {
		w.close()
		if errors.Is(err, syscall.ENOSPC) || errors.Is(err, errWatchLimit) && findGitRoot(p.Path) != "" {
			w.polling = true
			return w, nil
		}
		if errors.Is(err, errWatchLimit) {
			return nil, proto.Errorf(proto.CodeTooLarge, "filesystem watch setup exceeds limit")
		}
		return nil, proto.Errorf(proto.CodeInternalError, "filesystem watch setup failed")
	}
	return w, nil
}
func (w *inotifyWatch) isViewPath(relative string) bool {
	return w.hideViewRoot || isWatchViewPath(relative, w.viewPath)
}

func (w *inotifyWatch) mode() string {
	if w.polling {
		return "poll"
	}
	return "inotify"
}
func (w *inotifyWatch) close() {
	if w.fd >= 0 {
		syscall.Close(w.fd)
		w.fd = -1
	}
}
func (w *inotifyWatch) addTree(relative string) error {
	ctx, cancel := context.WithTimeout(w.ctx, fsSetupTimeout)
	defer cancel()
	seen := map[int]bool{}
	directories := 0
	err := walkDirectory(ctx, path.Join(w.p.Path, relative), w.p.Ignore, true, func(name string, info os.FileInfo, dir *os.Root) error {
		if !info.IsDir() {
			return nil
		}
		fullRelative := path.Join(relative, name)
		if fullRelative == "." {
			fullRelative = ""
		}
		if fullRelative != "" && w.isViewPath(fullRelative) {
			return fs.SkipDir
		}
		directories++
		if directories > maxFSItems || len(w.dirs) > maxFSItems {
			return errWatchLimit
		}
		// Register the pinned directory, not a name whose parents can be swapped
		// for symlinks between the traversal and inotify_add_watch.
		pinned, err := dir.Open(".")
		if err != nil {
			return err
		}
		wd, err := inotifyAddWatch(w.fd, fdPath(pinned)+"/.", syscall.IN_CREATE|syscall.IN_DELETE|syscall.IN_MODIFY|syscall.IN_ATTRIB|syscall.IN_MOVED_FROM|syscall.IN_MOVED_TO|syscall.IN_DELETE_SELF|syscall.IN_MOVE_SELF|syscall.IN_ONLYDIR|syscall.IN_DONT_FOLLOW)
		pinned.Close()
		if err != nil {
			return err
		}
		w.dirs[wd] = fullRelative
		seen[wd] = true
		if len(w.dirs) > maxFSItems {
			return errWatchLimit
		}
		if !w.p.IsRecursive() {
			return fs.SkipDir
		}
		return nil
	})
	if errors.Is(err, context.DeadlineExceeded) {
		return errWatchLimit
	}
	if err == nil && relative == "" {
		// Overflow can hide deletions and moves as well as new directories.
		for wd := range w.dirs {
			if !seen[wd] {
				syscall.InotifyRmWatch(w.fd, uint32(wd))
				delete(w.dirs, wd)
			}
		}
	}
	return err
}

// handleEvents is also used by tests to reproduce kernel queue overflows.
func (w *inotifyWatch) handleEvents(buffer []byte) ([]string, bool, error) {
	var names []string
	overflow := false
	pathBytes := 0
	for offset := 0; offset+16 <= len(buffer); {
		wd := int(int32(binary.NativeEndian.Uint32(buffer[offset:])))
		mask := binary.NativeEndian.Uint32(buffer[offset+4:])
		size := int(binary.NativeEndian.Uint32(buffer[offset+12:]))
		if size > len(buffer)-offset-16 {
			return names, true, nil
		}
		name := strings.TrimRight(string(buffer[offset+16:offset+16+size]), "\x00")
		offset += 16 + size
		if mask&syscall.IN_Q_OVERFLOW != 0 {
			overflow = true
			if err := w.addTree(""); err != nil {
				return names, true, err
			}
			continue
		}
		base, known := w.dirs[wd]
		if known && base == "" && mask&(syscall.IN_DELETE_SELF|syscall.IN_MOVE_SELF|syscall.IN_IGNORED) != 0 {
			return names, true, errWatchEnded
		}
		if mask&syscall.IN_IGNORED != 0 {
			delete(w.dirs, wd)
			continue
		}
		if !known {
			continue
		}
		relative := path.Join(base, name)
		if relative == "." {
			relative = ""
		}
		if w.isViewPath(relative) || ignoredPath(relative, w.p.Ignore) {
			continue
		}
		if relative != "" && len(names) < 1000 && pathBytes+len(relative) <= maxFSPathBytes {
			names = append(names, relative)
			pathBytes += len(relative)
		} else {
			overflow = true
		}
		if mask&syscall.IN_ISDIR != 0 && mask&(syscall.IN_MOVED_FROM|syscall.IN_DELETE) != 0 {
			for child, dir := range w.dirs {
				if dir == relative || strings.HasPrefix(dir, relative+"/") {
					syscall.InotifyRmWatch(w.fd, uint32(child))
					delete(w.dirs, child)
				}
			}
		}
		if w.p.IsRecursive() && mask&syscall.IN_ISDIR != 0 && mask&(syscall.IN_CREATE|syscall.IN_MOVED_TO) != 0 {
			overflow = true
			if err := w.addTree(relative); err != nil && !os.IsNotExist(err) {
				return names, true, err
			}
		}
	}
	return names, overflow, nil
}
func (w *inotifyWatch) read() ([]string, bool, error) {
	batch := fsEventBatch{}
	buffer := make([]byte, 64<<10)
	// A hot tree must not postpone cancellation indefinitely.
	for range 16 {
		n, err := syscall.Read(w.fd, buffer)
		if errors.Is(err, syscall.EAGAIN) {
			event := batch.event("", false)
			return event.Paths, event.Overflow, nil
		}
		if errors.Is(err, syscall.EINTR) {
			continue
		}
		if err != nil {
			return nil, true, err
		}
		if n == 0 {
			break
		}
		names, overflow, err := w.handleEvents(buffer[:n])
		batch.add(names, overflow, w.p.Ignore)
		if err != nil {
			event := batch.event("", false)
			return event.Paths, true, err
		}
	}
	event := batch.event("", false)
	return event.Paths, true, nil
}
