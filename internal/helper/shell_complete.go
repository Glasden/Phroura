package helper

import (
	"bufio"
	"cmp"
	"context"
	"encoding/json"
	"os"
	"path"
	"slices"
	"strings"
	"sync"
	"time"
	"unicode"
	"unicode/utf8"

	"phroura/internal/proto"
)

// Distinguish a missing optional limit from an explicit zero or null.
type shellCompleteRequest struct {
	proto.ShellCompleteParams
	Text  *string         `json:"text"`
	Limit json.RawMessage `json:"limit"`
}

func (p *shellCompleteRequest) Validate() *proto.Error {
	if p.Text == nil || p.Limit != nil && (json.Unmarshal(p.Limit, &p.ShellCompleteParams.Limit) != nil || p.ShellCompleteParams.Limit < 1) {
		return proto.Errorf(proto.CodeInvalidParams, "invalid shell completion parameters")
	}
	p.ShellCompleteParams.Text = *p.Text
	return p.ShellCompleteParams.Validate()
}

func (s *serveState) shellComplete(ctx context.Context, req *proto.Request, p proto.ShellCompleteParams) (any, error) {
	// Include runs already accepted on this connection, even when their
	// history appends are still waiting for another serve's file lock.
	s.shell.mu.Lock()
	historyDone := s.shell.historyDone
	s.shell.mu.Unlock()
	reply := req.Defer()
	if !s.worker(ctx, func() {
		cwd, dir, reason, err := s.shellCWD(ctx, p.Session, p.Agent)
		if err != nil || reason != "" {
			reply(proto.ShellCompleteResult{Reason: reason}, err)
			return
		}
		dir.Close()
		if historyDone != nil {
			select {
			case <-historyDone:
			case <-ctx.Done():
				return
			}
		}
		reply(s.shellCompletions(ctx, p, cwd), nil)
	}) {
		return nil, proto.ErrClosed
	}
	return nil, nil
}

func (s *serveState) shellCompletions(ctx context.Context, p proto.ShellCompleteParams, cwd string) proto.ShellCompleteResult {
	var shellPath string
	result := proto.ShellCompleteResult{CWD: cwd, Env: proto.ShellEnvServe}
	if env := s.loginEnv.Load(); env != nil {
		shellPath, result.Env = shellEnvValue(env.values, "PATH"), env.source
	} else {
		shellPath = s.cli.env.getenv("PATH")
	}
	limit := p.EffectiveLimit()
	word := strings.TrimLeftFunc(p.Text, unicode.IsSpace)
	if word != "" && !strings.ContainsFunc(word, unicode.IsSpace) {
		for _, name := range s.shellPaths.get(ctx, shellPath) {
			if strings.HasPrefix(name, word) {
				result.Commands = append(result.Commands, name)
				if len(result.Commands) == limit {
					break
				}
			}
		}
	}
	history := s.shellHistoryMatches(ctx, shellHistoryKey(cwd), p.Text, limit)
	// The limit is an upper bound. Escaped command strings and arrays of
	// rune positions can otherwise put a valid completion over 1 MiB.
	base, _ := json.Marshal(result)
	budget := proto.MaxMessageSize - len(base) - 1024
	for _, row := range history {
		data, _ := json.Marshal(row)
		budget -= len(data) + 1
		if budget < 0 {
			break
		}
		result.History = append(result.History, row)
	}
	return result
}

type shellHistoryEntry struct {
	Dir     string    `json:"dir"`
	Command string    `json:"command"`
	At      time.Time `json:"at"`
}

func shellHistoryKey(cwd string) string {
	for dir, depth := cwd, 0; depth < 64; depth++ {
		if info, err := os.Lstat(path.Join(dir, ".git")); err == nil && (info.IsDir() || info.Mode().IsRegular()) {
			return dir
		}
		parent := path.Dir(dir)
		if parent == dir {
			break
		}
		dir = parent
	}
	return cwd
}

type rankedShellHistory struct {
	proto.ShellHistoryMatch
	at time.Time
}

func (s *serveState) shellHistoryMatches(ctx context.Context, key, text string, limit int) []proto.ShellHistoryMatch {
	dir, file, err := s.openShellHistory(ctx, false)
	if err != nil {
		return nil
	}
	defer dir.Close()
	defer file.Close()

	query := []rune(text)
	for i, r := range query {
		query[i] = foldChatFileRune(r)
	}
	positions := make([]int, 0, len(query))
	reader := bufio.NewReaderSize(file, 128<<10)
	var prefixes, other []rankedShellHistory
	for ctx.Err() == nil {
		line, err := reader.ReadSlice('\n')
		if err == bufio.ErrBufferFull {
			for err == bufio.ErrBufferFull && ctx.Err() == nil {
				_, err = reader.ReadSlice('\n')
			}
			if err == nil {
				continue
			}
			break
		}
		var entry shellHistoryEntry
		if utf8.Valid(line) && json.Unmarshal(line, &entry) == nil && entry.Dir == key && !entry.At.IsZero() &&
			len(entry.Command) <= proto.MaxShellCommandBytes && strings.TrimSpace(entry.Command) != "" {
			positions = shellMatchPositions(entry.Command, query, positions[:0])
			if len(positions) == len(query) {
				if len(query) == 0 || positions[len(query)-1] == len(query)-1 {
					prefixes = insertShellHistory(prefixes, entry, positions, limit)
				} else {
					other = insertShellHistory(other, entry, positions, limit)
				}
			}
		}
		if err != nil {
			break
		}
	}
	result := make([]proto.ShellHistoryMatch, 0, limit)
	for _, group := range [][]rankedShellHistory{prefixes, other} {
		for _, row := range group {
			if len(result) == limit {
				return result
			}
			result = append(result, row.ShellHistoryMatch)
		}
	}
	return result
}

func shellMatchPositions(command string, query []rune, positions []int) []int {
	index := 0
	for _, r := range command {
		if len(positions) == len(query) {
			break
		}
		if foldChatFileRune(r) == query[len(positions)] {
			positions = append(positions, index)
		}
		index++
	}
	return positions
}

func insertShellHistory(rows []rankedShellHistory, entry shellHistoryEntry, positions []int, limit int) []rankedShellHistory {
	if len(rows) == limit && entry.At.Before(rows[len(rows)-1].at) {
		return rows
	}
	for i, row := range rows {
		if row.Command == entry.Command {
			if entry.At.Before(row.at) {
				return rows
			}
			rows = slices.Delete(rows, i, i+1)
			break
		}
	}
	i, _ := slices.BinarySearchFunc(rows, entry.At, func(row rankedShellHistory, at time.Time) int {
		return at.Compare(row.at)
	})
	if len(rows) == limit {
		rows = rows[:limit-1]
	}
	return slices.Insert(rows, i, rankedShellHistory{
		ShellHistoryMatch: proto.ShellHistoryMatch{Command: entry.Command, Match: slices.Clone(positions)},
		at:                entry.At,
	})
}

const (
	shellPathTTL      = 30 * time.Second
	shellPathTimeout  = time.Second
	shellPathMaxNames = 20_000
)

type shellPathCache struct {
	mu       sync.Mutex
	entries  map[string]*shellPathEntry
	scanning map[shellPathDirectory]bool
	list     func(context.Context, string, map[string]bool, func(string)) // tests can simulate a blocked filesystem
}

type shellPathDirectory struct {
	value, dir string
}

type shellPathEntry struct {
	done    chan struct{}
	expires time.Time
	names   []string
}

// An unset expiry means one scan is currently collecting the result.
func (e *shellPathEntry) usable(now time.Time) bool {
	return e.expires.IsZero() || now.Before(e.expires)
}

func (c *shellPathCache) get(ctx context.Context, value string) []string {
	c.mu.Lock()
	entry := c.entries[value]
	now := time.Now()
	if entry != nil && entry.usable(now) {
		c.mu.Unlock()
		select {
		case <-entry.done:
			return entry.names
		case <-ctx.Done():
			return nil
		}
	}
	entry = &shellPathEntry{done: make(chan struct{})}
	if c.entries == nil {
		c.entries = make(map[string]*shellPathEntry)
	}
	for key, cached := range c.entries {
		if !cached.usable(now) {
			delete(c.entries, key)
		}
	}
	c.entries[value] = entry
	c.mu.Unlock()

	scanCtx, cancel := context.WithTimeout(ctx, shellPathTimeout)
	defer cancel()
	var progressMu sync.Mutex
	var progress []string
	scanned := make(chan struct{})
	go func() {
		defer close(scanned)
		names := make(map[string]bool)
		for dir := range strings.SplitSeq(value, ":") {
			if scanCtx.Err() != nil || len(names) == shellPathMaxNames {
				return
			}
			if path.IsAbs(dir) {
				c.listDirectory(scanCtx, shellPathDirectory{value, dir}, names, func(name string) {
					progressMu.Lock()
					defer progressMu.Unlock()
					if scanCtx.Err() == nil {
						progress = append(progress, name)
					}
				})
			}
		}
	}()
	select {
	case <-scanned:
	case <-scanCtx.Done():
	}
	progressMu.Lock()
	names := slices.Clone(progress)
	progressMu.Unlock()
	slices.SortFunc(names, compareShellExecutable)
	c.mu.Lock()
	entry.names, entry.expires = names, time.Now().Add(shellPathTTL)
	close(entry.done)
	c.mu.Unlock()
	return names
}

func (c *shellPathCache) listDirectory(ctx context.Context, directory shellPathDirectory, names map[string]bool, found func(string)) {
	c.mu.Lock()
	// An expired scan can still be stuck in a syscall. Refresh the other
	// directories without starting another filesystem call on this one.
	if ctx.Err() != nil || c.scanning[directory] {
		c.mu.Unlock()
		return
	}
	if c.scanning == nil {
		c.scanning = make(map[shellPathDirectory]bool)
	}
	c.scanning[directory] = true
	c.mu.Unlock()
	defer func() {
		c.mu.Lock()
		delete(c.scanning, directory)
		c.mu.Unlock()
	}()
	list := c.list
	if list == nil {
		list = listShellExecutables
	}
	list(ctx, directory.dir, names, found)
}

func compareShellExecutable(a, b string) int {
	if order := cmp.Compare(utf8.RuneCountInString(a), utf8.RuneCountInString(b)); order != 0 {
		return order
	}
	return cmp.Compare(a, b)
}

func listShellExecutables(ctx context.Context, dir string, names map[string]bool, found func(string)) {
	file, err := openDirectory(dir)
	if err != nil {
		return
	}
	defer file.Close()
	// Keep .. in PATH entries so symlink traversal matches exec.
	prefix := dir + "/"
	for ctx.Err() == nil && len(names) < shellPathMaxNames {
		entries, err := file.ReadDir(64)
		for _, entry := range entries {
			if ctx.Err() != nil || len(names) == shellPathMaxNames {
				return
			}
			name := entry.Name()
			if !entry.IsDir() && !names[name] && utf8.ValidString(name) &&
				!strings.ContainsFunc(name, func(r rune) bool { return unicode.IsSpace(r) || unicode.IsControl(r) }) &&
				shellCanExecute(prefix+name) {
				names[name] = true
				found(name)
			}
		}
		if err != nil {
			return
		}
	}
}
