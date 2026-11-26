package view

import (
	"path"
	"time"

	"github.com/egoist/mygo/ui"

	"phroura/internal/proto"
	"phroura/internal/textsafe"
	"phroura/internal/ui/icons"
	"phroura/internal/ui/locales"
	"phroura/internal/ui/theme"
	"phroura/internal/ui/widget"
)

// The Git tab's context menus (§9.8, §9.16): what a commit and a changed file
// offer besides their click. They copy what names them, put it where the user
// writes to the agent, and reach what the tab already does; a write goes as
// the row's buttons send it, the discard asked first. Every item is the
// user's choice: nothing here runs on its own.

// menuActs is a menu's items and what each does, built in step.
type menuActs struct {
	items []widget.MenuItem
	acts  []func()
}

func (ma *menuActs) add(it widget.MenuItem, f func()) {
	ma.items = append(ma.items, it)
	ma.acts = append(ma.acts, f)
}

func (ma *menuActs) separator() { ma.add(widget.MenuItem{Separator: true}, nil) }

// run does what item i does, if anything.
func (ma *menuActs) run(i int) {
	if i >= 0 && i < len(ma.acts) && ma.acts[i] != nil {
		ma.acts[i]()
	}
}

// copyText puts s on the clipboard through the app, which writes it off the
// UI thread: another program may hold the clipboard a while (AGENTS.md
// invariant 8).
func copyText(m *Model, s string) {
	if s != "" {
		m.do(Action{Kind: DoCopyText, Name: s})
	}
}

// insertTarget says where the menus' inserts go (§9.16): into the box of the
// shown session's Chat while that shows, as typing would, else into its
// terminal; ok is false while the Chat's box takes nothing (CanInsert).
func (m *Model) insertTarget() (chat, ok bool) {
	if m.ChatOn(m.Shown) {
		return true, m.Chats[m.Shown].CanInsert()
	}
	return false, true
}

// insertItem is the menu item that inserts, its label as terminal or chat says
// where it goes, disabled while the Chat's box takes nothing.
func insertItem(m *Model, terminal, chat string) widget.MenuItem {
	inChat, ok := m.insertTarget()
	label := terminal
	if inChat {
		label = chat
	}
	return widget.MenuItem{Icon: icons.TextCursorInput, Label: label, Disabled: !ok}
}

// commitMenu is a commit's menu (§9.8): its hash, its short hash, its subject
// and its whole message to copy, its hash to insert; then comparing the
// working tree with it, and, while the tab writes, a new branch from it. A
// hash that is not one offers only the subject.
func commitMenu(c *ui.Context, m *Model, d *Diff, id string, commit Commit) menuActs {
	tx := locales.In(c.Locale())
	var ma menuActs
	hash := commit.Hash
	ok := proto.ValidGitCommitHash(hash)
	if ok {
		ma.add(widget.MenuItem{Icon: icons.Copy, Label: tx.CommitCopyHash()}, func() { copyText(m, hash) })
		ma.add(widget.MenuItem{Icon: icons.Copy, Label: tx.CommitCopyShort()}, func() { copyText(m, short(hash)) })
	}
	ma.add(widget.MenuItem{Icon: icons.Copy, Label: tx.CommitCopySubject()}, func() {
		copyText(m, textsafe.Line(commit.Subject, 0))
	})
	if !ok {
		return ma
	}
	ma.add(widget.MenuItem{Icon: icons.Copy, Label: tx.CommitCopyMessage()}, func() {
		m.do(Action{Kind: DoHistoryCopy, Tab: id, Name: hash})
	})
	ma.add(insertItem(m, tx.CommitInsertHash(), tx.CommitInsertHashChat()), func() {
		m.do(Action{Kind: DoInsertCommit, Name: hash})
	})
	ma.separator()
	ma.add(widget.MenuItem{Icon: icons.GitCompare, Label: tx.CommitCompareFrom()}, func() { compareFromCommit(m, d, id, hash) })
	if d.Runs {
		ma.add(widget.MenuItem{Icon: icons.GitBranch, Label: tx.GitBranchNewFrom(), Disabled: d.gitBusy()}, func() {
			if m.graph.open && m.graph.tab == id {
				// The dialog is the tab's, under the full window.
				m.graph.open = false
			}
			d.branch.askNew(d, hash)
		})
	}
	return ma
}

// compareFromCommit has tab id list the working tree's changes since the
// commit hash: what the commits after it and the files not committed yet
// changed, as the base chosen in the header would (§9.8). It leaves the
// history, the full window's too, and a commit shown.
func compareFromCommit(m *Model, d *Diff, id, hash string) {
	if m.graph.open && m.graph.tab == id {
		m.graph.open = false
	}
	switch {
	case d.Mode != DiffChanges:
		d.Mode = DiffChanges
		m.do(Action{Kind: DoDiffMode, Tab: id}) // leaves a commit shown too
	case d.Compare != nil:
		m.do(Action{Kind: DoCompareClose, Tab: id})
	}
	m.do(Action{Kind: DoDiffBase, Tab: id, Name: hash})
}

// fileMenu is a changed file's menu (§9.8): open it, open its folder in the
// file browser; its paths to copy and to insert; then, while the tab writes
// in groups, what its row's buttons do, the discard last and asked first.
// A deleted file has nothing to open.
func fileMenu(c *ui.Context, m *Model, d *Diff, id string, f DiffFile) menuActs {
	tx := locales.In(c.Locale())
	var ma menuActs
	full := path.Join(d.Repo, f.Path)
	if path.IsAbs(d.Repo) {
		ma.add(widget.MenuItem{Icon: icons.File, Label: tx.GitFileOpen(), Disabled: f.Status == 'D'}, func() {
			m.do(Action{Kind: DoOpenPath, Tab: id, Path: full})
		})
		ma.add(widget.MenuItem{Icon: icons.FolderOpen, Label: tx.GitFileFolder()}, func() {
			m.do(Action{Kind: DoBrowseProject, Project: projectOfRepo(m, worktreeMainPath(d)), Dir: path.Dir(full)})
		})
		ma.separator()
	}
	ma.add(widget.MenuItem{Icon: icons.Copy, Label: tx.MenuCopyRelPath()}, func() { copyText(m, f.Path) })
	if path.IsAbs(d.Repo) {
		ma.add(widget.MenuItem{Icon: icons.Copy, Label: tx.MenuCopyFullPath()}, func() { copyText(m, full) })
		if proto.ValidInputLine(full) {
			// Not a path that holds a line break or another control, which
			// would run what follows it in a shell.
			ma.add(insertItem(m, tx.MenuInsertPath(), tx.MenuInsertPathChat()), func() {
				m.do(Action{Kind: DoInsertPath, Path: full})
			})
		}
	}
	if !d.Split || !d.Write {
		return ma
	}
	busy := d.gitBusy()
	one := []DiffFile{f}
	ma.separator()
	switch fileGroup(f) {
	case groupConflicts:
		ma.add(widget.MenuItem{Icon: icons.Check, Label: tx.GitResolve(), Disabled: busy}, func() { gitWrite(m, id, d.Repo, DoGitStage, one) })
	case groupStaged:
		ma.add(widget.MenuItem{Icon: icons.Minus, Label: tx.GitUnstage(), Disabled: busy}, func() { gitWrite(m, id, d.Repo, DoGitUnstage, one) })
	default:
		ma.add(widget.MenuItem{Icon: icons.Plus, Label: tx.GitStage(), Disabled: busy}, func() { gitWrite(m, id, d.Repo, DoGitStage, one) })
		ma.separator()
		ma.add(widget.MenuItem{Icon: icons.Undo2, Label: tx.GitDiscard(), Danger: true, Disabled: busy}, func() { d.askDiscard(one, nil, "") })
	}
	return ma
}

// fileRowMenu gives row, changed file f's, its menu; what it chooses goes into
// menu, done once the list's rows are built. Opening it chooses nothing: the
// change shown stays, as reading it is what the user may be at.
func fileRowMenu(c *ui.Context, m *Model, d *Diff, id string, f DiffFile, row ui.Element, menu *func()) {
	ma := fileMenu(c, m, d, id, f)
	if j := widget.ContextMenu(c, row, ma.items); j >= 0 {
		*menu = func() { ma.run(j) }
	}
}

// commitHash is the short hash of the commit a Git tab shows, as a button that
// copies its whole hash, its tip naming it (§9.8); a check stands beside it a
// moment after, as Chat's copy buttons say they copied. Its menu is the
// commit's.
func commitHash(c *ui.Context, t *theme.Tokens, m *Model, d *Diff, id string, commit Commit) {
	tx := locales.In(c.Locale())
	if !proto.ValidGitCommitHash(commit.Hash) {
		mono(c, t, textsafe.Line(short(commit.Hash), 16), t.Type.Caption, t.Color.TextMuted).Shrink(0)
		return
	}
	b := ui.ButtonBase(c.Key("hash")).Height(t.Chip.Height).Shrink(0).Padding(0, theme.Space(1)).Margin(0, -theme.Space(1), 0, -theme.Space(1)).
		Gap(theme.Space(1)).AlignItems(ui.Center).Radius(t.Radius.Sm).Label(tx.CommitCopyHash()).Tooltip(tx.CommitHashTip(commit.Hash))
	at := ui.Local(b, commitHashKey{}, func() time.Time { return time.Time{} })
	if b.Hovered() {
		b.Background(t.Color.StateHover)
	}
	if b.Clicked() {
		copyText(m, commit.Hash)
		*at = c.Now()
	}
	left := chatCopiedFor - c.Now().Sub(*at)
	b.Children(func() {
		mono(c, t, short(commit.Hash), t.Type.Caption, t.Color.TextMuted)
		if left > 0 {
			icon(c, icons.Check, t.Icon.Small, t.Color.TextMuted)
		}
	})
	if left > 0 {
		c.After(left)
	}
	ma := commitMenu(c, m, d, id, commit)
	ma.run(widget.ContextMenu(c, b, ma.items))
}

// commitHashKey keys the moment commitHash last copied.
type commitHashKey struct{}
