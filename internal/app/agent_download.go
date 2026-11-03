package app

import (
	"context"
	"errors"
	"io"
	"path"

	"phroura/internal/chana"
	"phroura/internal/fsx"
	"phroura/internal/localsave"
	"phroura/internal/proto"
	"phroura/internal/ui/view"
)

func (f connectionFiles) StatDownload(ctx context.Context, p string) (chana.DownloadInfo, error) {
	if f.c.ctx.Err() != nil || f.c.files == nil {
		return chana.DownloadInfo{}, proto.Errorf(proto.CodeNotReady, "remote files are unavailable")
	}
	info, err := f.c.files.StatFollow(ctx, p)
	if err != nil {
		return chana.DownloadInfo{}, remoteFileError(err)
	}
	if info.Kind != fsx.File {
		return chana.DownloadInfo{}, proto.Errorf(proto.CodeUnsupported, "only regular files can be downloaded")
	}
	return chana.DownloadInfo{Size: info.Size, ModTime: info.ModTime}, nil
}

func (f connectionFiles) DownloadFile(ctx context.Context, p proto.FileDownloadParams, expected chana.DownloadInfo) (proto.FileDownloadResult, error) {
	a := f.app
	result := proto.FileDownloadResult{}
	// A worker owns the whole transfer and any shell invocation.
	ctx, progress, stop := stallContext(ctx, downloadStall)
	defer stop()
	dir, err := a.o.Platform.DownloadsDirectory()
	if err == nil && dir == "" {
		err = proto.Errorf(proto.CodeTransferFailed, "downloads directory is unavailable")
	}
	if err == nil {
		result.LocalPath, err = localsave.SaveUnique(ctx, dir, path.Base(p.Path), func(w io.Writer) error {
			_, e := f.c.files.DownloadExpect(ctx, p.Path, progressWriter{w, progress}, expected.Size, expected.ModTime)
			return e
		})
	}
	result.Size = progress.Load()
	if err == nil && p.Open && !chana.ExecutableDownload(p.Path) {
		if e := ctx.Err(); e != nil {
			err = e
		} else {
			err = a.o.Platform.OpenLocal(result.LocalPath)
		}
	}
	// Even if opening the default application fails, the saved file can be revealed.
	a.o.Platform.Post(func() {
		if a.shutdown {
			return
		}
		key := a.nextTab("download", &a.nextDownload)
		if result.LocalPath != "" {
			if a.downloads == nil {
				a.downloads = make(map[string]bool)
			}
			a.downloads[result.LocalPath] = true
			a.m.Notices = append(a.m.Notices, view.Notice{Level: view.NoticeInfo, Text: view.NoticeDownloaded, Arg: result.LocalPath, Key: key})
		}
		if err != nil {
			a.m.Notices = append(a.m.Notices, view.Notice{Level: view.NoticeError, Text: view.NoticeDownloadFailed, Arg: path.Base(p.Path), Key: key})
		}
	})
	if err != nil {
		if errors.Is(err, fsx.ErrFileChanged) {
			return proto.FileDownloadResult{}, proto.Errorf(proto.CodeTransferFailed, "file changed since confirmation")
		}
		return proto.FileDownloadResult{}, proto.Errorf(proto.CodeTransferFailed, "download or local open failed")
	}
	return result, nil
}
