package helper

import (
	"bufio"
	"context"
	"encoding/json"
	"io"
	"os"
	"os/exec"
	"path"
	"strconv"
	"strings"
	"sync"
	"time"

	"phroura/internal/proto"
)

// Preserve the distinction between an absent limit and an explicit zero.
type chatFilesRequest struct {
	proto.ChatFilesParams
	Limit json.RawMessage `json:"limit"`
}

func (p *chatFilesRequest) Validate() *proto.Error {
	if p.Limit != nil {
		if err := json.Unmarshal(p.Limit, &p.ChatFilesParams.Limit); err != nil || p.ChatFilesParams.Limit < 1 {
			return proto.Errorf(proto.CodeInvalidParams, "invalid chat files parameters")
		}
	}
	return p.ChatFilesParams.Validate()
}

func (s *serveState) chatFiles(ctx context.Context, req *proto.Request, p proto.ChatFilesParams) (any, error) {
	spec, _ := proto.LookupAgent(p.Agent)
	if !spec.ChatFiles {
		return nil, proto.Errorf(proto.CodeUnsupported, "agent file candidates are unavailable")
	}
	reply := req.Defer()
	if !s.worker(ctx, func() { reply(s.chatFileCandidates(ctx, p)) }) {
		return nil, proto.ErrClosed
	}
	return nil, nil
}

func (s *serveState) chatFileCandidates(ctx context.Context, p proto.ChatFilesParams) (proto.ChatFilesResult, error) {
	pid, reason, err := s.chatPaneAgentPID(ctx, p.Session, p.Agent)
	if err != nil {
		return proto.ChatFilesResult{}, err
	}
	result := proto.ChatFilesResult{Reason: reason}
	if reason == "" {
		cwd := path.Join(s.cli.env.ProcRoot, strconv.Itoa(pid), "cwd")
		root, err := os.Readlink(cwd)
		if err != nil || !path.IsAbs(root) {
			return proto.ChatFilesResult{}, proto.Errorf(proto.CodeInternalError, "agent working directory is unavailable")
		}
		result.Root = path.Clean(root)
		if result.Validate() != nil {
			return proto.ChatFilesResult{}, proto.Errorf(proto.CodeInternalError, "agent working directory is unavailable")
		}
		listing := s.chatFileLists.get(ctx, result.Root, func() chatFileList {
			return s.listChatFiles(ctx, result.Root)
		})
		if ctx.Err() != nil {
			return proto.ChatFilesResult{}, ctx.Err()
		}
		result.Files = rankChatFiles(listing.files, p.Query, p.EffectiveLimit())
		result.Complete = listing.complete
	}
	if result.Validate() != nil {
		return proto.ChatFilesResult{}, proto.Errorf(proto.CodeInternalError, "invalid chat files result")
	}
	return result, nil
}

type chatFileList struct {
	files    []proto.ChatFile
	complete bool
}

type chatFilesCache struct {
	mu    sync.Mutex
	roots map[string]*chatFilesCacheEntry
}

type chatFilesCacheEntry struct {
	done    chan struct{}
	listing chatFileList
	expires time.Time
}

func (c *chatFilesCache) get(ctx context.Context, root string, list func() chatFileList) chatFileList {
	c.mu.Lock()
	entry := c.roots[root]
	if entry != nil && (entry.expires.IsZero() || time.Now().Before(entry.expires)) {
		c.mu.Unlock()
		select {
		case <-entry.done:
			return entry.listing
		case <-ctx.Done():
			return chatFileList{}
		}
	}
	if c.roots == nil {
		c.roots = make(map[string]*chatFilesCacheEntry)
	}
	entry = &chatFilesCacheEntry{done: make(chan struct{})}
	c.roots[root] = entry
	c.mu.Unlock()

	listing := list()
	const ttl = proto.ChatFilesCacheMs * time.Millisecond
	c.mu.Lock()
	entry.listing = listing
	entry.expires = time.Now().Add(ttl)
	close(entry.done)
	c.mu.Unlock()
	time.AfterFunc(ttl, func() {
		c.mu.Lock()
		if c.roots[root] == entry {
			delete(c.roots, root)
		}
		c.mu.Unlock()
	})
	return listing
}

type chatFileLister struct {
	chatFileList
	limit   int
	visited int
	seen    map[string]struct{}
}

func newChatFileLister(limit int) *chatFileLister {
	return &chatFileLister{
		chatFileList: chatFileList{complete: true},
		limit:        limit,
		seen:         make(map[string]struct{}),
	}
}

func (l *chatFileLister) stopped(ctx context.Context) bool {
	if ctx.Err() != nil || l.visited >= l.limit || len(l.files) >= l.limit {
		l.complete = false
		return true
	}
	return false
}

func (l *chatFileLister) add(name string, dir bool) bool {
	if !proto.ValidChatFilePath(name, dir) {
		return false
	}
	for {
		if _, exists := l.seen[name]; exists || len(l.files) >= l.limit {
			break
		}
		l.seen[name] = struct{}{}
		l.files = append(l.files, proto.ChatFile{Path: name, Dir: dir})
		parent := strings.LastIndexByte(strings.TrimSuffix(name, "/"), '/')
		if parent < 0 {
			break
		}
		name, dir = name[:parent+1], true
	}
	return true
}

func (s *serveState) listChatFiles(ctx context.Context, root string) chatFileList {
	ctx, cancel := context.WithTimeout(ctx, proto.ChatFilesListMs*time.Millisecond)
	defer cancel()
	listing := newChatFileLister(proto.MaxChatFilesListed)
	if s.listChatGitFiles(ctx, root, listing) {
		return listing.chatFileList
	}
	// Discard output from failed Git commands and give the fallback the
	// remaining time from the same listing budget.
	listing = newChatFileLister(proto.MaxChatFilesListed)
	listing.walk(ctx, root)
	return listing.chatFileList
}

// listChatGitFiles reports whether Git supplied a complete or bounded listing.
func (s *serveState) listChatGitFiles(ctx context.Context, root string, l *chatFileLister) bool {
	g, err := s.openGitRead(ctx, root, true, "git repository lookup timed out")
	if err != nil {
		return l.stopped(ctx)
	}
	defer g.closeView()
	// A worktree that contains HOME can see the temporary configuration view
	// as untracked files. Derive its prefix relative to the requested directory.
	viewPath := canonicalWorktreePath(g.viewRoot) + "/view-"
	viewPrefix := ""
	if relative, inside := strings.CutPrefix(viewPath, strings.TrimSuffix(root, "/")+"/"); inside {
		viewPrefix = relative
	}
	gitCtx, cancel := context.WithCancel(ctx)
	defer cancel()
	flags := []string{"--no-pager", "--no-optional-locks", "-c", "core.fsmonitor=false", "-C", g.repo}
	flags = append(flags, g.readFlags...)
	// Stage mode identifies gitlinks even when the submodule is uninitialized.
	// Tags distinguish index records from untracked names containing a tab.
	cmd := exec.CommandContext(gitCtx, g.executable, append(flags, "ls-files", "-z", "--cached", "--others", "--exclude-standard", "-t", "--stage")...)
	cmd.Env = g.view.Environment(g.environment())
	output, err := cmd.StdoutPipe()
	if err != nil {
		return false
	}
	defer output.Close()
	if err := cmd.Start(); err != nil {
		return l.stopped(ctx)
	}
	stopClose := context.AfterFunc(gitCtx, func() { output.Close() })
	defer stopClose()
	readErr := l.readGitPaths(ctx, output, viewPrefix)
	if l.stopped(ctx) || readErr != io.EOF {
		cancel()
	}
	waitErr := cmd.Wait()
	return l.stopped(ctx) || (readErr == io.EOF && waitErr == nil)
}

func (l *chatFileLister) readGitPaths(ctx context.Context, output io.Reader, viewPrefix string) error {
	// Paths can exceed the protocol limit. Skip the remainder of an oversize
	// record while keeping memory bounded and resuming at the next NUL.
	reader := bufio.NewReaderSize(output, proto.MaxChatFilePathBytes+128)
	oversize := false
	for !l.stopped(ctx) {
		record, err := reader.ReadSlice(0)
		if err == bufio.ErrBufferFull {
			oversize = true
			continue
		}
		if err != nil {
			if err == io.EOF && (len(record) != 0 || oversize) {
				return io.ErrUnexpectedEOF
			}
			return err
		}
		l.visited++
		if !oversize {
			l.addGitPath(string(record[:len(record)-1]), viewPrefix)
		}
		oversize = false
	}
	return nil
}

func (l *chatFileLister) addGitPath(record, viewPrefix string) {
	tag, body, ok := strings.Cut(record, " ")
	if !ok || len(tag) != 1 {
		return
	}
	if tag == "?" {
		if viewPrefix == "" || !strings.HasPrefix(body, viewPrefix) {
			l.add(body, strings.HasSuffix(body, "/"))
		}
		return
	}
	stage, name, ok := strings.Cut(body, "\t")
	if !ok {
		return
	}
	if strings.HasPrefix(stage, "160000 ") {
		l.add(name+"/", true)
	} else {
		l.add(name, false)
	}
}

func (l *chatFileLister) walk(ctx context.Context, root string) {
	if l.stopped(ctx) {
		return
	}
	dir, err := openDirectory(root)
	if err != nil {
		l.complete = false
		return
	}
	defer dir.Close()
	l.walkDir(ctx, &fsDir{dir}, "", 1)
}

func (l *chatFileLister) walkDir(ctx context.Context, dir *fsDir, rel string, depth int) {
	for !l.stopped(ctx) {
		entries, err := dir.ReadDir(64)
		for _, entry := range entries {
			if l.stopped(ctx) {
				return
			}
			l.visited++
			name := rel + entry.Name()
			if !entry.IsDir() {
				l.add(name, false)
				continue
			}
			if entry.Name() == ".git" || !l.add(name+"/", true) {
				continue
			}
			if depth == proto.MaxChatFilesDepth {
				l.complete = false
				continue
			}
			if l.stopped(ctx) {
				return
			}
			// Open relative to the parent descriptor with O_NOFOLLOW; a
			// concurrent replacement by a symlink cannot redirect the walk.
			child, openErr := dir.OpenDir(entry.Name())
			if openErr != nil {
				l.complete = false
				continue
			}
			l.walkDir(ctx, child, name+"/", depth+1)
			child.Close()
		}
		if err != nil {
			if err != io.EOF {
				l.complete = false
			}
			break
		}
	}
	l.stopped(ctx)
}
