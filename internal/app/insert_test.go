package app

import (
	"fmt"
	"io"
	"net"
	"slices"
	"testing"
	"time"

	"github.com/egoist/mygo/plugins/terminal"

	"phroura/internal/proto"
	"phroura/internal/ui/view"
)

func TestShellQuote(t *testing.T) {
	for _, tc := range []struct{ input, want string }{
		{"", "''"},
		{"/a/b._-+@%,:=", "'/a/b._-+@%,:='"},
		{"two words", "'two words'"},
		{"a'b", "'a'\\''b'"},
		{"$HOME", "'$HOME'"},
		{"`id`", "'`id`'"},
		{"!event", "'!event'"},
		{"中文", "'中文'"},
		{"-flag", "'-flag'"},
	} {
		t.Run(tc.input, func(t *testing.T) {
			if got := shellQuote(tc.input); got != tc.want {
				t.Fatalf("shellQuote = %q, want %q", got, tc.want)
			}
		})
	}
}

func TestInsertPathInput(t *testing.T) {
	for _, tc := range []struct{ name, abs, base, want string }{
		{"child", "/project/src/main.go", "/project", " 'src/main.go' "},
		{"clean", "/project/src/../file", "/project/./", " 'file' "},
		{"same", "/project", "/project", " '.' "},
		{"root", "/file", "/", " 'file' "},
		{"outside", "/other/file", "/project", " '/other/file' "},
		{"sibling-prefix", "/project-two/file", "/project", " '/project-two/file' "},
		{"parent", "/project", "/project/src", " '/project' "},
		{"unknown-base", "/project/file", "", " '/project/file' "},
		{"invalid-base", "/project/file", "/project/\n", " '/project/file' "},
		{"space", "/project/a b", "/project", " 'a b' "},
		{"quote", "/project/a'b", "/project", " 'a'\\''b' "},
		{"expansions", "/project/$HOME`id`!", "/project", " '$HOME`id`!' "},
		{"unicode", "/project/中文", "/project", " '中文' "},
		{"option", "/project/-rf", "/project", " './-rf' "},
		{"nested-option", "/project/dir/-rf", "/project", " 'dir/-rf' "},
		{"empty", "", "/project", ""},
		{"relative", "file", "/project", ""},
		{"invalid-utf8", "/project/\xff", "/project", ""},
	} {
		t.Run(tc.name, func(t *testing.T) {
			got, err := pathInput(tc.abs, tc.base)
			if got != tc.want || (err != nil) != (tc.want == "") {
				t.Fatalf("pathInput = %q, %v; want %q", got, err, tc.want)
			}
		})
	}
}

func TestTypedPath(t *testing.T) {
	for _, tc := range []struct{ name, text, home, base, want string }{
		{"absolute", "/srv//a/../file", "", "", "/srv/file"},
		{"root", "/", "", "", "/"},
		{"home", "~", "/home/u", "", "/home/u"},
		{"home-child", "~/a/../中文", "/home/u", "/project", "/home/u/中文"},
		{"home-parent", "~/../shared", "/home/u", "", "/home/shared"},
		{"relative", "src/../file", "/home/u", "/project", "/project/file"},
		{"parent", "../file", "", "/project", "/file"},
		{"dot", ".", "", "/project", "/project"},
		{"spaces", " a b ", "", "/project", "/project/ a b "},
		{"literal-shell", "$HOME/`id`/!", "", "/project", "/project/$HOME/`id`/!"},
		{"literal-user-tilde", "~other/file", "", "/project", "/project/~other/file"},
		{"home-base", "file", "/home/u", "~", "/home/u/file"},
		{"home-child-base", "file", "/home/u", "~/project", "/home/u/project/file"},
		{"empty", "", "/home/u", "/project", ""},
		{"missing-home", "~/file", "", "/project", ""},
		{"relative-home", "~", "home/u", "/project", ""},
		{"invalid-home", "~", "/home/\nu", "/project", ""},
		{"missing-base", "file", "/home/u", "", ""},
		{"relative-base", "file", "/home/u", "project", ""},
		{"invalid-base", "file", "/home/u", "/project\t", ""},
		{"invalid-utf8", "/project/\xff", "", "", ""},
	} {
		t.Run(tc.name, func(t *testing.T) {
			got, err := resolveTypedPath(tc.text, tc.home, tc.base)
			if got != tc.want || (err != nil) != (tc.want == "") {
				t.Fatalf("resolveTypedPath = %q, %v; want %q", got, err, tc.want)
			}
		})
	}
}

func TestInsertAndTypedPathRejectControlsBeforeCleaning(t *testing.T) {
	for r := rune(0); r <= 0x9f; r++ {
		if r >= 0x20 && r < 0x7f {
			continue
		}
		t.Run(fmt.Sprintf("%02x", r), func(t *testing.T) {
			// Cleaning first would erase the malicious component.
			text := "/project/" + string(r) + "/../file"
			if _, err := pathInput(text, "/project"); err == nil {
				t.Fatal("insertion accepted a control character")
			}
			if _, err := resolveTypedPath(text, "/home/u", "/project"); err == nil {
				t.Fatal("typed path accepted a control character")
			}
		})
	}
}

func insertTerminal(t *testing.T) (*terminal.Terminal, net.Conn) {
	t.Helper()
	client, server := net.Pipe()
	t.Cleanup(func() { client.Close(); server.Close() })
	term, err := terminal.New(terminal.Options{Conn: client})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { term.Close() })
	return term, server
}

// A marker sent after the action makes rejected input observable without
// timing a negative assertion. net.Pipe has no network listener or peer.
func checkInsertedInput(t *testing.T, term *terminal.Terminal, server net.Conn, want string) {
	t.Helper()
	const marker = "<end>"
	term.Send([]byte(marker))
	if err := server.SetReadDeadline(time.Now().Add(2 * time.Second)); err != nil {
		t.Fatal(err)
	}
	buf := make([]byte, len(want)+len(marker))
	if _, err := io.ReadFull(server, buf); err != nil {
		t.Fatal(err)
	}
	if string(buf) != want+marker {
		t.Fatalf("terminal input = %q, want %q", buf, want+marker)
	}
}

func TestInsertPathShownTerminalAndActivePane(t *testing.T) {
	a := newRightTabsApp(t)
	a.placeSession("project", "/project", "one", "")
	term, server := insertTerminal(t)
	other, otherServer := insertTerminal(t)
	a.terminals["one"] = &terminalTab{term: term}
	a.terminals["other"] = &terminalTab{term: other}
	a.serverHome = "/home/u"
	for _, tc := range []struct{ name, cwd, abs, want string }{
		{"active-pane", "/project/src", "/project/src/a b", " 'a b' "},
		{"outside-pane", "/project/src", "/project/other", " '/project/other' "},
		{"missing-cwd", "", "/project/file", " 'file' "},
		{"invalid-cwd", "/project/\n", "/project/file", " 'file' "},
		{"relative-cwd", "src", "/project/file", " 'file' "},
		{"control", "/project", "/project/a\nb", ""},
	} {
		t.Run(tc.name, func(t *testing.T) {
			a.tmux = &proto.TmuxSnapshot{Sessions: []proto.TmuxSession{
				{Name: "other", Windows: []proto.TmuxWindow{{Active: true, Panes: []proto.TmuxPane{{Active: true, CWD: "/"}}}}},
				{Name: "one", Windows: []proto.TmuxWindow{
					{Panes: []proto.TmuxPane{{Active: true, CWD: "/wrong-window"}}},
					{Active: true, Panes: []proto.TmuxPane{{CWD: "/wrong-pane"}, {Active: true, CWD: tc.cwd}}},
				}},
			}}
			a.do(view.Action{Kind: view.DoInsertPath, Path: tc.abs})
			checkInsertedInput(t, term, server, tc.want)
		})
	}
	a.tmux = nil
	a.do(view.Action{Kind: view.DoInsertPath, Path: "/project/-file"})
	checkInsertedInput(t, term, server, " './-file' ")
	checkInsertedInput(t, other, otherServer, "")
	// An unready or missing shown terminal must not fall back to another.
	a.terminals["one"].term = nil
	a.do(view.Action{Kind: view.DoInsertPath, Path: "/project/file"})
	delete(a.terminals, "one")
	a.do(view.Action{Kind: view.DoInsertPath, Path: "/project/file"})
	checkInsertedInput(t, other, otherServer, "")
}

func TestChatPathText(t *testing.T) {
	for _, tc := range []struct{ name, abs, base, want string }{
		{"child", "/project/src/main.go", "/project", "src/main.go"},
		{"same", "/project", "/project", "."},
		{"outside", "/other/file", "/project", "/other/file"},
		{"option", "/project/-rf", "/project", "-rf"},
		{"shell", "/project/$HOME'!", "/project", "$HOME'!"},
		{"space", "/project/a b", "/project", "`a b`"},
		{"backtick-space", "/project/a`b c", "/project", "``a`b c``"},
		{"backtick-ends", "/project/`a b`", "/project", "`` `a b` ``"},
		{"unicode", "/project/中文 文件", "/project", "`中文 文件`"},
		{"control", "/project/a\nb", "/project", ""},
		{"relative", "file", "/project", ""},
	} {
		t.Run(tc.name, func(t *testing.T) {
			got, err := chatPathText(tc.abs, tc.base)
			if got != tc.want || (err != nil) != (tc.want == "") {
				t.Fatalf("chatPathText = %q, %v; want %q", got, err, tc.want)
			}
		})
	}
}

// While the shown session shows its Chat, an insert goes into the Chat's box,
// unquoted, and nothing into the terminal behind it; not while a send is on
// its way. Without the Chat it goes to the terminal as before, and a commit
// as its hash (§9.8, §9.16).
func TestInsertIntoShownChat(t *testing.T) {
	a := newRightTabsApp(t)
	a.placeSession("project", "/project", "one", "")
	term, server := insertTerminal(t)
	a.terminals["one"] = &terminalTab{term: term}
	a.serverHome = "/home/u"
	pane := &view.ChatPane{Available: true, On: true, Agent: proto.AgentClaude}
	a.m.Chats = map[string]*view.ChatPane{"one": pane}
	hash := "3a801c9b0e8e76ea3a801c9b0e8e76ea3a801c9b"

	a.do(view.Action{Kind: view.DoInsertPath, Path: "/project/src/a b.go"})
	a.do(view.Action{Kind: view.DoInsertCommit, Name: hash})
	if want := []string{"`src/a b.go`", hash}; !slices.Equal(pane.Inserts, want) {
		t.Fatalf("inserts %q, want %q", pane.Inserts, want)
	}
	checkInsertedInput(t, term, server, "")

	pane.Inserts = nil
	pane.Sending = true
	a.do(view.Action{Kind: view.DoInsertPath, Path: "/project/file"})
	if len(pane.Inserts) != 0 {
		t.Fatalf("inserted while sending: %q", pane.Inserts)
	}
	checkInsertedInput(t, term, server, "")

	pane.Sending, pane.On = false, false
	a.do(view.Action{Kind: view.DoInsertCommit, Name: hash})
	checkInsertedInput(t, term, server, " "+hash+" ")
	for _, bad := range []string{"", "HEAD", "abc", "3a801c9b; rm -rf ~", "3a801c9b\n"} {
		a.do(view.Action{Kind: view.DoInsertCommit, Name: bad})
	}
	checkInsertedInput(t, term, server, "")
	if len(pane.Inserts) != 0 {
		t.Fatalf("the Chat took an insert while hidden: %q", pane.Inserts)
	}
}
