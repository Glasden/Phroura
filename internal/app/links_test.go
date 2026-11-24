package app

import (
	"context"
	"fmt"
	"net"
	"strings"
	"sync"
	"testing"
	"time"

	"phroura/internal/tunnel"
)

func TestClassifyLink(t *testing.T) {
	for _, tc := range []struct {
		text string
		kind linkKind
		url  string
	}{
		{"HTTP://LOCALHOST:5173", linkLoopback, "http://localhost:5173"},
		{"http://localhost.:5173", linkLoopback, "http://localhost.:5173"},
		{"http://127.0.0.1", linkLoopback, "http://127.0.0.1"},
		{"http://127.1.2.3", linkLoopback, "http://127.1.2.3"},
		{"http://[::1]:3000/x?y#z", linkLoopback, "http://[::1]:3000/x?y#z"},
		{"http://0.0.0.0:8080", linkLoopback, "http://0.0.0.0:8080"},
		{"https://[::]", linkLoopback, "https://[::]"},
		{"http://localhost.evil.com", linkExternal, "http://localhost.evil.com"},
		{"http://127.0.0.1.nip.io", linkExternal, "http://127.0.0.1.nip.io"},
		{"http://[::ffff:127.0.0.1]", linkExternal, "http://[::ffff:127.0.0.1]"},
		{"http://user:pass@localhost:3000/", linkLoopback, "http://localhost:3000/"},
		{"HTTPS://User:Secret@EXAMPLE.COM/a?b#c", linkExternal, "https://example.com/a?b#c"},
		{"http://localhost/x%2Fy?q=%23#f%2Fg", linkLoopback, "http://localhost/x%2Fy?q=%23#f%2Fg"},
		{"http://localhost/?#", linkLoopback, "http://localhost/?"},
		{"file:///C:/Windows/calc.exe", linkDiscard, ""},
		{"FILE://server/share", linkDiscard, ""},
		// A file: URL names a path of the server's, never this machine's (ADR-0090 §6).
		{"file:///workspace/a.go", linkPath, ""},
		{"FILE://LOCALHOST/workspace/a.go#L19-L20", linkPath, ""},
		{"file:///workspace/%E4%B8%AD%20a.go", linkPath, ""},
		{"file:///c:/Windows/calc.exe", linkDiscard, ""},
		{"file:///C%3A/Windows/calc.exe", linkDiscard, ""},
		{"file://user@localhost/a.go", linkDiscard, ""},
		{"file:a.go", linkDiscard, ""},
		{"file:///a%0Ab.go", linkDiscard, ""},
		{"file:///a%E2%80%AEb.go", linkDiscard, ""},
		{"file:///a%FF.go", linkDiscard, ""},
		{"mailto:user@example.com", linkDiscard, ""},
		{"ftp://localhost/a", linkDiscard, ""},
		{"javascript:alert(1)", linkDiscard, ""},
		{"ms-settings:display", linkDiscard, ""},
		{`C:\Users\x`, linkDiscard, ""},
		{"C:/Users/x", linkDiscard, ""},
		{`\\server\share`, linkDiscard, ""},
		{"//server/share", linkDiscard, ""},
		{"~/a.txt", linkPath, ""},
		{"./a/b.go:12", linkPath, ""},
		{"src/app.ts:42:7", linkPath, ""},
		{"app.ts:42:7", linkPath, ""},
		{"/home/u/a.txt", linkPath, ""},
		{"../a/b", linkPath, ""},
		{"", linkDiscard, ""},
		{"plain", linkDiscard, ""},
		{"http://localhost/\nfile", linkDiscard, ""},
		{"src/\x1bapp.ts", linkDiscard, ""},
		{"http:///missing", linkDiscard, ""},
		{"https:example.com", linkDiscard, ""},
		{"http://localhost:0", linkDiscard, ""},
		{"http://localhost:65536", linkDiscard, ""},
		{"http://localhost:bad", linkDiscard, ""},
		{"http://127.1/", linkDiscard, ""},
		{`http://localhost\@evil.com`, linkDiscard, ""},
	} {
		t.Run(tc.text, func(t *testing.T) {
			kind, u := classifyLink(tc.text)
			got := ""
			if u != nil {
				got = u.String()
			}
			if kind != tc.kind || got != tc.url {
				t.Fatalf("classifyLink = (%v, %q), want (%v, %q)", kind, got, tc.kind, tc.url)
			}
		})
	}
}

func TestTerminalOpenLink(t *testing.T) {
	s := newReconnectSSH(t)
	h := newReconnectApp(t, s.dial)
	h.a.Start()
	h.ready(t, nil, "one")
	open := (<-h.terms).OpenLink
	if open == nil {
		t.Fatal("terminal has no OpenLink callback")
	}
	for _, text := range []string{"file:///C:/Windows/calc.exe", "FILE://server/share", "ftp://example.com", "mailto:a@b.com",
		"javascript:alert(1)", "ms-settings:display", `C:\Users\x`, "C:/Users/x", `\\server\share`, "//server/share",
		"~/a.txt", "src/app.ts:42:7", "./a/b.go:12", "", "http://localhost/\n"} {
		if !open(text) {
			t.Fatalf("OpenLink delegated %q to the system", text)
		}
	}
	// The folder tab opens by itself once the connection is up, whenever that lands.
	opened := 0
	for _, tab := range h.a.rightTabs {
		if _, folder := tab.(*browseTab); !folder {
			opened++
		}
	}
	if h.p.externalCalls != 0 || len(h.p.pages) != 0 || opened != 0 {
		t.Fatalf("discarded or path link had a visible effect: %d external, %d pages, right tabs %v", h.p.externalCalls, len(h.p.pages), h.a.rightTabs)
	}
	if !open("HTTPS://User:Secret@EXAMPLE.COM/a?b#c") || h.p.externalCalls != 1 || h.p.external != "https://example.com/a?b#c" {
		t.Fatalf("external calls = %d, URL = %q", h.p.externalCalls, h.p.external)
	}

	gate := make(chan struct{})
	var once sync.Once
	release := func() { once.Do(func() { close(gate) }) }
	t.Cleanup(release)
	d := &portDialer{gate: gate}
	c := h.a.current
	c.tunnels.Close()
	c.tunnels = tunnel.New(d, nil)
	h.a.m.Panes.RightHidden = true
	if !open("http://user:pass@localhost:30201/x%2Fy?q=secret#fragment") {
		t.Fatal("loopback link delegated to the system")
	}
	until(t, func() {}, func() bool { d.mu.Lock(); defer d.mu.Unlock(); return len(d.addrs) > 0 })
	if len(h.p.pages) != 0 || len(h.a.m.Ports) != 0 {
		t.Fatal("blocked tunnel changed the UI or required a port snapshot")
	}
	h.a.m.Shown = "shown-at-completion"
	release()
	until(t, h.p.drain, func() bool { return len(h.p.pages) == 1 })
	tab := h.a.m.Right.Tabs[0]
	want := fmt.Sprintf("http://localhost:%d/x%%2Fy?q=secret#fragment", tab.Preview.Local)
	if tab.Preview.URL != want || tab.Preview.Remote != 30201 || tab.Agent || h.a.rightTabs[tab.ID].tabState().owner != h.a.m.Shown ||
		h.a.m.Right.Chosen != 0 || h.a.m.Panes.RightHidden || h.p.externalCalls != 1 {
		t.Fatalf("loopback preview = %+v, pane = %+v", tab, h.a.m.Right)
	}
	if len(c.tunnels.List()) != 1 {
		t.Fatal("loopback link did not create a tunnel")
	}
	h.a.m.Right.Chosen, h.a.m.Panes.RightHidden = -1, true
	if !open("http://localhost:30201/x%2Fy?q=secret#fragment") {
		t.Fatal("repeat link delegated to the system")
	}
	until(t, h.p.drain, func() bool { return h.a.m.Right.Chosen == 0 })
	if len(h.p.pages) != 1 || len(h.p.pages[0].urls) != 1 || len(c.tunnels.List()) != 1 || h.a.m.Panes.RightHidden {
		t.Fatal("repeat link did not reuse the preview and tunnel")
	}
}

// TestFileURLText: what path.resolve is given for a file: URL, its line as it reads.
func TestFileURLText(t *testing.T) {
	for _, tc := range []struct{ link, text string }{
		{"file:///workspace/phroura/internal/proto/agents.go", "/workspace/phroura/internal/proto/agents.go"},
		{"file:///workspace/a.js#L19-L20", "/workspace/a.js#L19-L20"},
		{"file://localhost/workspace/a.js#L7", "/workspace/a.js#L7"},
		{"file:///workspace/a%20b/%E4%B8%AD.md", "/workspace/a b/中.md"},
		{"file:///workspace/a.md#heading", "/workspace/a.md"},
		{"file:///workspace/a.md?x=1#L3", "/workspace/a.md#L3"},
		{"file:/workspace/a.md", "/workspace/a.md"},
	} {
		got, ok := fileURLText(tc.link)
		if !ok || got != tc.text {
			t.Errorf("fileURLText(%q) = %q, %v; want %q", tc.link, got, ok, tc.text)
		}
	}
	for _, link := range []string{"src/a.go", "https://example.com/a.go", "file://host/a.go", "file:a.go", "file:///C:/a.go", "file:///a%00.go"} {
		if got, ok := fileURLText(link); ok {
			t.Errorf("fileURLText(%q) = %q, want none", link, got)
		}
	}
}

func TestLoopbackLinkDefaultsAndTargets(t *testing.T) {
	for _, tc := range []struct{ raw, addr, scheme string }{
		{"HTTP://LOCALHOST./", "127.0.0.1:80", "http"},
		{"https://127.1.2.3/", "127.1.2.3:443", "https"},
		{"http://0.0.0.0:30202/", "127.0.0.1:30202", "http"},
		{"https://[::]/", "[::1]:443", "https"},
	} {
		t.Run(tc.raw, func(t *testing.T) {
			d := &portDialer{}
			a, p, _ := startPortsApp(t, nil, d)
			if !a.openTerminalLink(&terminalTab{connection: a.current}, tc.raw) {
				t.Fatal("link delegated to the system")
			}
			until(t, p.drain, func() bool { return len(p.pages) == 1 })
			d.mu.Lock()
			got := d.addrs[0]
			d.mu.Unlock()
			_, port, _ := net.SplitHostPort(tc.addr)
			if got != tc.addr || !strings.HasPrefix(p.pages[0].url, tc.scheme+"://localhost:") ||
				fmt.Sprint(a.m.Right.Tabs[0].Preview.Remote) != port {
				t.Fatalf("dial = %q, preview = %+v", got, a.m.Right.Tabs[0].Preview)
			}
		})
	}
}

func TestLoopbackLinkFailureAndLateResult(t *testing.T) {
	for _, mode := range []string{"offline", "failure", "disconnect"} {
		t.Run(mode, func(t *testing.T) {
			d := &portDialer{fail: mode == "failure"}
			var mu sync.Mutex
			var logs []string
			p := &fakePlatform{}
			a := New(Options{Platform: p, Logf: func(format string, args ...any) {
				mu.Lock()
				defer mu.Unlock()
				logs = append(logs, fmt.Sprintf(format, args...))
			}})
			ctx, cancel := context.WithCancel(a.ctx)
			a.current = &connection{ctx: ctx, cancel: cancel, tunnels: tunnel.New(d, nil)}
			a.connections = append(a.connections, a.current)
			t.Cleanup(func() { a.Shutdown(); a.Teardown(time.Second) })
			tab := &terminalTab{connection: a.current}
			if mode == "offline" {
				a.disconnect()
			}
			if mode == "disconnect" {
				gate := make(chan struct{})
				d.gate = gate
				defer close(gate)
			}
			if !a.openTerminalLink(tab, "http://user:password@localhost:30203/a?secret-query#secret-fragment") {
				t.Fatal("failed link delegated to the system")
			}
			if mode == "disconnect" {
				until(t, func() {}, func() bool { d.mu.Lock(); defer d.mu.Unlock(); return len(d.addrs) > 0 })
				a.disconnect()
			}
			a.workers.Wait()
			p.drain()
			if len(p.pages) != 0 || p.externalCalls != 0 {
				t.Fatal("failed or stale link opened a page")
			}
			mu.Lock()
			defer mu.Unlock()
			if mode != "disconnect" && len(logs) == 0 {
				t.Fatal("unavailable preview was not logged")
			}
			for _, line := range logs {
				if strings.Contains(line, "password") || strings.Contains(line, "secret-query") || strings.Contains(line, "secret-fragment") {
					t.Fatalf("link secrets entered a log: %q", line)
				}
			}
		})
	}
}
