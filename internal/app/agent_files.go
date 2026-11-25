package app

import (
	"context"
	"errors"
	"path"
	"slices"

	"phroura/internal/chana"
	"phroura/internal/chanb"
	"phroura/internal/fsx"
	"phroura/internal/proto"
	"phroura/internal/ui/view"
	"phroura/internal/ui/widget"
)

// Each adapter is bound to the SSH connection that accepted the request.
// Old queued UI posts must never operate on a replacement connection.
type connectionFiles struct {
	app *App
	c   *connection
}

func (f connectionFiles) post(ctx context.Context, run func() error) error {
	done := make(chan error, 1)
	f.app.o.Platform.Post(func() {
		if ctx.Err() != nil {
			done <- ctx.Err()
			return
		}
		if !f.app.live(f.c) || f.app.shutdown {
			done <- context.Canceled
			return
		}
		done <- run()
	})
	select {
	case err := <-done:
		return err
	case <-ctx.Done():
		return ctx.Err()
	case <-f.c.ctx.Done():
		return context.Canceled
	}
}

func remoteFileError(err error) error {
	if err == nil {
		return nil
	}
	if pe, ok := proto.AsError(err); ok {
		return pe
	}
	switch {
	case errors.Is(err, fsx.ErrNotFound):
		return proto.Errorf(proto.CodeNotFound, "remote file does not exist")
	case errors.Is(err, fsx.ErrNotRegular):
		return proto.Errorf(proto.CodeUnsupported, "only regular files can be downloaded")
	case errors.Is(err, fsx.ErrNoSFTP), errors.Is(err, fsx.ErrClosed):
		return proto.Errorf(proto.CodeNotReady, "remote files are unavailable")
	default:
		return proto.Errorf(proto.CodeTransferFailed, "remote file operation failed")
	}
}

func (f connectionFiles) stat(ctx context.Context, p string) (fsx.Info, error) {
	if f.c.ctx.Err() != nil || f.c.files == nil {
		return fsx.Info{}, proto.Errorf(proto.CodeNotReady, "remote files are unavailable")
	}
	ctx, cancel := context.WithTimeout(ctx, fileReadTimeout)
	defer cancel()
	info, err := f.c.files.Stat(ctx, p)
	return info, remoteFileError(err)
}

func agentOwner(owner *proto.SessionInfo) string {
	if owner != nil {
		return owner.Name
	}
	return unownedOwner
}

func (a *App) agentFileSource(tab rightTab, origin proto.Origin) {
	state := tab.tabState()
	if state.owner == centerOwner {
		return
	}
	if state.at.IsZero() {
		state.dir, state.at = origin.CWD, a.now()
		if origin.Agent != nil {
			state.agent = origin.Agent.Kind
		}
	}
	if state.owner == unownedOwner {
		a.syncUnowned()
	} else if !a.inFront(state.owner) {
		a.editSession(state.owner, func(s *widget.Session) { s.Unread++ })
	}
}

func (f connectionFiles) ShowFile(ctx context.Context, p proto.FileOpenParams, origin proto.Origin, owner *proto.SessionInfo) error {
	ctx, cancel := context.WithTimeout(ctx, chanb.CallTimeout)
	defer cancel()
	info, err := f.stat(ctx, p.Path)
	if err != nil {
		return err
	}
	return f.post(ctx, func() error {
		a := f.app
		var tab rightTab
		var err error
		if directory(info) {
			tab, err = a.openBrowseTab(agentOwner(owner), p.Path, "", false)
		} else {
			line := 0
			if p.Line != nil {
				line = *p.Line
			}
			var file *fileTab
			file, err = a.openFileTab(agentOwner(owner), p.Path, line, false)
			tab = file
			if err == nil && line > 0 && file.file.Edit == nil {
				// The caret goes to the column with the line, the
				// first frame with the text.
				file.file.Column = 0
				if p.Column != nil {
					file.file.Column = *p.Column
				}
			}
		}
		if err != nil {
			return err
		}
		a.agentFileSource(tab, origin)
		return nil
	})
}

func (f connectionFiles) ShowDiff(ctx context.Context, p proto.DiffOpenParams, origin proto.Origin, owner *proto.SessionInfo) (proto.DiffOpenResult, error) {
	ctx, cancel := context.WithTimeout(ctx, chanb.CallTimeout)
	defer cancel()
	serve := f.c.serveClient()
	if serve == nil {
		return proto.DiffOpenResult{}, proto.Errorf(proto.CodeNotReady, "git service is unavailable")
	}
	// A commit or two of them, or the working tree against the base.
	asked := p.Changes()
	if asked.Head == "" {
		asked.Base = p.Revision()
		// As the tab will ask: grouped by the index against HEAD.
		asked.Split = splitQuestion(asked)
	}
	result, err := serve.GitChanges(ctx, asked)
	if err != nil {
		return proto.DiffOpenResult{}, remoteFileError(err)
	}
	if !serverPath(result.Root) {
		return proto.DiffOpenResult{}, proto.Errorf(proto.CodeInternalError, "invalid repository root")
	}
	var count int
	err = f.post(ctx, func() error {
		a := f.app
		target := ""
		if p.Path != "" {
			target = path.Join(result.Root, p.Path)
		}
		for _, model := range a.rightPane(agentOwner(owner)).Tabs {
			if model.Diff != nil && model.Diff.Repo == result.Root && model.Pinned {
				if existing, ok := a.rightTabs[model.ID].(*diffTab); ok && path.Clean(existing.filter) != path.Clean(p.Path) {
					return proto.Errorf(proto.CodeNotReady, "the diff view is pinned")
				}
			}
		}
		for _, model := range a.rightPane(agentOwner(owner)).Tabs {
			// A pinned tab keeps what it compares as it keeps its base.
			if d := model.Diff; d != nil && d.Repo == result.Root && model.Pinned {
				var now proto.GitChangesParams
				if d.Compare != nil {
					now = proto.GitChangesParams{Base: d.Compare.Base, Head: d.Compare.Head}
				}
				if now.Head != asked.Head || asked.Head != "" && now.Base != asked.Base {
					return proto.Errorf(proto.CodeNotReady, "the diff view is pinned")
				}
			}
		}
		base, staged := p.Revision(), p.Staged
		if asked.Head != "" {
			// What the working tree is compared with stays as it was.
			base, staged = "HEAD", false
			for _, model := range a.rightPane(agentOwner(owner)).Tabs {
				if d := model.Diff; d != nil && d.Repo == result.Root {
					base = d.Base
				}
			}
		}
		tab, err := a.openDiffTab(agentOwner(owner), result.Root, target, base, staged, true, asked.Head != "")
		if err != nil {
			return err
		}
		tab.diff.Compare = nil
		if asked.Head != "" {
			tab.diff.Compare = &view.DiffCompare{Base: asked.Base, Head: asked.Head}
			tab.diff.Body, tab.bodyPath = view.DiffBody{}, ""
		}
		if p.Commit != "" {
			tab.diff.Mode = view.DiffHistory
		} else {
			tab.diff.Mode = view.DiffChanges
		}
		tab.filter = path.Clean(p.Path)
		tab.last, tab.lastSplit, tab.listed = result, asked.Split, true
		tab.lastQuestion = tab.question(result.Root)
		tab.diff.Repo, tab.diff.Branch, tab.diff.Truncated, tab.diff.State = result.Root, result.Branch, result.Truncated, view.DiffReady
		diffStatus(tab.diff, result)
		a.diffWritable(tab, serve, result.Head)
		tab.dirtyAll = true
		a.applyDiffFiles(tab, nil, true)
		a.commitsListed(tab, result.Head, false)
		if p.Commit != "" {
			a.readCommitMessage(tab)
		}
		// Files, not entries: grouped, a path can have two. Those of the
		// question, which the last turn may show in place of (ADR-0040).
		paths := map[string]bool{}
		for _, f := range tab.listedFiles(tab.lastSplit && tab.diff.Compare == nil) {
			paths[f.Path] = true
		}
		count = len(paths)
		a.subscribeDiff(tab, f.c)
		a.agentFileSource(tab, origin)
		return nil
	})
	return proto.DiffOpenResult{Files: count}, err
}

// Used by completion events to link activity entries to the owning tab.
func (a *App) agentFileTab(owner, method, target string) string {
	if method == proto.MethodFileOpen {
		if tab := a.fileIn(centerOwner, path.Clean(target)); tab != nil {
			return tab.id
		}
	}
	pane := a.rightPane(owner)
	i := slices.IndexFunc(pane.Tabs, func(t view.RightTab) bool {
		switch method {
		case proto.MethodFileOpen:
			return t.File != nil && t.File.Path == target || t.Image != nil && t.Image.Path == target || t.Browse != nil && t.Browse.Dir == target
		case proto.MethodDiffOpen:
			return t.Diff != nil && t.Diff.Repo == target
		}
		return false
	})
	if i >= 0 {
		return pane.Tabs[i].ID
	}
	return ""
}

func (a *App) fileEvent(c *connection, e chana.Event) {
	if a.shutdown || c != nil && !a.live(c) {
		return
	}
	act := view.Activity{Time: e.Time, Kind: view.ActFile}
	if e.Method == proto.MethodDiffOpen {
		act.Kind = view.ActDiff
	}
	owner := agentOwner(e.Session)
	if e.Session != nil {
		act.Session = e.Session.Name
	}
	if e.Files != nil {
		act.Detail, act.Title, act.Count = e.Files.Path, path.Base(e.Files.Path), e.Files.Count
		if e.Err == nil {
			act.TabID = a.agentFileTab(owner, e.Method, e.Files.Path)
			if tab, ok := a.rightTabs[act.TabID].(*diffTab); ok {
				// No raw server string may bypass the owning channel's redaction.
				act.Detail = ""
				if c != nil {
					c.mu.Lock()
					channel := c.channel
					c.mu.Unlock()
					if channel != nil {
						act.Detail = channel.SafeText(tab.diff.Branch)
					}
				}
				for _, file := range tab.diff.Files {
					act.Added += file.Added
					act.Removed += file.Removed
				}
			}
		}
	}
	if e.Err != nil {
		act.Error = errorReason(e.Err)
	}
	a.m.Activity = append(a.m.Activity, act)
	if len(a.m.Activity) > 200 {
		a.m.Activity = slices.Clone(a.m.Activity[len(a.m.Activity)-200:])
	}
}
