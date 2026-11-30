package helper

import (
	"context"
	"fmt"
	"strings"
	"unicode"
	"unicode/utf8"

	"phroura/internal/proto"
	"phroura/internal/textsafe"
)

const (
	shellForwardLines = 200
	shellForwardBytes = 16 << 10
)

func (s *serveState) shellForward(ctx context.Context, req *proto.Request, p proto.ShellForwardParams) (any, error) {
	job, pending, err := s.lookupShellForward(p.Job)
	if err != nil {
		return nil, err
	}
	reply := req.Defer()
	if !s.worker(ctx, func() {
		for pending != nil {
			select {
			case <-pending:
			case <-ctx.Done():
				return
			}
			job, pending, err = s.lookupShellForward(p.Job)
		}
		if err != nil {
			reply(nil, err)
			return
		}
		reply(s.forwardShellJob(job))
	}) {
		return nil, proto.ErrClosed
	}
	return nil, nil
}

func (s *serveState) lookupShellForward(id string) (finishedShellJob, <-chan struct{}, error) {
	jobs := &s.shell
	jobs.mu.Lock()
	defer jobs.mu.Unlock()
	// The client can read the notification as Write returns. Resolve the
	// new entry and its potential eviction against the same commit.
	if job := jobs.notifying; job != nil && (job.id == id ||
		(len(jobs.finished) == shellFinishedLimit && jobs.finished[0].event.Job == id)) {
		return finishedShellJob{}, job.finalizing, nil
	}
	if jobs.active[id] != nil {
		return finishedShellJob{}, nil, proto.Errorf(proto.CodeBusy, "shell job is still running")
	}
	for _, candidate := range jobs.finished {
		if candidate.event.Job == id && candidate.event.Reason != proto.ShellJobStart {
			return candidate, nil, nil
		}
	}
	return finishedShellJob{}, nil, proto.Errorf(proto.CodeNotFound, "shell job is unavailable")
}

func (s *serveState) forwardShellJob(job finishedShellJob) (proto.ShellForwardResult, error) {
	var b strings.Builder
	fmt.Fprintf(&b, "I ran this in %s:\n\n", proto.CodeSpan(job.cwd))
	writeShellBlock(&b, "sh", job.command)
	b.WriteString("\n\n")
	event := job.event
	seconds := float64(*event.ElapsedMs) / 1000
	switch {
	case event.State == proto.ShellJobCanceled:
		fmt.Fprintf(&b, "Stopped after %.1f s.", seconds)
	case event.Reason == proto.ShellJobTimeout:
		fmt.Fprintf(&b, "Timed out after %d s.", proto.ShellTimeoutSeconds)
	case event.Signal != "":
		fmt.Fprintf(&b, "Killed by signal %s after %.1f s.", event.Signal, seconds)
	default:
		fmt.Fprintf(&b, "Exit code %d after %.1f s.", *event.Exit, seconds)
	}

	output := job.output
	var full, excerpt, omission string
	if output.omitted > 0 {
		head := textsafe.Reading(output.head)
		excerpt = strings.TrimRightFunc(textsafe.Reading(output.tailForForward), unicode.IsSpace)
		if head != "" && !strings.HasSuffix(head, "\n") {
			head += "\n"
		}
		omission = fmt.Sprintf("[… %d bytes omitted …]", output.omitted)
		full = head + omission + "\n" + excerpt
	} else {
		full = strings.TrimRightFunc(textsafe.Reading(output.head+output.tail), unicode.IsSpace)
		excerpt = full
	}
	if full == "" {
		b.WriteString(" No output.")
		return proto.ShellForwardResult{Text: b.String()}, nil
	}
	total := shellLineCount(excerpt)
	result := proto.ShellForwardResult{}
	if output.omitted > 0 || total > shellForwardLines || len(excerpt) > shellForwardBytes {
		file, err := s.saveShellOutput(event.Job, full)
		if err != nil {
			return result, proto.Errorf(proto.CodeInternalError, "could not save shell output")
		}
		result.File = file
		excerpt = lastShellLines(excerpt)
		lines := shellLineCount(excerpt)
		if output.omitted > 0 {
			fmt.Fprintf(&b, " Output (last %d lines; the output was too long, its first 256 KiB and last 64 KiB are in %s):", lines, file)
		} else {
			fmt.Fprintf(&b, " Output (last %d of %d lines; full output in %s):", lines, total, file)
		}
	} else {
		b.WriteString(" Output:")
	}
	b.WriteString("\n\n")
	if excerpt == "" && omission != "" {
		b.WriteString(omission)
	} else {
		writeShellBlock(&b, "text", excerpt)
	}
	result.Text = b.String()
	return result, nil
}

func writeShellBlock(out *strings.Builder, language, text string) {
	var run, longest int
	for _, r := range text {
		if r == '`' {
			run++
			longest = max(longest, run)
		} else {
			run = 0
		}
	}
	fence := strings.Repeat("`", max(3, longest+1))
	out.WriteString(fence)
	out.WriteString(language + "\n")
	out.WriteString(text)
	if text != "" && !strings.HasSuffix(text, "\n") {
		out.WriteByte('\n')
	}
	out.WriteString(fence)
}

func shellLineCount(text string) int {
	if text == "" {
		return 0
	}
	return strings.Count(text, "\n") + 1
}

func lastShellLines(text string) string {
	start := max(0, len(text)-shellForwardBytes)
	for start < len(text) && !utf8.RuneStart(text[start]) {
		start++
	}
	text = text[start:]
	end := len(text)
	for range shellForwardLines {
		end = strings.LastIndexByte(text[:end], '\n')
		if end < 0 {
			return text
		}
	}
	return text[end+1:]
}
