package app

import (
	"io/fs"
	"slices"
	"testing"

	"phroura/internal/ui/view"
)

// TestOpenComplete lists the layer of the path typed in the "+" menu from
// the shown session's project, one directory a time, without names the
// field can't take, and a later layer's listing wins over an earlier one.
func TestOpenComplete(t *testing.T) {
	a, p, _ := browseApp(t, &browseServer{dirs: map[string]fileTestList{
		"/project": {fileTestInfo{name: "src", mode: fs.ModeDir}, fileTestInfo{name: "README.md"}, fileTestInfo{name: ".env"},
			fileTestInfo{name: "bad\nname"}, fileTestInfo{name: "bidi\u202ename"}},
		"/project/src": {fileTestInfo{name: "app.go"}},
		"/home/u":      {fileTestInfo{name: "notes.txt"}},
	}})
	names := func() []string {
		var out []string
		for _, e := range a.m.Complete.Entries {
			out = append(out, e.Name)
		}
		return out
	}
	a.do(view.Action{Kind: view.DoOpenComplete, Path: ""})
	until(t, p.drain, func() bool { return a.m.Complete.State != view.BrowseLoading })
	if a.m.Complete.Dir != "" || a.m.Complete.State != view.BrowseLoaded || !slices.Equal(names(), []string{"src", ".env", "README.md"}) ||
		!a.m.Complete.Entries[0].Dir {
		t.Fatalf("project layer: %+v", a.m.Complete)
	}
	// Typed on before the first listing came: only the last one shows.
	a.do(view.Action{Kind: view.DoOpenComplete, Path: ""})
	a.do(view.Action{Kind: view.DoOpenComplete, Path: "src/"})
	a.workers.Wait()
	p.drain()
	if a.m.Complete.Dir != "src/" || !slices.Equal(names(), []string{"app.go"}) {
		t.Fatalf("sub layer: %+v", a.m.Complete)
	}
	a.do(view.Action{Kind: view.DoOpenComplete, Path: "~/"})
	until(t, p.drain, func() bool { return a.m.Complete.State != view.BrowseLoading })
	if !slices.Equal(names(), []string{"notes.txt"}) {
		t.Fatalf("home layer: %+v", a.m.Complete)
	}
	a.do(view.Action{Kind: view.DoOpenComplete, Path: "missing/"})
	until(t, p.drain, func() bool { return a.m.Complete.State != view.BrowseLoading })
	if a.m.Complete.State != view.BrowseNotFound || len(a.m.Complete.Entries) != 0 {
		t.Fatalf("missing layer: %+v", a.m.Complete)
	}
	a.m.Shown = unownedOwner
	a.do(view.Action{Kind: view.DoOpenComplete, Path: ""})
	if a.m.Complete.State != view.BrowseFailed {
		t.Fatalf("no session: %+v", a.m.Complete)
	}
}

// TestOpenTypedPreview previews an address typed after "Web preview…"
// through a tunnel to the server's loopback, as a terminal link does, and
// nothing else.
func TestOpenTypedPreview(t *testing.T) {
	d := &portDialer{}
	a, p, _ := startPortsApp(t, nil, d)
	for _, bad := range []string{"http://example.com/", "file:///etc/passwd", "localhost:99999", ""} {
		a.do(view.Action{Kind: view.DoOpenPreview, Path: bad})
	}
	a.workers.Wait()
	p.drain()
	if len(p.pages) != 0 || len(a.current.tunnels.List()) != 0 {
		t.Fatal("an address off the server's loopback was previewed")
	}
	a.do(view.Action{Kind: view.DoOpenPreview, Path: "http://localhost:30211/app"})
	until(t, p.drain, func() bool { return len(p.pages) == 1 })
	d.mu.Lock()
	addr := d.addrs[0]
	d.mu.Unlock()
	tab := a.m.Right.Tabs[0]
	if addr != "127.0.0.1:30211" || tab.Preview == nil || tab.Preview.Remote != 30211 || tab.Agent || a.m.Right.Chosen != 0 {
		t.Fatalf("dial %q, tab %+v", addr, tab)
	}
}
