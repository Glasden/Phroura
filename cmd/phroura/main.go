// Command phroura is the terminal (docs/adr/0001-stack-and-platform.md):
// one SSH connection to a host of ~/.ssh/config, its tmux sessions in tabs
// (ADR-0002), channel A for the agents on the server (ADR-0003) and the
// previews they open, in the window docs/DESIGN.md lays out.
//
//	phroura [-host <target>] [-session ph-home-1] [-config file] [-log file] [-data dir]
//
// One instance runs on a data directory: started again, it brings the
// running one's window back and ends (ADR-0021).
//
// Built with -tags e2e, mygo's automation plugin lets another process
// drive it through the socket MYGO_AUTOMATION names (AGENTS.md
// verification level 4), and the app keeps its data under another name
// than the installed terminal's (e2e.go).
package main

import (
	"context"
	"flag"
	"fmt"
	"io"
	"log"
	"os"
	"path/filepath"
	"runtime/debug"
	"strings"
	"time"

	"github.com/egoist/mygo"
	"github.com/egoist/mygo/ui"

	"phroura/internal/app"
	"phroura/internal/localsettings"
	"phroura/internal/ui/fonts"
	"phroura/internal/ui/theme"
	"phroura/internal/ui/view"
	"phroura/internal/ui/widget"
	"phroura/internal/version"
)

// teardownTimeout bounds the cleanup after the window closes: channel A's
// files on the server, the sessions, the tunnels and the connection.
const teardownTimeout = 8 * time.Second

// windowStateTimeout bounds the wait for window-state.json's last save
// after the window closed.
const windowStateTimeout = 2 * time.Second

func main() {
	var o app.Options
	flag.StringVar(&o.Host, "host", "", "connect to this host alias at start instead of the last one")
	flag.StringVar(&o.Session, "session", "ph-home-1", "tmux session to show first, created when the server has none of that name; without it, the tabs open last time on the host reopen")
	flag.StringVar(&o.ConfigPath, "config", "", "ssh config file (default ~/.ssh/config)")
	logPath := flag.String("log", "", "also write the log to this file")
	dataDir := flag.String("data", "", "keep settings, state, the window's place and the web views' data in this directory instead of the user's")
	flag.Parse()
	if flag.NArg() > 0 {
		fmt.Fprintln(os.Stderr, "usage: phroura [-host <target>] [-session name] [-config file] [-log file] [-data dir]")
		os.Exit(2)
	}
	flag.Visit(func(f *flag.Flag) { o.SessionGiven = o.SessionGiven || f.Name == "session" })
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
		// A crash's trace too, for the same reason: without it the
		// window is gone and nothing says why.
		if err := debug.SetCrashOutput(f, debug.CrashOptions{}); err != nil {
			log.Printf("crash output: %v", err)
		}
	}
	log.Printf("phroura %s", version.Version)
	if *dataDir != "" {
		if err := useDataDir(*dataDir); err != nil {
			log.Fatal(err)
		}
	}
	// The settings and the locale mygo keeps live under the app's name,
	// which is the executable's unless set (docs/DESIGN.md §11).
	mygo.App.SetName(appName)
	if !startInstance() {
		return
	}
	if err := fonts.Register(); err != nil {
		log.Fatal(err)
	}

	p := &platform{}
	o.Platform = p
	o.Logf = log.Printf
	o.Updates, o.UpdatesBlocked = newDevUpdates()
	statePath := ""
	var settings app.SettingsStore
	settingsFile := ""
	var windows *windowStates
	if dir, err := mygo.App.Path(mygo.PathUserData); err != nil {
		log.Printf("user data path unavailable (%T)", err)
	} else {
		statePath = filepath.Join(dir, "state.json")
		windows = openWindowStates(filepath.Join(dir, "window-state.json"))
		mygo.App.SetWindowStateStore(windows)
		settingsPath := filepath.Join(dir, "settings.json")
		store, err := localsettings.Open(settingsPath)
		settings = store
		if err != nil {
			log.Printf("settings unavailable (%T)", err)
		} else if store.Writable() {
			settingsFile = settingsDisplayPath(settingsPath, os.Getenv("APPDATA"))
		}
		if err == nil && store.Snapshot().Preview.BrowserControl.V {
			o.BrowserPort = useDebuggingPort()
			log.Printf("browser control: debugging port ready=%v", o.BrowserPort != 0)
		}
	}
	a := app.NewShell(app.ShellOptions{App: o, Host: o.Host, StatePath: statePath, Settings: settings, SettingsFile: settingsFile})
	mygo.App.WhenReady(func() {
		layout := theme.Resolve(false, ui.Preferences{TextScale: 1}, theme.Settings{}).Layout
		p.win = mygo.NewWindow(mygo.WindowOptions{
			Title:     windowTitle(""),
			Width:     1440,
			Height:    900,
			MinWidth:  int(layout.MinWindow.W),
			MinHeight: int(layout.MinWindow.H),
			// mygo keeps where the user left the window, its size and
			// whether it was maximized, in window-state.json (§2.2).
			StateKey: "main",
			// The view draws the title bar (§2.1), under the system's
			// window buttons.
			TitleBarStyle:   mygo.TitleBarHidden,
			TitleBarHeight:  int(layout.TitleBar),
			BackgroundColor: theme.WindowBackground(),
			Page:            mygo.PageOptions{DevTools: devTools(os.Getenv("PHROURA_DEVTOOLS"))},
			Content: ui.View(func(c *ui.Context) {
				widget.Frame(c, a.ThemeSettings(), func(*theme.Tokens) {
					view.Window(c, a.Model())
					// The view changes the shown session itself: the app
					// reads what the frame left.
					a.AfterFrame()
				})
			}),
		})
		p.win.OnClose(func(e *mygo.CloseEvent) {
			// Hidden in the tray, it has no close button: another program is
			// closing it, and nothing shows to ask in, or to hide (§9.19).
			if p.win.IsVisible() && !a.BeforeClose() {
				e.PreventDefault()
				p.win.Update(func() {})
			}
		})
		// Quitting, as from the tray's menu, closes the window whatever the
		// setting says.
		mygo.App.OnBeforeQuit(func(e *mygo.QuitEvent) {
			// Unless files have unsaved changes: the window comes back to
			// ask about them, and the answer closes it (ADR-0059).
			if !a.BeforeQuit() {
				e.PreventDefault()
				p.Post(p.Activate)
				return
			}
			a.AllowClose()
		})
		// The tray's icon is there as long as the window is, to bring it to
		// the front or quit from (ADR-0075). Without it, closing to the tray
		// tries again, then minimizes.
		if err := p.addTray(); err != nil {
			log.Printf("tray unavailable (%T)", err)
		}
		offLocale := mygo.App.OnLocaleChanged(p.trayLocale)
		p.win.OnFocus(a.WindowFocused)
		// A frame after the window goes to the background too: it says to the
		// terminals' programs that the focus went (ADR-0119).
		p.win.OnBlur(func() { p.win.Update(func() {}) })
		// The spinners and rings stop asking for frames while minimized or
		// in the tray: Windows keeps painting a minimized window (DESIGN
		// §7.3). Update builds the frame anew, its Draw callbacks with it.
		p.win.OnMinimize(func() { p.win.Update(func() { a.WindowMinimized(true) }) })
		p.win.OnRestore(func() { p.win.Update(func() { a.WindowMinimized(false) }) })
		p.win.OnHide(func() { p.win.Update(func() { a.WindowMinimized(true) }) })
		p.win.OnShow(func() { p.win.Update(func() { a.WindowMinimized(false) }) })
		// The user started it again: what that start asked for, as another
		// host, stays unasked (ADR-0021). Before the window, a start only ends:
		// the window is about to show.
		offSecondStart := mygo.App.OnSecondInstance(func([]string, string) { p.Activate() })
		p.win.OnClosed(func() {
			offSecondStart()
			offLocale()
			p.removeTray()
			a.Shutdown()
		})
		a.Start()
	})
	err := mygo.App.Run()
	// The app quits as its last window closes, before a goroutine started
	// then could finish: what waits for the server runs here, bounded
	// (AGENTS.md pitfalls).
	a.Teardown(teardownTimeout)
	if windows != nil {
		ctx, cancel := context.WithTimeout(context.Background(), windowStateTimeout)
		if err := windows.Close(ctx); err != nil {
			log.Printf("window state save failed (%T)", err)
		}
		cancel()
	}
	if err != nil {
		log.Fatal(err)
	}
}

// windowTitle is the window's title, which the taskbar shows: the host,
// or what the shown terminal titled itself, and the brand, words no
// language translates (docs/DESIGN.md §10 rule 7).
func windowTitle(name string) string {
	if name == "" {
		return appName
	}
	return name + " — " + appName
}

// webViewDataEnv names the directory of WebView2's profile, which mygo
// otherwise puts in %LocalAppData%\<app name>\WebView2.
const webViewDataEnv = "WEBVIEW2_USER_DATA_FOLDER"

// useDataDir keeps what the app saves on this machine in dir instead of
// the user's directories: settings.json, state.json, window-state.json and
// mygo's language in dir, WebView2's profile in its WebView2, unless
// webViewDataEnv already names one. The e2e scenarios start every run from
// an empty dir. Before anything reads the user data directory.
func useDataDir(dir string) error {
	abs, err := filepath.Abs(dir)
	if err != nil {
		return err
	}
	if err := os.MkdirAll(abs, 0o700); err != nil {
		return err
	}
	mygo.App.SetPath(mygo.PathUserData, abs)
	if os.Getenv(webViewDataEnv) == "" {
		return os.Setenv(webViewDataEnv, filepath.Join(abs, "WebView2"))
	}
	return nil
}

// devTools keeps mygo's inspector of native UI off unless env is "1": a
// build not made with `mygo build` has it on, and its keys (F12,
// Ctrl+Shift+I, Ctrl+Shift+C) come before the view's, so Ctrl+Shift+C
// would open it instead of copying from the terminal (DESIGN §9.17).
func devTools(env string) mygo.DevTools {
	if env == "1" {
		return mygo.DevToolsEnabled
	}
	return mygo.DevToolsDisabled
}

// settingsDisplayPath abbreviates only descendants of the Windows roaming directory.
func settingsDisplayPath(path, appData string) string {
	if appData != "" {
		rel, err := filepath.Rel(appData, path)
		if err == nil && rel != ".." && !strings.HasPrefix(rel, ".."+string(filepath.Separator)) && !filepath.IsAbs(rel) {
			return filepath.Join("%AppData%", rel)
		}
	}
	return path
}
