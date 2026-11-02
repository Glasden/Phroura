package app

import (
	"path"
	"strings"

	"github.com/egoist/mygo/ui"

	"phroura/internal/fsx"
	"phroura/internal/ui/view"
)

const imageLimit = 20 << 20

func imagePath(p string) bool {
	switch strings.ToLower(path.Ext(p)) {
	case ".png", ".jpg", ".jpeg", ".gif", ".webp", ".bmp":
		return true
	}
	return false
}

func decodeFileImage(content fsx.Content) view.Image {
	out := view.Image{Size: content.Info.Size}
	if content.Truncated || out.Size > imageLimit {
		out.State = view.FileTooLarge
		return out
	}
	var ok bool
	out.Format, out.Width, out.Height, ok = fsx.ImageConfig(content.Data)
	if !ok {
		out.State = view.FileFailed
		return out
	}
	if out.Width > 8000 || out.Height > 8000 {
		out.State = view.FileTooLarge
		return out
	}
	bitmap, err := ui.DecodeBitmap(content.Data)
	if err != nil {
		out.State = view.FileFailed
		return out
	}
	out.State, out.Bitmap = view.FileLoaded, bitmap
	return out
}
