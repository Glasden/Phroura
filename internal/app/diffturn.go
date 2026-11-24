package app

import (
	"context"
	"path"
	"strings"
	"time"

	"github.com/egoist/mygo/ui/editor"

	"phroura/internal/chanb"
	"phroura/internal/proto"
	"phroura/internal/ui/view"
)

// diffTurn is a diff tab's "last turn" (ADR-0040): its list and body are the
// files of the turn of the latest card of changes in its session's Chat, from
// before the turn to now, in place of the working tree's against the base,
// which waits behind it as it does behind a commit.
type diffTurn struct {
	// source is the record and the card the turn was last checked against:
	// spec was taken when either changed, and gen went up with it.
	source turnSource
	spec   view.ChatLastTurn
	gen    uint64
	// listed says that entries are a listing's, of the turn at listedGen;
	// failed that the listing failed, and they are all unknown.
	listed    bool
	listedGen uint64
	entries   []turnEntry
	failed    bool
}

// turnSource is a Chat's record as chat.subscribe and chat.rows name it, and
// the key of its latest card.
type turnSource struct {
	agent, record, file string
	key                 view.ChatKey
}

// turnEntry is a file of the turn as a listing has it: its absolute path, the
// changes it was asked about, nil where it can't be asked about, and what came
// back.
type turnEntry struct {
	path    string
	changes []proto.ChatTurnChange
	result  proto.ChatTurnFileChange
}

// turnAsk is a listing's view of a tab's turn, taken on the UI thread: what the
// worker asks, and what tells a late answer from the one the tab waits for.
type turnAsk struct {
	on     bool
	gen    uint64
	source turnSource
	spec   view.ChatLastTurn
}

// turnShown says that the tab's list and body are its turn's: it has been
// listed, and no commit shows over it.
func (tab *diffTab) turnShown() bool {
	return tab.turn != nil && tab.turn.listed && tab.diff.Compare == nil
}

// turnAsk is what the tab's next listing asks of its turn: nothing while a
// commit shows, whose files are git's.
func (tab *diffTab) turnAsk() turnAsk {
	t := tab.turn
	if t == nil || tab.diff.Compare != nil {
		return turnAsk{}
	}
	return turnAsk{on: true, gen: t.gen, source: t.source, spec: t.spec}
}

// same says that two asks are of the same turn, for a listing coming back.
func (q turnAsk) same(o turnAsk) bool {
	return q.on == o.on && q.gen == o.gen
}

// chatTurn is the turn of the latest card of the Chat of the session owner,
// false while there is none or its record is not yet known.
func (a *App) chatTurn(owner string) (*diffTurn, bool) {
	cs := a.chats[owner]
	if cs == nil || cs.file == "" || cs.path == "" {
		return nil, false
	}
	key, ok := cs.pane.LastTurnKey()
	if !ok {
		return nil, false
	}
	spec, ok := cs.pane.LastTurn()
	if !ok {
		return nil, false
	}
	return &diffTurn{source: turnSource{agent: cs.agent, record: cs.path, file: cs.file, key: key}, spec: spec}, true
}

// diffTurnOn has tab show its session's Chat's last turn: the user's choice.
// Until its first listing comes the tab shows what it showed. A commit open
// over the changes closes, as History gives way to them.
func (a *App) diffTurnOn(tab *diffTab) {
	t, ok := a.chatTurn(tab.sessionName())
	if !ok {
		return
	}
	if tab.turn == nil {
		tab.turn = t
	} else if tab.turn.source != t.source {
		t.gen, t.listed, t.listedGen, t.entries, t.failed = tab.turn.gen+1, tab.turn.listed, tab.turn.listedGen, tab.turn.entries, tab.turn.failed
		tab.turn = t
		tab.dirtyAll = true
	}
	tab.diff.Mode = view.DiffChanges
	if tab.diff.Compare != nil {
		a.compareDiff(tab, nil)
		return
	}
	tab.next = time.Time{}
	tab.stopTimer()
	a.requestDiff(tab)
}

// diffTurnOff has tab show the working tree's changes against its base again,
// with apply from the listing it has of them at once. A target an open waits
// to choose in the next listing stays its to choose.
func (a *App) diffTurnOff(tab *diffTab, apply bool) {
	if tab.turn == nil {
		return
	}
	tab.turn = nil
	tab.diff.Turn = false
	tab.diff.Body, tab.bodyPath = view.DiffBody{}, ""
	tab.readGeneration++
	tab.reading = false
	if apply && tab.listed && tab.diff.Compare == nil {
		pending := tab.targetPending
		a.applyDiffFiles(tab, nil, true)
		tab.targetPending = pending
	}
	tab.next = time.Time{}
	tab.stopTimer()
	a.requestDiff(tab)
}

// syncDiffTurns keeps the diff tabs' last turn with their sessions' Chats
// (ADR-0040): the base's popover offers it while the Chat has a card of
// changes, and a tab on it follows the latest card. A Chat that has none, or is
// gone, leaves the tab on the turn it has. UI thread, each frame.
func (a *App) syncDiffTurns() {
	for _, registered := range a.rightTabs {
		tab, ok := registered.(*diffTab)
		if !ok {
			continue
		}
		cs := a.chats[tab.sessionName()]
		var key view.ChatKey
		has := false
		if cs != nil && cs.file != "" && cs.path != "" {
			key, has = cs.pane.LastTurnKey()
		}
		tab.diff.TurnOffered = has
		t := tab.turn
		if t == nil || !has {
			continue
		}
		source := turnSource{agent: cs.agent, record: cs.path, file: cs.file, key: key}
		if t.source == source {
			continue
		}
		t.source = source
		spec, ok := cs.pane.LastTurn()
		if !ok {
			continue
		}
		t.spec = spec
		t.gen++
		tab.dirtyAll = true
		tab.next = time.Time{}
		tab.stopTimer()
		a.requestDiff(tab)
	}
}

// turnQuestion is what a listing asks of the turn's files in the repository at
// root, in the turn's order, each with every change of it: which of them tell
// the file before the turn is the agent's adapter's to say, on the server. A
// file that can't be asked about lists as unknown.
func turnQuestion(q turnAsk, root string) ([]turnEntry, proto.ChatTurnChangesParams) {
	p := proto.ChatTurnChangesParams{Agent: q.source.agent, Record: q.source.record, File: q.source.file}
	prefix := strings.TrimSuffix(root, "/") + "/"
	var entries []turnEntry
	for _, f := range q.spec.Files {
		if !strings.HasPrefix(f.Path, prefix) || len(f.Changes) == 0 {
			continue
		}
		e := turnEntry{path: f.Path, result: proto.ChatTurnFileChange{Path: f.Path, Status: proto.ChatTurnUnknown}}
		if len(p.Files) < proto.MaxChatTurnFiles && len(f.Changes) <= proto.MaxChatTurnChanges {
			e.changes = f.Changes
		}
		if e.changes != nil {
			p.Files = append(p.Files, proto.ChatTurnFileSpec{Path: f.Path, Changes: e.changes})
		}
		entries = append(entries, e)
	}
	return entries, p
}

// listTurn asks serve how the turn's files under root stand against before
// the turn. Worker; a failed listing has them all unknown.
func listTurn(ctx context.Context, serve *chanb.Client, q turnAsk, root string) ([]turnEntry, error) {
	entries, p := turnQuestion(q, root)
	if len(p.Files) == 0 {
		return entries, nil
	}
	r, err := serve.ChatTurnChanges(ctx, p)
	if err != nil {
		return entries, err
	}
	i := 0
	for k := range entries {
		if entries[k].changes != nil {
			entries[k].result = r.Files[i]
			i++
		}
	}
	return entries, nil
}

// turnListed takes a listing of the tab's turn. UI thread.
func (a *App) turnListed(tab *diffTab, q turnAsk, entries []turnEntry, err error) {
	t := tab.turn
	if err != nil {
		a.logf("turn listing failed (%s)", codeReason(err))
		if t.listed && t.listedGen == q.gen {
			// What the last listing of this turn had stands till the next.
			return
		}
	}
	t.entries, t.failed, t.listed, t.listedGen = entries, err != nil, true, q.gen
}

// diffFiles are the turn's files in the repository at root, relative to it, in
// the turn's order: those the turn left as they were are not among them.
func (t *diffTurn) diffFiles(root string) []view.DiffFile {
	prefix := strings.TrimSuffix(root, "/") + "/"
	var out []view.DiffFile
	for _, e := range t.entries {
		rel, ok := strings.CutPrefix(e.path, prefix)
		if !ok || rel == "" {
			continue
		}
		f := view.DiffFile{Path: rel}
		switch e.result.Status {
		case proto.ChatTurnAdded:
			f.Status = 'A'
		case proto.ChatTurnDeleted:
			f.Status = 'D'
		case proto.ChatTurnModified:
			f.Status = 'M'
		case proto.ChatTurnUnknown:
			f.Status = '!'
		default:
			continue
		}
		if e.result.Additions != nil && e.result.Deletions != nil {
			f.Added, f.Removed = max(0, *e.result.Additions), max(0, *e.result.Deletions)
		}
		out = append(out, f)
	}
	return out
}

// entry is the listed file at the absolute path p.
func (t *diffTurn) entry(p string) (turnEntry, bool) {
	for _, e := range t.entries {
		if e.path == p {
			return e, true
		}
	}
	return turnEntry{}, false
}

// readTurnDiff reads the chosen file of the tab's turn: before the turn and
// now. One the listing could not work out shows as such without asking again;
// after a failed listing it is asked. UI thread; the body is set loading.
func (a *App) readTurnDiff(tab *diffTab, f view.DiffFile, c *connection, serve *chanb.Client) {
	t := tab.turn
	e, ok := t.entry(path.Join(tab.diff.Repo, f.Path))
	if !ok || e.changes == nil || e.result.Status == proto.ChatTurnUnknown && !t.failed {
		tab.diff.Body = view.DiffBody{State: view.FileLoaded, Unknown: true}
		return
	}
	generation, readGeneration := tab.generation, tab.readGeneration
	p := proto.ChatTurnFileParams{Agent: t.source.agent, Record: t.source.record, File: t.source.file, Path: e.path, Changes: e.changes}
	tab.reading = true
	a.worker(func() {
		ctx, cancel := context.WithTimeout(c.ctx, chanb.CallTimeout)
		defer cancel()
		result, err := serve.ChatTurnFile(ctx, p)
		state, unknown := view.FileLoaded, false
		var old, new *editor.Buffer
		hidden := 0
		switch {
		case err != nil:
			state = view.FileFailed
		case result.Unknown:
			unknown = true
		case result.Binary:
			state = view.FileBinary
		case result.Truncated:
			state = view.FileTooLarge
		default:
			old, new, hidden = diffBuffers(f.Path, proto.GitFileVersionsResult{Old: result.Old, New: result.New})
		}
		a.o.Platform.Post(func() {
			if !a.live(c) || a.rightTabs[tab.id] != tab || tab.generation != generation || tab.readGeneration != readGeneration {
				return
			}
			tab.reading = false
			body := &tab.diff.Body
			body.State, body.Hidden, body.Unknown = state, hidden, unknown
			body.OldID, body.NewID, body.Hunks = "", "", false
			if state != view.FileLoaded || unknown {
				body.Code = nil
				return
			}
			if body.Code == nil || body.Code.Old.String() != old.String() || body.Code.New.String() != new.String() {
				body.Code = &editor.DiffState{Old: old, New: new}
			}
		})
	})
}
