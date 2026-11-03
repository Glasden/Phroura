package chana

import (
	"context"
	"path"
	"time"

	"phroura/internal/localsave"
	"phroura/internal/proto"
)

// FileEvent holds validated display metadata; no file contents enter activity.
type FileEvent struct {
	Path  string
	Count int
}

// File handlers run on channel workers and must honor cancellation. Presentation
// must preserve focus, selection and the right pane's collapsed state.
type FileOpener interface {
	ShowFile(context.Context, proto.FileOpenParams, proto.Origin, *proto.SessionInfo) error
}
type DiffOpener interface {
	ShowDiff(context.Context, proto.DiffOpenParams, proto.Origin, *proto.SessionInfo) (proto.DiffOpenResult, error)
}

// DownloadInfo is the immutable object metadata shown at confirmation time.
// It is kept inside the terminal, never accepted from the agent's wire params.
type DownloadInfo struct {
	Size    int64
	ModTime time.Time
}

type FileDownloader interface {
	// StatDownload rejects missing files, directories and special files before confirmation.
	StatDownload(context.Context, string) (DownloadInfo, error)
	DownloadFile(context.Context, proto.FileDownloadParams, DownloadInfo) (proto.FileDownloadResult, error)
}

func (s *session) files(ctx context.Context, req *proto.Request) (any, string, error) {
	summary := req.Method
	var wait int
	var target, key string
	var situation Situation
	var run func(context.Context, *proto.SessionInfo, any) (any, error)
	origin := s.origin
	switch req.Method {
	case proto.MethodFileOpen:
		if s.a.opts.FileOpener == nil {
			break
		}
		var p proto.FileOpenParams
		if err := req.Decode(&p); err != nil {
			return nil, summary, err
		}
		if err := p.Validate(); err != nil {
			return nil, summary, err
		}
		p.Path = path.Clean(p.Path)
		target = p.Path
		run = func(ctx context.Context, owner *proto.SessionInfo, _ any) (any, error) {
			return proto.FileOpenResult{}, s.a.opts.FileOpener.ShowFile(ctx, p, origin, owner)
		}
	case proto.MethodDiffOpen:
		if s.a.opts.DiffOpener == nil {
			break
		}
		var p proto.DiffOpenParams
		if err := req.Decode(&p); err != nil {
			return nil, summary, err
		}
		if err := p.Validate(); err != nil {
			return nil, summary, err
		}
		p.Repo = path.Clean(p.Repo)
		target = p.Repo
		run = func(ctx context.Context, owner *proto.SessionInfo, _ any) (any, error) {
			return s.a.opts.DiffOpener.ShowDiff(ctx, p, origin, owner)
		}
	case proto.MethodFileDownload:
		if s.a.opts.Downloader == nil {
			break
		}
		var p proto.FileDownloadParams
		if err := req.Decode(&p); err != nil {
			return nil, summary, err
		}
		if err := p.Validate(); err != nil {
			return nil, summary, err
		}
		p.Path = path.Clean(p.Path)
		target, key, wait = p.Path, p.DownloadGrantKey(), p.Wait
		if ExecutableDownload(p.Path) {
			key = ""
		}
		// Disabled requests do no server I/O; authorize still rechecks the policy.
		if s.a.opts.Policy.Level(req.Method, situation) == Disabled {
			return nil, summary, proto.Errorf(proto.CodePolicyDenied, "this method is disabled")
		}
		statCtx, cancel := context.WithTimeout(ctx, 5*time.Second)
		expected, err := s.a.opts.Downloader.StatDownload(statCtx, p.Path)
		cancel()
		if err != nil {
			return nil, summary, err
		}
		situation.Size = expected.Size
		run = func(ctx context.Context, _ *proto.SessionInfo, _ any) (any, error) {
			result, err := s.a.opts.Downloader.DownloadFile(ctx, p, expected)
			if err == nil && ExecutableDownload(p.Path) {
				result.Warnings = append(result.Warnings, proto.ExecutableDownloadWarning)
			}
			return result, err
		}
	}
	if run == nil {
		return nil, summary, proto.Errorf(proto.CodeMethodNotFound, "method is unavailable")
	}
	if s.a.containsToken(target) {
		return nil, summary, proto.Errorf(proto.CodeInvalidParams, "path contains protected channel data")
	}
	summary += " " + clip(target, 200)
	s.filesEvent = &FileEvent{Path: target}
	// Capture immutable event data: approved work may outlive this CLI connection.
	method := req.Method
	result, err := s.authorize(ctx, req, situation, wait, target, key, func(ctx context.Context, owner *proto.SessionInfo, input any) (any, error) {
		result, err := run(ctx, owner, input)
		event := &FileEvent{Path: target}
		if diff, ok := result.(proto.DiffOpenResult); ok {
			event.Count = diff.Files
		}
		s.a.emit(Event{Time: time.Now(), Method: method, Origin: origin, Session: owner, Files: event, Summary: summary, Err: err})
		return result, err
	})
	return result, summary, err
}

// ExecutableDownload also checks the filename Windows will actually receive.
func ExecutableDownload(p string) bool {
	return proto.ExecutablePath(p) || proto.ExecutablePath(localsave.Name(path.Base(p)))
}
