package app

import (
	"context"
	"path"

	"phroura/internal/chanb"
	"phroura/internal/proto"
	"phroura/internal/ui/view"
)

// changeDoc keeps the entry and comparison selected when it opened. The Git
// tab owns the watch and the write jobs, including for documents it no longer
// shows in its list.
type changeDoc struct {
	rightTabState
	git            *diffTab
	change         *view.Change
	asked          proto.GitChangesParams
	turnSource     turnSource
	turnEntry      turnEntry
	turnFailed     bool
	readGeneration uint64
}

func (doc *changeDoc) release(*App) { doc.readGeneration++ }

func findDiffEntry(files []view.DiffFile, name string, staged bool) (view.DiffFile, bool) {
	for _, f := range files {
		if f.Path == name && f.Staged == staged {
			return f, true
		}
	}
	return view.DiffFile{}, false
}

func (doc *changeDoc) sameQuestion(asked proto.GitChangesParams, turn bool, source turnSource) bool {
	if doc.change.Turn != turn {
		return false
	}
	if turn {
		return doc.change.Repo == asked.Repo && doc.turnSource == source
	}
	return doc.asked == asked
}

// workingChangeDoc finds an already-open worktree change for an outside file
// open. An empty repo checks whether there is a candidate before root lookup.
func (a *App) workingChangeDoc(owner, repo, target string) *changeDoc {
	for i := len(a.m.Docs.Tabs) - 1; i >= 0; i-- {
		doc, ok := a.rightTabs[a.m.Docs.Tabs[i].ID].(*changeDoc)
		if !ok || doc.git.owner != owner {
			continue
		}
		ch := doc.change
		if !ch.Turn && ch.Commit == "" && !ch.File.Staged && (repo == "" || ch.Repo == repo) && path.Join(ch.Repo, ch.File.Path) == target {
			return doc
		}
	}
	return nil
}

func (a *App) openChangeDoc(tab *diffTab, file view.DiffFile, focus bool) {
	if tab.owner == unownedOwner || tab.diff.Repo == "" {
		return
	}
	tab.auto = false
	show := a.m.PeekDoc
	if focus {
		show = a.m.OpenDoc
	}
	// Use the displayed list's question. A new base or a new turn can be
	// awaiting its listing while the user can still click the current list.
	asked := tab.lastQuestion
	turn := tab.turnShown()
	var source turnSource
	var entry turnEntry
	var failed bool
	if turn {
		source, failed = tab.turn.listedSource, tab.turn.failed
		entry, _ = tab.turn.entry(path.Join(asked.Repo, file.Path))
	} else if asked.Head != "" {
		// Pin an agent's symbolic revision to the commit the listing used.
		if compared := tab.last.Compared; compared != nil {
			if compared.Head != nil && proto.ValidGitRevision(*compared.Head) {
				asked.Head = *compared.Head
			}
			if asked.Base != "" && compared.Base != nil && proto.ValidGitRevision(*compared.Base) {
				asked.Base = *compared.Base
			}
		} else if compare := tab.diff.Compare; compare != nil && compare.Commit != nil && proto.ValidGitRevision(compare.Commit.Hash) {
			asked.Head = compare.Commit.Hash
		}
	}
	for _, model := range a.m.Docs.Tabs {
		doc, ok := a.rightTabs[model.ID].(*changeDoc)
		if ok && doc.git == tab && doc.change.File.Path == file.Path && doc.change.File.Staged == file.Staged && doc.sameQuestion(asked, turn, source) {
			show(doc.id)
			return
		}
	}
	ch := &view.Change{Repo: asked.Repo, File: file, Turn: turn, Git: tab.diff, Body: view.DiffBody{State: view.FileLoading}}
	switch {
	case turn:
	case asked.Head != "" && asked.Base != "":
		ch.Commit = asked.Base + ".." + asked.Head
	case asked.Head != "":
		ch.Commit = asked.Head
	case asked.Split && tab.diff.Split:
		ch.Split = true
	default:
		ch.Base, ch.Fork = asked.Base, asked.MergeBase
	}
	doc := &changeDoc{
		rightTabState: rightTabState{id: a.nextTab("c", &a.nextChange), owner: centerOwner, session: tab.sessionName()},
		git:           tab, change: ch, asked: asked, turnSource: source, turnEntry: entry, turnFailed: failed,
	}
	if err := a.registerRightTab(doc, view.RightTab{ID: doc.id, Kind: view.TabChange, Title: path.Base(file.Path), Change: ch}); err != nil {
		return
	}
	a.readChangeDoc(doc)
	show(doc.id)
}

func (a *App) readChangeDoc(doc *changeDoc) {
	doc.readGeneration++
	generation := doc.readGeneration
	ch, tab := doc.change, doc.git
	c := a.current
	var serve *chanb.Client
	if c != nil && a.live(c) {
		serve = c.serveClient()
	}
	if serve == nil {
		ch.Write = false
		ch.Body = view.DiffBody{State: view.FileFailed}
		return
	}
	hello, ready := serve.Hello()
	ch.Write = ch.Split && proto.GitRunSupported(hello.Git)
	if !ready {
		ch.Body = view.DiffBody{State: view.FileFailed}
		return
	}
	var turnParams proto.ChatTurnFileParams
	if ch.Turn {
		turnParams = turnReadParams(doc.turnSource, doc.turnEntry, doc.turnFailed)
		if turnParams.Path == "" {
			ch.Body = view.DiffBody{State: view.FileLoaded, Unknown: true}
			return
		}
	}
	f, turn, grouped, asked := ch.File, ch.Turn, ch.Split, doc.asked
	a.worker(func() {
		ctx, cancel := context.WithTimeout(c.ctx, chanb.CallTimeout)
		defer cancel()
		var body view.DiffBody
		if turn {
			body = readTurnDiffBody(ctx, serve, f.Path, turnParams)
		} else {
			body = readGitDiffBody(ctx, serve, asked, grouped, f)
		}
		a.o.Platform.Post(func() {
			if a.live(c) && a.rightTabs[doc.id] == doc && a.rightTabs[tab.id] == tab && doc.readGeneration == generation {
				setDiffBody(&ch.Body, body)
			}
		})
	})
}

// refreshChangeDocs uses the Git tab's listing for metadata only when it
// answers the same question. The watch still refreshes a document showing a
// different comparison of the worktree or a different turn.
func (a *App) refreshChangeDocs(tab *diffTab, dirty map[string]bool, all bool) {
	if len(a.m.Docs.Tabs) == 0 {
		return
	}
	shown, turn := tab.diff.Files, tab.turnShown()
	var source turnSource
	if turn {
		source = tab.turn.listedSource
	} else if tab.filtered() {
		// An agent's filter can hide an entry without changing the file.
		shown = diffFiles(tab.last, tab.lastSplit)
	}
	for _, model := range a.m.Docs.Tabs {
		doc, ok := a.rightTabs[model.ID].(*changeDoc)
		if !ok || doc.git != tab || doc.change.Commit != "" {
			continue
		}
		ch, f := doc.change, doc.change.File
		if doc.sameQuestion(tab.lastQuestion, turn, source) {
			listed, ok := findDiffEntry(shown, f.Path, f.Staged)
			if !ok {
				ch.Gone = true
				doc.readGeneration++
				continue
			}
			ch.File.Added, ch.File.Removed, ch.File.Status = listed.Added, listed.Removed, listed.Status
			if turn {
				doc.turnEntry, _ = tab.turn.entry(path.Join(ch.Repo, f.Path))
				doc.turnFailed = tab.turn.failed
			}
			if ch.Gone || listed.Status != f.Status {
				ch.Gone = false
				a.readChangeDoc(doc)
				continue
			}
		}
		if all || dirty[f.Path] || f.Old != "" && dirty[f.Old] {
			a.readChangeDoc(doc)
		}
	}
}

func (a *App) closeChangeDocs(tab *diffTab) {
	for id, registered := range a.rightTabs {
		if doc, ok := registered.(*changeDoc); ok && doc.git == tab {
			a.destroyRightTab(id)
		}
	}
}
