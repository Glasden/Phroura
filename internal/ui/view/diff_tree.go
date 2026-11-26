package view

import (
	"path"
	"slices"
	"strconv"
	"strings"

	"github.com/egoist/mygo/ui"

	"phroura/internal/textsafe"
	"phroura/internal/ui/icons"
	"phroura/internal/ui/theme"
)

// The changed files as a tree (§9.8): the paths the list has, grouped by
// folder. Its folders come from the files alone, so it costs the server
// nothing: all open at first, a folder with one folder in it and nothing else
// shows as one row, as an editor's source control does.

// diffTreeListRows is how many rows the tree shows before it scrolls, until
// the user drags it. Its folders take rows too, and its rows are lower than
// the flat list's.
const diffTreeListRows = 9

// diffRow is one row of the tree.
type diffRow struct {
	key   string // its identity among the rows
	label string // a file's name; a folder's path from the folder above
	path  string // a folder's path from the repository after its tree's prefix, "" for a file
	dir   string // a folder's path from the repository
	file  int    // the file's index in Diff.Files, -1 for a folder
	depth int
	open  bool // a folder showing what lies in it
	// A file's lines added and removed, or the sum of those in a folder.
	added, removed int
}

// diffNode is a folder or a file in the tree as it is built.
type diffNode struct {
	name, path     string
	file           int
	kids           map[string]*diffNode
	added, removed int
}

// diffTree lists the rows of files as a tree: folders first, then by name;
// closed holds the folders not showing what lies in them, by their paths
// after prefix, which tells the trees of the groups apart (groupTree).
func diffTree(files []DiffFile, closed map[string]bool, prefix string) []diffRow {
	root := &diffNode{file: -1, kids: map[string]*diffNode{}}
	for i, f := range files {
		parts := strings.Split(f.Path, "/")
		n := root
		for k, name := range parts[:len(parts)-1] {
			// A folder's key never meets a file's: a file replaced by a folder
			// of its name is listed as both.
			kid := n.kids[name+"/"]
			if kid == nil {
				kid = &diffNode{name: name, path: strings.Join(parts[:k+1], "/"), file: -1, kids: map[string]*diffNode{}}
				n.kids[name+"/"] = kid
			}
			kid.added += f.Added
			kid.removed += f.Removed
			n = kid
		}
		name := parts[len(parts)-1]
		n.kids[name] = &diffNode{name: name, file: i, added: f.Added, removed: f.Removed}
	}
	var rows []diffRow
	var walk func(n *diffNode, depth int)
	walk = func(n *diffNode, depth int) {
		kids := make([]*diffNode, 0, len(n.kids))
		for _, kid := range n.kids {
			kids = append(kids, kid)
		}
		slices.SortFunc(kids, func(a, b *diffNode) int {
			if (a.file < 0) != (b.file < 0) {
				if a.file < 0 {
					return -1
				}
				return 1
			}
			if c := strings.Compare(strings.ToLower(a.name), strings.ToLower(b.name)); c != 0 {
				return c
			}
			return strings.Compare(a.name, b.name)
		})
		for _, kid := range kids {
			if kid.file >= 0 {
				f := files[kid.file]
				rows = append(rows, diffRow{key: diffFileKey(f), label: kid.name, file: kid.file, depth: depth, added: kid.added, removed: kid.removed})
				continue
			}
			label := kid.name
			for len(kid.kids) == 1 {
				var only *diffNode
				for _, k := range kid.kids {
					only = k
				}
				if only.file >= 0 {
					break
				}
				label += "/" + only.name
				kid = only
			}
			open := !closed[prefix+kid.path]
			rows = append(rows, diffRow{key: "\x00dir/" + prefix + kid.path, label: label, path: prefix + kid.path, dir: kid.path, file: -1, depth: depth, open: open, added: kid.added, removed: kid.removed})
			if open {
				walk(kid, depth+1)
			}
		}
	}
	walk(root, 0)
	return rows
}

// openToChosen opens the folders the chosen file lies in as the choice
// changes, as an agent's diff.open or a refresh makes it, so that its row
// shows; the user closing them afterwards is the user's.
func (d *Diff) openToChosen() {
	if d.Chosen < 0 || d.Chosen >= len(d.Files) || len(d.treeClosed) == 0 {
		return
	}
	f := d.Files[d.Chosen]
	if diffFileKey(f) == d.listShown {
		return
	}
	prefix := d.treePrefix(fileGroup(f))
	for p := path.Dir(f.Path); p != "." && p != "/"; p = path.Dir(p) {
		delete(d.treeClosed, prefix+p)
	}
}

// treePrefix tells the folders of group g's tree from the other groups':
// a folder closed in one stays open in the others.
func (d *Diff) treePrefix(g diffGroup) string {
	if !d.Split {
		return ""
	}
	return "\x00" + strconv.Itoa(int(g)) + "/"
}

// groupTree is the rows of the tree of group g's files, or of all the
// files with no Split, their file indexes into d.Files.
func (d *Diff) groupTree(g diffGroup) []diffRow {
	var files []DiffFile
	var index []int
	for i, f := range d.Files {
		if !d.Split || fileGroup(f) == g {
			files, index = append(files, f), append(index, i)
		}
	}
	rows := diffTree(files, d.treeClosed, d.treePrefix(g))
	for i := range rows {
		if rows[i].file >= 0 {
			rows[i].file = index[rows[i].file]
		}
	}
	return rows
}

// diffTreeFiles builds the rows of the tree in the list of changed files,
// height high each. Choosing a file shows its change; a click on a folder
// opens or closes it, as → and ← do.
func diffTreeFiles(c *ui.Context, t *theme.Tokens, m *Model, d *Diff, id string, rows []diffRow, height float32, act func(ActionKind), menu *func()) {
	for _, r := range rows {
		b := ui.ButtonBase(c.Key(r.key)).Height(height).Shrink(0).Radius(t.Radius.Sm).Padding(0, theme.Space(1.5)).
			AlignItems(ui.Center)
		if r.file < 0 {
			diffTreeFolder(c, t, m, d, id, r, b, height)
			continue
		}
		f := d.Files[r.file]
		b.Label(textsafe.MiddlePath(f.Path, 96))
		on := r.file == d.Chosen
		switch {
		case on:
			b.Background(t.Color.StateActive)
		case b.Hovered():
			b.Background(t.Color.StateHover)
		}
		if on && d.listShown != r.key {
			d.listShown = r.key
			b.ScrollIntoView()
		}
		if b.Clicked() && (!on || d.listOnly) {
			d.chooseFile(m, id, r.file, r.key, act)
		}
		b.Children(func() {
			treeLead(c, t, r.depth, height, false, false)
			ui.Row(c).Grow(1).Shrink(1).MinWidth(0).Gap(theme.Space(1.5)).AlignItems(ui.Center).Children(func() {
				icon(c, entryIcon(Entry{Name: r.label}), t.Icon.Small, t.Color.TextMuted)
				ui.Row(c).Grow(1).Shrink(1).MinWidth(0).Gap(theme.Space(1.5)).AlignItems(ui.Center).Children(func() {
					name := text(c, textsafe.Line(r.label, 80), t.Type.Small, t.Color.Text).Shrink(1).MinWidth(0)
					if on {
						name.FontWeight(theme.Medium)
					}
					if f.Old != "" {
						text(c, "← "+textsafe.MiddlePath(f.Old, 40), t.Type.Caption, t.Color.TextMuted).Shrink(1000).MinWidth(0)
					}
				})
				if d.Split && d.Write {
					diffRowEnd(c, t, m, d, id, f, b)
				} else {
					counts(c, t, f.Added, f.Removed)
				}
				ui.Box(c).Width(colGit).Shrink(0).Center().Children(func() {
					mono(c, t, string(f.Status), t.Type.Caption, statusColor(t, f.Status)).FontWeight(theme.Medium)
				})
			})
		})
		fileRowMenu(c, m, d, id, f, b, menu)
	}
}

// diffTreeFolder fills b, a folder's row, and opens or closes the folder as
// asked. Its counts are of all that lies in it, which still tells of a folder
// closed.
func diffTreeFolder(c *ui.Context, t *theme.Tokens, m *Model, d *Diff, id string, r diffRow, b ui.Element, height float32) {
	label := textsafe.Line(r.label, 120)
	b.Label(label).Expanded(r.open)
	if b.Hovered() {
		b.Background(t.Color.StateHover)
	}
	toggle := b.Clicked()
	if r.open && b.Shortcut(0, ui.KeyLeft) || !r.open && b.Shortcut(0, ui.KeyRight) {
		toggle = true
	}
	if toggle {
		if d.treeClosed == nil {
			d.treeClosed = map[string]bool{}
		}
		if r.open {
			d.treeClosed[r.path] = true
		} else {
			delete(d.treeClosed, r.path)
		}
		c.Invalidate()
	}
	b.Children(func() {
		treeLead(c, t, r.depth, height, true, r.open)
		ui.Row(c).Grow(1).Shrink(1).MinWidth(0).Gap(theme.Space(1.5)).AlignItems(ui.Center).Children(func() {
			ic := icons.Folder
			if r.open {
				ic = icons.FolderOpen
			}
			icon(c, ic, t.Icon.Small, t.Color.TextSecondary)
			text(c, label, t.Type.Small, t.Color.TextSecondary).Grow(1).Shrink(1).MinWidth(0)
			if d.Split && d.Write {
				// The folder's buttons act on its files in this group alone.
				diffFolderEnd(c, t, m, d, id, r, b)
			} else {
				counts(c, t, r.added, r.removed)
			}
			ui.Box(c).Width(colGit).Shrink(0)
		})
	})
}
