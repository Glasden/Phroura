package app

import (
	"io"
	"path"

	"glaterm/internal/localsave"
	"glaterm/internal/ui/view"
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
				err := localsave.Save(c.ctx, destination, func(w io.Writer) error {
					_, err := c.files.Download(c.ctx, p, w)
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
