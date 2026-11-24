package app

import (
	"net"
	"strings"
	"testing"

	"github.com/egoist/mygo/plugins/terminal"
	"github.com/egoist/mygo/ui"

	"phroura/internal/ui/locales"
	"phroura/internal/ui/theme"
	"phroura/internal/ui/uitest"
)

// TestLinkTip checks the tip under a link Ctrl is held over (DESIGN
// §9.12): the line a path goes to, none for links the app discards, one
// for a file: URL that opens as the server's path, and none without Ctrl.
func TestLinkTip(t *testing.T) {
	client, server := net.Pipe()
	t.Cleanup(func() { client.Close(); server.Close() })
	term, err := terminal.New(terminal.Options{Conn: client, OpenLink: func(string) bool { return true }})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { term.Close() })
	term.Feed([]byte("see src/lib/search.ts:42 now\r\nfile://host/etc/passwd\r\nfile:///etc/hosts\r\nhttps://example.com/docs\r\n"))
	env := uitest.Envs[1] // dark, English
	tx := locales.In(env.Locale)
	tt := uitest.New(t, env, 900, 400, func(c *ui.Context, _ *theme.Tokens) {
		slot := ui.Box(c).Fill()
		slot.Children(func() {
			terminal.View(c, term).Fill()
			linkTip(c, slot, term)
		})
	})
	tt.Frame()
	tt.Image() // the view measures its cells as it paints
	// find moves the pointer over the row, then holds Ctrl (a move in the
	// tester lets go of the modifiers), until the terminal reports a link
	// with want in it.
	find := func(row int, want string) bool {
		_, rows := term.Size()
		cell := float32(400) / float32(max(rows, 1))
		for y := float32(row) * cell; y < float32(row+1)*cell+8; y += 3 {
			for x := float32(2); x < 400; x += 6 {
				tt.Move(x, y)
				tt.HoldModifiers(ui.Cmd)
				tt.Frame()
				if l, _, _ := term.HoveredLink(); strings.Contains(l, want) {
					return true
				}
			}
		}
		return false
	}
	if !find(0, "search.ts") {
		cols, rows := term.Size()
		t.Fatalf("no link found under the pointer: %dx%d %q", cols, rows, term.Text())
	}
	if !tt.HasText(tx.LinkTipLine(42)) {
		t.Fatalf("no tip: %v", tt.Texts())
	}
	uitest.Save(t, tt, "link-tip-"+env.String())
	tt.HoldModifiers(0)
	tt.Frame()
	tt.Frame()
	if tt.HasText(tx.LinkTipLine(42)) {
		t.Fatal("the tip stayed without Ctrl")
	}
	if !find(1, "file://host") {
		t.Fatal("no file: link found")
	}
	if tt.HasText(tx.LinkTip()) {
		t.Fatal("a discarded link has a tip")
	}
	if !find(2, "file:///etc/hosts") {
		t.Fatal("no local file: link found")
	}
	if !tt.HasText(tx.LinkTip()) {
		t.Fatalf("no tip for a file: URL: %v", tt.Texts())
	}
	if !find(3, "example.com") {
		t.Fatal("no URL found")
	}
	if !tt.HasText(tx.LinkTip()) {
		t.Fatalf("no tip for a URL: %v", tt.Texts())
	}
}
