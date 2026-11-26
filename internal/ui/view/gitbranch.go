package view

import (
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

// The Git tab's branches and sync (ADR-0031 stages 3 and 4, §9.8): the
// branch section under the worktree popover's worktrees, the new-branch
// dialog, the menu the header's ahead and behind open, and what is
// confirmed first: a switch or a pull where an agent is at work, and the
// deletion of a branch git kept as not merged. Every write is the user's
// click; the controller sends what the click says and asks nothing more.

// gitBranchRows is how many branches the popover shows before they
// scroll; past it, a field narrows them.
const gitBranchRows = 6

// gitPublishRemotes is how many remotes the sync menu offers to publish
// to: origin first, then by name.
const gitPublishRemotes = 4

// gitBranchUI is a Git tab's state for its branches and sync, the view's:
// what the popover's field narrows the branches to, the new-branch dialog
// and the confirmation, each for the worktree it was opened in.
type gitBranchUI struct {
	filter string

	newOpen, newSwitch        bool
	newRepo, newName, newBase string

	askOpen  bool
	askKind  gitAskKind
	askRepo  string
	askCount int
	ask      Action // what the confirmation sends
}

// gitAskKind is what a confirmation asks about.
type gitAskKind int

const (
	gitAskSwitch gitAskKind = iota // switching where an agent works
	gitAskPull                     // pulling where an agent works
	gitAskDelete                   // deleting a branch with commits only it has
)

// askNew opens the new-branch dialog for d's worktree, starting at base,
// "" for the commit checked out; switching to it is on unless something
// is in the middle of the working tree, which a switch would not leave.
func (st *gitBranchUI) askNew(d *Diff, base string) {
	st.newOpen, st.newRepo, st.newName, st.newBase = true, d.Repo, "", base
	st.newSwitch = d.Operation == ""
}

// confirm sends act, a switch or a pull, at once, or first asks while an
// agent is at work in the worktree: the files change under it.
func (st *gitBranchUI) confirm(m *Model, d *Diff, kind gitAskKind, act Action, count int) {
	if !d.AgentHere {
		m.do(act)
		return
	}
	st.askOpen, st.askKind, st.askRepo, st.ask, st.askCount = true, kind, d.Repo, act, count
}

// askDelete asks before deleting with force the branch name, at hash,
// that git kept as not merged.
func (st *gitBranchUI) askDelete(id string, d *Diff, name, hash string) {
	st.askOpen, st.askKind, st.askRepo = true, gitAskDelete, d.Repo
	st.ask = Action{Kind: DoGitBranchDelete, Tab: id, Dir: d.Repo, Name: name, Head: hash, Force: true}
}

// gitRemoteBranch is a remote-tracking branch no local branch is named
// after: choosing it makes Local, which tracks it, and switches to it.
type gitRemoteBranch struct {
	DiffBranch
	Local string
}

// gitBranchLists are the popover's branches with typed in their names:
// the local ones, the one checked out first, then the newest first as the
// server lists them; then the remote-tracking ones no local branch has the
// name of. Names git would not take are left out.
func gitBranchLists(d *Diff, typed string) (local []DiffBranch, remote []gitRemoteBranch) {
	typed = strings.ToLower(strings.TrimSpace(typed))
	match := func(name string) bool { return typed == "" || strings.Contains(strings.ToLower(name), typed) }
	have := map[string]bool{}
	for _, b := range d.Refs.Branches {
		if b.Remote || !proto.ValidGitBranch(b.Name) {
			continue
		}
		have[b.Name] = true
		if match(b.Name) {
			local = append(local, b)
		}
	}
	slices.SortStableFunc(local, func(a, b DiffBranch) int {
		switch {
		case a.Name == d.Branch && b.Name != d.Branch:
			return -1
		case b.Name == d.Branch && a.Name != d.Branch:
			return 1
		}
		return 0
	})
	for _, b := range d.Refs.Branches {
		if !b.Remote || !proto.ValidGitBranch(b.Name) {
			continue
		}
		name := gitRemoteLocal(d.Refs.Remotes, b.Name)
		if name == "" || name == "HEAD" || have[name] || !proto.ValidGitBranch(name) || !match(b.Name) {
			continue
		}
		remote = append(remote, gitRemoteBranch{DiffBranch: b, Local: name})
	}
	return local, remote
}

// gitRemoteLocal is the name of a remote-tracking branch without its
// remote's, which may hold "/" itself: the longest of remotes it starts
// with, or up to its first "/" while there are none.
func gitRemoteLocal(remotes []string, name string) string {
	best := ""
	for _, r := range remotes {
		if len(r) > len(best) && strings.HasPrefix(name, r+"/") {
			best = r
		}
	}
	if best != "" {
		return name[len(best)+1:]
	}
	if _, rest, ok := strings.Cut(name, "/"); ok {
		return rest
	}
	return ""
}

// gitBranches is the worktree popover's branch section (§9.8): its title
// with "New branch…", why nothing switches while the working tree is in
// the middle of something, and the branches, narrowed by a field when
// they are many. A local branch's row switches to it, or shows the
// worktree that has it; its menu switches, starts a new branch there or
// deletes it. A remote-tracking one's makes a branch tracking it and
// switches to that. open is the popover's.
func gitBranches(c *ui.Context, t *theme.Tokens, m *Model, id string, d *Diff, open *bool, choose func(string)) {
	tx := locales.In(c.Locale())
	st := &d.branch
	busy := d.gitBusy()
	op := gitOperationName(tx, d.Operation)
	canSwitch := !busy && op == ""
	ui.Box(c).Height(1).Shrink(0).Margin(theme.Space(1.5), 0).Background(t.Color.Hairline)
	ui.Row(c).Padding(theme.Space(1), theme.Space(2.5)).AlignItems(ui.Center).Children(func() {
		text(c, tx.GitBranchesTitle(), t.Type.BodyStrong, t.Color.Text)
		grow(c)
		b := widget.Button(c.Key("new-branch"), widget.Ghost, tx.GitBranchNew(), widget.Compact(), widget.Icon(icons.Plus),
			widget.Disabled(busy)).Shrink(0)
		if b.Clicked() {
			*open = false
			st.askNew(d, "")
			c.Invalidate()
		}
	})
	if op != "" {
		ui.Row(c).Padding(0, theme.Space(2.5), theme.Space(1), theme.Space(2.5)).Gap(theme.Space(1.5)).AlignItems(ui.Center).
			Children(func() {
				icon(c, icons.TriangleAlert, t.Icon.Small, t.Color.Warning).Shrink(0)
				text(c, tx.GitBranchOperation(op), t.Type.Caption, t.Color.TextSecondary).Shrink(1).MinWidth(0)
			})
	}
	if d.Refs.Branches == nil {
		ui.Row(c).Height(t.Height.Control).Padding(0, theme.Space(2.5)).AlignItems(ui.Center).Children(func() {
			text(c, tx.GitBranchLoading(), t.Type.Small, t.Color.TextMuted)
		})
		return
	}
	if all, remote := gitBranchLists(d, ""); len(all)+len(remote) > gitBranchRows {
		ui.Column(c).Padding(theme.Space(.5), theme.Space(2.5), theme.Space(1.5), theme.Space(2.5)).Children(func() {
			textField(c, t, &st.filter, tx.GitBranchFilter(), tx.GitBranchFilter(), false)
		})
	} else {
		st.filter = ""
	}
	local, remote := gitBranchLists(d, st.filter)
	if len(local)+len(remote) == 0 {
		ui.Row(c).Height(t.Height.Control).Padding(0, theme.Space(2.5)).AlignItems(ui.Center).Children(func() {
			text(c, tx.GitBranchNone(), t.Type.Small, t.Color.TextMuted)
		})
		return
	}
	row := t.Height.Control
	ui.Scroll(c.Key("branches")).MaxHeight((gitBranchRows + .5) * row).Children(func() {
		ui.Column(c).Children(func() {
			for _, b := range local {
				clicked, item := gitBranchRow(c.Key("branch:"+b.Name), t, tx, d, b, canSwitch, busy)
				other := b.Worktree != "" && b.Worktree != d.Repo
				switchTo := func() {
					*open = false
					st.confirm(m, d, gitAskSwitch, Action{Kind: DoGitSwitch, Tab: id, Dir: d.Repo, Name: b.Name}, 0)
				}
				switch {
				case clicked && b.Name == d.Branch:
					*open = false
				case clicked && other:
					*open = false
					choose(b.Worktree)
				case clicked && canSwitch:
					switchTo()
				case item == 0:
					switchTo()
				case item == 1:
					*open = false
					st.askNew(d, b.Name)
				case item == 2:
					*open = false
					copyText(m, b.Name)
				case item == 4:
					*open = false
					m.do(Action{Kind: DoGitBranchDelete, Tab: id, Dir: d.Repo, Name: b.Name, Head: b.Hash})
				}
			}
			for _, b := range remote {
				if gitRemoteRow(c.Key("remote:"+b.Name), t, tx, b, canSwitch) {
					*open = false
					st.confirm(m, d, gitAskSwitch, Action{Kind: DoGitBranchCreate, Tab: id, Dir: d.Repo, Name: b.Local,
						Base: b.Name, Track: true, On: true}, 0)
				}
			}
		})
	})
}

// gitBranchRow is a local branch in the popover: the check of the one
// checked out, its name, and the worktree that has it or when its last
// commit was made; then its menu. It returns whether the row was clicked
// and the menu's item chosen, -1 for none: 0 switches, 1 starts a new
// branch there, 2 copies its name, 4 deletes it.
func gitBranchRow(c *ui.Context, t *theme.Tokens, tx locales.Messages, d *Diff, b DiffBranch, canSwitch, busy bool) (bool, int) {
	name := textsafe.Line(b.Name, 96)
	current := b.Name == d.Branch
	other := b.Worktree != "" && b.Worktree != d.Repo
	enabled := current || other || canSwitch
	clicked, chosen := false, -1
	holder := ui.Row(c).Height(t.Height.Control).Shrink(0).AlignItems(ui.Center).Padding(0, theme.Space(1), 0, 0).
		Radius(t.Radius.Md)
	if holder.Hovered() && enabled {
		holder.Background(t.Color.StateHover)
	}
	holder.Children(func() {
		r := ui.ButtonBase(c.Key("pick")).Disabled(!enabled).Grow(1).Shrink(1).MinWidth(0).Height(t.Height.Control).
			Padding(0, theme.Space(2), 0, theme.Space(2.5)).Gap(theme.Space(2)).AlignItems(ui.Center).Justify(ui.Start).
			Radius(t.Radius.Md).Label(name)
		r.Children(func() {
			check := t.Color.Text
			if !current {
				check = ui.Transparent
			}
			icon(c, icons.Check, t.Icon.Small, check).Shrink(0)
			fg := t.Color.Text
			if !enabled {
				fg = t.Color.TextMuted
			}
			mono(c, t, name, t.Type.Small, fg).Grow(1).Shrink(1).MinWidth(0)
			if other {
				ui.Row(c).Shrink(0).Gap(theme.Space(1)).AlignItems(ui.Center).Children(func() {
					icon(c, icons.Folder, t.Icon.Small, t.Color.TextMuted)
					text(c, tx.GitBranchInWorktree(textsafe.Line(path.Base(b.Worktree), 24)), t.Type.Caption, t.Color.TextSecondary)
				})
			} else {
				text(c, commitWhen(c, tx, b.Time), t.Type.Caption, t.Color.TextSecondary).Shrink(0)
			}
		})
		clicked = r.Clicked()
		more := widget.IconButton(c.Key("more"), icons.Ellipsis, tx.GitBranchMenu(), widget.Compact()).Shrink(0)
		open := ui.Local(more, moreKey{}, func() bool { return false })
		if more.Clicked() {
			*open = !*open
		}
		chosen = widget.Menu(c, more, open, []widget.MenuItem{
			{Icon: icons.GitBranch, Label: tx.GitBranchSwitch(), Disabled: current || other || !canSwitch},
			{Icon: icons.Plus, Label: tx.GitBranchNewFrom(), Disabled: busy},
			{Icon: icons.Copy, Label: tx.GitBranchCopyName()},
			{Separator: true},
			{Icon: icons.Trash2, Label: tx.GitBranchDelete(), Danger: true, Disabled: current || b.Worktree != "" || busy},
		})
	})
	return clicked, chosen
}

// gitRemoteRow is a remote-tracking branch in the popover, which no local
// branch is named after: its name, muted, and "remote". It reports a click.
func gitRemoteRow(c *ui.Context, t *theme.Tokens, tx locales.Messages, b gitRemoteBranch, canSwitch bool) bool {
	name := textsafe.Line(b.Name, 96)
	r := ui.ButtonBase(c).Disabled(!canSwitch).Height(t.Height.Control).Shrink(0).
		Padding(0, theme.Space(2), 0, theme.Space(2.5)).Gap(theme.Space(2)).AlignItems(ui.Center).Radius(t.Radius.Md).
		Label(name + " " + tx.GitBranchRemote())
	if r.Hovered() && canSwitch {
		r.Background(t.Color.StateHover)
	}
	r.Children(func() {
		icon(c, icons.Check, t.Icon.Small, ui.Transparent).Shrink(0)
		fg := t.Color.TextSecondary
		if !canSwitch {
			fg = t.Color.TextMuted
		}
		mono(c, t, name, t.Type.Small, fg).Grow(1).Shrink(1).MinWidth(0)
		text(c, tx.GitBranchRemote(), t.Type.Caption, t.Color.TextMuted).Shrink(0)
	})
	return r.Clicked()
}

type gitSyncKey struct{}

// gitSyncMenu is the header's ahead and behind as a button (§9.8), for a
// branch checked out on a server whose git writes: the counts, the check
// while level, "Publish" without an upstream. Its menu has the most to do
// first: pull or push, publishing without an upstream, or that the two
// have diverged, which is the agent's or the terminal's; then fetching,
// with when the repository last did. Nothing goes from the button itself.
func gitSyncMenu(c *ui.Context, t *theme.Tokens, m *Model, id string, d *Diff) {
	tx := locales.In(c.Locale())
	s := d.GitSync
	st := &d.branch
	busy := d.gitBusy()
	label := gitSyncWords(tx, s)
	switch {
	case s.Upstream == "":
		label = tx.GitSyncUnpublished()
	case !s.Known():
		label = tx.GitSyncMenu()
	}
	b := ui.ButtonBase(c.Key("sync")).Height(t.Chip.Height).Shrink(0).Padding(0, theme.Space(1.5)).Gap(theme.Space(1)).
		AlignItems(ui.Center).Radius(t.Chip.Radius).Label(label).Tooltip(label)
	open := ui.Local(b, gitSyncKey{}, func() bool { return false })
	if b.Hovered() || *open {
		b.Background(t.Color.StateHover)
	}
	if b.Clicked() {
		*open = !*open
		if *open && s.Upstream == "" {
			// Where it can publish to: the remotes, read with the branches.
			m.do(Action{Kind: DoDiffRefs, Tab: id})
		}
	}
	b.Children(func() {
		count := func(n int, arrow icons.Name) {
			if n > 0 {
				ui.Row(c).Shrink(0).AlignItems(ui.Center).Children(func() {
					icon(c, arrow, t.Icon.Small, t.Color.TextSecondary)
					mono(c, t, itoa(n), t.Type.Caption, t.Color.TextSecondary)
				})
			}
		}
		switch {
		case s.Upstream == "":
			icon(c, icons.Upload, t.Icon.Small, t.Color.TextSecondary).Shrink(0)
			text(c, tx.GitSyncPublishShort(), t.Type.Caption, t.Color.TextSecondary).Shrink(0)
		case !s.Known():
			icon(c, icons.ArrowLeftRight, t.Icon.Small, t.Color.TextSecondary).Shrink(0)
			text(c, tx.GitSyncMenu(), t.Type.Caption, t.Color.TextSecondary).Shrink(0)
		case s.Ahead == 0 && s.Behind == 0:
			icon(c, icons.Check, t.Icon.Small, t.Color.TextMuted).Shrink(0)
		default:
			count(s.Ahead, icons.ArrowUp)
			count(s.Behind, icons.ArrowDown)
		}
		icon(c, icons.ChevronDown, t.Icon.Small-2, t.Color.TextMuted).Shrink(0)
	})

	var items []widget.MenuItem
	var acts []func()
	add := func(it widget.MenuItem, f func()) { items, acts = append(items, it), append(acts, f) }
	act := func(a Action) func() { return func() { m.do(a) } }
	repo := d.Repo
	switch {
	case s.Upstream == "":
		remotes := gitPublishOrder(d.Refs.Remotes)
		switch {
		case len(remotes) == 0 && d.Refs.Branches == nil:
			add(widget.MenuItem{Icon: icons.Upload, Label: tx.GitBranchLoading(), Disabled: true}, nil)
		case len(remotes) == 0:
			add(widget.MenuItem{Icon: icons.Upload, Label: tx.GitPublishNoRemote(), Disabled: true}, nil)
		}
		for _, r := range remotes {
			add(widget.MenuItem{Icon: icons.Upload, Label: tx.GitPublishTo(textsafe.Line(r, 32)), Disabled: busy},
				act(Action{Kind: DoGitPush, Tab: id, Dir: repo, Name: r}))
		}
	case s.Known() && s.Ahead > 0 && s.Behind > 0:
		add(widget.MenuItem{Icon: icons.TriangleAlert, Label: tx.GitSyncDiverged(), Disabled: true}, nil)
	default:
		up := textsafe.Line(s.Upstream, 48)
		pull := widget.MenuItem{Icon: icons.Download, Label: tx.GitPull(), Disabled: busy || d.Operation != ""}
		if s.Known() && s.Behind > 0 {
			pull.Label = tx.GitPullCount(s.Behind)
		}
		pullAct := func() {
			st.confirm(m, d, gitAskPull, Action{Kind: DoGitPull, Tab: id, Dir: repo}, max(0, s.Behind))
		}
		push := widget.MenuItem{Icon: icons.Upload, Label: tx.GitPushTo(up), Disabled: busy || s.Known() && s.Ahead == 0}
		if s.Known() && s.Ahead > 0 {
			push.Label = tx.GitPushCount(s.Ahead, up)
		}
		pushAct := act(Action{Kind: DoGitPush, Tab: id, Dir: repo})
		if s.Known() && s.Ahead > 0 {
			add(push, pushAct)
			add(pull, pullAct)
		} else {
			add(pull, pullAct)
			add(push, pushAct)
		}
	}
	add(widget.MenuItem{Separator: true}, nil)
	fetched := browseWhen(c, tx, d.FetchedAt)
	if d.FetchedAt.IsZero() {
		fetched = tx.GitFetchNever()
	}
	add(widget.MenuItem{Icon: icons.RotateCw, Label: tx.GitFetch(), Shortcut: fetched, Disabled: busy},
		act(Action{Kind: DoGitFetch, Tab: id, Dir: repo}))
	if i := widget.MenuWith(c, b, open, items, widget.MenuOptions{Label: tx.GitSyncMenu()}); i >= 0 && acts[i] != nil {
		acts[i]()
	}
}

// gitPublishOrder is where the sync menu offers to publish: origin first,
// then the other remotes by name, at most gitPublishRemotes of them.
func gitPublishOrder(remotes []string) []string {
	var out []string
	if slices.Contains(remotes, "origin") {
		out = append(out, "origin")
	}
	for _, r := range remotes {
		if r != "origin" && len(out) < gitPublishRemotes {
			out = append(out, r)
		}
	}
	return out
}

// gitBranchDialogs are a Git tab's new-branch dialog and its
// confirmation (§9.8); each closes, doing nothing, when the tab turns to
// another worktree.
func gitBranchDialogs(c *ui.Context, t *theme.Tokens, m *Model, d *Diff, id string) {
	tx := locales.In(c.Locale())
	st := &d.branch
	if st.newOpen && st.newRepo != d.Repo {
		st.newOpen = false
	}
	if st.askOpen && st.askRepo != d.Repo {
		st.askOpen = false
	}
	widget.Dialog(c, &st.newOpen, tx.GitBranchNewTitle(), func() ui.Element {
		return gitNewBranchForm(c, t, m, d, id)
	})
	title := ""
	switch st.askKind {
	case gitAskSwitch:
		title = tx.GitAskSwitchTitle(textsafe.Line(st.ask.Name, 48))
	case gitAskPull:
		title = tx.GitAskPullTitle(st.askCount)
	case gitAskDelete:
		title = tx.GitAskDeleteTitle(textsafe.Line(st.ask.Name, 48))
	}
	widget.Dialog(c, &st.askOpen, title, func() ui.Element {
		body, label, kind := tx.GitAskSwitchBody(), tx.GitAskSwitchAction(), widget.Primary
		switch st.askKind {
		case gitAskPull:
			body, label = tx.GitAskPullBody(), tx.GitAskPullAction()
		case gitAskDelete:
			h := st.ask.Head
			body = tx.GitAskDeleteBody(textsafe.Line(st.ask.Name, 64), h[:min(7, len(h))])
			label, kind = tx.GitAskDeleteAction(), widget.DangerSolid
		}
		widget.DialogText(c, body)
		var cancel, ok ui.Element
		widget.DialogActions(c, func() {
			cancel = widget.Button(c, widget.Secondary, tx.DialogCancel())
			ok = widget.Button(c, kind, label, widget.Disabled(d.gitBusy()))
		})
		if cancel.Clicked() {
			st.askOpen = false
		}
		if ok.Clicked() && !d.gitBusy() {
			st.askOpen = false
			m.do(st.ask)
		}
		// Enter must not go ahead: Cancel has the focus.
		return cancel
	})
}

// gitNewBranchForm is the new-branch dialog's body: the name, where it
// starts (the commit checked out while empty; a remote-tracking branch
// becomes its upstream), and whether to switch to it, which says so when
// an agent is at work in the worktree, and is off while the working tree
// is in the middle of something.
func gitNewBranchForm(c *ui.Context, t *theme.Tokens, m *Model, d *Diff, id string) ui.Element {
	tx := locales.In(c.Locale())
	st := &d.branch
	name, base := strings.TrimSpace(st.newName), strings.TrimSpace(st.newBase)
	nameProblem := ""
	switch {
	case name != "" && !proto.ValidGitBranch(name):
		nameProblem = tx.GitBranchNameInvalid()
	case name != "" && slices.ContainsFunc(d.Refs.Branches, func(b DiffBranch) bool { return !b.Remote && b.Name == name }):
		nameProblem = tx.GitBranchNameTaken(textsafe.Line(name, 48))
	}
	baseProblem := ""
	if base != "" && !proto.ValidGitRevision(base) {
		baseProblem = tx.WorktreeBaseInvalid()
	}
	track := base != "" && proto.ValidGitBranch(base) &&
		slices.ContainsFunc(d.Refs.Branches, func(b DiffBranch) bool { return b.Remote && b.Name == base })
	op := gitOperationName(tx, d.Operation)
	if op != "" {
		st.newSwitch = false
	}
	ready := name != "" && nameProblem == "" && baseProblem == "" && !d.gitBusy()
	var nameIn, baseIn, cancel, ok ui.Element
	ui.Column(c).Gap(theme.Space(3)).Children(func() {
		ui.Column(c).Gap(theme.Space(1.5)).Children(func() {
			formField(c, t, tx.GitBranchNameLabel(), func() {
				nameIn = textField(c, t, &st.newName, tx.GitBranchNameLabel(), "feat/…", true)
			})
			hint(c, t, nameProblem)
		})
		ui.Column(c).Gap(theme.Space(1.5)).Children(func() {
			formField(c, t, tx.GitBranchBaseLabel(), func() {
				baseIn = textField(c, t, &st.newBase, tx.GitBranchBaseLabel(), tx.GitBranchBaseCurrent(), true)
			})
			hint(c, t, baseProblem)
			if track {
				para(c, tx.GitBranchTracks(textsafe.Line(base, 48)), t.Type.Caption, t.Color.TextMuted)
			}
		})
		ui.Column(c).Gap(theme.Space(1.5)).Children(func() {
			widget.Checkbox(c, &st.newSwitch, tx.GitBranchSwitchAfter(), widget.Disabled(op != ""))
			switch {
			case op != "":
				para(c, tx.GitBranchOperation(op), t.Type.Caption, t.Color.TextSecondary)
			case st.newSwitch && d.AgentHere:
				ui.Row(c).Gap(theme.Space(1.5)).AlignItems(ui.Center).Children(func() {
					icon(c, icons.Bot, t.Icon.Small, t.Color.TextMuted).Shrink(0)
					para(c, tx.GitBranchAgentHere(), t.Type.Caption, t.Color.TextSecondary).Shrink(1).MinWidth(0)
				})
			}
		})
	})
	widget.DialogActions(c, func() {
		cancel = widget.Button(c, widget.Secondary, tx.DialogCancel())
		ok = widget.Button(c, widget.Primary, tx.GitBranchCreateAction(), widget.Disabled(!ready))
	})
	if cancel.Clicked() {
		st.newOpen = false
	}
	if ready && (ok.Clicked() || nameIn.Submitted() || baseIn.Submitted()) {
		st.newOpen = false
		m.do(Action{Kind: DoGitBranchCreate, Tab: id, Dir: st.newRepo, Name: name, Base: base, Track: track,
			On: st.newSwitch && op == ""})
	}
	return nameIn
}
