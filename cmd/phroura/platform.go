package main

import (
	"errors"
	"io"
	"log"
	"math"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"sync/atomic"

	"github.com/egoist/mygo"
	"github.com/egoist/mygo/i18n"
	"github.com/egoist/mygo/transfer"
	"github.com/egoist/mygo/ui"

	"phroura/internal/app"
	"phroura/internal/localsave"
	"phroura/internal/textsafe/urltext"
	"phroura/internal/ui/locales"
	"phroura/internal/ui/view"
)

// platform is the app's way to mygo's window (app.Platform). win is set on
// the main thread before the app starts, and read only after.
type platform struct {
	win               *mygo.Window
	notificationShown <-chan struct{} // UI thread; preserves replacement order.

	// What the tray's icon shows, UI thread: the icon itself, there from when
	// the window is made until it closes (tray.go), what SetTitle was last
	// told, and what SetIcon was.
	tray  *mygo.Tray
	title string
	icon  app.IconState
}

func (p *platform) Post(fn func()) { p.win.Update(fn) }

func (p *platform) SetColorMode(mode int) {
	mygo.Theme.SetSource([]mygo.ThemeSource{mygo.ThemeSystem, mygo.ThemeLight, mygo.ThemeDark}[mode])
}

func (p *platform) SetLocale(locale string) {
	// mygo ignores pre-ready changes under MYGO_LOCALE, but after ready
	// it changes the display (without saving). Keep the run's override in
	// both cases, as DESIGN §10 requires for screenshots and testing.
	if strings.TrimSpace(os.Getenv("MYGO_LOCALE")) == "" {
		mygo.App.SetLocale(locale)
	}
}

// SetTitle shows only the brand when no host has been selected.
func (p *platform) SetTitle(title string) {
	p.title = title
	p.win.SetTitle(windowTitle(title))
	if p.tray != nil {
		p.tray.SetToolTip(trayTip(windowTitle(title), p.icon))
	}
}

// OpenExternal opens url in the system's browser. The app gives only http
// and https URLs it parsed (docs/DESIGN.md §3.2 rule 7).
func (p *platform) OpenExternal(url string) { openBrowser(url) }

// NewPage makes the web view of a preview tab: an untrusted page, which
// cannot call the app's bindings (protocol §5.5 preview.open 5), whose new
// windows open in the system's browser (§9.11.2).
func (p *platform) NewPage() (app.Page, error) {
	wv, err := p.win.NewWebView(mygo.WebViewOptions{Page: mygo.PageOptions{Untrusted: true}})
	if err != nil {
		return nil, err
	}
	wv.Page().SetWindowOpenHandler(func(req mygo.WindowOpenRequest) *mygo.WindowOptions {
		// Only what the user clicked; a pop-up the page opens on its own
		// opens nowhere.
		if req.UserInitiated {
			openBrowser(req.URL)
		}
		return nil
	})
	return &page{wv: wv}, nil
}

// openBrowser opens raw in the system's browser when it is an http or https
// URL that parses, as parsed: the host shown is then the host visited
// (docs/DESIGN.md §3.2 rule 7). Anything else, as file: or a custom scheme
// a page names, is dropped.
func openBrowser(raw string) {
	u, err := urltext.Parse(raw)
	if err != nil || (u.Scheme != "http" && u.Scheme != "https") {
		return
	}
	mygo.Shell.OpenExternal(u.String())
}

// page is a preview tab's web view (app.Page). Its methods run on the main
// thread, but Capture.
type page struct {
	wv    *mygo.WebView
	width atomic.Uint32 // float32 bits: the DIP width the web view last showed at
}

func (p *page) LoadURL(url string) error { return p.wv.Page().LoadURL(url) }
func (p *page) Reload()                  { p.wv.Page().Reload() }
func (p *page) GoBack()                  { p.wv.Page().GoBack() }
func (p *page) GoForward()               { p.wv.Page().GoForward() }
func (p *page) CanGoBack() bool          { return p.wv.Page().CanGoBack() }
func (p *page) CanGoForward() bool       { return p.wv.Page().CanGoForward() }
func (p *page) URL() string              { return p.wv.Page().URL() }
func (p *page) Destroy()                 { p.wv.Destroy() }

// OnLoad gives fn the page's load events. A failure carries the
// platform's description alone: the URL is the event's own argument, and
// the description is what the preview shows of why (view.Preview.Failure).
func (p *page) OnLoad(fn func(failedURL string, err error)) {
	pg := p.wv.Page()
	pg.OnDidFinishLoad(func() { fn("", nil) })
	pg.OnDidFailLoad(func(e *mygo.LoadError) {
		desc := e.Description
		if desc == "" {
			desc = "error " + strconv.Itoa(e.Code)
		}
		fn(e.URL, errors.New(desc))
	})
}

// OnTitle gives fn the page's <title> as it changes. A web view's page has
// no window title of its own to change (mygo webViewNative.SetTitle).
func (p *page) OnTitle(fn func(title string)) {
	p.wv.Page().OnPageTitleUpdated(func(e *mygo.TitleEvent) { fn(e.Title) })
}

// OnNavigate gives fn the page's navigations LoadURL did not start. With
// it registered, mygo no longer cancels an untrusted page's cross-origin
// navigations itself (S19): fn decides them all.
func (p *page) OnNavigate(fn func(url string) bool) {
	p.wv.Page().OnWillNavigate(func(e *mygo.NavigateEvent) {
		if !fn(e.URL) {
			e.PreventDefault()
		}
	})
}

// View shows the web view in slot, filling it.
func (p *page) View(c *ui.Context, slot ui.Element) {
	slot.Column().Children(func() {
		// Bounds is the last frame's, as the capture that follows a frame
		// wants.
		if w := ui.WebView(c, p.wv).Grow(1).Bounds().W; w > 0 {
			p.width.Store(math.Float32bits(w))
		}
	})
}

// Capture blocks its goroutine until WebView2 gives the PNG, which it
// does not while the web view is not built (spikes/02-background-web);
// the app bounds it and leaves it.
func (p *page) Capture() ([]byte, float64, error) {
	data, err := p.wv.CapturePage()
	return data, float64(math.Float32frombits(p.width.Load())), err
}

// SaveFile blocks only its worker while the native dialog is open. The one
// "All files" type is there so the dialog's type list isn't left empty.
func (p *platform) SaveFile(name string) (string, error) {
	return mygo.Dialog.Save(mygo.SaveDialogOptions{
		Parent:      p.win,
		DefaultPath: filepath.Join(downloadsDirectory(), localsave.Name(name)),
		Filters:     []mygo.FileFilter{{Name: locales.FileSaveAllFiles(), Extensions: []string{"*"}}},
	})
}

func (p *platform) ShowInFolder(localPath string) { mygo.Shell.ShowItemInFolder(localPath) }

// WriteClipboard puts an agent's text on the clipboard with Windows' line
// ends, as programs pasting text expect. Its error never holds the text.
// It runs on a worker, but mygo writes on the main thread, which, while
// another program holds the clipboard, retries for up to a second handling
// only sent messages (mygo internal/windows/system.go retryClipboard):
// the window can stall that long. Only the user's click on a copy card
// calls it (protocol §5.5 clipboard.write), one write at a time.
func (p *platform) WriteClipboard(text string) error {
	text = strings.ReplaceAll(strings.ReplaceAll(text, "\r\n", "\n"), "\n", "\r\n")
	if err := mygo.Clipboard.Write(transfer.TextData(text)); err != nil {
		return errors.New("clipboard write failed")
	}
	return nil
}

// WriteClipboardHTML puts both formats on the clipboard in a single item.
func (p *platform) WriteClipboardHTML(html, text string) error {
	text = strings.ReplaceAll(strings.ReplaceAll(text, "\r\n", "\n"), "\n", "\r\n")
	data := transfer.New(transfer.NewItem(
		transfer.Bytes(transfer.HTML, []byte(html)),
		transfer.Bytes(transfer.Text, []byte(text)),
	))
	if err := mygo.Clipboard.Write(data); err != nil {
		return errors.New("clipboard write failed")
	}
	return nil
}

// WriteClipboardImage puts a PNG on the clipboard; on Windows mygo offers it
// as a DIB too, for programs that paste no PNG. Its error never holds the
// image's bytes. It may stall as WriteClipboard does.
func (p *platform) WriteClipboardImage(png []byte) error {
	if err := mygo.Clipboard.WriteImage(png); err != nil {
		return errors.New("clipboard write failed")
	}
	return nil
}

// ChooseFiles blocks only its worker while the native dialog is open. The
// agent's extensions are the first file type, then all files: they set
// what the dialog shows, and nothing enforces them (protocol §5.5
// file.pick). Its error never names a path.
func (p *platform) ChooseFiles(multiple bool, accept []string) ([]app.LocalFile, error) {
	var filters []mygo.FileFilter
	if len(accept) > 0 {
		exts := make([]string, len(accept))
		for i, e := range accept {
			exts[i] = strings.TrimPrefix(e, ".")
		}
		filters = append(filters, mygo.FileFilter{Name: strings.Join(accept, " "), Extensions: exts})
	}
	filters = append(filters, mygo.FileFilter{Name: locales.FileSaveAllFiles(), Extensions: []string{"*"}})
	paths, err := mygo.Dialog.Open(mygo.OpenDialogOptions{Parent: p.win, Filters: filters, Multiple: multiple})
	if err != nil {
		return nil, errors.New("file dialog failed")
	}
	files, err := p.LocalFiles(paths)
	if err != nil {
		return nil, errors.New("a chosen file cannot be read")
	}
	return files, nil
}

func (p *platform) LocalFiles(paths []string) ([]app.LocalFile, error) {
	files := make([]app.LocalFile, 0, len(paths))
	for _, name := range paths {
		fi, err := os.Stat(name)
		if err != nil {
			return nil, errors.New("a local file cannot be read")
		}
		if fi.IsDir() {
			return nil, app.ErrLocalDirectory
		}
		if !fi.Mode().IsRegular() {
			return nil, errors.New("a local file cannot be read")
		}
		files = append(files, app.LocalFile{Name: filepath.Base(name), Size: fi.Size(),
			Open: func() (io.ReadCloser, error) {
				f, err := os.Open(name)
				if err != nil {
					return nil, errors.New("a local file cannot be read")
				}
				return f, nil
			}})
	}
	return files, nil
}

func (p *platform) ClipboardFiles() ([]string, error) {
	return mygo.Clipboard.ReadFiles()
}

func (p *platform) ClipboardImage() ([]byte, error) {
	return mygo.Clipboard.ReadFormat(transfer.PNG)
}

// ConfirmUpload asks with a native dialog, as the user's own choice of
// files just closed one; Escape and closing it upload nothing.
func (p *platform) ConfirmUpload(total int64) bool {
	locale := i18n.Locale()
	tx := locales.In(locale)
	res, err := mygo.Dialog.Message(mygo.MessageOptions{
		Parent:       p.win,
		Type:         mygo.MessageWarning,
		Message:      tx.PickLargeTitle(view.Size(locale, total)),
		Detail:       tx.PickLargeDetail(),
		Buttons:      []string{tx.PickLargeUpload(), tx.DialogCancel()},
		CancelButton: 1,
	})
	return err == nil && res.Button == 0
}

func fallbackDownloadsDirectory() string {
	home, _ := os.UserHomeDir()
	return filepath.Join(home, "Downloads")
}

func (p *platform) Notify(n app.Notification) {
	note := mygo.NewNotification(mygo.NotificationOptions{ID: n.ID, Title: n.Title, Body: n.Body})
	note.OnClick(func() {
		p.win.Update(func() {
			if n.OnClick != nil {
				n.OnClick()
			}
		})
	})
	previous := p.notificationShown
	shown := make(chan struct{})
	p.notificationShown = shown
	go func() {
		defer close(shown)
		if previous != nil {
			<-previous
		}
		if err := note.Show(); err != nil {
			log.Printf("notification failed (%T)", err)
		}
	}()
}

// Focused reports whether the user can see the window and works in it: it
// is the foreground window, showing and not minimized. A window minimized
// without activating another (SW_SHOWMINNOACTIVE) stays the foreground window,
// and mygo's IsFocused only asks that; what shows in it then reaches no one.
// A window gone to the tray may stay it as well, with nothing to take over.
func (p *platform) Focused() bool {
	return p.win.IsVisible() && p.win.IsFocused() && !p.win.IsMinimized()
}

func (p *platform) Activate() {
	hidden := !p.win.IsVisible()
	if p.win.IsMinimized() {
		p.win.Restore()
	}
	p.win.Show()
	p.win.Focus()
	if hidden {
		p.cameBack()
	}
}
func (p *platform) Close() { p.win.Close() }

func (p *platform) DownloadsDirectory() (string, error) {
	dir := downloadsDirectory()
	if !filepath.IsAbs(dir) {
		return "", errors.New("downloads directory is unavailable")
	}
	return dir, nil
}
