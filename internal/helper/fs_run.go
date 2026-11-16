package helper

import (
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"path"
	"strings"
	"time"

	"phroura/internal/proto"
)

// Per-serve overrides keep timing and filesystem races deterministic in tests.
// beforeUse runs after lstat and before opening/removing an entry.
type fsRunConfig struct {
	interval, timeout time.Duration
	now               func() time.Time
	sameDevice        func(os.FileInfo, os.FileInfo) bool
	beforeUse         func(string)
	copyBlock         func()                             // after a copied block, for deterministic cancellation tests
	renameNoReplace   func(*fsDir, string, string) error // syscall override
	extraProtected    fsProtected                        // adds identities to the real home protection in tests
}

func (c fsRunConfig) defaults() fsRunConfig {
	if c.interval <= 0 {
		c.interval = 500 * time.Millisecond
	}
	if c.timeout <= 0 {
		c.timeout = proto.FSJobTimeoutSecs * time.Second
	}
	if c.now == nil {
		c.now = time.Now
	}
	if c.sameDevice == nil {
		c.sameDevice = fsSameDevice
	}
	return c
}

type fsFileID struct{ dev, ino uint64 }
type fsProtected map[fsFileID]struct{}

// Build a fresh snapshot per job; tests may add identities, never remove home.
func (s *serveState) fsProtection(ctx context.Context, home string) (fsProtected, error) {
	protected, err := fsCollectProtected(ctx, home)
	if err != nil {
		return nil, err
	}
	for id := range s.fsConfig.extraProtected {
		protected[id] = struct{}{}
	}
	return protected, nil
}

type fsJob struct {
	protected fsProtected
	to        *fsDir
	done      chan struct{}
	abandon   chan struct{}
	// started: its worker was asked for; dropped: serve ended before that,
	// and stopFSJobs released it. Both under fsMu, so that one of the two
	// releases it.
	started, dropped bool
	id               string
	p                proto.FSRunParams
	ctx              context.Context
	cancel           context.CancelFunc
}

func (s *serveState) fsRun(ctx context.Context, req *proto.Request, p proto.FSRunParams) (any, error) {
	if e := p.Validate(); e != nil {
		return nil, e
	}
	if !fsRunSupported {
		return nil, proto.Errorf(proto.CodeUnsupported, "filesystem jobs require Linux")
	}
	var protected fsProtected
	var to *fsDir
	var err error
	if p.Op == proto.FSRunCopy {
		to, err = fsOpenDirectory(p.To)
		if err != nil {
			return nil, proto.Errorf(proto.CodeNotFound, "destination directory is unavailable")
		}
	} else {
		home, err := s.cli.env.homeDir()
		// Without a trustworthy home, fail closed before registering a job.
		if err != nil || !path.IsAbs(home) {
			return nil, proto.Errorf(proto.CodeInvalidParams, "home directory is unavailable")
		}
		home = path.Clean(home)
		for _, item := range p.Items {
			if item.Path == home || strings.HasPrefix(home, item.Path+"/") {
				return nil, proto.Errorf(proto.CodeInvalidParams, "cannot remove home or its ancestors")
			}
		}
		protected, err = s.fsProtection(ctx, home)
		if err != nil {
			return nil, proto.Errorf(proto.CodeInvalidParams, "home directory is unavailable")
		}
	}
	s.fsMu.Lock()
	defer s.fsMu.Unlock()
	if len(s.fsJobs) >= proto.MaxFSJobs {
		if to != nil {
			to.Close()
		}
		return nil, proto.Errorf(proto.CodeBusy, "too many filesystem jobs")
	}
	if s.fsJobs == nil {
		s.fsJobs = make(map[string]*fsJob)
	}
	s.fsNext++
	jobCtx, cancel := context.WithCancel(ctx)
	j := &fsJob{id: fmt.Sprintf("fj_%d", s.fsNext), p: p, ctx: jobCtx, cancel: cancel, protected: protected, to: to, done: make(chan struct{}), abandon: make(chan struct{})}
	s.fsJobs[j.id] = j
	req.AfterReply(func() {
		s.fsMu.Lock()
		if j.dropped {
			s.fsMu.Unlock()
			return
		}
		j.started = true
		s.fsMu.Unlock()
		if !s.worker(ctx, func() {
			defer j.cancel()
			notify := func(event proto.FSJob) {
				s.mu.Lock()
				closed := s.closed
				s.mu.Unlock()
				if !closed && ctx.Err() == nil {
					_ = req.Notify(proto.NotifyFSJob, event)
				}
			}
			var event proto.FSJob
			if j.p.Op == proto.FSRunCopy {
				// Keep the serve worker bounded on shutdown even if kernel I/O stalls.
				result := make(chan proto.FSJob, 1)
				go func() {
					defer close(j.done)
					defer j.to.Close()
					result <- s.executeFSJob(j, notify)
				}()
				select {
				case event = <-result:
				case <-j.abandon:
					s.fsMu.Lock()
					delete(s.fsJobs, j.id)
					s.fsMu.Unlock()
					return
				}
			} else {
				defer close(j.done)
				event = s.executeFSJob(j, notify)
			}
			s.fsMu.Lock()
			// Complete the job under the same lock as cancellation. A cancellation
			// accepted after the walk finished still determines the terminal state.
			if j.ctx.Err() != nil && event.Reason != proto.FSJobTimeout {
				event.State = proto.FSJobCanceled
			}
			delete(s.fsJobs, j.id)
			s.fsMu.Unlock()
			s.logFSJob(j, event)
			notify(event)
		}) {
			j.cancel()
			if j.to != nil {
				j.to.Close()
			}
			close(j.done)
			s.fsMu.Lock()
			delete(s.fsJobs, j.id)
			s.fsMu.Unlock()
		}
	})
	return proto.FSRunResult{Job: j.id}, nil
}

func (s *serveState) fsCancel(p proto.FSCancelParams) (any, error) {
	s.fsMu.Lock()
	defer s.fsMu.Unlock()
	j := s.fsJobs[p.Job]
	if j == nil {
		return nil, proto.Errorf(proto.CodeNotFound, "filesystem job does not exist")
	}
	j.cancel()
	return proto.FSCancelResult{}, nil
}

func (s *serveState) stopFSJobs() {
	s.fsMu.Lock()
	var copies []*fsJob
	for id, j := range s.fsJobs {
		j.cancel()
		if !j.started {
			// Registered, but the connection closed before the reply's end:
			// no worker will come to release it or to close done.
			j.dropped = true
			if j.to != nil {
				j.to.Close()
			}
			close(j.done)
			delete(s.fsJobs, id)
			continue
		}
		if j.p.Op == proto.FSRunCopy {
			copies = append(copies, j)
		}
	}
	s.fsMu.Unlock()
	timer := time.NewTimer(5 * time.Second)
	defer timer.Stop()
	for _, j := range copies {
		select {
		case <-j.done:
		case <-timer.C:
			// Release worker registrations after the common five-second budget.
			s.fsMu.Lock()
			for _, pending := range copies {
				select {
				case <-pending.abandon:
				default:
					close(pending.abandon)
				}
			}
			s.fsMu.Unlock()
			return
		}
	}
}

type fsRemoval struct {
	protected fsProtected
	ctx       context.Context
	cfg       fsRunConfig
	event     proto.FSJob
	notify    func(proto.FSJob)
	last      time.Time
	reported  int64
}

func (s *serveState) executeFSJob(j *fsJob, notify func(proto.FSJob)) proto.FSJob {
	if j.p.Op == proto.FSRunCopy {
		return s.executeFSCopy(j, notify)
	}
	cfg := s.fsConfig.defaults()
	start := cfg.now()
	ctx, cancel := context.WithTimeout(j.ctx, cfg.timeout)
	defer cancel()
	w := fsRemoval{protected: j.protected, ctx: ctx, cfg: cfg, event: proto.FSJob{Job: j.id, Op: j.p.Op}, notify: notify, last: start}
	for _, item := range j.p.Items {
		if ctx.Err() != nil {
			break
		}
		parent, err := fsOpenParent(ctx, item.Path)
		if err != nil {
			w.failError(item.Path, err)
			continue
		}
		w.remove(parent, path.Base(item.Path), item.Path, item.Kind, nil)
		parent.Close()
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

func (s *serveState) logFSJob(j *fsJob, event proto.FSJob) {
	s.diagnostic(fmt.Sprintf("fs job op=%s items=%d entries=%d failed=%d bytes=%d skipped=%d state=%s elapsedMs=%d", j.p.Op, len(j.p.Items), event.Entries, event.Failed, event.Bytes, event.Skipped, event.State, event.ElapsedMs))
}

func fsKind(info os.FileInfo) string {
	if info.Mode()&os.ModeSymlink != 0 {
		return proto.FSKindLink
	}
	if info.IsDir() {
		return proto.FSKindDir
	}
	return proto.FSKindFile
}

var errFSChanged = errors.New("filesystem entry changed")

func (w *fsRemoval) fail(name, reason string) bool {
	w.event.Failed++
	if len(w.event.Failures) < proto.MaxFSJobFailures {
		w.event.Failures = append(w.event.Failures, proto.FSFailure{Path: name, Reason: reason})
	}
	return false
}

func (w *fsRemoval) failError(name string, err error) bool {
	if errors.Is(err, os.ErrNotExist) {
		return true
	}
	if w.ctx.Err() != nil {
		return false
	}
	if errors.Is(err, errFSChanged) {
		return w.fail(name, proto.FSFailChanged)
	}
	return w.fail(name, fsErrorReason(err))
}

func (w *fsRemoval) progress() {
	w.event.Entries++
	now := w.cfg.now()
	if w.event.Entries != w.reported && now.Sub(w.last) >= w.cfg.interval {
		if w.notify != nil {
			w.notify(proto.FSJob{Job: w.event.Job, Op: w.event.Op, State: proto.FSJobRunning, Entries: w.event.Entries})
		}
		w.last, w.reported = now, w.event.Entries
	}
}

// Each name is one component relative to a held parent descriptor. The open
// uses O_NOFOLLOW, and SameFile is checked before reading even one child.
// Returning false leaves all ancestors without duplicating their failures.
func (w *fsRemoval) remove(parent *fsDir, name, absolute, kind string, device os.FileInfo) bool {
	if w.ctx.Err() != nil {
		return false
	}
	info, err := parent.Lstat(name)
	if err != nil {
		return w.failError(absolute, err)
	}
	if kind != "" && fsKind(info) != kind {
		return w.fail(absolute, proto.FSFailChanged)
	}
	if w.cfg.beforeUse != nil {
		w.cfg.beforeUse(absolute)
	}
	if w.ctx.Err() != nil {
		return false
	}
	if info.IsDir() {
		dir, err := parent.OpenDir(name)
		if err != nil {
			return w.openError(parent, name, absolute, info, err)
		}
		defer dir.Close()
		opened, err := dir.Stat()
		if err != nil {
			return w.failError(absolute, err)
		}
		if !os.SameFile(info, opened) {
			return w.fail(absolute, proto.FSFailChanged)
		}
		id, ok := fsDirectoryIdentity(opened)
		if !ok {
			return w.fail(absolute, proto.FSFailIO)
		}
		if _, protected := w.protected[id]; protected {
			return w.fail(absolute, proto.FSFailProtected)
		}
		if device != nil && !w.cfg.sameDevice(device, opened) {
			return w.fail(absolute, proto.FSFailMount)
		}
		if device == nil {
			device = opened
		}
		all := true
		for {
			if w.ctx.Err() != nil {
				return false
			}
			entries, readErr := dir.Readdirnames(128)
			for _, entry := range entries {
				if w.ctx.Err() != nil {
					return false
				}
				if !w.remove(dir, entry, path.Join(absolute, entry), "", device) {
					all = false
				}
			}
			if readErr != nil {
				if !errors.Is(readErr, io.EOF) {
					w.failError(absolute, readErr)
					all = false
				}
				break
			}
		}
		if !all {
			return false
		}
	}
	if w.ctx.Err() != nil {
		return false
	}
	// Do not unlink a replacement noticed after the directory walk either.
	current, err := parent.Lstat(name)
	if err != nil {
		return w.failError(absolute, err)
	}
	if !os.SameFile(info, current) || fsKind(info) != fsKind(current) {
		return w.fail(absolute, proto.FSFailChanged)
	}
	if err := parent.Remove(name, info.IsDir()); err != nil {
		return w.failError(absolute, err)
	}
	w.progress()
	return true
}

func (w *fsRemoval) openError(parent *fsDir, name, absolute string, original os.FileInfo, err error) bool {
	current, statErr := parent.Lstat(name)
	if errors.Is(statErr, os.ErrNotExist) {
		return true
	}
	if statErr == nil && (!os.SameFile(original, current) || !current.IsDir()) {
		return w.fail(absolute, proto.FSFailChanged)
	}
	return w.failError(absolute, err)
}
