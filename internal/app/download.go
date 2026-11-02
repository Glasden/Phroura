package app

import (
	"context"
	"io"
	"path"
	"sync/atomic"
	"time"

	"phroura/internal/localsave"
	"phroura/internal/ui/view"
)

func (a *App) downloadFile(p string) {
	if a.shutdown || !serverPath(p) {
		return
	}
	name := path.Base(p)
	key := a.nextTab("download", &a.nextDownload)
	notice := func(level view.NoticeLevel, text view.NoticeText, arg string) {
		if !a.shutdown {
			a.m.Notices = append(a.m.Notices, view.Notice{Level: level, Text: text, Arg: arg, Key: key})
		}
	}
	c := a.current
	if c == nil || !a.live(c) || c.files == nil {
		notice(view.NoticeError, view.NoticeDownloadFailed, name)
		return
	}
	a.worker(func() {
		destination, err := a.o.Platform.SaveFile(localsave.Name(name))
		if err != nil {
			a.logf("download save dialog failed (%T)", err)
			a.o.Platform.Post(func() { notice(view.NoticeError, view.NoticeDownloadFailed, name) })
			return
		}
		if destination == "" {
			return
		}
		a.o.Platform.Post(func() {
			notice(view.NoticeInfo, view.NoticeDownloading, name)
			if a.shutdown {
				return
			}
			a.worker(func() {
				ctx, progress, stop := stallContext(c.ctx, downloadStall)
				defer stop()
				err := localsave.Save(ctx, destination, func(w io.Writer) error {
					_, err := c.files.Download(ctx, p, progressWriter{w, progress})
					return err
				})
				if err != nil {
					a.logf("download failed (%T)", err)
				}
				a.o.Platform.Post(func() {
					if err != nil {
						notice(view.NoticeError, view.NoticeDownloadFailed, name)
						return
					}
					if a.downloads == nil {
						a.downloads = make(map[string]bool)
					}
					a.downloads[destination] = true
					notice(view.NoticeInfo, view.NoticeDownloaded, destination)
				})
			})
		})
	})
}

func (a *App) revealDownload(p string) {
	if a.downloads[p] {
		// The shell may perform blocking OS work too.
		a.worker(func() { a.o.Platform.ShowInFolder(p) })
	}
}

// downloadStall is how long a download may go without a byte before it is
// given up: a server file swapped for a FIFO after it was checked would
// otherwise hold the open, the temporary file and the toast forever.
var downloadStall = 30 * time.Second

// stallContext is parent, cancelled once the returned counter has not
// moved for stall. stop releases it.
func stallContext(parent context.Context, stall time.Duration) (context.Context, *atomic.Int64, func()) {
	ctx, cancel := context.WithCancel(parent)
	progress := new(atomic.Int64)
	go func() {
		tick := time.NewTicker(max(stall/6, time.Millisecond))
		defer tick.Stop()
		last, since := progress.Load(), time.Now()
		for {
			select {
			case <-ctx.Done():
				return
			case now := <-tick.C:
				if n := progress.Load(); n != last {
					last, since = n, now
				} else if now.Sub(since) >= stall {
					cancel()
					return
				}
			}
		}
	}()
	return ctx, progress, cancel
}

// progressWriter counts what passes into progress.
type progressWriter struct {
	w        io.Writer
	progress *atomic.Int64
}

func (pw progressWriter) Write(p []byte) (int, error) {
	n, err := pw.w.Write(p)
	pw.progress.Add(int64(n))
	return n, err
}
