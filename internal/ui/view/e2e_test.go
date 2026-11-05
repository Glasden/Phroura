//go:build e2e

package view

// The reference screens in a real window (docs/DESIGN.md §12 level 4),
// for the Windows desktop: built with -tags e2e, the test binary shows one
// screen when given -e2e.screen, instead of running the tests, with mygo's
// automation plugin listening where MYGO_AUTOMATION names. What headless
// tests cannot see is checked there: the system's fonts and scaling, and
// the keys a real terminal gets.
//
//	GOOS=windows go test -c -tags e2e -o view-e2e.exe ./internal/ui/view
//	view-e2e.exe -e2e.screen main-bar -e2e.term
//
// It logs on its standard error what the checks read: the keys the
// terminal sees, the drawer opening and closing, the requests injected,
// the user's decisions. The scenarios of internal/ui/view/e2e start it
// and wait for those lines, so change them together.

import (
	"flag"
	"fmt"
	"log"
	"os"
	"slices"
	"testing"
	"time"

	"github.com/egoist/mygo"
	_ "github.com/egoist/mygo/plugins/automation"
	"github.com/egoist/mygo/plugins/terminal"
	"github.com/egoist/mygo/ui"

	"phroura/internal/ui/fonts"
	"phroura/internal/ui/theme"
	"phroura/internal/ui/widget"
)

var (
	e2eScreen  = flag.String("e2e.screen", "", "show this reference screen in a window instead of running the tests")
	e2eLight   = flag.Bool("e2e.light", false, "light mode (default dark)")
	e2eLocale  = flag.String("e2e.locale", "zh-Hans", "the interface's language")
	e2eTerm    = flag.Bool("e2e.term", false, "a real terminal, running a program that prints the keys it reads, in place of the drawn one")
	e2eInject  = flag.String("e2e.inject", "", "a file whose appearance adds a request of the shown session")
	e2eZoom    = flag.String("e2e.zoom", "", "a file whose appearance enlarges the image of the chosen tab")
	e2eAnimate = flag.Bool("e2e.animate", false, "keep animations on")
	e2eList    = flag.Bool("e2e.list", false, "print the reference screens' names, one a line, and exit")
	e2eTabs    = flag.Int("e2e.tabs", 0, "this many more terminal tabs, as many as overflow the bar")
)

func TestMain(m *testing.M) {
	flag.Parse()
	if *e2eList {
		for _, sc := range referenceScreens() {
			fmt.Println(sc.name)
		}
		os.Exit(0)
	}
	if *e2eScreen == "" {
		os.Exit(m.Run())
	}
	log.SetFlags(log.Ltime | log.Lmicroseconds)
	if err := showScreen(); err != nil {
		log.Fatal(err)
	}
}

// stubTB is the testing.TB the fixtures take, outside a test: they only
// call Fatal.
type stubTB struct{ testing.TB }

func (stubTB) Helper()           {}
func (stubTB) Fatal(args ...any) { log.Fatal(args...) }

// keyEcho prints the keys the terminal sends it, as the console reads
// them: what reaches the agent.
const keyEcho = `[Console]::TreatControlCAsInput = $true; Write-Host 'phroura e2e: keys reaching the program'; ` +
	`while ($true) { $k = [Console]::ReadKey($true); Write-Host ('key ' + $k.Key + ' ' + [int]$k.KeyChar) }`

func showScreen() error {
	var sc *screen
	all := referenceScreens()
	for i := range all {
		if all[i].name == *e2eScreen {
			sc = &all[i]
		}
	}
	if sc == nil {
		return fmt.Errorf("no reference screen %q", *e2eScreen)
	}
	if err := fonts.Register(); err != nil {
		return err
	}
	// Not the installed terminal's name: SetLocale saves the language in
	// %AppData%\<name>, and the terminal may be running beside it.
	mygo.App.SetName("Phroura E2E")
	mygo.App.SetLocale(*e2eLocale)
	if *e2eLight {
		mygo.Theme.SetSource(mygo.ThemeLight)
	} else {
		mygo.Theme.SetSource(mygo.ThemeDark)
	}
	settings := theme.Settings{}
	if !*e2eAnimate {
		settings.Motion = theme.MotionReduced
	}
	l := lang(*e2eLocale)

	var (
		win      *mygo.Window
		m        *Model
		term     *terminal.Terminal
		expanded bool
		page     Page
	)
	// The window's own title bar is the screens' (§2.1); a sheet, as the
	// cards', keeps the system's, whose buttons would lie over it.
	bar, barHeight := mygo.TitleBarHidden, 44
	if sc.draw != nil {
		bar, barHeight = mygo.TitleBarDefault, 0
	}
	mygo.App.WhenReady(func() {
		win = mygo.NewWindow(mygo.WindowOptions{
			Title:           "Phroura e2e — " + sc.name,
			Width:           sc.w,
			Height:          sc.h,
			TitleBarStyle:   bar,
			TitleBarHeight:  barHeight,
			BackgroundColor: theme.WindowBackground(),
			Content: ui.View(func(c *ui.Context) {
				widget.Frame(c, settings, func(tok *theme.Tokens) {
					if m == nil {
						m = sc.model(stubTB{}, l, c.Now())
						for i := range *e2eTabs {
							m.Mounted = append(m.Mounted, fmt.Sprintf("ph-extra-%d", i+1))
						}
						m.Do = func(a Action) {
							log.Printf("action kind=%d request=%q %+v", a.Kind, a.Request, a)
							switch a.Kind {
							case DoAllow, DoAllowAlways, DoDeny, DoCancel:
								// As the terminal does once the helper has the answer.
								m.Pending = slices.DeleteFunc(m.Pending, func(r Request) bool { return r.ID == a.Request })
							}
						}
						if *e2eTerm {
							t, err := newTerminal(tok)
							if err != nil {
								log.Printf("terminal: %v", err)
							}
							term = t
						}
						if term != nil {
							m.Terminal = func(c *ui.Context, slot ui.Element, session string) ui.Element {
								var v ui.Element
								slot.Children(func() {
									v = terminal.View(c.Key("term"), term).Fill()
								})
								return v
							}
						}
						expanded, page = m.Drawer.Expanded, m.Page
						log.Printf("screen %s: drawer %d", sc.name, m.drawerMode())
					}
					if sc.draw != nil {
						sc.draw(c, tok, m)
						return
					}
					Window(c, m)
					if m.Drawer.Expanded != expanded || m.Page != page {
						expanded, page = m.Drawer.Expanded, m.Page
						log.Printf("drawer %d expanded=%v page=%d", m.drawerMode(), expanded, page)
					}
				})
			}),
		})
		// Width and Height size the window's frame on Windows, borders and
		// all; a screen's size is its content's, as the headless reference
		// draws it, so the two compare pixel for pixel.
		if cb := win.ContentBounds(); cb.Width != sc.w || cb.Height != sc.h {
			win.SetContentBounds(mygo.Rectangle{X: cb.X, Y: cb.Y, Width: sc.w, Height: sc.h})
		}
		if *e2eInject != "" {
			go watchInject(win, *e2eInject, func() {
				r := tunnelRequest(l, time.Now())
				r.ID = fmt.Sprintf("injected-%d", len(m.Pending))
				m.Pending = append(m.Pending, r)
				log.Printf("injected request %s: drawer %d", r.ID, m.drawerMode())
			})
		}
		if *e2eZoom != "" {
			go watchInject(win, *e2eZoom, func() {
				m.ZoomImage(m.Right.Tabs[m.Right.Chosen].ID)
				log.Printf("enlarged the image")
			})
		}
	})
	err := mygo.App.Run()
	if term != nil {
		term.Close()
	}
	return err
}

// newTerminal starts keyEcho in a terminal with the theme's colors, font
// and padding, as the window's will be.
func newTerminal(tok *theme.Tokens) (*terminal.Terminal, error) {
	return terminal.New(terminal.Options{
		Command: []string{"powershell.exe", "-NoLogo", "-NoProfile", "-Command", keyEcho},
		Font:    terminal.Font{Family: tok.Terminal.Font},
		Theme:   tok.Terminal.Theme,
		Padding: tok.Terminal.Padding,
		OnKey: func(mods ui.Modifiers, key ui.Key) bool {
			name := fmt.Sprint(key)
			if key == ui.KeyEscape {
				name = "Escape"
			}
			log.Printf("terminal key %s mods=%v", name, mods)
			return false
		},
	})
}

// watchInject runs add on the main thread each time the file at path
// appears, and removes it.
func watchInject(win *mygo.Window, path string, add func()) {
	for {
		time.Sleep(200 * time.Millisecond)
		if _, err := os.Stat(path); err != nil {
			continue
		}
		if err := os.Remove(path); err != nil {
			log.Printf("inject: %v", err)
			continue
		}
		win.Update(add)
	}
}
