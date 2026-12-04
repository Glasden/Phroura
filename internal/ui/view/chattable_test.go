package view

import (
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/egoist/mygo/ui"
	"github.com/egoist/mygo/ui/markdown"
	"github.com/egoist/mygo/ui/markdown/parser"

	"phroura/internal/proto"
	"phroura/internal/ui/locales"
)

// chatWideTable is a reply holding a table wider than the column of the Chat's text.
func chatWideTable(l lang) string {
	return l.s("对比结果如下：\n\n| 方案 | 实现位置 | 改动范围 | 风险 | 性能影响 | 兼容性 | 预计工作量 | 备注 |\n|---|---|---|---|---:|---|---|---|\n"+
		"| A：服务端分页 | `internal/helper/serve_chat.go` | 协议加 `cursor` 字段，终端和手机都要跟 | 低：旧客户端忽略未知字段 | 首屏快 40% | 向后兼容 | 2 天 | 需要补 protocol.md 示例 |\n"+
		"| B：客户端虚拟列表 | `internal/ui/view/chat.go` | 只改视图 | 中：滚动位置可能跳 | 内存降一半 | 无影响 | 1 天 | mygo 的 List 已支持 |\n"+
		"| C：两者都做 | 两处 | 最大 | 中 | 最好 | 向后兼容 | 3 天 | 分两个提交 |\n\n选 A。",
		"Here is how they compare:\n\n| Option | Where | Scope | Risk | Speed | Compatibility | Effort | Notes |\n|---|---|---|---|---:|---|---|---|\n"+
			"| A: server paging | `internal/helper/serve_chat.go` | a `cursor` field in the protocol, both clients follow | low: old clients ignore it | first screen 40% faster | compatible | 2 days | needs a protocol.md example |\n"+
			"| B: virtual list | `internal/ui/view/chat.go` | the view only | medium: the scroll may jump | half the memory | none | 1 day | mygo's List does it |\n"+
			"| C: both | both | most | medium | best | compatible | 3 days | two commits |\n\nGo with A.")
}

// chatTableModel is a Chat whose reply holds chatWideTable, the work folded.
func chatTableModel(t testing.TB, l lang, now time.Time) *Model {
	m := mdChatModel(t, l, now)
	m.Panes.RightHidden = true
	p := m.Chats[m.Shown]
	p.work, p.segs, p.open = nil, nil, nil
	rows := p.Rows()
	for i := range rows {
		if rows[i].Offset == 6 {
			rows[i].Text = chatWideTable(l)
		}
	}
	p.Reset(rows)
	return m
}

// chatHoverTable puts the pointer on the table of chatWideTable.
func chatHoverTable(tt *ui.Tester) {
	for _, s := range []string{"A：服务端分页", "A: server paging"} {
		if r, ok := tt.Find(s); ok {
			tt.Move(r.X+r.W/2, r.Y+r.H/2)
			tt.Frame()
		}
	}
}

func init() {
	// A table wider than the column: past it, centered, the pointer on it.
	chatScreens = append(chatScreens, screen{name: "chat-table", w: 1440, h: 900, model: chatTableModel,
		act: chatHoverTable,
		want: func(tx locales.Messages) []string {
			return []string{tx.ChatTableLabel(3, 8), tx.ChatTableCopy(), tx.ChatTableZoom()}
		}})
	// Narrower than the table can go: its columns wrapped as far as they do, then
	// scrolled, the edge that hides more fading.
	chatScreens = append(chatScreens, screen{name: "chat-table-narrow", w: 900, h: 700, model: chatTableModel,
		want: func(tx locales.Messages) []string { return []string{tx.ChatTableLabel(3, 8)} }})
	// Over the whole window.
	chatScreens = append(chatScreens, screen{name: "chat-table-zoom", w: 1440, h: 900, model: chatTableModel,
		act: func(tt *ui.Tester) {
			chatHoverTable(tt)
			for _, s := range []string{"全屏查看", "View full window", locales.In("en-XA").ChatTableZoom()} {
				if tt.Click(s) == nil {
					tt.Frame()
					return
				}
			}
		},
		want: func(tx locales.Messages) []string { return []string{tx.ChatTableZoomClose(), tx.ChatTableCSV()} }})
}

// chatTableIn is the index of the first table of d.
func chatTableIn(t *testing.T, d *parser.Document) int {
	t.Helper()
	for i := range d.Len() {
		if d.Block(i).Kind == parser.Table {
			return i
		}
	}
	t.Fatalf("no table in %q", d.Source())
	return -1
}

func TestChatCellText(t *testing.T) {
	for _, c := range []struct{ in, want string }{
		{"**粗** *斜* `code` [链接](https://example.com)", "粗 斜 code 链接"},
		{"~~gone~~ ![alt](p.png)", "gone alt"},
		{"a<br>b<br/>c", "a\nb\nc"},
		{"<b>bold</b> <kbd>K</kbd> <sup>2</sup>", "bold K 2"},
		{"<img src=x onerror=y>", "<img src=x onerror=y>"},
		{"a \\| b", "a | b"},
		{"&lt;tag&gt; &amp;", "<tag> &"},
		{"   ", ""},
	} {
		d := parser.Parse("| h |\n|---|\n| " + c.in + " |\n")
		ti := chatTableIn(t, d)
		var tv chatTableView
		tv.read(d, ti)
		if len(tv.cells) != 2 || tv.cells[1][0] != c.want {
			t.Errorf("%q: cells %q, want %q", c.in, tv.cells, c.want)
		}
	}
}

func TestChatTableRead(t *testing.T) {
	// In a list's item: its Markdown without the item's indent, a short row filled out.
	src := "1. item\n\n   | a | **b** |\n   |:-|-:|\n   | 1 | x \\| y |\n   | 3 |\n"
	d := parser.Parse(src)
	ti := chatTableIn(t, d)
	var tv chatTableView
	tv.read(d, ti)
	if want := "| a | **b** |\n|:---|---:|\n| 1 | x \\| y |\n| 3 |  |\n"; tv.src != want {
		t.Errorf("src = %q, want %q", tv.src, want)
	}
	if want := [][]string{{"a", "b"}, {"1", "x | y"}, {"3", ""}}; !slices.EqualFunc(tv.cells, want, slices.Equal) {
		t.Errorf("cells = %q, want %q", tv.cells, want)
	}
	// Read again from its source as it is, it keeps what it made; changed, it makes
	// new slices, those the app holds left as they were.
	held := tv.cells
	tv.read(d, ti)
	if &tv.cells[0] != &held[0] {
		t.Error("read the same source again")
	}
	d2 := parser.Parse(strings.Replace(src, "| 1 |", "| 2 |", 1))
	tv.read(d2, chatTableIn(t, d2))
	if held[1][0] != "1" || tv.cells[1][0] != "2" {
		t.Errorf("held %q, now %q", held, tv.cells)
	}
	// What it writes out reads back as the same table.
	back := parser.Parse(tv.src)
	var again chatTableView
	again.read(back, chatTableIn(t, back))
	if !slices.EqualFunc(again.cells, tv.cells, slices.Equal) || again.src != tv.src {
		t.Errorf("read back %q from %q", again.cells, tv.src)
	}
}

func TestChatTableMost(t *testing.T) {
	k := &markdown.Theme{FontSize: 16, TableCellPadding: [2]float32{.5, .3}, TableMaxColumn: 24}
	widths := []float32{100, 800, 800}
	// Each column 16+1 wider, the table 2.
	if got := chatTableWidth(widths, k, 24); got != 2+3*17+100+2*384 {
		t.Fatalf("width at 24em = %v", got)
	}
	if got := chatTableMost(widths, k, 8, 2000); got != 24 {
		t.Errorf("room for all: %v, want 24", got)
	}
	// 853 leaves 800 for the text: the narrow column as it is, 350 each for the
	// others, 21.875 ems, down to the quarter.
	if got := chatTableMost(widths, k, 8, 853); got != 21.75 {
		t.Errorf("853 wide: %v, want 21.75", got)
	} else if w := chatTableWidth(widths, k, got); w > 853 {
		t.Errorf("853 wide: the table is %v", w)
	}
	if got := chatTableMost(widths, k, 8, 300); got != 8 {
		t.Errorf("too narrow: %v, want the least, 8", got)
	}
	if got := chatTableMost(widths, k, 8, 0); got != 24 {
		t.Errorf("no room known: %v, want 24", got)
	}
}

func TestChatMayHoldTable(t *testing.T) {
	for s, want := range map[string]bool{
		"| a | b |\n|---|---|\n| 1 | 2 |": true,
		"a | b\n:-|-:\n1 | 2":             true,
		"> | a |\n> |---|":                true,
		"   |:---:|":                      true,
		"plain\n\n---\n\nmore":            false,
		"a | b, c - d":                    false,
		"":                                false,
	} {
		if got := chatMayHoldTable(s); got != want {
			t.Errorf("%q: %v, want %v", s, got, want)
		}
	}
}

// TestChatTable: a table wider than the column lays out past it, says what it is,
// shows its buttons with the pointer on it, and each asks the app for what it does
// with the table's cells and Markdown; the full-window table takes the focus to its
// close button and closes with Escape.
func TestChatTable(t *testing.T) {
	tx := locales.In("en")
	tt, m, actions := chatRun(t, func(m *Model) {
		m.Panes.RightHidden = true
		m.Chats[m.Shown].Reset([]proto.ChatRow{{Offset: 1, Kind: proto.ChatKindText, Text: chatWideTable("en")}})
	})
	label, ok := tt.Find(tx.ChatTableLabel(3, 8))
	if !ok {
		t.Fatalf("no line over the table in %q", tt.Texts())
	}
	reply, ok := tt.Find("Here is how they compare:")
	if !ok {
		t.Fatal("no reply")
	}
	if label.X >= reply.X-1 {
		t.Errorf("the table starts at %v, the text at %v: not past the column", label.X, reply.X)
	}
	if _, ok := tt.Find(tx.ChatTableCopy()); ok {
		t.Fatal("buttons with no pointer there")
	}
	cell, _ := tt.Find("A: server paging")
	tt.Move(cell.X+cell.W/2, cell.Y+cell.H/2)
	tt.Frame()
	for _, s := range []string{tx.ChatTableCopy(), tx.ChatTableImage(), tx.ChatTableCSV()} {
		if err := tt.Click(s); err != nil {
			t.Fatal(err)
		}
		tt.Frame()
	}
	header := []string{"Option", "Where", "Scope", "Risk", "Speed", "Compatibility", "Effort", "Notes"}
	for _, k := range []ActionKind{DoChatTableCopy, DoChatTableImage, DoChatTableCSV} {
		got := chatActed(actions, k)
		if len(got) != 1 || got[0].Table == nil {
			t.Fatalf("%v: %+v", k, got)
		}
		tb := got[0].Table
		if len(tb.Cells) != 4 || !slices.Equal(tb.Cells[0], header) || tb.Cells[1][1] != "internal/helper/serve_chat.go" ||
			!strings.HasPrefix(tb.Markdown, "| Option | Where |") || strings.Contains(tb.Markdown, "Go with A") {
			t.Errorf("%v: cells %q, Markdown %q", k, tb.Cells, tb.Markdown)
		}
		if (tb.Picture != nil) != (k == DoChatTableImage) {
			t.Errorf("%v: a picture %v", k, tb.Picture != nil)
		}
	}
	img, err := chatActed(actions, DoChatTableImage)[0].Table.Picture()
	if err != nil || img == nil || img.Bounds().Dx() < 800 || img.Bounds().Dy() < 100 {
		t.Fatalf("picture %v, %v", img, err)
	}
	if !tt.HasText(tx.ChatTableCopy()) {
		t.Error("the buttons left while copied says so")
	}
	if err := tt.Click(tx.ChatTableZoom()); err != nil {
		t.Fatal(err)
	}
	tt.Frame()
	if !tt.Focused(tx.ChatTableZoomClose()) || m.tableZoom.table == nil {
		t.Fatalf("full window: focused close %v", tt.Focused(tx.ChatTableZoomClose()))
	}
	tt.Key(0, ui.KeyEscape)
	tt.Frame()
	if m.tableZoom.open || tt.HasText(tx.ChatTableZoomClose()) {
		t.Fatal("Escape left it open")
	}
}
