package app

import (
	"bytes"
	"errors"
	"image"
	"image/png"
	"io"

	"phroura/internal/localsave"
	"phroura/internal/mdtable"
	"phroura/internal/ui/view"
)

func (a *App) chatTableCopy(cells [][]string, markdown string) {
	a.worker(func() {
		if err := a.o.Platform.WriteClipboardHTML(mdtable.HTML(cells), markdown); err != nil {
			a.logf("table copy failed (%T)", err)
		}
	})
}

func (a *App) chatTableImage(picture func() (*image.RGBA, error)) {
	if a.shutdown || picture == nil || a.copyingImage {
		return
	}
	a.copyingImage = true
	finish := func(err error) {
		a.copyingImage = false
		if err != nil {
			a.logf("table image copy failed (%T)", err)
			a.notify(view.NoticeError, view.NoticeImageCopyFailed)
			return
		}
		a.notify(view.NoticeSuccess, view.NoticeImageCopied)
	}
	// Draw on the UI thread after the frame that sent the action.
	a.o.Platform.Post(func() {
		if a.shutdown || a.refusing() {
			a.copyingImage = false
			return
		}
		img, err := drawChatTable(picture)
		if err != nil {
			finish(err)
			return
		}
		a.worker(func() {
			var out bytes.Buffer
			err := (&png.Encoder{CompressionLevel: png.BestSpeed}).Encode(&out, img)
			if err == nil {
				err = a.o.Platform.WriteClipboardImage(out.Bytes())
			}
			a.o.Platform.Post(func() { finish(err) })
		})
	})
}

func drawChatTable(picture func() (*image.RGBA, error)) (img *image.RGBA, err error) {
	defer func() {
		if recover() != nil {
			img, err = nil, errors.New("table drawing panicked")
		}
	}()
	img, err = picture()
	if err == nil && img == nil {
		err = errors.New("table drawing returned no image")
	}
	return img, err
}

func (a *App) chatTableCSV(cells [][]string) {
	name := "table-" + a.now().Local().Format("20060102-150405") + ".csv"
	fail := func() {
		if !a.shutdown {
			a.m.Notices = append(a.m.Notices, view.Notice{
				Level: view.NoticeError, Text: view.NoticeSaveFailed, Arg: name,
			})
		}
	}
	a.worker(func() {
		destination, err := a.o.Platform.SaveFile(localsave.Name(name))
		if err != nil {
			a.logf("table save dialog failed (%T)", err)
			a.o.Platform.Post(fail)
			return
		}
		if destination == "" {
			return
		}
		err = localsave.Save(a.ctx, destination, func(w io.Writer) error {
			_, err := w.Write(mdtable.CSV(cells))
			return err
		})
		if err != nil {
			a.logf("table save failed (%T)", err)
			a.o.Platform.Post(fail)
			return
		}
		a.o.Platform.Post(func() {
			if a.shutdown {
				return
			}
			if a.downloads == nil {
				a.downloads = make(map[string]bool)
			}
			a.downloads[destination] = true
			a.m.Notices = append(a.m.Notices, view.Notice{
				Level: view.NoticeInfo, Text: view.NoticeDownloaded, Arg: destination,
				Key: a.nextTab("download", &a.nextDownload),
			})
		})
	})
}
