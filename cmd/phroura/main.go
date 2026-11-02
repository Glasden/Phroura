// Command glaterm is the terminal (docs/adr/0001-stack-and-platform.md):
// one SSH connection to a host of ~/.ssh/config, its tmux sessions in tabs
// (ADR-0002), channel A for the agents on the server (ADR-0003) and the
// previews they open, in the window docs/DESIGN.md lays out.
//
//	glaterm [-host <target>] [-session gt-home-1] [-config file] [-log file]
//
// Built with -tags e2e, mygo's automation plugin lets another process
// drive it through the socket MYGO_AUTOMATION names (AGENTS.md
// verification level 4).
package main

import (
	"flag"
	"fmt"
	"io"
	"log"
	"os"
	"path/filepath"
	"time"

	"github.com/egoist/mygo"
	"github.com/egoist/mygo/ui"

	"glaterm/internal/app"
	"glaterm/internal/ui/fonts"
	"glaterm/internal/ui/theme"
	"glaterm/internal/ui/view"
	"glaterm/internal/ui/widget"
)

// teardownTimeout bounds the cleanup after the window closes: channel A's
// files on the server, the sessions, the tunnels and the connection.
const teardownTimeout = 8 * time.Second

func main() {
	var o app.Options
	flag.StringVar(&o.Host, "host", "", "connect to this host alias at start instead of the last one")
	flag.StringVar(&o.Session, "session", "gt-home-1", "tmux session to attach, or to create when the server has none of that name")
	flag.StringVar(&o.ConfigPath, "config", "", "ssh config file (default ~/.ssh/config)")
	logPath := flag.String("log", "", "also write the log to this file")
	flag.Parse()
	if flag.NArg() > 0 {
		fmt.Fprintln(os.Stderr, "usage: glaterm [-host <target>] [-session name] [-config file] [-log file]")
		os.Exit(2)
	}
	log.SetFlags(log.LstdFlags | log.Lmicroseconds)
	if *logPath != "" {
		f, err := os.OpenFile(*logPath, os.O_CREATE|os.O_WRONLY|os.O_APPEND, 0o600)
		if err != nil {
			log.Fatal(err)
		}
		defer f.Close()
		// The file first: a GUI executable may have no standard error,
		// and MultiWriter stops at the first writer that fails.
		log.SetOutput(io.MultiWriter(f, os.Stderr))
	}
	if err := fonts.Register(); err != nil {
		log.Fatal(err)
	}
	// The settings and the locale mygo keeps live under the app's name,
	// which is the executable's unless set (docs/DESIGN.md §11).
	mygo.App.SetName("glaterm")

	p := &platform{}
	o.Platform = p
	o.Logf = log.Printf
	statePath := ""
	if dir, err := mygo.App.Path(mygo.PathUserData); err != nil {
		log.Printf("user data path unavailable (%T)", err)
	} else {
		statePath = filepath.Join(dir, "state.json")
	}
	a := app.NewShell(app.ShellOptions{App: o, Host: o.Host, StatePath: statePath})
	mygo.App.WhenReady(func() {
		layout := theme.Resolve(false, ui.Preferences{TextScale: 1}, theme.Settings{}).Layout
		p.win = mygo.NewWindow(mygo.WindowOptions{
			Title:     windowTitle(""),
			Width:     1440,
			Height:    900,
			MinWidth:  960,
			MinHeight: 600,
			// The view draws the title bar (§2.1), under the system's
			// window buttons.
			TitleBarStyle:   mygo.TitleBarHidden,
			TitleBarHeight:  int(layout.TitleBar),
			BackgroundColor: theme.WindowBackground(),
			Content: ui.View(func(c *ui.Context) {
				widget.Frame(c, theme.Settings{}, func(*theme.Tokens) {
					view.Window(c, a.Model())
					// The view changes the shown session itself: the app
					// reads what the frame left.
					a.AfterFrame()
				})
			}),
		})
		p.win.OnClosed(a.Shutdown)
		a.Start()
	})
	err := mygo.App.Run()
	// The app quits as its last window closes, before a goroutine started
	// then could finish: what waits for the server runs here, bounded
	// (AGENTS.md pitfalls).
	a.Teardown(teardownTimeout)
	if err != nil {
		log.Fatal(err)
	}
}

// windowTitle is the window's title, which the taskbar shows: the host,
// or what the shown terminal titled itself, and the brand, words no
// language translates (docs/DESIGN.md §10 rule 7).
func windowTitle(name string) string {
	if name == "" {
		return "glaterm"
	}
	return name + " — glaterm"
}
