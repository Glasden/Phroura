package view

import (
	"cmp"
	"path"
	"slices"
	"strings"

	"github.com/egoist/mygo/ui"

	"phroura/internal/proto"
	"phroura/internal/textsafe"
	"phroura/internal/ui/icons"
	"phroura/internal/ui/locales"
	"phroura/internal/ui/theme"
	"phroura/internal/ui/widget"
)

// worktreeForms keeps the dialog state for creating and removing worktrees.
type worktreeForms struct {
	newOpen        bool
	newRepo        string
	newProject     string
	newDefaultBase string
	newTab         string
	newName        string
	newBase        string
	newAfter       string // "-" (create only), QuickShell, or agent kind

	removeOpen         bool
	removeRepo         string
	removeTab          string
	removePath         string
	removeName         string
	removeBranch       string
	removeHead         string
	removeBase         string
	removeMain         bool
	removeManaged      bool
	removeBaseKnown    bool
	removeDeleteBranch bool
	removeChanges      int
	removeBaseAhead    int
	removeSessions     int
}

const worktreeAfterNone = "-"

const (
	wtMenuNewSession = iota
	wtMenuChanges
	wtMenuBrowse
	wtMenuCopyPath
	_ // separator
	wtMenuRemove
)

// askNewWorktree opens the dialog to create a managed worktree under
// <repo>/.phroura/worktrees/.
func askNewWorktree(m *Model, repo, project, defaultBase, tab string, openSession bool) {
	if repo == "" {
		return
	}
	w := &m.forms.worktree
	w.newRepo = repo
	w.newProject = cmp.Or(project, dirProject(repo))
	w.newDefaultBase = defaultBase
	w.newTab = tab
	w.newName = ""
	w.newBase = ""
	w.newAfter = worktreeAfterNone
	if openSession && !m.NoTmux {
		w.newAfter = quickFirst(&m.Settings)
	}
	w.newOpen = true
}

// askRemoveWorktree opens the removal confirmation dialog for wt.
func askRemoveWorktree(m *Model, repo, tab string, wt DiffWorktree) {
	if wt.Path == "" || wt.Main || !worktreeIdentityKnown(wt.Branch, wt.Head) {
		return
	}
	if repo == "" {
		repo = wt.Path
	}
	w := &m.forms.worktree
	w.removeRepo = repo
	w.removeTab = tab
	w.removePath = wt.Path
	w.removeName = cmp.Or(wt.Branch, path.Base(wt.Path))
	w.removeBranch = wt.Branch
	w.removeHead = wt.Head
	w.removeBase = wt.Base
	w.removeMain = wt.Main
	w.removeManaged = wt.Managed
	w.removeBaseKnown = wt.BaseKnown
	w.removeChanges = wt.Changes
	w.removeBaseAhead = wt.BaseAhead
	w.removeSessions = worktreeSessionCount(m, wt.Path, wt.Sessions)
	// Default to cleaning up the managed branch when it is already clean,
	// unoccupied, and merged into the default branch.
	w.removeDeleteBranch = wt.Managed && wt.Branch != "" && wt.Branch != wt.Base &&
		wt.Base != "" && wt.BaseKnown && wt.BaseAhead == 0 && wt.Changes == 0 && w.removeSessions == 0
	w.removeOpen = true
}

func worktreeSessionCount(m *Model, wtPath string, explicit int) int {
	if m == nil || wtPath == "" {
		return explicit
	}
	if m.WorktreeSessions != nil {
		return max(explicit, m.WorktreeSessions[wtPath])
	}
	count := 0
	for _, g := range m.Groups {
		if g.Other {
			continue
		}
		for _, s := range g.Sessions {
			if _, resuming := g.Resumes[s.Name]; resuming || s.State == widget.SessionResumable {
				continue
			}
			if g.SessionWorktrees != nil {
				if g.SessionWorktrees[s.Name] == wtPath {
					count++
				}
			} else if g.Dir == wtPath {
				count++
			}
		}
	}
	return max(explicit, count)
}

func diffWorktreeFromProject(m *Model, g Group, wt ProjectWorktree) DiffWorktree {
	return DiffWorktree{
		Path:       wt.Path,
		Branch:     wt.Branch,
		Head:       wt.Head,
		Main:       wt.Main,
		Managed:    wt.Managed,
		Base:       wt.Base,
		BaseKnown:  wt.BaseKnown,
		BaseAhead:  wt.BaseAhead,
		BaseBehind: wt.BaseBehind,
		Changes:    wt.Changes,
		Sessions:   worktreeSessionCount(m, wt.Path, 0),
	}
}

func mainPathOfGroup(g Group) string {
	if g.MainRoot != "" {
		return g.MainRoot
	}
	for _, w := range g.Worktrees {
		if w.Main && w.Path != "" {
			return w.Path
		}
	}
	return g.Dir
}

func worktreeMainPath(d *Diff) string {
	for _, w := range d.Worktrees {
		if w.Main && w.Path != "" {
			return w.Path
		}
	}
	if len(d.Worktrees) > 0 && d.Worktrees[0].Path != "" {
		return d.Worktrees[0].Path
	}
	return d.Repo
}

func worktreeDefaultBase(d *Diff) string {
	for _, w := range d.Worktrees {
		if w.Base != "" {
			return w.Base
		}
	}
	for _, w := range d.Worktrees {
		if w.Main && w.Branch != "" {
			return w.Branch
		}
	}
	return d.Base
}

func projectOfRepo(m *Model, repo string) string {
	if repo == "" {
		return ""
	}
	repo = path.Clean(repo)
	for _, g := range m.Groups {
		if g.Other {
			continue
		}
		if g.Dir == repo {
			return g.Project
		}
		for _, w := range g.Worktrees {
			if w.Path == repo {
				return g.Project
			}
		}
	}
	return dirProject(repo)
}

func worktreeNameTaken(m *Model, repo, name string) bool {
	if name == "" || repo == "" {
		return false
	}
	targetPath := path.Join(path.Clean(repo), ".phroura/worktrees", name)
	for _, g := range m.Groups {
		if g.Other {
			continue
		}
		matchesGroup := g.Dir == repo || (g.MainRoot != "" && g.MainRoot == repo)
		for _, w := range g.Worktrees {
			if w.Path == repo {
				matchesGroup = true
			}
		}
		if !matchesGroup {
			continue
		}
		for _, w := range g.Worktrees {
			if w.Path == targetPath || w.Branch == name || w.Branch == "wt/"+name {
				return true
			}
		}
	}
	for _, rt := range slices.Concat(m.Right.Tabs, m.Docs.Tabs) {
		if rt.Diff == nil {
			continue
		}
		for _, w := range rt.Diff.Worktrees {
			if w.Path == targetPath || (w.Branch == name && worktreeMainPath(rt.Diff) == repo) {
				return true
			}
		}
	}
	return false
}

func worktreeDialogs(c *ui.Context, t *theme.Tokens, m *Model) {
	tx := locales.In(c.Locale())
	w := &m.forms.worktree

	widget.Dialog(c, &w.newOpen, tx.WorktreeNewTitle(), func() ui.Element {
		name := strings.TrimSpace(w.newName)
		base := strings.TrimSpace(w.newBase)
		nameProblem := ""
		switch {
		case name != "" && !proto.ValidWorktreeName(name):
			nameProblem = tx.WorktreeNameInvalid()
		case name != "" && worktreeNameTaken(m, w.newRepo, name):
			nameProblem = tx.WorktreeNameTaken(textsafe.Line(name, 48))
		}
		baseProblem := ""
		if base != "" && !proto.ValidGitRevision(base) {
			baseProblem = tx.WorktreeBaseInvalid()
		}
		canSubmit := name != "" && nameProblem == "" && baseProblem == ""

		var nameInput, baseInput, cancel, ok ui.Element
		ui.Column(c).Gap(theme.Space(3)).Children(func() {
			ui.Column(c).Gap(theme.Space(1.5)).Children(func() {
				formField(c, t, tx.WorktreeNameLabel(), func() {
					nameInput = textField(c, t, &w.newName, tx.WorktreeNameLabel(), tx.WorktreeNamePlaceholder(), true)
				})
				hint(c, t, nameProblem)
				previewName := cmp.Or(name, tx.WorktreeNamePlaceholder())
				previewPath := path.Join(w.newRepo, ".phroura/worktrees", previewName)
				para(c, tx.WorktreePathPreview(textsafe.MiddlePath(previewPath, 56)), t.Type.Caption, t.Color.TextMuted)
			})
			ui.Column(c).Gap(theme.Space(1.5)).Children(func() {
				basePlaceholder := tx.WorktreeBasePlaceholder()
				formField(c, t, tx.WorktreeBaseLabel(), func() {
					baseInput = textField(c, t, &w.newBase, tx.WorktreeBaseLabel(), basePlaceholder, true)
				})
				hint(c, t, baseProblem)
			})
			if !m.NoTmux {
				entries := quickAll(&m.Settings, tx)
				opts := make([]widget.Option[string], 0, len(entries)+1)
				opts = append(opts, widget.Option[string]{Value: worktreeAfterNone, Label: tx.WorktreeOpenNone()})
				for _, e := range entries {
					opts = append(opts, widget.Option[string]{Value: e.Kind, Label: e.newSessionLabel(tx)})
				}
				formField(c, t, tx.WorktreeOpenWithLabel(), func() {
					widget.Select(c, &w.newAfter, opts).Label(tx.WorktreeOpenWithLabel())
				})
			}
		})
		widget.DialogActions(c, func() {
			cancel = widget.Button(c, widget.Secondary, tx.DialogCancel())
			ok = widget.Button(c, widget.Primary, tx.WorktreeCreateAction(), widget.Disabled(!canSubmit))
		})
		if cancel.Clicked() {
			w.newOpen = false
		}
		submitted := ok.Clicked() || (canSubmit && (nameInput.Submitted() || baseInput.Submitted()))
		if submitted {
			w.newOpen = false
			openSession := !m.NoTmux && w.newAfter != "" && w.newAfter != worktreeAfterNone
			agent := ""
			if openSession && w.newAfter != QuickShell {
				agent = w.newAfter
			}
			m.do(Action{
				Kind:    DoNewWorktree,
				Dir:     w.newRepo,
				Project: w.newProject,
				Name:    name,
				Base:    base,
				Tab:     w.newTab,
				On:      openSession,
				Agent:   agent,
			})
		}
		return nameInput
	})

	widget.Dialog(c, &w.removeOpen, tx.WorktreeRemoveTitle(textsafe.Line(w.removeName, 40)), func() ui.Element {
		var risks []string
		switch {
		case w.removeChanges > 0:
			risks = append(risks, tx.WorktreeRiskDirty(w.removeChanges))
		case w.removeChanges < 0:
			risks = append(risks, tx.WorktreeRiskUnknownDirty())
		}
		rawBranch := w.removeBranch
		rawBase := w.removeBase
		branch := textsafe.Line(rawBranch, 48)
		base := textsafe.Line(rawBase, 48)
		mergeKnown := w.removeBaseKnown && rawBase != ""
		if rawBranch == "" {
			switch {
			case !mergeKnown:
				risks = append(risks, tx.WorktreeRiskDetachedUnknown())
			case w.removeBaseAhead > 0:
				risks = append(risks, tx.WorktreeRiskDetachedCommits(w.removeBaseAhead, base))
			}
		} else {
			switch {
			case !mergeKnown:
				risks = append(risks, tx.WorktreeRiskBranchUnknown(branch))
			case w.removeBaseAhead > 0:
				risks = append(risks, tx.WorktreeRiskUnmergedCommits(branch, w.removeBaseAhead, base))
			}
		}
		if w.removeSessions > 0 {
			risks = append(risks, tx.WorktreeRiskSessions(w.removeSessions))
		}
		needsForce := len(risks) > 0

		var cancel, ok ui.Element
		ui.Column(c).Gap(theme.Space(2.5)).Children(func() {
			para(c, tx.WorktreeRemoveBody(textsafe.MiddlePath(w.removePath, 64)), t.Type.Body, t.Color.TextSecondary)
			if rawBranch != "" && (rawBranch != rawBase || w.removeBaseAhead > 0) {
				widget.Checkbox(c, &w.removeDeleteBranch, tx.WorktreeRemoveDeleteBranch(branch))
			}
			if needsForce {
				ui.Column(c).Gap(theme.Space(1.5)).Padding(theme.Space(2.5), theme.Space(3)).
					Radius(t.Radius.Md).Background(t.Color.Stage).Border(1, t.Color.Border).Children(func() {
					para(c, tx.WorktreeRemoveForceHint(), t.Type.Small, t.Color.Text).FontWeight(theme.Medium)
					for _, risk := range risks {
						ui.Row(c).Gap(theme.Space(1.5)).AlignItems(ui.Center).Children(func() {
							icon(c, icons.TriangleAlert, t.Icon.Small, t.Color.Warning).Shrink(0)
							para(c, risk, t.Type.Small, t.Color.Text).Grow(1).Shrink(1).MinWidth(0)
						})
					}
				})
			}
		})
		widget.DialogActions(c, func() {
			cancel = widget.Button(c, widget.Secondary, tx.DialogCancel())
			if needsForce {
				ok = widget.Button(c, widget.DangerSolid, tx.WorktreeRemoveForceAction())
			} else {
				ok = widget.Button(c, widget.Danger, tx.WorktreeRemoveAction())
			}
		})
		if cancel.Clicked() {
			w.removeOpen = false
		}
		if ok.Clicked() {
			w.removeOpen = false
			m.do(Action{
				Kind:         DoRemoveWorktree,
				Dir:          w.removeRepo,
				Tab:          w.removeTab,
				Path:         w.removePath,
				Branch:       w.removeBranch,
				Head:         w.removeHead,
				DeleteBranch: w.removeDeleteBranch,
				On:           needsForce,
			})
		}
		if needsForce {
			// Unsafe removals must never trigger accidentally on Enter.
			return cancel
		}
		return ok
	})
}

func projectWorktreeTitle(tx locales.Messages, wt ProjectWorktree) string {
	if wt.Branch != "" {
		return textsafe.Line(wt.Branch, 40)
	}
	if wt.Head != "" {
		return textsafe.Line(wt.Head[:min(len(wt.Head), 7)], 7)
	}
	// Neither a branch nor a commit: git could not read HEAD, which a
	// detached worktree always has.
	return tx.WorktreeHeadUnreadable()
}

func worktreeMenuItems(tx locales.Messages, m *Model, wt ProjectWorktree, canWrite bool) []widget.MenuItem {
	return []widget.MenuItem{
		{Icon: icons.Plus, Label: tx.WorktreeMenuNewSession(), Disabled: m.NoTmux},
		{Icon: icons.GitCompare, Label: tx.WorktreeMenuChanges()},
		{Icon: icons.FolderOpen, Label: tx.WorktreeMenuBrowse()},
		{Icon: icons.Copy, Label: tx.WorktreeMenuCopyPath()},
		{Separator: true},
		{Icon: icons.Trash2, Label: tx.WorktreeMenuRemove(), Danger: true, Disabled: wt.Main || !canWrite || !worktreeIdentityKnown(wt.Branch, wt.Head)},
	}
}

// worktreeIdentityKnown: the branch or commit a remove can be bound to is
// known. A tree known only by its path (outside a truncated list) has
// neither, and is not offered for removal.
func worktreeIdentityKnown(branch, head string) bool {
	return branch != "" || head != ""
}

func worktreeMenuChosen(c *ui.Context, m *Model, g Group, wt ProjectWorktree, chosen int) {
	switch chosen {
	case wtMenuNewSession:
		if m.NoTmux {
			return
		}
		openNewIn(m, worktreeHeadKey{g.Dir, wt.Path}, wt.Path)
	case wtMenuChanges:
		m.do(Action{Kind: DoOpenChanges, Dir: wt.Path})
	case wtMenuBrowse:
		m.do(Action{Kind: DoBrowseProject, Project: g.Project, Dir: wt.Path})
	case wtMenuCopyPath:
		c.WriteClipboard(wt.Path)
	case wtMenuRemove:
		if wt.Main || !g.CanWorktree {
			return
		}
		askRemoveWorktree(m, mainPathOfGroup(g), "", diffWorktreeFromProject(m, g, wt))
	}
}

func worktreeDiffMenuItems(tx locales.Messages, m *Model, gMain, canWrite bool) []widget.MenuItem {
	return []widget.MenuItem{
		{Icon: icons.Plus, Label: tx.WorktreeMenuNewSession(), Disabled: m.NoTmux},
		{Icon: icons.FolderOpen, Label: tx.WorktreeMenuBrowse()},
		{Icon: icons.Copy, Label: tx.WorktreeMenuCopyPath()},
		{Separator: true},
		{Icon: icons.Trash2, Label: tx.WorktreeMenuRemove(), Danger: true, Disabled: gMain || !canWrite},
	}
}

type worktreeHeadKey struct{ dir, path string }

// worktreeSubHeader is a worktree's label across its project's card
// (ADR-0091, ADR-0092): the branch, which opens the worktree's changes, its
// state, and a rule to the card's edge; then + opening the new-session popover
// in it and its menu's button, shown while the pointer or the keyboard's
// focus is on the label, or the menu or the popover is open, and else out of
// the way. Gone from the list (live false), it does nothing as it folds away.
func worktreeSubHeader(c *ui.Context, t *theme.Tokens, m *Model, g Group, wt ProjectWorktree, live bool) {
	tx := locales.In(c.Locale())
	key := worktreeHeadKey{g.Dir, wt.Path}
	// Compact high whether its buttons show or not, lest the rows under it
	// move as the pointer comes.
	row := ui.Row(c.Key(key)).Height(t.Height.Compact).
		Margin(theme.Space(1), 0, 0, 0).Padding(0, theme.Space(2)).
		Gap(theme.Space(1)).AlignItems(ui.Center).
		Radius(t.Radius.Md).Transition(t.Motion.Colors())
	// keys: the keyboard's focus was on the label or one of its buttons in the
	// last frame, which then show as they do for the pointer.
	keys := ui.Local(row, worktreeKeys{}, func() bool { return false })
	hovered := row.Hovered()
	branchCol := t.Color.TextSecondary
	if hovered {
		row.Background(t.Color.StateHover)
		branchCol = t.Color.Text
	}
	items := worktreeMenuItems(tx, m, wt, g.CanWorktree)
	title := projectWorktreeTitle(tx, wt)
	focused := false
	var info ui.Element
	row.Children(func() {
		info = ui.ButtonBase(c.Key("info")).Grow(1).Shrink(1).MinWidth(0).AlignSelf(ui.Stretch).
			Gap(theme.Space(1.5)).AlignItems(ui.Center).Justify(ui.Start).
			Label(title).Tooltip(textsafe.MiddlePath(wt.Path, 80))
		if info.Hovered() || info.FocusVisible() {
			row.Background(t.Color.StateHover)
			branchCol = t.Color.Text
		}
		focused = info.FocusVisible()
		if live && info.Clicked() {
			worktreeMenuChosen(c, m, g, wt, wtMenuChanges)
		}
		rowActive := hovered || info.Hovered() || info.FocusVisible()
		mainCol := t.Color.TextMuted
		mergedCol := t.Color.Success
		dirtyCol := t.Color.Warning
		if rowActive {
			mainCol = t.Color.TextSecondary
			mergedCol = t.Color.TextSecondary
			dirtyCol = t.Color.TextSecondary
		}
		info.Children(func() {
			icon(c, icons.GitBranch, t.Icon.Small, t.Color.TextMuted).Shrink(0)
			if wt.Branch != "" || wt.Head != "" {
				mono(c, t, title, t.Type.Caption, branchCol).FontWeight(theme.Medium).SingleLine().Shrink(1).MinWidth(0)
			} else {
				text(c, title, t.Type.Caption, branchCol).FontWeight(theme.Medium).SingleLine().Shrink(1).MinWidth(0)
			}
			if wt.Main {
				if !strings.EqualFold(title, tx.WorktreeMainBadge()) {
					text(c, tx.WorktreeMainBadge(), t.Type.Caption, mainCol).SingleLine().Shrink(0)
				}
			} else if wt.BaseKnown && wt.Base != "" && wt.Branch != "" && wt.Branch != wt.Base && wt.BaseAhead == 0 {
				text(c, tx.WorktreeMerged(textsafe.Line(wt.Base, 16)), t.Type.Caption, mergedCol).SingleLine().Shrink(0)
			}
			if wt.Changes > 0 {
				text(c, tx.WorktreeDirtyCount(wt.Changes), t.Type.Caption, dirtyCol).SingleLine().Shrink(0)
			}
			// The rule the label lies on, to the card's edge.
			ui.Box(c).Height(1).Grow(1).Shrink(1).MinWidth(theme.Space(2)).Background(t.Color.Hairline)
		})
		acts := ui.Row(c.Key("wt-acts")).Gap(theme.Space(.5)).Shrink(0).AlignItems(ui.Center)
		menuOpen := false
		acts.Children(func() {
			// Named for the worktree, as the labels' buttons look alike.
			addLabel := tx.WorktreeNewSessionIn(textsafe.Line(title, 64))
			if m.NoTmux {
				addLabel = tx.SidebarNoTmuxDisabled()
			}
			addBtn := widget.IconButton(c.Key("wt-add"), icons.Plus, addLabel, widget.Compact(), widget.Disabled(m.NoTmux)).Shrink(0)
			if !addBtn.Hovered() && !addBtn.Pressed() {
				addBtn.TextColor(t.Color.TextMuted)
			}
			if live && m.forms.newAt == key {
				newSessionPopover(c, t, m, addBtn, newFromWorktree)
			}
			if live && addBtn.Clicked() && !m.NoTmux {
				toggleNewIn(m, key, wt.Path)
			}
			moreBtn := widget.IconButton(c.Key("wt-more"), icons.Ellipsis, tx.WorktreeMoreFor(textsafe.Line(title, 64)), widget.Compact()).Shrink(0)
			open := ui.Local(moreBtn, moreKey{}, func() bool { return false })
			if !moreBtn.Hovered() && !moreBtn.Pressed() && !*open {
				moreBtn.TextColor(t.Color.TextMuted)
			}
			if live && moreBtn.Clicked() {
				*open = !*open
			}
			if !live {
				// Gone, its menu goes with it.
				*open = false
			}
			if chosen := widget.Menu(c, moreBtn, open, items); live && chosen >= 0 {
				worktreeMenuChosen(c, m, g, wt, chosen)
			}
			focused = focused || addBtn.FocusVisible() || moreBtn.FocusVisible()
			menuOpen = *open
		})
		if !hovered && !*keys && !menuOpen && m.forms.newAt != key {
			// Out of the way, the rule taking their room; hidden, they stay
			// in Tab's way, to show as Tab comes to them.
			acts.Width(0).Clip().Opacity(0)
		}
	})
	for _, target := range []ui.Element{info, row} {
		if chosen := widget.ContextMenu(c, target, items); live && chosen >= 0 {
			worktreeMenuChosen(c, m, g, wt, chosen)
		}
	}
	if focused != *keys {
		*keys = focused
		c.Invalidate()
	}
}

// worktreeKeys keys whether the keyboard's focus was on a worktree's label.
type worktreeKeys struct{}

func worktreeOptions(tx locales.Messages, list []ProjectWorktree) []widget.Option[string] {
	opts := make([]widget.Option[string], len(list))
	for i, w := range list {
		label := projectWorktreeTitle(tx, w)
		if w.Main {
			label = tx.WorktreeMainOption(label)
		}
		opts[i] = widget.Option[string]{Value: w.Path, Label: label}
	}
	return opts
}
