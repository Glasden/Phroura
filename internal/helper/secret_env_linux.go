package helper

import (
	"bytes"
	"context"
	"errors"
	"io"
	"os"
	"path"
	"strings"
	"syscall"

	"phroura/internal/proto"
)

var (
	errSecretEnvType = proto.Errorf(proto.CodeUnsupported, "env file must be a regular file")
	errSecretEnvRead = proto.Errorf(proto.CodeInternalError, "could not read env file")
	errSecretEnvSave = proto.Errorf(proto.CodeInternalError, "could not write env file")
	errSecretEnvBusy = proto.Errorf(proto.CodeBusy, "env file changed during write")
)

func (s *serveState) inspectSecretEnv(ctx context.Context, p proto.SecretEnvInspectParams) (any, error) {
	var data []byte
	var info os.FileInfo
	dir, err := fsOpenDirectory(path.Dir(p.Path))
	if err == nil {
		data, info, err = readSecretEnvFile(dir, path.Base(p.Path))
		dir.Close()
		if err != nil {
			return nil, err
		}
	} else if !errors.Is(err, os.ErrNotExist) {
		return nil, errSecretEnvRead
	}
	result := proto.SecretEnvInspectResult{Exists: info != nil, Present: presentSecretEnvNames(data, p.Names)}
	result.Git = s.inspectSecretEnvGit(ctx, p.Path)
	return result, nil
}

func (s *serveState) inspectSecretEnvGit(ctx context.Context, file string) string {
	if s.envGitReads.Add(1) > maxGitReads {
		s.envGitReads.Add(-1)
		return ""
	}
	state := make(chan string, 1)
	// A blocked filesystem lookup can outlast the request's deadline. Keep
	// the probe counted until it returns, even when the reply has gone out.
	if !s.worker(ctx, func() {
		defer s.envGitReads.Add(-1)
		state <- s.secretEnvGit(ctx, file)
	}) {
		s.envGitReads.Add(-1)
		return ""
	}
	select {
	case <-ctx.Done():
	case git := <-state:
		if ctx.Err() == nil {
			return git
		}
	}
	return ""
}

func (s *serveState) secretEnvGit(ctx context.Context, file string) string {
	dir := path.Dir(file)
	for {
		if ctx.Err() != nil {
			return ""
		}
		info, err := os.Stat(dir)
		if err == nil && info.IsDir() {
			break
		}
		if !errors.Is(err, os.ErrNotExist) || dir == "/" {
			return ""
		}
		dir = path.Dir(dir)
	}
	g, err := newServeGitRunner(s.cli.env, dir)
	if err != nil || ctx.Err() != nil {
		return ""
	}
	g, err = g.openRead(ctx, true, "git repository lookup timed out")
	if err != nil {
		return ""
	}
	defer g.closeView()
	rel := strings.TrimPrefix(file, strings.TrimSuffix(dir, "/")+"/")
	query := "./" + rel
	out, err := g.run(ctx, "ls-files", "--cached", "-z", "--", query)
	if err != nil {
		return ""
	}
	for name := range bytes.SplitSeq(out, []byte{0}) {
		if string(name) == rel {
			return proto.SecretEnvTracked
		}
	}
	// The literal index lookup already settled tracking. Skip check-ignore's
	// index lookup, which can match the argument as a pathspec pattern.
	ignored, err := g.pathIgnored(ctx, dir, query, "--no-index")
	if err != nil {
		return ""
	}
	if ignored {
		return proto.SecretEnvIgnored
	}
	return proto.SecretEnvUntracked
}

func readSecretEnvFile(dir *fsDir, name string) ([]byte, os.FileInfo, error) {
	// Pin and check the leaf before opening it for I/O, even if another
	// process replaces the name with a symlink or device.
	fd, err := syscall.Openat(int(dir.Fd()), name, fsOPath|syscall.O_NOFOLLOW|syscall.O_CLOEXEC, 0)
	if errors.Is(err, os.ErrNotExist) {
		return nil, nil, nil
	}
	if err != nil {
		return nil, nil, errSecretEnvRead
	}
	pinned := os.NewFile(uintptr(fd), name)
	defer pinned.Close()
	info, err := pinned.Stat()
	if err != nil {
		return nil, nil, errSecretEnvRead
	}
	if !info.Mode().IsRegular() {
		return nil, nil, errSecretEnvType
	}
	if info.Size() > proto.MaxSecretEnvFile {
		return nil, nil, errSecretEnvTooLarge
	}
	f, err := os.Open(fdPath(pinned))
	if err != nil {
		return nil, nil, errSecretEnvRead
	}
	defer f.Close()
	data, err := io.ReadAll(io.LimitReader(f, proto.MaxSecretEnvFile+1))
	if err != nil {
		return nil, nil, errSecretEnvRead
	}
	if len(data) > proto.MaxSecretEnvFile {
		return nil, nil, errSecretEnvTooLarge
	}
	return data, info, nil
}

func (s *serveState) writeSecretEnv(p proto.SecretEnvWriteParams) (any, error) {
	s.secretEnvMu.Lock()
	defer s.secretEnvMu.Unlock()
	parent, name := path.Dir(p.Path), path.Base(p.Path)
	dir, err := fsOpenDirectory(parent)
	var data []byte
	var info os.FileInfo
	if err == nil {
		defer dir.Close()
		data, info, err = readSecretEnvFile(dir, name)
		if err != nil {
			return nil, err
		}
	} else if !errors.Is(err, os.ErrNotExist) {
		return nil, errSecretEnvRead
	}
	merged, err := mergeSecretEnv(data, p.Set, p.Keep)
	if err != nil {
		return nil, err
	}
	if dir == nil {
		dir, err = makeSecretEnvDir(parent)
		if err != nil {
			return nil, errSecretEnvSave
		}
		defer dir.Close()
	}
	if err := replaceSecretEnvFile(dir, p.Path, merged, info, nil); err != nil {
		return nil, err
	}
	return proto.SecretEnvWriteResult{Path: p.Path, Created: info == nil}, nil
}

func makeSecretEnvDir(dir string) (*fsDir, error) {
	opened, err := fsOpenDirectory(dir)
	if !errors.Is(err, os.ErrNotExist) || dir == "/" {
		return opened, err
	}
	parent, err := makeSecretEnvDir(path.Dir(dir))
	if err != nil {
		return nil, err
	}
	defer parent.Close()
	name := path.Base(dir)
	if err := syscall.Mkdirat(int(parent.Fd()), name, 0700); err != nil {
		if errors.Is(err, os.ErrExist) {
			return fsOpenDirectory(path.Join(fdPath(parent.File), name))
		}
		return nil, err
	}
	// O_PATH works regardless of umask. Chmod the opened directory rather
	// than its name, which could be replaced with a symbolic link.
	opened, err = parent.openDir(name, fsOPath)
	if err != nil {
		return nil, err
	}
	if err := os.Chmod(fdPath(opened.File), 0700); err != nil {
		opened.Close()
		return nil, err
	}
	return opened, nil
}

func replaceSecretEnvFile(dir *fsDir, target string, data []byte, original os.FileInfo, beforeRename func()) error {
	f, err := createPrivateTemp(dir.File)
	if err != nil {
		return errSecretEnvSave
	}
	defer syscall.Unlinkat(int(dir.Fd()), f.Name())
	if err = f.Chmod(0600); err == nil {
		_, err = f.Write(data)
	}
	if err == nil {
		err = f.Sync()
	}
	if closeErr := f.Close(); err == nil {
		err = closeErr
	}
	if err != nil {
		return errSecretEnvSave
	}
	if beforeRename != nil {
		beforeRename()
	}
	// A parent symlink can be retargeted while the temporary file is open.
	// Check the named parent as well as the leaf in the pinned directory.
	opened, err := dir.Stat()
	if err != nil {
		return errSecretEnvSave
	}
	currentParent, err := os.Stat(path.Dir(target))
	if errors.Is(err, os.ErrNotExist) || errors.Is(err, syscall.ENOTDIR) || err == nil && !os.SameFile(opened, currentParent) {
		return errSecretEnvBusy
	}
	if err != nil {
		return errSecretEnvSave
	}
	name := path.Base(target)
	if original == nil {
		return publishNewSecretEnvFile(dir, f.Name(), name)
	}
	current, err := os.Lstat(path.Join(fdPath(dir.File), name))
	switch {
	case errors.Is(err, os.ErrNotExist):
		return errSecretEnvBusy
	case err != nil:
		return errSecretEnvSave
	case !os.SameFile(original, current) || original.Size() != current.Size() || !original.ModTime().Equal(current.ModTime()):
		return errSecretEnvBusy
	}
	if err := syscall.Renameat(int(dir.Fd()), f.Name(), int(dir.Fd()), name); err != nil {
		return errSecretEnvSave
	}
	return nil
}

func publishNewSecretEnvFile(dir *fsDir, temp, name string) error {
	err := fsRenameAt2(dir, temp, name)
	if errors.Is(err, syscall.ENOSYS) || errors.Is(err, syscall.EINVAL) || errors.Is(err, syscall.EOPNOTSUPP) {
		// Linking an already synced file also fails if the destination exists.
		// The caller removes the temporary name after either operation.
		parent := fdPath(dir.File)
		err = os.Link(path.Join(parent, temp), path.Join(parent, name))
	}
	if errors.Is(err, os.ErrExist) {
		return errSecretEnvBusy
	}
	if err != nil {
		return errSecretEnvSave
	}
	return nil
}
