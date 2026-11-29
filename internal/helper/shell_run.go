package helper

import (
	"context"
	"fmt"
	"os"
	"os/exec"
	"path"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"
	"unicode/utf8"

	"phroura/internal/proto"
)

const (
	shellFinishedLimit = 8
	shellHeadInterval  = 200 * time.Millisecond
	shellTailInterval  = time.Second
)

var shellJobTimeout = proto.ShellTimeoutSeconds * time.Second

type shellJobs struct {
	mu             sync.Mutex
	publishMu      sync.Mutex // terminal writes and retention use the same order
	next           uint64
	active         map[string]*shellJob
	finished       []finishedShellJob
	historyDone    <-chan struct{} // last accepted history write, in request order
	history        []shellHistoryWrite
	writingHistory bool
}

type shellJob struct {
	id, cwd, command string
	ctx              context.Context
	cancel           context.CancelFunc
	dir              *os.File
	deadline         time.Time // deadline, sealed and timedOut are protected by shellJobs.mu
	sealed           bool
	timedOut         bool
}

type finishedShellJob struct {
	cwd, command string
	event        proto.ShellJob
	output       shellOutputSnapshot
}

func (s *serveState) shellCWD(ctx context.Context, session, agent string) (string, *os.File, string, error) {
	pid, reason, err := s.chatPaneAgentPID(ctx, session, agent)
	if err != nil || reason != "" {
		return "", nil, reason, err
	}
	link := path.Join(s.cli.env.ProcRoot, strconv.Itoa(pid), "cwd")
	unavailable := proto.Errorf(proto.CodeNotFound, "agent working directory is unavailable")
	dir, err := openShellDirectory(link)
	if err != nil {
		return "", nil, "", unavailable
	}
	cwd, err := os.Readlink(link)
	if err != nil || !path.IsAbs(cwd) || !utf8.ValidString(cwd) {
		dir.Close()
		return "", nil, "", unavailable
	}
	cwd = path.Clean(cwd)
	info, err := os.Stat(cwd)
	pinned, pinErr := dir.Stat()
	if err != nil || pinErr != nil || !os.SameFile(info, pinned) {
		dir.Close()
		return "", nil, "", unavailable
	}
	return cwd, dir, "", nil
}

func (s *serveState) shellRun(ctx context.Context, req *proto.Request, p proto.ShellRunParams) (any, error) {
	cwd, dir, reason, err := s.shellCWD(ctx, p.Session, p.Agent)
	if err != nil || reason != "" {
		return proto.ShellRunResult{Reason: reason}, err
	}
	jobs := &s.shell
	jobs.mu.Lock()
	if len(jobs.active) >= proto.MaxShellJobs {
		jobs.mu.Unlock()
		dir.Close()
		return nil, proto.Errorf(proto.CodeBusy, "too many shell jobs")
	}
	if jobs.active == nil {
		jobs.active = make(map[string]*shellJob)
	}
	jobs.next++
	jobCtx, cancel := context.WithCancel(ctx)
	j := &shellJob{id: fmt.Sprintf("sj_%d", jobs.next), cwd: cwd, dir: dir, command: p.Command, ctx: jobCtx, cancel: cancel}
	jobs.active[j.id] = j
	jobs.mu.Unlock()

	replied := make(chan struct{})
	if !s.worker(ctx, func() {
		defer dir.Close()
		defer j.cancel()
		defer func() {
			jobs.mu.Lock()
			delete(jobs.active, j.id)
			jobs.mu.Unlock()
		}()
		select {
		case <-replied:
			s.runShellJob(ctx, j, func(event proto.ShellJob) error { return req.Notify(proto.NotifyShellJob, event) })
		case <-ctx.Done():
		}
	}) {
		dir.Close()
		j.cancel()
		jobs.mu.Lock()
		delete(jobs.active, j.id)
		jobs.mu.Unlock()
		return nil, proto.ErrClosed
	}
	s.queueShellHistory(ctx, shellHistoryEntry{Dir: cwd, Command: j.command, At: s.cli.env.now().UTC()})
	req.AfterReply(func() { close(replied) })
	return proto.ShellRunResult{Job: j.id, CWD: cwd}, nil
}

func (s *serveState) shellCancel(p proto.ShellCancelParams) (any, error) {
	s.shell.mu.Lock()
	defer s.shell.mu.Unlock()
	j := s.shell.active[p.Job]
	if j == nil || j.timedOut || (!j.sealed && !j.deadline.IsZero() && !time.Now().Before(j.deadline)) {
		return nil, proto.Errorf(proto.CodeNotFound, "shell job does not exist")
	}
	j.cancel()
	return proto.ShellCancelResult{}, nil
}

func (s *serveState) stopShellJobs() {
	s.shell.mu.Lock()
	defer s.shell.mu.Unlock()
	for _, j := range s.shell.active {
		j.cancel()
	}
}

// Seal and cancel share the job lock. When cancellation wins, the process
// worker still has its session ID and must clean up even if Wait has returned.
func (s *serveState) sealShellJob(j *shellJob) (canceled, timedOut bool) {
	s.shell.mu.Lock()
	defer s.shell.mu.Unlock()
	j.sealed = true
	canceled = j.ctx.Err() != nil
	j.timedOut = !canceled && !j.deadline.IsZero() && !time.Now().Before(j.deadline)
	return canceled, j.timedOut
}

func (s *serveState) runShellJob(ctx context.Context, j *shellJob, notify func(proto.ShellJob) error) {
	var output shellOutput
	var final finishedShellJob
	done := make(chan struct{})
	go func() {
		defer close(done)
		env := s.loadLoginEnv(ctx, j.ctx, false)
		event := s.executeShellJob(j, env, &output)
		snapshot := output.snapshot()
		total := snapshot.bytes
		event.Bytes = &total
		final = finishedShellJob{cwd: j.cwd, command: j.command, event: event, output: snapshot}
	}()
	var logged bool
	defer func() {
		<-done
		if !logged {
			s.logShellJob(final.event)
		}
	}()

	// Keep reads, timeout and cancellation independent of the wire writer.
	var sent int
	var lastHead, lastTail time.Time
	var tailBytes int64
	timer := time.NewTimer(shellHeadInterval)
	defer timer.Stop()
	send := func(event proto.ShellJob) bool {
		if ctx.Err() != nil {
			return false
		}
		if notify(event) != nil {
			j.cancel()
			return false
		}
		return true
	}
	for {
		select {
		case <-ctx.Done():
			return
		case <-done:
			sendShellEnd(ctx, final, sent, lastHead, send, func(event proto.ShellJob) {
				s.shell.publishMu.Lock()
				defer s.shell.publishMu.Unlock()
				if ctx.Err() != nil {
					return
				}
				s.shell.mu.Lock()
				// A cancel can arrive after the process settled while output is
				// still being published. Do not signal an already settled session.
				if j.ctx.Err() != nil && !j.timedOut {
					markShellCanceled(&event)
				}
				final.event = event
				delete(s.shell.active, j.id)
				if len(s.shell.finished) == shellFinishedLimit {
					copy(s.shell.finished, s.shell.finished[1:])
					s.shell.finished = s.shell.finished[:shellFinishedLimit-1]
				}
				s.shell.finished = append(s.shell.finished, final)
				s.shell.mu.Unlock()
				s.logShellJob(event)
				logged = true
				send(event)
			})
			return
		case <-timer.C:
			event := proto.ShellJob{Job: j.id, State: proto.ShellJobRunning}
			if head := output.headChunk(sent); head != "" {
				event.Output = head
				sent += len(head)
				lastHead = time.Now()
			} else if time.Since(lastTail) >= shellTailInterval {
				tail, omitted, total := output.tailUpdate(sent, tailBytes)
				if tail != "" {
					event.Tail, event.OmittedBytes = tail, &omitted
					tailBytes, lastTail = total, time.Now()
				}
			}
			if (event.Output != "" || event.Tail != "") && !send(event) {
				return
			}
			timer.Reset(shellHeadInterval)
		}
	}
}

func markShellCanceled(event *proto.ShellJob) {
	event.State, event.Reason = proto.ShellJobCanceled, ""
	event.Exit, event.Signal = nil, ""
}

func (s *serveState) logShellJob(event proto.ShellJob) {
	exit := "none"
	if event.Exit != nil {
		exit = strconv.Itoa(*event.Exit)
	}
	s.diagnostic(fmt.Sprintf("shell job state=%s exit=%s elapsedMs=%d bytes=%d",
		event.State, exit, *event.ElapsedMs, *event.Bytes))
}

func sendShellEnd(ctx context.Context, final finishedShellJob, sent int, lastHead time.Time, send func(proto.ShellJob) bool, finish func(proto.ShellJob)) {
	head := final.output.head[sent:]
	event := final.event
	// A fast exit may leave several head chunks unsent. Deliver the head in
	// order before the last tail snapshot, respecting the running rate limit.
	for len(head) > proto.ShellEventBytes || (head != "" && final.output.tail != "") {
		if delay := time.Until(lastHead.Add(shellHeadInterval)); delay > 0 {
			timer := time.NewTimer(delay)
			select {
			case <-ctx.Done():
				timer.Stop()
				return
			case <-timer.C:
			}
		}
		chunk := shellChunk(head)
		lastHead = time.Now()
		if !send(proto.ShellJob{Job: event.Job, State: proto.ShellJobRunning, Output: chunk}) {
			return
		}
		head = head[len(chunk):]
	}
	event.Output = head
	if final.output.tail != "" {
		event.Tail, event.OmittedBytes = final.output.tail, &final.output.omitted
	}
	finish(event)
}

func (s *serveState) executeShellJob(j *shellJob, env *serveLoginEnv, output *shellOutput) (event proto.ShellJob) {
	start := time.Now()
	event = proto.ShellJob{Job: j.id, State: proto.ShellJobFailed, Reason: proto.ShellJobStart, Env: proto.ShellEnvServe}
	var sealed, canceled, timedOut bool
	seal := func() {
		if !sealed {
			canceled, timedOut = s.sealShellJob(j)
			sealed = true
		}
	}
	defer func() {
		seal()
		if canceled && !timedOut {
			markShellCanceled(&event)
		}
		if timedOut {
			event.State, event.Reason = proto.ShellJobFailed, proto.ShellJobTimeout
			event.Exit, event.Signal = nil, ""
		}
		elapsed := time.Since(start).Milliseconds()
		event.ElapsedMs = &elapsed
	}()
	if env == nil || j.ctx.Err() != nil {
		return
	}
	event.Env = env.source
	deadline := start.Add(shellJobTimeout)
	s.shell.mu.Lock()
	j.deadline = deadline
	s.shell.mu.Unlock()
	ctx, cancel := context.WithDeadline(j.ctx, deadline)
	defer cancel()
	shell := shellEnvValue(env.values, "SHELL")
	switch path.Base(shell) {
	case "bash", "zsh", "fish":
		if path.IsAbs(shell) && shellCanExecute(shell) {
			break
		}
		fallthrough
	default:
		shell = "/bin/sh"
	}
	cmd := exec.Command(shell, "-c", j.command)
	cmd.Dir = shellDirectoryPath(j.dir)
	cmd.Env = append(slices.Clone(env.values), "TERM=dumb", "PAGER=cat", "GIT_PAGER=cat", "GIT_TERMINAL_PROMPT=0")
	if !gitSession(cmd) {
		return
	}
	reader, writer, err := os.Pipe()
	if err != nil {
		return
	}
	defer reader.Close()
	cmd.Stdout, cmd.Stderr = writer, writer
	// A nil Cmd.Stdin connects /dev/null. Using an explicit output pipe
	// keeps cmd.Wait independent of children that inherited the writer.
	if err := ctx.Err(); err != nil {
		writer.Close()
		return
	}
	err = cmd.Start()
	writer.Close()
	if err != nil {
		return
	}
	drained := make(chan struct{})
	go func() { defer close(drained); output.read(reader) }()
	exited := make(chan struct{})
	go func() { defer close(exited); _ = cmd.Wait() }()
	select {
	case <-exited:
	case <-ctx.Done():
	}
	if ctx.Err() == nil {
		select {
		case <-drained:
		case <-time.After(gitOutputGrace):
		case <-ctx.Done():
		}
	}
	seal()
	if canceled || timedOut {
		gitStopSession(cmd.Process.Pid, gitCancelGrace)
		select {
		case <-drained:
		case <-time.After(gitOutputGrace):
		}
	}
	reader.Close()
	<-drained
	<-exited
	event.State, event.Reason = proto.ShellJobDone, ""
	event.Exit, event.Signal = shellExit(cmd.ProcessState)
	return
}

func shellEnvValue(env []string, key string) string {
	for _, variable := range slices.Backward(env) {
		if value, ok := strings.CutPrefix(variable, key+"="); ok {
			return value
		}
	}
	return ""
}
