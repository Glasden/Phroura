package view

import (
	"path"
	"strconv"
	"strings"
	"time"

	"github.com/egoist/mygo/i18n"
	"github.com/egoist/mygo/ui"

	"phroura/internal/gitgraph"
	"phroura/internal/proto"
	"phroura/internal/textsafe"
	"phroura/internal/ui/icons"
	"phroura/internal/ui/locales"
	"phroura/internal/ui/theme"
	"phroura/internal/ui/widget"
)

const (
	// commitRefs is how many of a commit's names its row shows; the rest
	// are counted. commitRefWidth is the most a name takes of the row.
	commitRefs     = 2
	commitRefWidth = 132
	// commitNarrow is the width under which a row shows one name, no wider
	// than commitRefNarrow: the subject keeps half the row (ADR-0031).
	commitNarrow    = 430
	commitRefNarrow = 104
	// commitRefWide is the most a name takes of a wide row.
	commitRefWide = 220
	// commitWide is the width from which a row has room for the author and
	// the commit's short hash beside its subject (§9.8).
	commitWide = 560
	// commitMessageLines is how many lines of a commit's message show
	// before they scroll.
	commitMessageLines = 5
	// shortHash is how many digits of a hash are written.
	shortHash = 7
)

// gitHead is the first row of a Git tab's header (§9.8): where it looks,
// the branch, or the worktree chooser while the repository has several;
// how the branch stands to its upstream; what the working tree is in the
// middle of; and which of the tab's two views shows.
func gitHead(c *ui.Context, t *theme.Tokens, m *Model, id string, d *Diff, act func(ActionKind), setWorktree func(string)) {
	tx := locales.In(c.Locale())
	ui.Row(c).Height(diffHeadHeight).Shrink(0).Padding(theme.Space(1), theme.Space(2), 0, theme.Space(3.5)).Gap(theme.Space(2)).
		AlignItems(ui.Center).Children(func() {
		switch {
		case len(d.Worktrees) > 1 || ((d.Write || d.Runs) && len(d.Worktrees) > 0):
			diffWorktree(c, t, m, id, d, setWorktree)
		case d.Branch != "":
			icon(c, icons.GitBranch, t.Icon.Small, t.Color.TextMuted)
			mono(c, t, textsafe.Line(d.Branch, 48), t.Type.Small, t.Color.TextSecondary).Shrink(1).MinWidth(0)
		}
		if d.Runs && d.Branch != "" {
			gitSyncMenu(c, t, m, id, d)
		} else {
			gitSync(c, t, d.GitSync)
		}
		gitOperation(c, t, d.Operation)
		grow(c)
		mode := d.Mode
		widget.Segmented(c, (*int)(&d.Mode), []string{tx.GitModeChanges(), tx.GitModeHistory()}).Label(tx.GitMode()).Shrink(0)
		if d.Mode != mode {
			act(DoDiffMode)
		}
	})
}

// gitSync says how the branch stands to its upstream as of the last fetch:
// the commits only it has, those only the upstream has, or a check mark
// while they are level. Nothing while there is no upstream or it is not
// known.
func gitSync(c *ui.Context, t *theme.Tokens, d GitSync) {
	if !d.Known() {
		return
	}
	tx := locales.In(c.Locale())
	up := textsafe.Line(d.Upstream, 64)
	if d.Ahead == 0 && d.Behind == 0 {
		ui.Row(c).Shrink(0).Label(tx.GitLevel(up)).Tooltip(tx.GitLevel(up)).Children(func() {
			icon(c, icons.Check, t.Icon.Small, t.Color.TextMuted)
		})
		return
	}
	count := func(n int, arrow icons.Name, tip string) {
		if n == 0 {
			return
		}
		ui.Row(c).Shrink(0).AlignItems(ui.Center).Label(tip).Tooltip(tip).Children(func() {
			icon(c, arrow, t.Icon.Small, t.Color.TextSecondary)
			mono(c, t, strconv.Itoa(n), t.Type.Caption, t.Color.TextSecondary)
		})
	}
	count(d.Ahead, icons.ArrowUp, tx.GitAhead(d.Ahead, up))
	count(d.Behind, icons.ArrowDown, tx.GitBehind(d.Behind, up))
}

// gitSyncWords says in words what gitSync draws, "" for nothing.
func gitSyncWords(tx locales.Messages, d GitSync) string {
	if !d.Known() {
		return ""
	}
	up := textsafe.Line(d.Upstream, 64)
	if d.Ahead == 0 && d.Behind == 0 {
		return tx.GitLevel(up)
	}
	var words []string
	if d.Ahead > 0 {
		words = append(words, tx.GitAhead(d.Ahead, up))
	}
	if d.Behind > 0 {
		words = append(words, tx.GitBehind(d.Behind, up))
	}
	return strings.Join(words, " · ")
}

// gitSyncWidth is about how wide gitSync draws d in a row of gap
// Space(1): it decides whether there is room, not where things go.
func (m *Model) gitSyncWidth(t *theme.Tokens, d GitSync) float32 {
	if d.Ahead == 0 && d.Behind == 0 {
		return t.Icon.Small
	}
	w := float32(0)
	for _, n := range []int{d.Ahead, d.Behind} {
		if n > 0 {
			if w > 0 {
				w += theme.Space(1)
			}
			w += t.Icon.Small + m.textWidth(t, strconv.Itoa(n), t.Type.Caption)
		}
	}
	return w
}

// Known reports whether there is an upstream and how the branch stands
// to it is known: whether gitSync shows anything.
func (d GitSync) Known() bool {
	return d.Upstream != "" && d.Ahead >= 0 && d.Behind >= 0
}

// gitOperation is the chip of what the working tree is in the middle of:
// a state to see, which the terminal or the agent ends (ADR-0031).
func gitOperation(c *ui.Context, t *theme.Tokens, op string) {
	tx := locales.In(c.Locale())
	name := gitOperationName(tx, op)
	if name == "" {
		return
	}
	st := theme.ChipStyle{Background: colorTint(t, t.Color.Warning), Text: t.Color.Text}
	chip(c, t, st, func() {
		icon(c, icons.TriangleAlert, t.Icon.Small, t.Color.Warning)
		text(c, name, t.Type.Caption, st.Text)
	}).Tooltip(tx.GitOpTip())
}

// gitOperationName is the chip's text for op, "" for none known.
func gitOperationName(tx locales.Messages, op string) string {
	switch op {
	case proto.GitOpRebase:
		return tx.GitOpRebase()
	case proto.GitOpAm:
		return tx.GitOpAm()
	case proto.GitOpMerge:
		return tx.GitOpMerge()
	case proto.GitOpCherryPick:
		return tx.GitOpCherryPick()
	case proto.GitOpRevert:
		return tx.GitOpRevert()
	case proto.GitOpBisect:
		return tx.GitOpBisect()
	}
	return ""
}

// historyHead is the header's second row over the commits (§9.8): which
// of them the list shows, and the button that shows the history over the
// whole window, where the graph has its room. It reports that the button
// did: the list is the full-window view's to build from this frame on.
func historyHead(c *ui.Context, t *theme.Tokens, m *Model, d *Diff, act func(ActionKind), id string) (zoomed bool) {
	tx := locales.In(c.Locale())
	ui.Row(c).Height(diffHeadHeight).Shrink(0).Padding(0, theme.Space(2), 0, theme.Space(2)).Gap(theme.Space(2)).AlignItems(ui.Center).Children(func() {
		historyScope(c, t, d, act)
		grow(c)
		if widget.IconButton(c, icons.Maximize, tx.HistoryZoom(), widget.Compact()).Shrink(0).Clicked() {
			m.ZoomHistory(id)
			zoomed = true
		}
	})
	return zoomed
}

// historyScope chooses which commits History lists, and shows that older
// ones or the first are being read behind those listed.
func historyScope(c *ui.Context, t *theme.Tokens, d *Diff, act func(ActionKind)) {
	tx := locales.In(c.Locale())
	d.commitScope = 0
	if d.History.All {
		d.commitScope = 1
	}
	was := d.commitScope
	widget.Segmented(c, &d.commitScope, []string{tx.HistoryScopeBranch(), tx.HistoryScopeAll()}).Label(tx.HistoryScope()).Shrink(0)
	if d.commitScope != was {
		d.History.All = d.commitScope == 1
		act(DoHistoryScope)
	}
	// Always there: what follows keeps its identity as it comes and goes.
	ui.Row(c).Width(t.Icon.Small).Shrink(0).Children(func() {
		if d.History.Paging || d.History.State == HistoryLoading && len(d.History.Commits) > 0 {
			widget.Spinner(c, t.Icon.Small, t.Color.TextMuted, time.Time{}, false)
		}
	})
}

// compareHead is what a Git tab's header shows under its first row while
// the tab compares commits (§9.8): the way back, the commit's short hash
// and subject or the two commits, the lines added and removed and how the
// files and the long lines show; then who committed and when, and the rest
// of the message. Without back there is no way back in it: the list of
// commits shows beside it. It returns its height past the header's two
// rows, as of the last frame.
func compareHead(c *ui.Context, t *theme.Tokens, m *Model, d *Diff, act func(ActionKind), back bool, id string) float32 {
	tx := locales.In(c.Locale())
	cmp := d.Compare
	added, removed := 0, 0
	for _, f := range d.Files {
		added += f.Added
		removed += f.Removed
	}
	way, left := tx.CompareBackChanges(), theme.Space(1.5)
	if d.Mode == DiffHistory {
		way = tx.CompareBackHistory()
	}
	if !back {
		left = theme.Space(4)
	}
	ui.Row(c).Height(diffHeadHeight).Shrink(0).Padding(0, theme.Space(2), 0, left).Gap(theme.Space(1.5)).AlignItems(ui.Center).Children(func() {
		if back && widget.IconButton(c, icons.ChevronLeft, way, widget.Compact()).Shrink(0).Clicked() {
			act(DoCompareClose)
		}
		if cmp.Commit != nil {
			commitHash(c, t, m, d, id, *cmp.Commit)
			text(c, textsafe.Line(cmp.Commit.Subject, 200), t.Type.Small, t.Color.Text).FontWeight(theme.Medium).Shrink(1).MinWidth(0)
		} else {
			base := cmp.Base
			if base == "" {
				base = cmp.Head + "^"
			}
			mono(c, t, textsafe.Line(short(base), 40)+".."+textsafe.Line(short(cmp.Head), 40), t.Type.Small, t.Color.Text).Shrink(1).MinWidth(0)
		}
		grow(c)
		counts(c, t, added, removed)
		if back {
			diffOpenCenter(c, m, d, id)
		}
		diffMdHead(c, d)
		treeToggle(c, t, &m.Settings.DiffTree)
		wrapToggle(c, t, m)
	})
	commit := cmp.Commit
	if commit == nil {
		return 0
	}
	msg := textsafe.Block(cmp.Message, 8000)
	if strings.TrimSpace(msg) == "" {
		msg = ""
	}
	why := mdWhy(tx, d.msgMd.blocked(msg))
	about := ui.Column(c.Key("commit-about")).Shrink(0).Padding(0, theme.Space(4), theme.Space(2), theme.Space(4)).Gap(theme.Space(1.5))
	about.Children(func() {
		ui.Row(c).Gap(theme.Space(1.5)).AlignItems(ui.Center).Children(func() {
			who := textsafe.Line(commit.Author, 64)
			if when := commitWhen(c, tx, commit.Time); when != "" && who != "" {
				who += " · " + when
			} else {
				who += when
			}
			text(c, who, t.Type.Caption, t.Color.TextMuted).Shrink(1).MinWidth(0)
			if commit.Local {
				st := t.Chip.Branch
				chip(c, t, st, func() {
					icon(c, icons.ArrowUp, t.Icon.Small, st.Text)
					text(c, tx.CommitLocal(), t.Type.Caption, st.Text)
				}).Padding(0, theme.Space(2), 0, theme.Space(1.5)).Tooltip(tx.HistoryLocal())
			}
			grow(c)
			if proto.ValidGitCommitHash(commit.Hash) &&
				widget.IconButton(c.Key("copy-message"), icons.Copy, tx.CommitCopyMessage(), widget.Compact()).Shrink(0).Clicked() {
				// Read anew: the body shown may not have come yet.
				m.do(Action{Kind: DoHistoryCopy, Tab: id, Name: commit.Hash})
			}
			// The message as Markdown or as it was written (ADR-0107 §3).
			if msg != "" {
				mdFlip(c, &d.msgMd, why, widget.Compact()).Shrink(0)
			}
		})
		if commit.Merge {
			text(c, tx.CommitMerge(), t.Type.Caption, t.Color.TextMuted)
		}
		if msg != "" {
			line := t.Type.Small.Size * t.Type.LineHeight
			ui.Scroll(c.Key("commit-message")).MaxHeight(commitMessageLines * line).Children(func() {
				if why != "" || d.msgMd.Source {
					para(c, msg, t.Type.Small, t.Color.TextSecondary).Selectable()
					return
				}
				// Its links go from the repository's root.
				file := path.Join(d.Repo, "COMMIT_EDITMSG")
				ui.Column(c.Key("md")).Children(func() {
					mdView(c, t, &d.msgMd, msg, false, t.Chat.ResultMarkdown, t.Color.TextSecondary, func(link string) {
						m.mdFileLink(&d.msgMd, id, file, msg, link)
					})
				})
			})
		}
	})
	return about.Bounds().H
}

// short writes a hash as its first digits; a name stays as it is.
func short(rev string) string {
	if len(rev) != 40 && len(rev) != 64 {
		return rev
	}
	for _, r := range rev {
		if !strings.ContainsRune("0123456789abcdef", r) {
			return rev
		}
	}
	return rev[:shortHash]
}

// commitWhen writes when a commit was made: as browseWhen within the day,
// then the date, with the year when it is another.
func commitWhen(c *ui.Context, tx locales.Messages, tm time.Time) string {
	if !tm.IsZero() && tm.Year() != c.Now().Year() {
		return i18n.FormatDate(c.Locale(), tm, i18n.DateOptions{Skeleton: "yMMMd"})
	}
	return browseWhen(c, tx, tm)
}

// commits is the list of a Git tab's commits (§9.8, ADR-0031), each a row
// of its lanes of the graph, the names on it, its subject and when it was
// made, and what stands for them while there are none. Choosing a commit
// shows its changes; the list's end reads older commits as it comes into
// view, once for a length, and by its button after that. chosen is the
// hash of the commit whose changes show beside the list, "" for none.
func commits(c *ui.Context, t *theme.Tokens, m *Model, d *Diff, id string, act func(ActionKind), open func(string), chosen string) {
	tx := locales.In(c.Locale())
	h := &d.History
	if len(h.Commits) == 0 {
		switch h.State {
		case HistoryFailed:
			empty(c, t, icons.TriangleAlert, tx.HistoryFailed(), "", tx.FileRetry(), func() { act(DoHistoryRetry) })
		case HistoryReady:
			empty(c, t, icons.History, tx.HistoryEmpty(), "", "", nil)
		default:
			ui.Column(c).Fill().Center().Children(func() {
				text(c, tx.FileLoading(), t.Type.Small, t.Color.TextMuted)
			})
		}
		// The list that comes is another one.
		d.commitsTop = true
		return
	}
	// A list keeps its place by the commit at its top as its rows change,
	// which is right while older commits are read under it and wrong when
	// it is read anew: the commits made since come above that one, out of
	// view, and they are the ones to see. A list that showed its first
	// commit shows the first of the one that replaces it.
	if first, last := d.commitList.Visible(); d.commitsWalk != h.Walk {
		if d.commitsTop || first == 0 || last < first {
			d.commitList.ScrollTo(0, ui.Start)
		}
		d.commitsWalk = h.Walk
	}
	d.commitsTop = false
	g := t.Graph
	lanes := min(max(h.Lanes, 1), g.MaxLanes)
	n := len(h.Commits)
	rows := n
	if h.More {
		rows++
	}
	box := ui.Column(c.Key("commits")).Grow(1).Shrink(1).MinHeight(0)
	// The last frame's width: none yet on the first, which is not narrow.
	width := box.Bounds().W
	wide, narrow := width >= commitWide, width > 0 && width < commitNarrow
	d.commitList.Key = func(i int) any {
		if i >= n {
			return "more"
		}
		return h.Commits[i].Hash
	}
	var clicked string
	var menu func()
	box.Children(func() {
		ui.List(c, &d.commitList, rows, func(i int) {
			if i >= n {
				if asked := [2]int{h.Walk, n}; !h.Paging && d.commitsAsked != asked {
					d.commitsAsked = asked
					act(DoHistoryMore)
				}
				commitsMore(c, t, h, act)
				return
			}
			var row gitgraph.Row
			if i < len(h.Rows) {
				row = h.Rows[i]
			}
			commit := h.Commits[i]
			hit, b := commitRow(c, t, commit, row, lanes, h.Lanes > g.MaxLanes, wide, narrow, commit.Hash == chosen)
			if hit && commit.Hash != chosen {
				clicked = commit.Hash
			}
			ma := commitMenu(c, m, d, id, commit)
			if j := widget.ContextMenu(c, b, ma.items); j >= 0 {
				menu = func() { ma.run(j) }
			}
		}).Grow(1).Shrink(1).MinHeight(0).Padding(theme.Space(.5), theme.Space(2), theme.Space(2), theme.Space(2)).Label(tx.GitModeHistory())
	})
	// Once the rows are built: the app may change the list at once.
	if clicked != "" {
		open(clicked)
	}
	if menu != nil {
		menu()
	}
}

// commitsMore is the end of a list that has older commits to read: the
// button that reads them, or that they are being read.
func commitsMore(c *ui.Context, t *theme.Tokens, h *History, act func(ActionKind)) {
	ui.Row(c).Height(t.Height.Field).Center().Children(func() {
		if h.Paging {
			widget.Spinner(c, t.Icon.Small, t.Color.TextMuted, time.Time{}, false)
			return
		}
		if widget.Button(c, widget.Ghost, locales.In(c.Locale()).HistoryMore(), widget.Compact()).Clicked() {
			act(DoHistoryMore)
		}
	})
}

// commitRow is a commit's row, lanes of the graph wide at its left, and
// reports a click, with the row for its menu. A commit no remote branch has is a ring in the graph,
// the others dots: unpushed is a state to see, not one that waits for the
// user (§5.3). A merge's subject is secondary: it tells less than the
// commits it merges. over says some row has more lanes than are drawn,
// which keeps a slot for their count; wide rows name the author and the
// hash too, narrow ones fewer names. on marks the commit whose changes
// show beside the list: what is muted elsewhere is secondary on it (§5.2).
func commitRow(c *ui.Context, t *theme.Tokens, commit Commit, row gitgraph.Row, lanes int, over, wide, narrow, on bool) (bool, ui.Element) {
	tx := locales.In(c.Locale())
	g := t.Graph
	subject := textsafe.Line(commit.Subject, 200)
	b := ui.ButtonBase(c).Height(t.Height.Control).Shrink(0).Radius(t.Radius.Md).Padding(0, theme.Space(2), 0, theme.Space(1)).
		Gap(theme.Space(1.5)).AlignItems(ui.Center).Label(subject)
	muted := t.Color.TextMuted
	switch {
	case on:
		b.Background(t.Color.StateActive)
		muted = t.Color.TextSecondary
	case b.Hovered():
		b.Background(t.Color.StateHover)
	}
	b.Children(func() {
		graph := ui.Box(c).Width(float32(lanes) * g.Lane).Height(t.Height.Control).Shrink(0).Draw(func(p *ui.Painter, r ui.Rect) {
			paintLanes(p, g, row, r, commit.Local)
		})
		if commit.Local {
			graph.Tooltip(tx.HistoryLocal())
		}
		if over {
			more := ui.Row(c).Width(theme.Space(4)).Shrink(0)
			if extra := row.Width() - g.MaxLanes; extra > 0 {
				more.Tooltip(tx.HistoryLanes(extra)).Children(func() {
					mono(c, t, "+"+strconv.Itoa(extra), t.Type.Caption, muted)
				})
			}
		}
		shown, widest := commitRefs, float32(commitRefWidth)
		switch {
		case narrow:
			shown, widest = 1, commitRefNarrow
		case wide:
			widest = commitRefWide
		}
		commitNames(c, t, commit, shown, widest)
		fg := t.Color.Text
		if commit.Merge {
			fg = t.Color.TextSecondary
		}
		text(c, subject, t.Type.Small, fg).Grow(1).Shrink(1).MinWidth(0)
		if wide {
			text(c, textsafe.Line(commit.Author, 32), t.Type.Caption, muted).Shrink(0).MaxWidth(140)
			mono(c, t, short(commit.Hash), t.Type.Caption, muted).Shrink(0)
		}
		text(c, commitWhen(c, tx, commit.Time), t.Type.Caption, muted).Shrink(0)
	})
	return b.Clicked(), b
}

// commitNames are the branches and tags on a commit, the first commitRefs
// of them as chips: the branch checked out here before the others, those
// checked out in other worktrees marked as folders, tags as tags. The rest
// are counted, and named in the count's tip. At most most show, none
// wider than widest.
func commitNames(c *ui.Context, t *theme.Tokens, commit Commit, most int, widest float32) {
	if len(commit.Refs) == 0 {
		return
	}
	tx := locales.In(c.Locale())
	refs := make([]CommitRef, 0, len(commit.Refs))
	for _, r := range commit.Refs {
		if r.Head {
			refs = append(refs, r)
		}
	}
	for _, r := range commit.Refs {
		if !r.Head {
			refs = append(refs, r)
		}
	}
	shown := min(len(refs), most)
	ui.Row(c).Shrink(0).Gap(theme.Space(1)).AlignItems(ui.Center).Children(func() {
		for _, r := range refs[:shown] {
			name := textsafe.Line(r.Name, 96)
			st, mark, tip := t.Chip.Branch, icons.Name(0), name
			switch {
			case r.Head:
				st, mark = t.Chip.Head, icons.GitBranch
			case r.Worktree:
				mark, tip = icons.Folder, tx.HistoryWorktree(name)
			case r.Kind == RefRemote:
				st = t.Chip.Ref
			case r.Kind == RefTag:
				st, mark = t.Chip.Ref, icons.Tag
			}
			chip(c, t, st, func() {
				if mark != 0 {
					icon(c, mark, t.Icon.Small, st.Text).Shrink(0)
				}
				mono(c, t, name, t.Type.Caption, st.Text).Shrink(1).MinWidth(0)
			}).Padding(0, theme.Space(1.5)).MaxWidth(widest).Shrink(1).Tooltip(tip)
		}
		if rest := refs[shown:]; len(rest) > 0 || commit.RefsMore {
			names := make([]string, 0, len(rest))
			for _, r := range rest {
				names = append(names, textsafe.Line(r.Name, 96))
			}
			count := "+" + strconv.Itoa(len(rest))
			if commit.RefsMore {
				count += "…"
				names = append(names, "…")
			}
			mono(c, t, count, t.Type.Caption, t.Color.TextSecondary).Shrink(0).Tooltip(strings.Join(names, "\n"))
		}
	})
}

// paintLanes draws a row of the commit graph in r: the lines of the upper
// half, those of the lower, and the commit's dot at the middle, a ring
// while hollow. A line that stays in its lane is straight. One that ends
// at the dot comes down its lane and turns into the dot, and one that
// leaves the dot for a parent's lane turns down into it: the lines of the
// next rows go on from them. The dot's own lines stop at its edge, so that
// a ring stays empty. Lanes past the last drawn are drawn in it.
func paintLanes(p *ui.Painter, g theme.Graph, row gitgraph.Row, r ui.Rect, hollow bool) {
	if len(g.Lanes) == 0 {
		return
	}
	x := func(lane int) float32 {
		return r.X + (float32(min(lane, g.MaxLanes-1))+.5)*g.Lane
	}
	color := func(n int) ui.Color { return g.Lanes[n%len(g.Lanes)] }
	// Half a pixel into the rows above and below, so that no seam shows
	// between two rows' lines.
	top, mid, bottom := r.Y-.5, r.Y+r.H/2, r.Y+r.H+.5
	// edge is how far from the dot's middle its own lines stop.
	edge := func(lane int) float32 {
		if lane == row.Lane {
			return g.Dot
		}
		return 0
	}
	side := func(from, to float32) float32 {
		if to < from {
			return -1
		}
		return 1
	}
	for _, e := range row.In {
		x0, x1, stop := x(e.From), x(e.To), edge(e.To)
		path := (&ui.Path{}).MoveTo(x0, top)
		if x0 == x1 {
			path.LineTo(x1, mid-stop)
		} else {
			x1 -= side(x0, x1) * stop
			path.CubeTo(x0, mid-(mid-top)*.2, x0+(x1-x0)*.3, mid, x1, mid)
		}
		p.StrokePath(path, g.Stroke, color(e.Color))
	}
	for _, e := range row.Out {
		x0, x1, stop := x(e.From), x(e.To), edge(e.From)
		if x0 == x1 {
			p.StrokePath((&ui.Path{}).MoveTo(x0, mid+stop).LineTo(x1, bottom), g.Stroke, color(e.Color))
			continue
		}
		x0 += side(x0, x1) * stop
		path := (&ui.Path{}).MoveTo(x0, mid).CubeTo(x1-(x1-x0)*.3, mid, x1, mid+(bottom-mid)*.2, x1, bottom)
		p.StrokePath(path, g.Stroke, color(e.Color))
	}
	if hollow {
		p.StrokePath((&ui.Path{}).Circle(x(row.Lane), mid, g.Dot-g.Stroke/2), g.Stroke, color(row.Color))
		return
	}
	p.FillPath((&ui.Path{}).Circle(x(row.Lane), mid, g.Dot), color(row.Color))
}
