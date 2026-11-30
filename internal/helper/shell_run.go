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
	notifying      *shellJob  // active terminal write, under mu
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
	finalizing       chan struct{} // outcome selected, terminal write still pending, under shellJobs.mu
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

func (s *serveState) shellCancel(ctx context.Context, req *proto.Request, p proto.ShellCancelParams) (any, error) {
	s.shell.mu.Lock()
	j := s.shell.active[p.Job]
	unavailable := proto.Errorf(proto.CodeNotFound, "shell job does not exist")
	if j == nil || j.timedOut || (!j.sealed && !j.deadline.IsZero() && !time.Now().Before(j.deadline)) {
		s.shell.mu.Unlock()
		return nil, unavailable
	}
	if done := j.finalizing; done != nil {
		s.shell.mu.Unlock()
		reply := req.Defer()
		if !s.worker(ctx, func() {
			select {
			case <-done:
				reply(nil, unavailable)
			case <-ctx.Done():
			}
		}) {
			return nil, proto.ErrClosed
		}
		return nil, nil
	}
	j.cancel()
	s.shell.mu.Unlock()
	return proto.ShellCancelResult{}, nil
}

func (s *serveState) stopShellJobs() {
	s.shell.mu.Lock()
	defer s.shell.mu.Unlock()
	for _, j := range s.shell.active {
		j.cancel()
	}
}

// Seal and cancel share the job lock. The process worker cleans up a
// cancellation or timeout that won before the output pipe was settled.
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
	var finishProcess func(*proto.ShellJob, bool)
	done := make(chan struct{})
	go func() {
		defer close(done)
		env := s.loadLoginEnv(ctx, j.ctx, false)
		started := time.Now()
		event, leader := s.executeShellJob(j, env, &output, started)
		finishProcess = shellProcessFinisher(j.ctx, leader, event.State, started)
		snapshot := output.snapshot()
		total := snapshot.bytes
		event.Bytes = &total
		final = finishedShellJob{cwd: j.cwd, command: j.command, event: event, output: snapshot}
	}()
	var finalized bool
	defer func() {
		<-done
		if !finalized {
			finishProcess(&final.event, true)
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
				s.shell.mu.Lock()
				j.finalizing = make(chan struct{})
				canceled := ctx.Err() != nil || j.ctx.Err() != nil
				s.shell.mu.Unlock()
				finishProcess(&event, canceled)
				final.event = event
				finalized = true
				s.publishShellEnd(j, final, send)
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

func shellProcessFinisher(ctx context.Context, leader *exec.Cmd, state string, started time.Time) func(*proto.ShellJob, bool) {
	var stopCleanup func() bool
	var cleaned chan struct{}
	if leader != nil && state == proto.ShellJobDone {
		// The shell has exited, but buffered output can still be held up by
		// the transport. Stop any remaining processes as soon as it is canceled.
		cleaned = make(chan struct{})
		stopCleanup = context.AfterFunc(ctx, func() {
			gitStopSession(leader.Process.Pid, gitCancelGrace)
			close(cleaned)
		})
	}
	return func(event *proto.ShellJob, canceled bool) {
		if stopCleanup != nil {
			if !stopCleanup() {
				<-cleaned
			} else if canceled {
				gitStopSession(leader.Process.Pid, gitCancelGrace)
			}
		}
		if canceled && event.State != proto.ShellJobCanceled && event.Reason != proto.ShellJobTimeout {
			markShellCanceled(event)
			elapsed := time.Since(started).Milliseconds()
			event.ElapsedMs = &elapsed
		}
		if leader != nil {
			_ = leader.Wait()
			if event.State == proto.ShellJobDone {
				event.Exit, event.Signal = shellExit(leader.ProcessState)
			}
		}
	}
}

func (s *serveState) publishShellEnd(j *shellJob, final finishedShellJob, send func(proto.ShellJob) bool) {
	s.logShellJob(final.event)
	jobs := &s.shell
	jobs.publishMu.Lock()
	defer jobs.publishMu.Unlock()

	jobs.mu.Lock()
	jobs.notifying = j
	jobs.mu.Unlock()
	sent := send(final.event)
	jobs.mu.Lock()
	defer jobs.mu.Unlock()
	delete(jobs.active, j.id)
	if sent {
		if len(jobs.finished) == shellFinishedLimit {
			copy(jobs.finished, jobs.finished[1:])
			jobs.finished = jobs.finished[:shellFinishedLimit-1]
		}
		jobs.finished = append(jobs.finished, final)
	}
	jobs.notifying = nil
	close(j.finalizing)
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

func (s *serveState) executeShellJob(j *shellJob, env *serveLoginEnv, output *shellOutput, start time.Time) (event proto.ShellJob, leader *exec.Cmd) {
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
	leader = cmd
	drained := make(chan struct{})
	go func() { defer close(drained); output.read(reader) }()
	exited := make(chan struct{})
	go func() { defer close(exited); waitShellExit(cmd.Process.Pid) }()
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
