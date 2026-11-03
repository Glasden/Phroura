package view

import (
	"path"
	"strconv"
	"strings"

	"github.com/egoist/mygo/ui"
	"github.com/egoist/mygo/ui/editor"

	"phroura/internal/proto"
	"phroura/internal/textsafe"
	"phroura/internal/ui/icons"
	"phroura/internal/ui/locales"
	"phroura/internal/ui/theme"
	"phroura/internal/ui/widget"
)

// diffListRows is how many changed files the list shows before it
// scrolls; it then shows half a row more, so that the cut says there are
// more.
const diffListRows = 6

// diffSplitWidth is the body's width from which it shows the versions
// side by side; narrower, one over the other (§9.8).
const diffSplitWidth = 880

// diffView builds a diff tab (§9.8), the right island's tab id: the
// header, the changed files and the chosen one's change, or what stands
// for them.
func diffView(c *ui.Context, t *theme.Tokens, m *Model, id string, d *Diff) {
	tx := locales.In(c.Locale())
	act := func(k ActionKind) { m.do(Action{Kind: k, Tab: id}) }
	setBase := func(base string) { m.do(Action{Kind: DoDiffBase, Tab: id, Name: base}) }
	ui.Column(c.Key("diff-state")).Grow(1).Shrink(1).MinHeight(0).Children(func() {
		switch d.State {
		case DiffLoading:
			ui.Column(c).Fill().Center().Children(func() {
				text(c, tx.FileLoading(), t.Type.Small, t.Color.TextMuted)
			})
			return
		case DiffNotRepo:
			empty(c, t, icons.GitCompare, tx.DiffNotRepo(), "", "", nil)
			return
		case DiffNoGit:
			empty(c, t, icons.GitCompare, tx.DiffNoGit(), "", "", nil)
			return
		case DiffUnavailable:
			empty(c, t, icons.Unplug, tx.DiffUnavailable(), "", "", nil)
			return
		case DiffFailed:
			empty(c, t, icons.TriangleAlert, tx.DiffFailed(), "", tx.FileRetry(), func() { act(DoDiffRetry) })
			return
		}
		diffHead(c, t, d, act, setBase)
		if len(d.Files) == 0 {
			if d.Filter != "" {
				// Not the tree: what the agent narrowed the list to.
				empty(c, t, icons.GitCompare, tx.DiffCleanUnder(textsafe.Line(d.Filter, 80)), "", tx.DiffFilterAll(), func() { act(DoDiffAll) })
				return
			}
			clean := tx.DiffClean()
			if d.Staged {
				clean = tx.DiffCleanStaged()
			}
			empty(c, t, icons.GitCompare, clean, "", "", nil)
			return
		}
		diffFiles(c, t, d, act)
		diffBody(c, t, d, act)
	})
}

// diffHead is a diff tab's header (§9.8): the branch, what the changes
// are against, how often it refreshes while the server polls, the lines
// added and removed, and the switch to the staged changes alone.
func diffHead(c *ui.Context, t *theme.Tokens, d *Diff, act func(ActionKind), setBase func(string)) {
	tx := locales.In(c.Locale())
	added, removed := 0, 0
	for _, f := range d.Files {
		added += f.Added
		removed += f.Removed
	}
	ui.Row(c).Height(36).Shrink(0).Padding(0, theme.Space(2), 0, theme.Space(3.5)).Gap(theme.Space(2)).AlignItems(ui.Center).Children(func() {
		if d.Branch != "" {
			icon(c, icons.GitBranch, t.Icon.Small, t.Color.TextMuted)
			mono(c, t, textsafe.Line(d.Branch, 48), t.Type.Small, t.Color.TextSecondary).Shrink(1).MinWidth(0)
		}
		diffBase(c, t, d, setBase)
		if d.Filter != "" {
			diffFilter(c, t, d.Filter, func() { act(DoDiffAll) })
		}
		if d.Poll > 0 {
			text(c, "· "+tx.DiffPoll(max(1, int(d.Poll.Seconds()+.5))), t.Type.Caption, t.Color.TextMuted).Shrink(1).MinWidth(0)
		}
		grow(c)
		counts(c, t, added, removed)
		staged := d.Staged
		widget.Switch(c, &d.Staged, tx.DiffStaged()).Shrink(0)
		if d.Staged != staged {
			act(DoDiffStaged)
		}
	})
}

// diffFilter is the header's chip of the path an agent's diff.open
// narrowed the list to (§9.8), which would otherwise pass for all the
// changes: clicking it lists them all.
func diffFilter(c *ui.Context, t *theme.Tokens, filter string, all func()) {
	label := locales.In(c.Locale()).DiffFilterAll()
	st := t.Chip.Port
	b := ui.ButtonBase(c).Label(label).Tooltip(label).Height(t.Chip.Height).Shrink(1).MinWidth(0).
		Padding(0, theme.Space(1.5), 0, theme.Space(2)).Gap(theme.Space(1)).AlignItems(ui.Center).
		Radius(t.Chip.Radius).Background(st.Background).Transition(t.Motion.Colors())
	if b.Hovered() {
		b.Background(t.Color.StateActive)
	}
	if b.Clicked() {
		all()
	}
	b.Children(func() {
		icon(c, icons.ListFilter, t.Icon.Small, st.Text).Shrink(0)
		mono(c, t, textsafe.Line(filter, 80), t.Type.Caption, st.Text).Shrink(1).MinWidth(0)
		icon(c, icons.X, t.Icon.Small, st.Text).Shrink(0)
	})
}

// diffBaseState is the base popover's state: whether it shows, what is
// typed, whether that is no revision, and whether its field is to take
// the focus.
type diffBaseState struct {
	open, bad, focus bool
	typed            string
}

type diffBaseKey struct{}

// diffBase is the header's "against HEAD", a button opening what to
// compare with (§9.8): HEAD, or a branch, tag or commit typed, which must
// be a revision protocol §6.8 lets go to git.
func diffBase(c *ui.Context, t *theme.Tokens, d *Diff, setBase func(string)) {
	tx := locales.In(c.Locale())
	base := d.Base
	if base == "" {
		base = "HEAD"
	}
	b := ui.ButtonBase(c.Key("base")).Height(t.Chip.Height).Shrink(1).MinWidth(0).Padding(0, theme.Space(1.5)).
		Gap(theme.Space(1)).AlignItems(ui.Center).Radius(t.Chip.Radius).Label(tx.DiffBaseChoose())
	st := ui.Local(b, diffBaseKey{}, func() diffBaseState { return diffBaseState{} })
	if b.Hovered() || st.open {
		b.Background(t.Color.StateHover)
	}
	if b.Clicked() {
		st.open = !st.open
		st.typed, st.bad, st.focus = "", false, st.open
		if base != "HEAD" {
			st.typed = base
		}
	}
	b.Children(func() {
		text(c, tx.DiffBase(textsafe.Line(base, 32)), t.Type.Caption, t.Color.TextMuted).Shrink(1).MinWidth(0)
		icon(c, icons.ChevronDown, t.Icon.Small-2, t.Color.TextMuted)
	})
	choose := func(rev string) {
		if !proto.ValidGitRevision(rev) {
			st.bad = true
			return
		}
		st.open = false
		if rev != base {
			setBase(rev)
		}
	}
	var in ui.Element
	widget.Popover(c, b, &st.open, func(panel ui.Element) {
		panel.Width(t.Layout.DiffBase).Padding(theme.Space(1.5))
		ui.Column(c).Children(func() {
			ui.Row(c).Padding(theme.Space(2), theme.Space(2.5)).Children(func() {
				text(c, tx.DiffBaseTitle(), t.Type.BodyStrong, t.Color.Text)
			})
			head := ui.ButtonBase(c.Key("head")).Height(t.Height.MenuRow).Padding(0, theme.Space(2.5)).Gap(theme.Space(2)).
				AlignItems(ui.Center).Justify(ui.Start).Radius(t.Radius.Md).Label(tx.DiffBaseHead())
			if head.Hovered() {
				head.Background(t.Color.StateHover)
			}
			head.Children(func() {
				check := t.Color.Text
				if base != "HEAD" {
					check = ui.Transparent
				}
				icon(c, icons.Check, t.Icon.Small, check)
				text(c, tx.DiffBaseHead(), t.Type.Body, t.Color.Text).Shrink(1).MinWidth(0)
			})
			if head.Clicked() {
				choose("HEAD")
			}
			ui.Box(c).Height(1).Shrink(0).Margin(theme.Space(1.5), 0).Background(t.Color.Hairline)
			ui.Column(c).Padding(theme.Space(1), theme.Space(2.5), theme.Space(2.5), theme.Space(2.5)).Gap(theme.Space(2.5)).Children(func() {
				formField(c, t, tx.DiffBaseRev(), func() {
					in = textField(c, t, &st.typed, tx.DiffBaseRev(), "main", true)
					if in.Changed() {
						st.bad = false
					}
				})
				if st.bad {
					hint(c, t, tx.DiffBaseInvalid())
				}
				ui.Row(c).Children(func() {
					grow(c)
					apply := widget.Button(c, widget.Primary, tx.DiffBaseApply(), widget.Compact(), widget.Disabled(strings.TrimSpace(st.typed) == ""))
					if strings.TrimSpace(st.typed) != "" && (apply.Clicked() || in.Submitted()) {
						choose(strings.TrimSpace(st.typed))
					}
				})
			})
		})
	})
	if st.open && st.focus && in.Valid() {
		in.Focus()
		st.focus = false
	}
}

// diffFiles is the list of changed files (§9.8), diffListRows high at
// most: each a row of git's letter, the path, its directory muted, and
// the lines added and removed. Choosing one shows its change.
func diffFiles(c *ui.Context, t *theme.Tokens, d *Diff, act func(ActionKind)) {
	tx := locales.In(c.Locale())
	row, gap := t.Height.Control, theme.Space(.5)
	pad := theme.Space(.5)
	shown := float32(len(d.Files))
	if len(d.Files) > diffListRows {
		shown = diffListRows + .5
	}
	list := ui.Scroll(c.Key("diff-files")).Shrink(0).Height(shown*row+(shown-1)*gap+2*pad).
		Margin(0, theme.Space(2))
	list.Children(func() {
		ui.Column(c).Padding(pad, 0).Gap(gap).Children(func() {
			for i, f := range d.Files {
				key := f.Path
				if f.Staged {
					key += "\x00staged"
				}
				b := ui.ButtonBase(c.Key(key)).Height(row).Shrink(0).Radius(t.Radius.Md).Padding(0, theme.Space(2)).
					Gap(theme.Space(2)).AlignItems(ui.Center).Label(textsafe.MiddlePath(f.Path, 96))
				on := i == d.Chosen
				switch {
				case on:
					b.Background(t.Color.StateActive)
				case b.Hovered():
					b.Background(t.Color.StateHover)
				}
				if on && d.listShown != key {
					d.listShown = key
					b.ScrollIntoView()
				}
				if b.Clicked() && !on {
					d.Chosen = i
					d.listShown = key
					act(DoDiffChoose)
				}
				b.Children(func() {
					mono(c, t, string(f.Status), t.Type.Caption, statusColor(t, f.Status)).Width(theme.Space(3)).Shrink(0)
					diffPath(c, t, f, on)
					counts(c, t, f.Added, f.Removed)
				})
			}
		})
	})
	if d.Truncated {
		ui.Row(c).Shrink(0).Padding(theme.Space(1), theme.Space(4), 0, theme.Space(4)).Children(func() {
			text(c, tx.DiffTruncated(len(d.Files)), t.Type.Caption, t.Color.TextMuted)
		})
	}
}

// diffPath is a changed file's path in the list: its directory muted and
// its name in Text, weight 500 while chosen; a renamed file's old path
// before it, muted.
func diffPath(c *ui.Context, t *theme.Tokens, f DiffFile, on bool) {
	ui.Row(c).Grow(1).Shrink(1).MinWidth(0).AlignItems(ui.Center).Children(func() {
		if f.Old != "" {
			mono(c, t, textsafe.MiddlePath(f.Old, 40)+" → ", t.Type.Small, t.Color.TextMuted).Shrink(1).MinWidth(0)
		}
		dir, base := path.Split(f.Path)
		if dir != "" {
			mono(c, t, textsafe.MiddlePath(dir, 56), t.Type.Small, t.Color.TextMuted).Shrink(1).MinWidth(0)
		}
		name := mono(c, t, textsafe.Line(base, 80), t.Type.Small, t.Color.Text).Shrink(0).MaxWidth(280)
		if on {
			name.FontWeight(theme.Medium)
		}
	})
}

// diffBody is the chosen file's change (§9.8): a notice of hidden
// characters, then the versions in a box on Stage as the file viewer's
// code (§9.11.3), one over the other, side by side from diffSplitWidth;
// or what stands for them.
func diffBody(c *ui.Context, t *theme.Tokens, d *Diff, act func(ActionKind)) {
	tx := locales.In(c.Locale())
	if d.Chosen < 0 || d.Chosen >= len(d.Files) {
		grow(c)
		return
	}
	b := d.Body
	if b.Hidden > 0 && b.State == FileLoaded {
		ui.Box(c).Shrink(0).Height(theme.Space(2))
		strip(c, t, icons.TriangleAlert, t.Color.Warning, tx.FileHidden(b.Hidden), nil)
	}
	f := d.Files[d.Chosen]
	key := "diff-body-" + f.Path
	if f.Staged {
		key += "\x00staged"
	}
	ui.Column(c.Key(key)).Grow(1).Shrink(1).MinHeight(0).Children(func() {
		switch {
		case b.State == FileLoading:
			ui.Column(c).Fill().Center().Children(func() {
				text(c, tx.FileLoading(), t.Type.Small, t.Color.TextMuted)
			})
		case b.State == FileBinary:
			empty(c, t, icons.File, tx.DiffBinary(), "", "", nil)
		case b.State == FileTooLarge:
			empty(c, t, icons.FileText, tx.DiffTooLarge(), "", "", nil)
		case b.State != FileLoaded || b.Code == nil:
			empty(c, t, icons.TriangleAlert, tx.DiffFileFailed(), "", tx.FileRetry(), func() { act(DoDiffChoose) })
		default:
			diffCode(c, t, b.Code, f.Path)
		}
	})
}

// diffCode lays out and themes the versions as the file viewer's code
// (§9.11.3), read only, in a box on Stage inset in the island.
func diffCode(c *ui.Context, t *theme.Tokens, dv *editor.DiffState, name string) {
	box := ui.Box(c).Grow(1).Shrink(1).MinHeight(0).Margin(theme.Space(2), theme.Space(2.5), theme.Space(2.5), theme.Space(2.5)).
		Padding(theme.Space(1), 0).Radius(t.Radius.Lg).Background(t.Color.Stage).Border(1, t.Color.Hairline).Clip()
	dv.Editable = false
	dv.Theme = t.Code.DiffTheme
	dv.Font = ui.Font{Family: t.Font.Mono, Size: t.Type.Small.Size, Features: "calt=0, liga=0"}
	dv.Indicators = editor.DiffClassic
	dv.Layout = editor.DiffUnified
	if box.Bounds().W >= diffSplitWidth {
		dv.Layout = editor.DiffSplit
	}
	box.Label(path.Base(name)).Children(func() {
		editor.DiffView(c, dv).Fill()
	})
}

// counts shows +added -removed in tabular digits.
func counts(c *ui.Context, t *theme.Tokens, added, removed int) {
	ui.Row(c).Gap(theme.Space(1.5)).Shrink(0).Children(func() {
		if added > 0 {
			mono(c, t, "+"+strconv.Itoa(added), t.Type.Caption, t.Diff.AddedCount)
		}
		if removed > 0 {
			mono(c, t, "-"+strconv.Itoa(removed), t.Type.Caption, t.Diff.RemovedCount)
		}
	})
}

// statusColor is the color of a git status letter (§5.4).
func statusColor(t *theme.Tokens, s byte) ui.Color {
	switch s {
	case 'M':
		return t.Diff.Modified
	case 'A':
		return t.Diff.Addition
	case 'D':
		return t.Diff.Deletion
	case 'R':
		return t.Diff.Renamed
	}
	return t.Diff.Untracked
}
