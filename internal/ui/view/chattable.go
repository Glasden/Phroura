package view

import (
	"errors"
	"image"
	"math"
	"slices"
	"strings"
	"time"

	"github.com/egoist/mygo/ui"
	"github.com/egoist/mygo/ui/markdown"
	"github.com/egoist/mygo/ui/markdown/parser"

	"phroura/internal/ui/icons"
	"phroura/internal/ui/locales"
	"phroura/internal/ui/theme"
	"phroura/internal/ui/widget"
)

// The tables of a reply (ADR-0137): each in a block of its own, a line over it saying
// what it is with the buttons that copy, picture, save and zoom it, laid out to the
// room the Chat has rather than to the column of its text: past the column, centered
// on it, up to the Chat's width; beyond that, its widest columns wrap down to
// TableLeast; beyond that, it scrolls sideways, fading at the edge that hides more.

const (
	// chatTableShotPixels is the most pixels a picture of a table has, and
	// chatTableShotSide the most along a side: a long table pictures at fewer pixels
	// to a DIP, not as a clipboard's worth of memory.
	chatTableShotPixels = 12 << 20
	chatTableShotSide   = 16000
)

// chatTableView is what a reply keeps of one of its tables.
type chatTableView struct {
	// raw is the table's source as last read, to tell when it changes; src is its
	// Markdown written out again from its cells, without what holds it (a list's
	// indent, a quote's marks), which its view shows and the copy's text is.
	raw, src string
	// cells is the text of its cells, its header first, the marks taken out: what a
	// copy as HTML and a CSV hold. A read makes new slices: the app reads them on
	// goroutines of its own.
	cells [][]string
	// runs is its cells' text in their styles, to measure: by row, then column.
	runs [][][]chatCellRun
	// widths is how wide each column's widest cell is on one line, in DIPs, as
	// sized shows it.
	widths []float32
	sized  *markdown.Theme
	fit    chatTableFit
	scroll ui.ScrollState
}

// chatCellRun is a run of a cell's text in one style.
type chatCellRun struct {
	text                       string
	code, strong, italic, link bool
}

// chatTableFit is a view of a table and the theme it shows in: the Chat's, its columns
// growing to most ems. The view tells a theme by its pointer: a new one for each width.
type chatTableFit struct {
	o    *markdown.Options
	base *markdown.Theme
	most float32
	th   *markdown.Theme
}

// opts is the options of the view, k's theme with columns most ems wide at most.
func (f *chatTableFit) opts(k *markdown.Theme, most float32, link func(string)) *markdown.Options {
	if f.o == nil {
		f.o = &markdown.Options{}
	}
	if f.th == nil || f.base != k || f.most != most {
		th := *k
		th.TableMaxColumn = most
		f.th, f.base, f.most = &th, k, most
	}
	f.o.Theme, f.o.OnLink = f.th, link
	return f.o
}

// table is what the reply keeps of its table whose source starts at start.
func (r *chatReplyView) table(start int) *chatTableView {
	tv := r.tables[start]
	if tv == nil {
		tv = &chatTableView{}
		if r.tables == nil {
			r.tables = map[int]*chatTableView{}
		}
		r.tables[start] = tv
	}
	return tv
}

// hasTables says that the reply s may hold a table: a line of only pipes, dashes,
// colons and spaces, as the one under a table's header is. Worked out once for
// each text: a reply that may hold one has each of its blocks asked about.
func (r *chatReplyView) hasTables(s string) bool {
	if !r.tablesLooked || r.tablesFor != s {
		r.tablesFor, r.tablesLooked, r.tablesMay = s, true, chatMayHoldTable(s)
	}
	return r.tablesMay
}

func chatMayHoldTable(s string) bool {
	for line := range strings.Lines(s) {
		line = strings.TrimSpace(line)
		if !strings.Contains(line, "-") || !strings.Contains(line, "|") {
			continue
		}
		if strings.Trim(line, "|-: \t>") == "" {
			return true
		}
	}
	return false
}

// read reads block i of d, a table, again as its source changes.
func (tv *chatTableView) read(d *parser.Document, i int) {
	b := d.Block(i)
	src := d.Source()
	raw := src[min(b.Start, len(src)):min(b.End, len(src))]
	if tv.cells != nil && raw == tv.raw {
		return
	}
	tv.raw = raw
	cols := len(b.Align)
	var md strings.Builder
	var cells [][]string
	var runs [][][]chatCellRun
	for r := i + 1; r < b.Next; r = d.Block(r).Next {
		row := d.Block(r)
		texts, marks, styled := make([]string, cols), make([]string, cols), make([][]chatCellRun, cols)
		k := 0
		for cell := r + 1; cell < row.Next && k < cols; cell = d.Block(cell).Next {
			if cb := d.Block(cell); cb.End > cb.Start && cb.End <= len(src) {
				marks[k] = strings.TrimSpace(src[cb.Start:cb.End])
			}
			texts[k], styled[k] = chatCellText(d.Inlines(cell))
			k++
		}
		md.WriteByte('|')
		for _, s := range marks {
			md.WriteString(" " + s + " |")
		}
		md.WriteByte('\n')
		if len(cells) == 0 {
			md.WriteByte('|')
			for _, a := range b.Align {
				md.WriteString(chatAlignMark(a) + "|")
			}
			md.WriteByte('\n')
		}
		cells, runs = append(cells, texts), append(runs, styled)
	}
	tv.src, tv.cells, tv.runs, tv.sized, tv.widths = md.String(), cells, runs, nil, nil
}

// chatAlignMark is a column's cell in the line under a table's header.
func chatAlignMark(a parser.Align) string {
	switch a {
	case parser.AlignLeft:
		return ":---"
	case parser.AlignCenter:
		return ":---:"
	case parser.AlignRight:
		return "---:"
	}
	return "---"
}

// chatCellText is the text of a cell whose inlines are in: its marks taken out, a
// line break a newline, the formatting tags of HTML gone and other tags as written;
// and its runs, to measure.
func chatCellText(in []parser.Inline) (string, []chatCellRun) {
	var b strings.Builder
	var runs []chatCellRun
	type open struct {
		next                 int
		strong, italic, link bool
	}
	var stack []open
	var cur open
	add := func(s string, code bool) {
		if s == "" {
			return
		}
		b.WriteString(s)
		runs = append(runs, chatCellRun{text: s, code: code, strong: cur.strong, italic: cur.italic, link: cur.link})
	}
	for k := range in {
		for len(stack) > 0 && k >= stack[len(stack)-1].next {
			stack = stack[:len(stack)-1]
		}
		cur = open{}
		if len(stack) > 0 {
			cur = stack[len(stack)-1]
		}
		x := &in[k]
		switch x.Kind {
		case parser.Emphasis, parser.Strong, parser.Link, parser.Strikethrough, parser.Image:
			o := cur
			o.next = x.Next
			o.italic = o.italic || x.Kind == parser.Emphasis
			o.strong = o.strong || x.Kind == parser.Strong
			o.link = o.link || x.Kind == parser.Link
			stack = append(stack, o)
		case parser.Text, parser.Math:
			add(x.Text, false)
		case parser.Code:
			add(x.Text, true)
		case parser.SoftBreak:
			add(" ", false)
		case parser.LineBreak:
			add("\n", false)
		case parser.HTML:
			switch chatHTMLTag(x.Text) {
			case "br":
				add("\n", false)
			case "b", "strong", "i", "em", "u", "s", "del", "strike", "ins", "code", "kbd", "mark", "sub", "sup", "small":
			default:
				add(x.Text, false)
			}
		case parser.FootnoteRef:
			add("[^"+x.Text+"]", false)
		}
	}
	return strings.TrimSpace(b.String()), runs
}

// chatHTMLTag is the name of the tag s, an opening or a closing one, in lower case:
// "" for HTML that is no tag, as a comment.
func chatHTMLTag(s string) string {
	s = strings.TrimPrefix(strings.TrimPrefix(s, "<"), "/")
	end := strings.IndexFunc(s, func(r rune) bool { return !('a' <= r && r <= 'z' || 'A' <= r && r <= 'Z' || '0' <= r && r <= '9') })
	if end < 0 {
		end = len(s)
	}
	return strings.ToLower(s[:end])
}

// measure is how wide each column's widest cell is on one line in DIPs, as k shows
// it: in its weight for the header and for strong text and links, code in its font.
func (tv *chatTableView) measure(c *ui.Context, k *markdown.Theme) []float32 {
	if tv.sized == k && tv.widths != nil {
		return tv.widths
	}
	cols := 0
	if len(tv.runs) > 0 {
		cols = len(tv.runs[0])
	}
	widths := make([]float32, cols)
	var spans []ui.Span
	for r, row := range tv.runs {
		for col, cell := range row {
			spans = spans[:0]
			for _, run := range cell {
				sp := ui.Span{Text: run.text, Font: k.Font, Size: k.FontSize, Italic: run.italic}
				if r == 0 || run.strong {
					sp.Weight = k.StrongWeight
				}
				if run.code {
					sp.Font, sp.Size = k.CodeFont, k.FontSize*k.CodeSize
					sp.Background, sp.Radius = k.CodeBackground, max(3, sp.Size/4)
				}
				if run.link && k.LinkWeight > sp.Weight {
					sp.Weight = k.LinkWeight
				}
				spans = append(spans, sp)
			}
			if len(spans) > 0 && col < cols {
				w, _ := c.MeasureText(0, spans...)
				widths[col] = max(widths[col], w)
			}
		}
	}
	tv.widths, tv.sized = widths, k
	return widths
}

// chatTableWidth is how wide a table whose columns' widest cells are widths wide
// shows in k with its columns growing to most ems: as mygo lays a table out, each
// column its padding and a line wider, the table a line on each side.
func chatTableWidth(widths []float32, k *markdown.Theme, most float32) float32 {
	pad := k.FontSize * k.TableCellPadding[0]
	w := float32(2)
	for _, n := range widths {
		w += min(n, most*k.FontSize) + 2*pad + 1
	}
	return w
}

// chatTableMost is how wide, in ems, the columns of a table whose columns' widest
// cells are widths wide grow in k for the table to fit room DIPs: k's TableMaxColumn
// when it fits, else the widest columns cut down alike, the narrower ones as they
// are, to a quarter of an em, not under least.
func chatTableMost(widths []float32, k *markdown.Theme, least, room float32) float32 {
	top := k.TableMaxColumn
	if top <= 0 || room <= 0 || chatTableWidth(widths, k, top) <= room {
		return top
	}
	em := k.FontSize
	left := room - chatTableWidth(widths, k, 0)
	most := float32(0)
	for i, n := range slices.Sorted(slices.Values(widths)) {
		if share := left / float32(len(widths)-i); share <= n {
			most = share
			break
		}
		left -= n
	}
	most = float32(math.Floor(float64(most/em*4))) / 4
	return min(max(most, least), top)
}

// chatTable builds table tv of the reply whose key is key: as wide as its columns'
// cells up to the column of the reply's text, past it up to room DIPs (the Chat's
// width inside its margins, 0 for none), centered on it, beyond that wrapping its
// widest columns, beyond that scrolling. part tells its copy button from the reply's.
func chatTable(c *ui.Context, t *theme.Tokens, m *Model, p *ChatPane, key ChatKey, part int, tv *chatTableView, link func(string), room float32) {
	k := t.Chat.Markdown
	widths := tv.measure(c, k)
	// The column of the text, as wide as the last frame laid it out and where; as
	// wide as it gets till then.
	at := ui.Box(c).Height(0).Shrink(0).LayoutBounds()
	col := at.W
	if col <= 0 {
		col = chatWidth(c, t)
		if room > 0 {
			col = min(col, room)
		}
	}
	room = max(room, col)
	most := chatTableMost(widths, k, t.Chat.TableLeast, room)
	out := chatTableWidth(widths, k, most) > col
	outer := ui.Column(c).Shrink(0)
	if out {
		// From the start of the room: the column's indent in it, as a list's item
		// has, or half of what the room has past the column, which is centered in it.
		shift := (room - col) / 2
		if in := at.X - p.roomX; at.W > 0 && p.roomX > 0 && in >= 0 && in <= room-col+.5 {
			shift = in
		}
		outer.Width(room).MarginStart(-shift).AlignItems(ui.Center)
	} else {
		outer.AlignItems(ui.Start)
	}
	outer.Children(func() {
		inner := ui.Column(c).Shrink(1).MinWidth(0).MaxWidth(room).Gap(t.Space(1))
		left := time.Duration(0)
		if p.copied == key && p.copiedPart == part {
			left = chatCopiedFor - c.Now().Sub(p.copiedAt)
		}
		show := inner.Hovered() || left > 0
		inner.Children(func() {
			chatTableHead(c, t, tv, show, true, chatTableButtons{
				copied: left,
				copy: func() {
					p.copied, p.copiedPart, p.copiedAt = key, part, c.Now()
					m.do(Action{Kind: DoChatTableCopy, Table: tv.payload(nil)})
				},
				picture: func() {
					m.do(Action{Kind: DoChatTableImage, Table: tv.payload(chatTablePicture(t, tv.src, tv.widths))})
				},
				save: func() { m.do(Action{Kind: DoChatTableCSV, Table: tv.payload(nil)}) },
				zoom: func() { m.tableZoom = tableZoomState{open: true, table: tv, link: link} },
			})
			chatTableScroll(c, t, tv, k, most, link)
		})
	})
}

// payload is the table as an action gives it to the app, with picture for a copy as
// an image.
func (tv *chatTableView) payload(picture func() (*image.RGBA, error)) *ChatTable {
	return &ChatTable{Markdown: tv.src, Cells: tv.cells, Picture: picture}
}

// chatTableScroll builds the view of table tv in k, its columns growing to most ems,
// scrolling sideways when it is wider than its room, what lies past an edge fading
// into the Chat.
func chatTableScroll(c *ui.Context, t *theme.Tokens, tv *chatTableView, k *markdown.Theme, most float32, link func(string)) {
	st := &tv.scroll
	ui.Column(c).Shrink(1).MinWidth(0).Children(func() {
		ui.ScrollHorizontal(c).Shrink(1).MinWidth(0).TrackScroll(st).Children(func() {
			markdown.View(c, tv.src, tv.fit.opts(k, most, link))
		})
		if st.X > .5 {
			ui.Box(c.Key("fade-start")).Absolute().Top(0).Bottom(0).Left(0).Width(t.Chat.FadeHeight).
				Gradient(t.Chat.FadeClear, t.Chat.Fade, 270).PassThrough()
		}
		if st.X < st.MaxX-.5 {
			ui.Box(c.Key("fade-end")).Absolute().Top(0).Bottom(0).Right(0).Width(t.Chat.FadeHeight).
				Gradient(t.Chat.FadeClear, t.Chat.Fade, 90).PassThrough()
		}
	})
}

// chatTableButtons is what the buttons over a table do.
type chatTableButtons struct {
	// copied is how much longer the copy button says that it copied.
	copied                    time.Duration
	copy, picture, save, zoom func()
}

// chatTableHead builds the line over table tv: what it is, and its buttons while
// show says, in room kept for them so that nothing moves as they come. compact
// builds them as a message's are; the full-window table has its close button after
// them, and no zoom.
func chatTableHead(c *ui.Context, t *theme.Tokens, tv *chatTableView, show, compact bool, do chatTableButtons) {
	tx := locales.In(c.Locale())
	var o []widget.Opt
	size, gap := t.Button.Height, t.Space(1)
	if compact {
		o, size, gap = []widget.Opt{widget.Compact()}, t.Height.Compact, t.Space(.5)
	}
	n := 3
	if do.zoom != nil {
		n = 4
	}
	rows, cols := max(len(tv.cells)-1, 0), 0
	if len(tv.cells) > 0 {
		cols = len(tv.cells[0])
	}
	ui.Row(c).Height(size).Shrink(0).AlignItems(ui.Center).Gap(t.Space(2)).Children(func() {
		text(c, tx.ChatTableLabel(rows, cols), t.Type.Small, t.Color.TextMuted).Shrink(1).MinWidth(0)
		grow(c)
		bar := ui.Row(c).Shrink(0).Width(float32(n)*size + float32(n-1)*gap).Justify(ui.End).AlignItems(ui.Center).Gap(gap)
		bar.Children(func() {
			if !show {
				return
			}
			glyph := icons.Copy
			if do.copied > 0 {
				glyph = icons.Check
			}
			if widget.IconButton(c, glyph, tx.ChatTableCopy(), o...).Clicked() {
				do.copy()
			}
			if widget.IconButton(c, icons.Image, tx.ChatTableImage(), o...).Clicked() {
				do.picture()
			}
			if widget.IconButton(c, icons.Download, tx.ChatTableCSV(), o...).Clicked() {
				do.save()
			}
			if do.zoom != nil && widget.IconButton(c, icons.Maximize, tx.ChatTableZoom(), o...).Clicked() {
				do.zoom()
			}
		})
	})
	if do.copied > 0 {
		c.After(do.copied)
	}
}

// chatTablePicture draws table src as t's Chat shows it, its columns' widest cells
// widths wide, on the Chat's ground, laid out up to TableShot DIPs wide: what a copy
// as an image puts on the clipboard. Called on the UI thread, outside a frame.
func chatTablePicture(t *theme.Tokens, src string, widths []float32) func() (*image.RGBA, error) {
	return func() (*image.RGBA, error) {
		k := t.Chat.Markdown
		shot, pad := t.Chat.TableShot, t.Chat.TableShotPad
		var fit chatTableFit
		o := fit.opts(k, chatTableMost(widths, k, t.Chat.TableLeast, shot), nil)
		var got ui.Rect
		view := func(c *ui.Context) {
			ui.Column(c).Fill().AlignItems(ui.Start).Padding(pad).Background(t.TerminalIsland.Background).Children(func() {
				in := ui.Column(c).Shrink(0).MaxWidth(shot)
				in.Children(func() { markdown.View(c, src, o) })
				got = in.LayoutBounds()
			})
		}
		tt := ui.NewTester(view, int(shot+2*pad)+1, 64)
		tt.Frame()
		if got.W <= 0 || got.H <= 0 {
			return nil, errors.New("table laid out empty")
		}
		w, h := math.Ceil(float64(got.W+2*pad)), math.Ceil(float64(got.H+2*pad))
		scale := min(float64(t.Chat.TableShotScale), math.Sqrt(chatTableShotPixels/(w*h)), chatTableShotSide/max(w, h))
		tt.SetSize(int(w), int(h))
		tt.SetScale(float32(scale))
		tt.Frame()
		return tt.Image(), nil
	}
}
