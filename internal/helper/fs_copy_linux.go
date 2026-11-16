//go:build linux

package helper

import (
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"path"
	"runtime"
	"strings"
	"syscall"
	"unsafe"

	"phroura/internal/proto"
)

type fsCopy struct {
	fsRemoval
	reportedBytes int64
	buffer        []byte
	to            *fsDir
	// toID is the destination directory's identity: a source directory that
	// turns out to be it is not gone into (it was moved in during the job).
	toID       fsFileID
	toKnown    bool
	diagnostic func(string)
}

func (s *serveState) executeFSCopy(j *fsJob, notify func(proto.FSJob)) proto.FSJob {
	cfg := s.fsConfig.defaults()
	start := cfg.now()
	ctx, cancel := context.WithTimeout(j.ctx, cfg.timeout)
	defer cancel()
	w := fsCopy{fsRemoval: fsRemoval{ctx: ctx, cfg: cfg, event: proto.FSJob{Job: j.id, Op: j.p.Op}, notify: notify, last: start}, to: j.to, diagnostic: s.diagnostic}
	if info, err := j.to.Stat(); err == nil {
		w.toID, w.toKnown = fsDirectoryIdentity(info)
	}
	for i, item := range j.p.Items {
		if ctx.Err() != nil {
			break
		}
		w.item(item, j.p.Suffix, fmt.Sprintf(".phroura-copy-%s-%d", j.id, i+1), j.p.To)
	}
	w.event.State = proto.FSJobDone
	if w.event.Failed > 0 {
		w.event.State = proto.FSJobFailed
	}
	if errors.Is(ctx.Err(), context.DeadlineExceeded) {
		w.event.State, w.event.Reason = proto.FSJobFailed, proto.FSJobTimeout
	} else if ctx.Err() != nil {
		w.event.State = proto.FSJobCanceled
	}
	w.event.ElapsedMs = max(1, cfg.now().Sub(start).Milliseconds())
	return w.event
}

// Start from the held destination descriptor, including when its path was a
// symlink. Do not reopen the destination by its spelling during the job.
func fsCopyAncestors(ctx context.Context, to *fsDir) (fsProtected, error) {
	dir, err := to.openDir(".", fsOPath)
	if err != nil {
		return nil, err
	}
	defer func() { dir.Close() }()
	result := make(fsProtected)
	for {
		if ctx.Err() != nil {
			return nil, ctx.Err()
		}
		info, err := dir.Stat()
		if err != nil {
			return nil, err
		}
		id, ok := fsDirectoryIdentity(info)
		if !ok {
			return nil, os.ErrInvalid
		}
		if _, seen := result[id]; seen {
			return nil, os.ErrInvalid
		}
		result[id] = struct{}{}
		parent, err := dir.openDir("..", fsOPath)
		if err != nil {
			return nil, err
		}
		above, err := parent.Stat()
		if err != nil {
			parent.Close()
			return nil, err
		}
		if os.SameFile(info, above) {
			parent.Close()
			return result, nil
		}
		dir.Close()
		dir = parent
	}
}

func (w *fsCopy) failCopy(absolute string, err error) bool {
	if w.ctx.Err() != nil {
		return false
	}
	reason := fsErrorReason(err)
	if errors.Is(err, syscall.ENOSPC) || errors.Is(err, syscall.EDQUOT) {
		reason = proto.FSFailSpace
	}
	if errors.Is(err, errFSChanged) || errors.Is(err, os.ErrNotExist) {
		reason = proto.FSFailChanged
	}
	return w.fail(absolute, reason)
}

func fsCopyName(base, kind string, n int) string {
	if n == 0 {
		return base
	}
	ext := ""
	if kind == proto.FSKindFile {
		ext = path.Ext(base)
		if ext == base {
			ext = ""
		} // .env has no extension.
	}
	return strings.TrimSuffix(base, ext) + fmt.Sprintf("-%d", n) + ext
}

func (w *fsCopy) candidate(base, kind string, suffix bool, start int) (string, int, error) {
	limit := 0
	if suffix {
		limit = 1000
	}
	for n := start; n <= limit; n++ {
		if w.ctx.Err() != nil {
			return "", n, w.ctx.Err()
		}
		name := fsCopyName(base, kind, n)
		_, err := w.to.Lstat(name)
		if errors.Is(err, os.ErrNotExist) {
			return name, n, nil
		}
		if err != nil {
			return "", n, err
		}
	}
	return "", limit, syscall.EEXIST
}

func (w *fsCopy) item(item proto.FSItem, suffix bool, temp, destination string) {
	parent, err := fsOpenParent(w.ctx, item.Path)
	if err != nil {
		w.failCopy(item.Path, err)
		return
	}
	defer parent.Close()
	source := path.Base(item.Path)
	info, err := parent.Lstat(source)
	if err != nil {
		w.failCopy(item.Path, err)
		return
	}
	if fsKind(info) != item.Kind {
		w.fail(item.Path, proto.FSFailChanged)
		return
	}
	if !info.IsDir() && !info.Mode().IsRegular() && info.Mode()&os.ModeSymlink == 0 {
		w.fail(item.Path, proto.FSFailSpecial)
		return
	}
	if info.IsDir() {
		id, ok := fsDirectoryIdentity(info)
		if !ok {
			w.fail(item.Path, proto.FSFailIO)
			return
		}
		ancestors, err := fsCopyAncestors(w.ctx, w.to)
		if err != nil {
			w.failCopy(item.Path, err)
			return
		}
		if _, inside := ancestors[id]; inside {
			w.fail(item.Path, proto.FSFailInside)
			return
		}
	}
	final, n, err := w.candidate(source, item.Kind, suffix, 0)
	if err != nil {
		w.targetError(item.Path, err)
		return
	}
	// Only clean a temporary name that this item actually created. A preexisting
	// name (including a stale directory from an earlier serve) belongs to nobody
	// in this job and is never removed. made is the inode this item created
	// under the temporary name: cleanup and publishing act on that inode only,
	// so something else moved to the name meanwhile is neither removed nor
	// published as the copy.
	var made os.FileInfo
	defer func() {
		if made != nil {
			if err := fsCopyCleanup(w.to, temp, made); err != nil {
				w.diagnostic("fs copy temporary cleanup failed")
			}
		}
	}()
	if !w.entry(parent, source, item.Path, w.to, temp, info, nil, true, &made) {
		return
	}
	for {
		if w.ctx.Err() != nil {
			return
		}
		current, err := w.to.Lstat(temp)
		if err != nil || made == nil || !os.SameFile(made, current) {
			// Not what was made: it is not ours to publish or to remove.
			made = nil
			w.fail(item.Path, proto.FSFailChanged)
			return
		}
		rename := w.cfg.renameNoReplace
		if rename == nil {
			rename = fsRenameNoReplace
		}
		err = rename(w.to, temp, final)
		if err == nil {
			made = nil
			if len(w.event.Made) < 20 {
				w.event.Made = append(w.event.Made, path.Join(destination, final))
			}
			return
		}
		if errors.Is(err, syscall.EEXIST) && suffix {
			final, n, err = w.candidate(source, item.Kind, true, n+1)
			if err == nil {
				continue
			}
		}
		w.targetError(item.Path, err)
		return
	}
}

func (w *fsCopy) targetError(absolute string, err error) {
	if errors.Is(err, syscall.EEXIST) {
		w.fail(absolute, proto.FSFailExists)
	} else {
		w.failCopy(absolute, err)
	}
}

// Every source and destination name is a single component relative to pinned
// parents. device is the selected source directory's filesystem, never to's.
func (w *fsCopy) entry(src *fsDir, name, absolute string, dst *fsDir, target string, info, device os.FileInfo, top bool, made *os.FileInfo) bool {
	if w.ctx.Err() != nil {
		return false
	}
	if w.cfg.beforeUse != nil {
		w.cfg.beforeUse(absolute)
	}
	if w.ctx.Err() != nil {
		return false
	}
	switch {
	case info.IsDir():
		dir, err := src.OpenDir(name)
		if err != nil {
			return w.sourceOpenError(src, name, absolute, info, err)
		}
		defer dir.Close()
		opened, err := dir.Stat()
		if err != nil {
			return w.failCopy(absolute, err)
		}
		if !os.SameFile(info, opened) {
			return w.failCopy(absolute, errFSChanged)
		}
		if device != nil && !w.cfg.sameDevice(device, opened) {
			return w.fail(absolute, proto.FSFailMount)
		}
		if device == nil {
			device = opened
		}
		// The destination itself, moved into the source after the job began:
		// going into it would copy the copy being made.
		if id, ok := fsDirectoryIdentity(opened); ok && w.toKnown && id == w.toID {
			return w.fail(absolute, proto.FSFailInside)
		}
		if err := syscall.Mkdirat(int(dst.Fd()), target, 0700); err != nil {
			return w.failCopy(absolute, err)
		}
		runtime.KeepAlive(dst)
		// mkdirat gives no descriptor: the name is bound to an inode by the
		// lstat after it, and opened only as that inode.
		created, err := dst.Lstat(target)
		if err != nil {
			return w.failCopy(absolute, err)
		}
		*made = created
		out, err := fsCopyWritableDir(dst, target, created)
		if err != nil {
			return w.failCopy(absolute, err)
		}
		defer out.Close()
		// mkdir is subject to umask; copying must work even with umask 0777.
		if err := out.Chmod(0700); err != nil {
			return w.failCopy(absolute, err)
		}
		for {
			if w.ctx.Err() != nil {
				return false
			}
			names, readErr := dir.Readdirnames(128)
			for _, child := range names {
				if w.ctx.Err() != nil {
					return false
				}
				childPath := path.Join(absolute, child)
				childInfo, err := dir.Lstat(child)
				if err != nil {
					return w.failCopy(childPath, err)
				}
				var childMade os.FileInfo
				if !w.entry(dir, child, childPath, out, child, childInfo, device, false, &childMade) {
					return false
				}
			}
			if readErr != nil {
				if !errors.Is(readErr, io.EOF) {
					return w.failCopy(absolute, readErr)
				}
				break
			}
		}
		if err := fsCopyMetadata(out.File, info); err != nil {
			return w.failCopy(absolute, err)
		}
	case info.Mode().IsRegular():
		fd, err := syscall.Openat(int(src.Fd()), name, syscall.O_RDONLY|syscall.O_NONBLOCK|syscall.O_NOFOLLOW|syscall.O_CLOEXEC, 0)
		runtime.KeepAlive(src)
		if err != nil {
			return w.sourceOpenError(src, name, absolute, info, err)
		}
		in := os.NewFile(uintptr(fd), name)
		defer in.Close()
		opened, err := in.Stat()
		if err != nil {
			return w.failCopy(absolute, err)
		}
		if !opened.Mode().IsRegular() || !os.SameFile(info, opened) {
			return w.failCopy(absolute, errFSChanged)
		}
		fd, err = syscall.Openat(int(dst.Fd()), target, syscall.O_WRONLY|syscall.O_CREAT|syscall.O_EXCL|syscall.O_NOFOLLOW|syscall.O_CLOEXEC, 0600)
		runtime.KeepAlive(dst)
		if err != nil {
			return w.failCopy(absolute, err)
		}
		out := os.NewFile(uintptr(fd), target)
		defer out.Close()
		created, err := out.Stat()
		if err != nil {
			return w.failCopy(absolute, err)
		}
		*made = created
		if w.buffer == nil {
			w.buffer = make([]byte, 128*1024)
		}
		buf := w.buffer
		for {
			if w.ctx.Err() != nil {
				return false
			}
			n, readErr := in.Read(buf)
			if n > 0 {
				written, writeErr := out.Write(buf[:n])
				w.event.Bytes += int64(written)
				w.progressCopy(false)
				if writeErr != nil {
					return w.failCopy(absolute, writeErr)
				}
				if written != n {
					return w.failCopy(absolute, io.ErrShortWrite)
				}
				if w.cfg.copyBlock != nil {
					w.cfg.copyBlock()
				}
			}
			if readErr != nil {
				if !errors.Is(readErr, io.EOF) {
					return w.failCopy(absolute, readErr)
				}
				break
			}
		}
		if w.ctx.Err() != nil {
			return false
		}
		if err := fsCopyMetadata(out, info); err != nil {
			return w.failCopy(absolute, err)
		}
		// Surface delayed filesystem errors before publishing the item.
		if err := out.Close(); err != nil {
			return w.failCopy(absolute, err)
		}
	case info.Mode()&os.ModeSymlink != 0:
		link, err := fsReadlinkAt(src, name)
		if err != nil {
			return w.failCopy(absolute, err)
		}
		current, err := src.Lstat(name)
		if err != nil {
			return w.failCopy(absolute, err)
		}
		if !os.SameFile(info, current) || current.Mode()&os.ModeSymlink == 0 {
			return w.failCopy(absolute, errFSChanged)
		}
		if err := fsSymlinkAt(link, dst, target); err != nil {
			return w.failCopy(absolute, err)
		}
		created, err := dst.Lstat(target)
		if err != nil {
			return w.failCopy(absolute, err)
		}
		*made = created
		if err := fsCopyTimes(dst.Fd(), target, info, 0x100 /* AT_SYMLINK_NOFOLLOW */); err != nil {
			return w.failCopy(absolute, err)
		}
	default:
		if top {
			return w.fail(absolute, proto.FSFailSpecial)
		}
		w.event.Skipped++
		return true
	}
	w.progressCopy(true)
	return true
}

func (w *fsCopy) sourceOpenError(src *fsDir, name, absolute string, info os.FileInfo, openErr error) bool {
	current, err := src.Lstat(name)
	if errors.Is(err, os.ErrNotExist) || err == nil && (!os.SameFile(info, current) || fsKind(info) != fsKind(current)) {
		return w.failCopy(absolute, errFSChanged)
	}
	return w.failCopy(absolute, openErr)
}

func (w *fsCopy) progressCopy(entry bool) {
	if entry {
		w.event.Entries++
	}
	now := w.cfg.now()
	if (w.event.Entries != w.reported || w.event.Bytes != w.reportedBytes) && now.Sub(w.last) >= w.cfg.interval {
		if w.notify != nil {
			w.notify(proto.FSJob{Job: w.event.Job, Op: w.event.Op, State: proto.FSJobRunning, Entries: w.event.Entries, Bytes: w.event.Bytes})
		}
		w.last, w.reported, w.reportedBytes = now, w.event.Entries, w.event.Bytes
	}
}

func fsCopyMetadata(out *os.File, info os.FileInfo) error {
	if err := out.Chmod(info.Mode().Perm()); err != nil {
		return err
	}
	return fsCopyTimes(out.Fd(), "", info, 0)
}

// Linux accepts a NULL pathname with utimensat to address the open fd. This
// preserves nanoseconds, unlike syscall.Futimes's microsecond timeval API.
func fsCopyTimes(fd uintptr, name string, info os.FileInfo, flags uintptr) error {
	stamp := syscall.Timespec{Sec: info.ModTime().Unix(), Nsec: int64(info.ModTime().Nanosecond())}
	times := [2]syscall.Timespec{stamp, stamp}
	var p *byte
	var err error
	if name != "" {
		p, err = syscall.BytePtrFromString(name)
		if err != nil {
			return err
		}
	}
	_, _, errno := syscall.Syscall6(syscall.SYS_UTIMENSAT, fd, uintptr(unsafe.Pointer(p)), uintptr(unsafe.Pointer(&times[0])), flags, 0, 0)
	runtime.KeepAlive(p)
	if errno != 0 {
		return errno
	}
	return nil
}

func fsReadlinkAt(dir *fsDir, name string) (string, error) {
	p, err := syscall.BytePtrFromString(name)
	if err != nil {
		return "", err
	}
	for size := 256; ; size *= 2 {
		buf := make([]byte, size)
		n, _, errno := syscall.Syscall6(syscall.SYS_READLINKAT, dir.Fd(), uintptr(unsafe.Pointer(p)), uintptr(unsafe.Pointer(&buf[0])), uintptr(len(buf)), 0, 0)
		runtime.KeepAlive(dir)
		runtime.KeepAlive(p)
		if errno != 0 {
			return "", errno
		}
		if n < uintptr(len(buf)) {
			return string(buf[:int(n)]), nil
		}
	}
}

func fsSymlinkAt(link string, dir *fsDir, name string) error {
	p, err := syscall.BytePtrFromString(name)
	if err != nil {
		return err
	}
	target, err := syscall.BytePtrFromString(link)
	if err != nil {
		return err
	}
	_, _, errno := syscall.Syscall(syscall.SYS_SYMLINKAT, uintptr(unsafe.Pointer(target)), dir.Fd(), uintptr(unsafe.Pointer(p)))
	runtime.KeepAlive(dir)
	runtime.KeepAlive(target)
	runtime.KeepAlive(p)
	if errno != 0 {
		return errno
	}
	return nil
}

// Numbers from Linux's architecture syscall tables (arm64 uses asm-generic).
// The frozen syscall package omits SYS_RENAMEAT2 on amd64.
func fsRenameAt2(dir *fsDir, old, new string) error {
	var number uintptr
	switch runtime.GOARCH {
	case "amd64":
		number = 316
	case "arm64":
		number = 276
	default:
		return syscall.ENOSYS
	}
	a, err := syscall.BytePtrFromString(old)
	if err != nil {
		return err
	}
	b, err := syscall.BytePtrFromString(new)
	if err != nil {
		return err
	}
	_, _, errno := syscall.Syscall6(number, dir.Fd(), uintptr(unsafe.Pointer(a)), dir.Fd(), uintptr(unsafe.Pointer(b)), 1 /* RENAME_NOREPLACE */, 0)
	runtime.KeepAlive(dir)
	runtime.KeepAlive(a)
	runtime.KeepAlive(b)
	if errno != 0 {
		return errno
	}
	return nil
}

func fsRenameNoReplace(dir *fsDir, old, new string) error {
	return fsRenameFallback(dir, old, new, fsRenameAt2(dir, old, new))
}

func fsRenameFallback(dir *fsDir, old, new string, err error) error {
	if !errors.Is(err, syscall.EINVAL) && !errors.Is(err, syscall.ENOSYS) {
		return err
	}
	if _, err := dir.Lstat(new); err == nil {
		return syscall.EEXIST
	} else if !errors.Is(err, os.ErrNotExist) {
		return err
	}
	// Documented small race window on filesystems without RENAME_NOREPLACE.
	err = syscall.Renameat(int(dir.Fd()), old, int(dir.Fd()), new)
	runtime.KeepAlive(dir)
	return err
}

// A completed child directory may already have mode 000 when a later child
// fails. Pin the inode with O_PATH before chmod through procfs; this changes
// only the pinned temporary directory and never follows a replaced name.
func fsCopyWritableDir(parent *fsDir, name string, expected os.FileInfo) (*fsDir, error) {
	pinned, err := parent.openDir(name, fsOPath)
	if err != nil {
		return nil, err
	}
	defer pinned.Close()
	if expected != nil {
		current, err := pinned.Stat()
		if err != nil {
			return nil, err
		}
		if !os.SameFile(expected, current) {
			return nil, errFSChanged
		}
	}
	if err := os.Chmod(fmt.Sprintf("/proc/self/fd/%d", pinned.Fd()), 0700); err != nil {
		return nil, err
	}
	return pinned.OpenDir(".")
}

// fsCopyCleanup removes the temporary copy at name while it still is the
// inode made: what another process moved to the name is left alone.
func fsCopyCleanup(parent *fsDir, name string, made os.FileInfo) error {
	return fsCopyCleanupAt(parent, name, nil, made)
}

func fsCopyCleanupAt(parent *fsDir, name string, device, expected os.FileInfo) error {
	info, err := parent.Lstat(name)
	if errors.Is(err, os.ErrNotExist) {
		return nil
	}
	if err != nil {
		return err
	}
	if expected != nil && !os.SameFile(expected, info) {
		return errFSChanged
	}
	if info.IsDir() {
		if device != nil && !fsSameDevice(device, info) {
			return syscall.EBUSY
		}
		if device == nil {
			device = info
		}
		dir, err := fsCopyWritableDir(parent, name, info)
		if err != nil {
			return err
		}
		defer dir.Close()
		opened, err := dir.Stat()
		if err != nil {
			return err
		}
		if !os.SameFile(info, opened) {
			return errFSChanged
		}
		for {
			names, readErr := dir.Readdirnames(128)
			for _, child := range names {
				if err := fsCopyCleanupAt(dir, child, device, nil); err != nil {
					return err
				}
			}
			if readErr != nil {
				if !errors.Is(readErr, io.EOF) {
					return readErr
				}
				break
			}
		}
	}
	current, err := parent.Lstat(name)
	if err != nil {
		return err
	}
	if !os.SameFile(info, current) || fsKind(info) != fsKind(current) {
		return errFSChanged
	}
	return parent.Remove(name, info.IsDir())
}
