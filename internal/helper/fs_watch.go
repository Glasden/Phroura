package helper

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path"
	"sort"
	"strings"
	"sync"
	"time"

	"phroura/internal/proto"
)

const maxFSWatches = 32
const maxFSItems = 20000
const maxFSPathBytes = 512 << 10
const fsSetupTimeout = 5 * time.Second

var errWatchLimit = errors.New("filesystem watch limit exceeded")
var errWatchEnded = errors.New("filesystem watch root ended")

type fileWatch struct {
	cancel context.CancelFunc
	done   chan struct{}
}
type watchBackend interface {
	mode() string
	close()
	read() ([]string, bool, error)
}

func (s *serveState) watch(ctx context.Context, req *proto.Request, p proto.FSWatchParams) (any, error) {
	started := time.Now()
	s.pruneWatches()
	if len(s.watches) >= maxFSWatches {
		return nil, proto.Errorf(proto.CodeTooLarge, "too many filesystem watches")
	}
	p.Path = path.Clean(p.Path)
	if p.Ignore == nil {
		p.Ignore = []string{".git", ".phroura", "node_modules", "dist"}
	}
	info, err := os.Lstat(p.Path)
	if err != nil || !info.IsDir() {
		return nil, proto.Errorf(proto.CodeNotFound, "watch directory does not exist")
	}
	backend, err := newWatchBackend(ctx, p, gitViewRoot(s.cli.env))
	if err != nil {
		return nil, err
	}
	var baseline map[string]string
	if backend.mode() == "poll" {
		baselineCtx, cancel := context.WithDeadline(ctx, started.Add(fsSetupTimeout))
		baseline, err = s.pollFiles(baselineCtx, p)
		cancel()
		if errors.Is(err, context.DeadlineExceeded) && ctx.Err() == nil && p.IsRecursive() && findGitRoot(p.Path) != "" {
			err = nil
			baseline = nil
		}
		if err != nil {
			backend.close()
			if errors.Is(err, errWatchLimit) || errors.Is(err, context.DeadlineExceeded) {
				return nil, proto.Errorf(proto.CodeTooLarge, "filesystem poll exceeds limit")
			}
			return nil, proto.Errorf(proto.CodeInternalError, "filesystem poll setup failed")
		}
	}
	s.nextWatch++
	id := fmt.Sprintf("w_%d", s.nextWatch)
	ctx, cancel := context.WithCancel(ctx)
	done := make(chan struct{})
	var finishOnce sync.Once
	finish := func() { finishOnce.Do(func() { close(done) }) }
	if s.watches == nil {
		s.watches = map[string]*fileWatch{}
	}
	s.watches[id] = &fileWatch{cancel: cancel, done: done}
	ready := make(chan struct{})
	req.AfterReply(func() { close(ready) })
	if !s.worker(ctx, func() {
		defer cancel()
		defer finish()
		defer backend.close()
		select {
		case <-ctx.Done():
			return
		case <-ready:
		}
		s.watchLoop(ctx, req, id, p, backend, baseline, info, finish)
	}) {
		backend.close()
		cancel()
		finish()
		delete(s.watches, id)
		return nil, proto.ErrClosed
	}
	return proto.FSWatchResult{WatchID: id, Mode: backend.mode()}, nil
}
func ignoredPath(name string, ignore []string) bool {
	for _, part := range strings.Split(name, "/") {
		for _, skip := range ignore {
			if part == skip {
				return true
			}
		}
	}
	return false
}

// watchViewPath compares real paths so a symlinked HOME still identifies
// the view root, even before serve creates it.
func watchViewPath(watched, viewRoot string) (relative string, inside bool) {
	if !path.IsAbs(viewRoot) {
		return "", false
	}
	home, err := spawnRealDir(path.Dir(path.Dir(path.Dir(viewRoot))))
	if err != nil {
		return "", false
	}
	watched, err = spawnRealDir(watched)
	if err != nil {
		return "", false
	}
	viewRoot = path.Join(home, ".phroura", "run", "gitview")
	relative, contains := strings.CutPrefix(viewRoot, strings.TrimSuffix(watched, "/")+"/")
	if contains {
		return relative, false
	}
	return "", watched == viewRoot || strings.HasPrefix(watched, viewRoot+"/")
}

func isWatchViewPath(relative, viewPath string) bool {
	return viewPath != "" && (relative == viewPath || strings.HasPrefix(relative, viewPath+"/"))
}

// Pruning is handler-only; workers only close their done channel.
func (s *serveState) pruneWatches() {
	for id, w := range s.watches {
		select {
		case <-w.done:
			delete(s.watches, id)
		default:
		}
	}
}
func walkDirectory(ctx context.Context, root string, ignore []string, recursive bool, visit func(string, os.FileInfo, *os.Root) error) error {
	info, err := os.Lstat(root)
	if err != nil {
		return err
	}
	if !info.IsDir() {
		return errWatchEnded
	}
	tree, err := os.OpenRoot(root)
	if err != nil {
		return err
	}
	defer tree.Close()
	pinned, err := tree.Stat(".")
	if err != nil || !os.SameFile(info, pinned) {
		return errWatchEnded
	}
	var walk func(*os.Root, string, os.FileInfo) error
	walk = func(dir *os.Root, relative string, info os.FileInfo) error {
		if err := ctx.Err(); err != nil {
			return err
		}
		if err := visit(relative, info, dir); err != nil {
			if errors.Is(err, fs.SkipDir) {
				return nil
			}
			return err
		}
		stream, err := dir.Open(".")
		if err != nil {
			return err
		}
		defer stream.Close()
		for {
			if err := ctx.Err(); err != nil {
				return err
			}
			entries, readErr := stream.ReadDir(256)
			for _, entry := range entries {
				if err := ctx.Err(); err != nil {
					return err
				}
				next := path.Join(relative, entry.Name())
				if ignoredPath(next, ignore) {
					continue
				}
				info, err := dir.Lstat(entry.Name())
				if os.IsNotExist(err) {
					continue
				}
				if err != nil {
					return err
				}
				if recursive && info.Mode()&os.ModeSymlink != 0 {
					continue
				}
				if recursive && info.IsDir() {
					child, err := openCleanupRoot(dir, entry.Name())
					// A subdirectory this user may not read cannot be watched
					// or listed: leave it out rather than fail the whole tree.
					if os.IsNotExist(err) || os.IsPermission(err) {
						continue
					}
					if err != nil {
						return err
					}
					err = walk(child, next, info)
					child.Close()
					if err != nil {
						return err
					}
				} else if err := visit(next, info, nil); err != nil {
					return err
				}
			}
			if errors.Is(readErr, io.EOF) {
				return nil
			}
			if readErr != nil {
				return readErr
			}
		}
	}
	return walk(tree, "", info)
}
func (s *serveState) pollFiles(ctx context.Context, p proto.FSWatchParams) (map[string]string, error) {
	result := map[string]string{}
	root := ""
	if p.IsRecursive() {
		root = findGitRoot(p.Path)
	}
	if root != "" {
		git, err := newServeGitRunner(s.cli.env, root)
		if err == nil {
			git, err = git.openRead(ctx, false, "git repository lookup timed out")
			if err != nil {
				return nil, err
			}
			defer git.closeView()
			out, err := git.run(ctx, "status", "--porcelain=v1", "-z", "--untracked-files=all", "--ignore-submodules=dirty", "--", p.Path)
			if err != nil {
				return nil, err
			}
			for _, file := range parseGitStatus(out) {
				if err := ctx.Err(); err != nil {
					return nil, err
				}
				if file.Status == "?" && git.view.IsTemporaryPath(file.Path) {
					continue
				}
				full := path.Join(root, file.Path)
				relative := strings.TrimPrefix(full, strings.TrimSuffix(p.Path, "/")+"/")
				if relative == full || ignoredPath(relative, p.Ignore) {
					continue
				}
				result[relative] = file.Status
				if info, err := os.Lstat(full); err == nil {
					result[relative] += fmt.Sprintf(":%d:%d:%d", info.ModTime().UnixNano(), info.Size(), info.Mode())
				}
			}
			return result, nil
		}
	}
	viewPath, _ := watchViewPath(p.Path, gitViewRoot(s.cli.env))
	err := walkDirectory(ctx, p.Path, p.Ignore, p.IsRecursive(), func(relative string, info os.FileInfo, _ *os.Root) error {
		if isWatchViewPath(relative, viewPath) {
			if p.IsRecursive() && info.IsDir() {
				return fs.SkipDir
			}
			return nil
		}
		if relative != "" {
			if len(result) >= maxFSItems {
				return errWatchLimit
			}
			result[relative] = fmt.Sprintf("%d:%d:%d", info.ModTime().UnixNano(), info.Size(), info.Mode())
			if !p.IsRecursive() && info.IsDir() {
				// Entry changes inside a child alter its size and mtime. Those
				// are outside a shallow watch; compare mode and identity only.
				result[relative] = fmt.Sprintf("%d:%s", info.Mode(), watchDirectoryIdentity(info))
			}
		}
		return nil
	})
	return result, err
}

type fsEventBatch struct {
	paths               map[string]bool
	bytes, encodedBytes int
	overflow            bool
}

func (b *fsEventBatch) add(names []string, overflow bool, ignore []string) {
	if b.paths == nil {
		b.paths = map[string]bool{}
	}
	b.overflow = b.overflow || overflow
	for _, name := range names {
		if name == "" || ignoredPath(name, ignore) || b.paths[name] {
			continue
		}
		encoded, _ := json.Marshal(name)
		if len(b.paths) >= 1000 || b.bytes+len(name) > maxFSPathBytes || b.encodedBytes+len(encoded)+1 > proto.MaxMessageSize-(4<<10) {
			b.overflow = true
			continue
		}
		b.paths[name] = true
		b.bytes += len(name)
		b.encodedBytes += len(encoded) + 1
	}
}
func (b *fsEventBatch) event(id string, ended bool) proto.FSChangedParams {
	names := make([]string, 0, len(b.paths))
	for name := range b.paths {
		names = append(names, name)
	}
	sort.Strings(names)
	return proto.FSChangedParams{WatchID: id, Paths: names, Overflow: b.overflow || ended, Ended: ended}
}
func (s *serveState) notifyFS(ctx context.Context, notify func(string, any) error, event proto.FSChangedParams) bool {
	err := notify(proto.NotifyFSChanged, event)
	if err == nil {
		return true
	}
	if ctx.Err() != nil || errors.Is(err, proto.ErrClosed) {
		return false
	}
	// Keep the watch alive after a single oversized or otherwise rejected event.
	event.Paths = []string{}
	event.Overflow = true
	if err = notify(proto.NotifyFSChanged, event); err != nil {
		if ctx.Err() != nil || errors.Is(err, proto.ErrClosed) {
			return false
		}
		s.diagnostic("filesystem notification failed")
	}
	return true
}
func (s *serveState) watchLoop(ctx context.Context, req *proto.Request, id string, p proto.FSWatchParams, b watchBackend, previous map[string]string, rootInfo os.FileInfo, finish func()) {
	ticker := time.NewTicker(25 * time.Millisecond)
	defer ticker.Stop()
	batch := fsEventBatch{}
	var deadline time.Time
	lastPoll := time.Now()
	poll := b.mode() == "poll"
	add := func(names []string, overflow bool) {
		batch.add(names, overflow, p.Ignore)
		if len(names) > 0 || overflow {
			deadline = time.Now().Add(time.Duration(p.Debounce()) * time.Millisecond)
		}
	}
	end := func() { b.close(); finish(); s.notifyFS(ctx, req.Notify, batch.event(id, true)) }
	if poll && previous == nil {
		add(nil, true)
	}
	for {
		select {
		case <-ctx.Done():
			return
		case now := <-ticker.C:
			current, err := os.Lstat(p.Path)
			if os.IsNotExist(err) || err == nil && (!current.IsDir() || !os.SameFile(rootInfo, current)) {
				end()
				return
			}
			if !poll {
				names, over, err := b.read()
				add(names, over)
				if errors.Is(err, errWatchEnded) {
					end()
					return
				}
				if err != nil {
					s.diagnostic("filesystem watch switched to polling")
					b.close()
					poll = true
					previous, err = s.pollFiles(ctx, p)
					if errors.Is(err, errWatchLimit) {
						end()
						return
					}
					add(nil, true)
				}
			} else if now.Sub(lastPoll) >= 2*time.Second {
				next, err := s.pollFiles(ctx, p)
				if errors.Is(err, errWatchLimit) || os.IsNotExist(err) {
					end()
					return
				}
				if err == nil {
					// Add incrementally: a large repository must not allocate an unbounded
					// temporary event before the batch's byte and count limits are applied.
					changed := false
					for name, value := range next {
						if previous[name] != value {
							batch.add([]string{name}, false, p.Ignore)
							changed = true
						}
					}
					for name := range previous {
						if _, ok := next[name]; !ok {
							batch.add([]string{name}, false, p.Ignore)
							changed = true
						}
					}
					previous = next
					if changed {
						deadline = now.Add(time.Duration(p.Debounce()) * time.Millisecond)
					}
				} else {
					s.diagnostic("filesystem poll failed")
					add(nil, true)
				}
				lastPoll = now
			}
			if !deadline.IsZero() && !now.Before(deadline) {
				if !s.notifyFS(ctx, req.Notify, batch.event(id, false)) {
					return
				}
				batch = fsEventBatch{}
				deadline = time.Time{}
			}
		}
	}
}
