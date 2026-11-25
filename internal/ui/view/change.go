package view

import (
	"cmp"
	"path"
	"strings"

	"github.com/egoist/mygo/ui"
	"github.com/egoist/mygo/ui/editor"

	"phroura/internal/textsafe"
	"phroura/internal/ui/icons"
	"phroura/internal/ui/locales"
	"phroura/internal/ui/theme"
)

// changeView builds a change doc (ADR-0120 §2), the doc id: a head of one row —
// the file's status and path, what the change is against, its lines added and
// removed, how a Markdown file and long lines show — over its change as the Git
// tab shows it, the hunks taking their buttons as there.
func changeView(c *ui.Context, t *theme.Tokens, m *Model, id string, ch *Change) {
	tx := locales.In(c.Locale())
	f := ch.File
	gitConfirmDialog(c, t, m, &ch.confirm, ch.Repo, id)
	ui.Row(c).Height(36).Shrink(0).Padding(0, theme.Space(1.5), 0, theme.Space(3.5)).Gap(theme.Space(2)).
		AlignItems(ui.Center).Children(func() {
		mono(c, t, string(f.Status), t.Type.Caption, statusColor(t, f.Status)).FontWeight(theme.Medium).Shrink(0)
		ui.Row(c).Grow(1).Shrink(1).MinWidth(0).Gap(theme.Space(2)).AlignItems(ui.Center).Children(func() {
			changePath(c, t, f)
			chipText(c, t, t.Chip.Port, changeAgainst(tx, ch)).Shrink(0)
		})
		if !ch.Gone {
			counts(c, t, f.Added, f.Removed)
		}
		ui.Row(c).Shrink(0).Gap(theme.Space(.5)).AlignItems(ui.Center).Children(func() {
			_, blk, md := ch.md.markdown(f, ch.Body)
			if md && !ch.Gone {
				diffMdSwitch(c, &ch.md, mdWhy(tx, blk))
			}
			if !md || !ch.md.show || blk != mdOK || ch.Gone {
				wrapToggle(c, t, m)
			}
		})
	})
	if ch.Gone {
		empty(c, t, icons.GitCompare, tx.ChangeGone(), tx.ChangeGoneWhy(), "", nil)
		return
	}
	// The hunks take their buttons as they do in the Git tab (§9.8), and wait for
	// a write of its.
	var bar func(*ui.Context, ui.Element, *editor.DiffHunkActions)
	if ch.Split && ch.Write && ch.Body.Hunks && fileGroup(f) != groupConflicts {
		site := hunkSite{id: id, repo: ch.Repo, body: ch.Body, busy: ch.Git != nil && ch.Git.gitBusy(), confirm: &ch.confirm}
		bar = func(c *ui.Context, el ui.Element, a *editor.DiffHunkActions) { gitHunkBar(c, t, m, site, f, el, a) }
	}
	changeBody(c, t, m, id, ch.Repo, f, ch.Body, &ch.md, 0, bar, func() { m.do(Action{Kind: DoDiffRetry, Tab: id}) })
}

// changePath is a change doc's path in its head, from the worktree: a renamed
// file's old path first, then the directory muted and the name in Text.
func changePath(c *ui.Context, t *theme.Tokens, f DiffFile) {
	ui.Row(c).Shrink(1).MinWidth(0).AlignItems(ui.Center).Children(func() {
		if f.Old != "" {
			mono(c, t, textsafe.MiddlePath(f.Old, 48)+" → ", t.Type.Small, t.Color.TextMuted).Shrink(1).MinWidth(0)
		}
		dir, base := path.Split(f.Path)
		if dir != "" {
			mono(c, t, textsafe.MiddlePath(dir, 56), t.Type.Small, t.Color.TextMuted).Shrink(1).MinWidth(0)
		}
		mono(c, t, textsafe.Line(base, 80), t.Type.Small, t.Color.Text).FontWeight(theme.Medium).Shrink(0).MaxWidth(320)
	})
}

// changeAgainst is what a change doc's change is against, as its head says it.
func changeAgainst(tx locales.Messages, ch *Change) string {
	switch {
	case ch.Turn:
		return tx.DiffBaseTurnOption()
	case ch.Commit != "":
		return tx.ChangeCommit(changeCommits(ch.Commit))
	case ch.Split && ch.File.Status == 'U':
		return tx.GitGroupConflicts()
	case ch.Split && ch.File.Staged:
		return tx.GitGroupStaged()
	case ch.Split:
		return tx.GitGroupUnstaged()
	}
	base := textsafe.Line(cmp.Or(ch.Base, "HEAD"), 32)
	if ch.Fork {
		return tx.DiffBaseFork(base)
	}
	return tx.DiffBase(base)
}

// changeSuffix is what a change doc's tab says after the file's name, for the
// docs of one Git tab that can have the same name to tell apart (ADR-0120 §2):
// the index's, a commit's, the last turn's or another base's; "" for the working
// tree's against HEAD.
func changeSuffix(tx locales.Messages, ch *Change) string {
	switch {
	case ch == nil:
		return ""
	case ch.Turn:
		return tx.DiffBaseTurnOption()
	case ch.Commit != "":
		return changeCommits(ch.Commit)
	case ch.Split && ch.File.Staged:
		return tx.GitGroupStaged()
	case ch.Split || ch.Base == "" || ch.Base == "HEAD":
		return ""
	}
	return textsafe.Line(ch.Base, 24)
}

// changeCommits is the commits a change doc compares, short: a commit's hash, or
// the two of "A..B".
func changeCommits(s string) string {
	if a, b, ok := strings.Cut(s, ".."); ok {
		return textsafe.Line(short(a), 16) + ".." + textsafe.Line(short(b), 16)
	}
	return textsafe.Line(short(s), 16)
}
