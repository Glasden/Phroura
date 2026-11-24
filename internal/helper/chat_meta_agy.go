package helper

import (
	"context"
	"encoding/hex"
	"io"
	"os"
	"path"
	"strconv"
	"strings"
	"time"

	"phroura/internal/proto"
)

type chatServeMetaReader interface {
	ChatServeMeta(record string, f *os.File) func(context.Context, *serveState, string) *proto.ChatMeta
}

const chatMetaInterval = 2 * time.Second

type chatMetaPoll struct {
	read  func(context.Context, *serveState, string) *proto.ChatMeta
	next  time.Time
	timer *time.Timer
}

func (p *chatMetaPoll) refresh(ctx context.Context, s *serveState, session string, reset bool) (*proto.ChatMeta, bool) {
	if p.read == nil || !reset && time.Now().Before(p.next) {
		return nil, false
	}
	p.next = time.Now().Add(chatMetaInterval)
	if p.timer == nil {
		p.timer = time.NewTimer(time.Until(p.next))
	} else {
		p.timer.Reset(time.Until(p.next))
	}
	return p.read(ctx, s, session), true
}

func (p *chatMetaPoll) tick() <-chan time.Time {
	if p.timer == nil {
		return nil
	}
	return p.timer.C
}

func (p *chatMetaPoll) stop() {
	if p.timer != nil {
		p.timer.Stop()
	}
}

func (a agyAgent) ChatServeMeta(record string, f *os.File) func(context.Context, *serveState, string) *proto.ChatMeta {
	spec, _ := proto.LookupAgent(a.Kind())
	root := spec.TranscriptRoot(record)
	id, mainPath := a.ChatConversation(record)
	if root == "" || !mainPath {
		return nil
	}
	var main bool
	index := sessionCache{files: make(map[string]sessionCacheEntry)}
	var git chatMetaGitHead
	return func(ctx context.Context, s *serveState, session string) *proto.ChatMeta {
		// Child records share the path layout. Like sessions.list, identify
		// the main conversation from the first record's explicit user input.
		if !main {
			var head [128]byte
			n, _ := f.ReadAt(head[:], 0)
			main = agyUserPrefix.Match(head[:n])
			if !main {
				return nil
			}
		}
		cwd := a.chatPaneCWD(ctx, s, session, record)
		if cwd == "" {
			cwd = agySessionWorkspace(ctx, root, id, &index)
		}
		if _, ok := proto.ChatMetaOf(cwd, ""); !ok {
			return nil
		}
		value, ok := proto.ChatMetaOf(cwd, git.branch(cwd))
		if !ok {
			return nil
		}
		return &value
	}
}

func (a agyAgent) chatPaneCWD(ctx context.Context, s *serveState, session, record string) string {
	env := s.cli.env
	if session == "" || env.ProcRoot == "" {
		return ""
	}
	captureCtx, cancel := context.WithTimeout(ctx, agentScreenTimeout)
	defer cancel()
	pane, err := s.captureChatReadyPane(captureCtx, session, false)
	if err != nil {
		return ""
	}
	// Copy mode still leaves the process in the foreground of its PTY.
	pane.inMode = false
	pid, _, err := chatReadyForeground(env.ProcRoot, pane, a.Kind())
	if err != nil || pid == 0 {
		return ""
	}
	root, id := agyPresence(captureCtx, env, pid, false)
	if agyTranscript(root, id) != record {
		return ""
	}
	cwd, _ := os.Readlink(path.Join(env.ProcRoot, strconv.Itoa(pid), "cwd"))
	return cwd
}

const chatGitFileLimit = 4 << 10

type chatMetaGitHead struct {
	cwd, name, value string
	info             os.FileInfo
}

func (h *chatMetaGitHead) branch(cwd string) string {
	if root := findGitRoot(cwd); root != "" {
		if name := chatGitHeadPath(root); name != "" {
			return h.read(cwd, name)
		}
	}
	*h = chatMetaGitHead{}
	return ""
}

func chatGitHeadPath(root string) string {
	marker := path.Join(root, ".git")
	info, err := os.Lstat(marker)
	if err != nil {
		return ""
	}
	if info.IsDir() {
		return path.Join(marker, "HEAD")
	}
	f, _, err := openChatGitFile(marker)
	if err != nil {
		return ""
	}
	line, err := readChatGitLine(f)
	f.Close()
	dir, ok := strings.CutPrefix(line, "gitdir: ")
	if err != nil || !ok || dir == "" || strings.ContainsAny(dir, "\x00\r\n") {
		return ""
	}
	if !path.IsAbs(dir) {
		dir = path.Join(root, dir)
	}
	return path.Join(dir, "HEAD")
}

func openChatGitFile(name string) (*os.File, os.FileInfo, error) {
	lstat, err := os.Lstat(name)
	if err != nil {
		return nil, nil, err
	}
	if !lstat.Mode().IsRegular() || lstat.Size() > chatGitFileLimit {
		return nil, nil, os.ErrInvalid
	}
	f, err := openRegularFile(name)
	if err != nil {
		return nil, nil, err
	}
	info, err := f.Stat()
	if err != nil || !os.SameFile(lstat, info) || info.Size() > chatGitFileLimit {
		f.Close()
		return nil, nil, os.ErrInvalid
	}
	return f, info, nil
}

func readChatGitLine(f *os.File) (string, error) {
	raw, err := io.ReadAll(io.LimitReader(f, chatGitFileLimit))
	line := string(raw)
	if text, ok := strings.CutSuffix(line, "\n"); ok {
		line = strings.TrimSuffix(text, "\r")
	}
	return line, err
}

func (h *chatMetaGitHead) read(cwd, name string) string {
	f, info, err := openChatGitFile(name)
	if err != nil {
		*h = chatMetaGitHead{}
		return ""
	}
	defer f.Close()
	if h.cwd == cwd && h.name == name && h.info != nil && os.SameFile(h.info, info) &&
		h.info.Size() == info.Size() && h.info.ModTime().Equal(info.ModTime()) {
		return h.value
	}
	line, err := readChatGitLine(f)
	if err != nil {
		*h = chatMetaGitHead{}
		return ""
	}
	value, branch := strings.CutPrefix(line, "ref: refs/heads/")
	if !branch {
		value = ""
		if len(line) == 40 || len(line) == 64 {
			if _, err := hex.DecodeString(line); err == nil {
				value = "HEAD"
			}
		}
	}
	*h = chatMetaGitHead{cwd: cwd, name: name, value: value, info: info}
	return value
}
