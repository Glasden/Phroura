package app

import (
	"bytes"
	"errors"
	"fmt"
	"image"
	"image/png"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"phroura/internal/mdtable"
	"phroura/internal/ui/view"
)

func TestChatTableNil(t *testing.T) {
	h := newHarness(t)
	for _, kind := range []view.ActionKind{view.DoChatTableCopy, view.DoChatTableImage, view.DoChatTableCSV} {
		h.a.do(view.Action{Kind: kind})
	}
	h.a.do(view.Action{Kind: view.DoChatTableImage, Table: &view.ChatTable{}})
	h.a.workers.Wait()
	h.p.drain()
	if len(h.p.clipboardHTML) != 0 || len(h.p.clipboard) != 0 || len(h.p.clipboardImages) != 0 ||
		len(h.p.saveNames) != 0 || len(h.a.m.Notices) != 0 || h.a.copyingImage {
		t.Fatal("a missing table or picture started an operation")
	}
}

func TestChatTableCopy(t *testing.T) {
	h := newHarness(t)
	table := &view.ChatTable{Markdown: "| Name |\n| --- |\n| <tag> |", Cells: [][]string{{"Name"}, {"<tag>"}}}
	action := view.Action{Kind: view.DoChatTableCopy, Table: table}
	var logs []string
	h.a.o.Logf = func(format string, args ...any) { logs = append(logs, fmt.Sprintf(format, args...)) }

	h.a.do(action)
	h.a.workers.Wait()
	writes := h.p.clipboardHTML
	if len(writes) != 1 || writes[0].HTML != mdtable.HTML(table.Cells) || writes[0].Text != table.Markdown || len(h.p.clipboard) != 0 {
		t.Fatalf("clipboard writes = %+v, plain-only writes = %v", writes, h.p.clipboard)
	}

	h.p.clipboardErr = errors.New(table.Markdown)
	h.a.do(action)
	h.a.workers.Wait()
	h.p.drain()
	if len(h.a.m.Notices) != 0 || !slices.Equal(logs, []string{"table copy failed (*errors.errorString)"}) {
		t.Fatalf("failed copy produced notices %+v and logs %v", h.a.m.Notices, logs)
	}
}

func TestChatTableImage(t *testing.T) {
	h := newHarness(t)
	want := image.Rect(0, 0, 24, 12)
	var draws int
	table := &view.ChatTable{Picture: func() (*image.RGBA, error) {
		draws++
		return image.NewRGBA(want), nil
	}}
	action := view.Action{Kind: view.DoChatTableImage, Table: table}
	h.a.do(action)
	h.a.do(action)
	if draws != 0 || !h.a.copyingImage {
		t.Fatalf("before Post: draws = %d, copying = %v", draws, h.a.copyingImage)
	}
	h.p.drain()
	if draws != 1 || !h.a.copyingImage || len(h.a.m.Notices) != 0 {
		t.Fatalf("after drawing: draws = %d, copying = %v, notices = %+v", draws, h.a.copyingImage, h.a.m.Notices)
	}
	h.a.do(action)
	h.a.workers.Wait()
	h.p.drain()
	if draws != 1 || len(h.p.clipboardImages) != 1 || h.a.copyingImage {
		t.Fatalf("draws = %d, writes = %d, copying = %v", draws, len(h.p.clipboardImages), h.a.copyingImage)
	}
	got, err := png.Decode(bytes.NewReader(h.p.clipboardImages[0]))
	if err != nil || got.Bounds() != want {
		t.Fatalf("copied PNG = %+v, %v", got, err)
	}
	if notices := h.a.m.Notices; !slices.Equal(notices, []view.Notice{{Level: view.NoticeSuccess, Text: view.NoticeImageCopied}}) {
		t.Fatalf("success notices = %+v", notices)
	}
}

func TestChatTableImageFailureCanRetry(t *testing.T) {
	sentinel := errors.New("table contents")
	draw := func() (*image.RGBA, error) { return image.NewRGBA(image.Rect(0, 0, 2, 2)), nil }
	for _, tt := range []struct {
		name    string
		picture func() (*image.RGBA, error)
		write   error
	}{
		{name: "draw", picture: func() (*image.RGBA, error) { return nil, sentinel }},
		{name: "panic", picture: func() (*image.RGBA, error) { panic(sentinel) }},
		{name: "nil image", picture: func() (*image.RGBA, error) { return nil, nil }},
		{name: "encode", picture: func() (*image.RGBA, error) { return image.NewRGBA(image.Rectangle{}), nil }},
		{name: "clipboard", picture: draw, write: sentinel},
	} {
		t.Run(tt.name, func(t *testing.T) {
			h := newHarness(t)
			var logs []string
			h.a.o.Logf = func(format string, args ...any) { logs = append(logs, fmt.Sprintf(format, args...)) }
			h.p.clipboardErr = tt.write
			copyImage := func(picture func() (*image.RGBA, error)) {
				h.a.do(view.Action{Kind: view.DoChatTableImage, Table: &view.ChatTable{Picture: picture}})
				h.p.drain()
				h.a.workers.Wait()
				h.p.drain()
			}
			copyImage(tt.picture)
			want := []view.Notice{{Level: view.NoticeError, Text: view.NoticeImageCopyFailed}}
			if h.a.copyingImage || len(h.p.clipboardImages) != 0 || !slices.Equal(h.a.m.Notices, want) {
				t.Fatalf("copying = %v, writes = %d, notices = %+v", h.a.copyingImage, len(h.p.clipboardImages), h.a.m.Notices)
			}
			if len(logs) != 1 || strings.Contains(logs[0], sentinel.Error()) {
				t.Fatalf("failure logs = %v", logs)
			}

			h.p.clipboardErr = nil
			copyImage(draw)
			if h.a.copyingImage || len(h.p.clipboardImages) != 1 || !hasUploadNotice(h.a, view.NoticeImageCopied) {
				t.Fatalf("retry: copying = %v, writes = %d, notices = %+v", h.a.copyingImage, len(h.p.clipboardImages), h.a.m.Notices)
			}
		})
	}
}

func TestChatTableCSV(t *testing.T) {
	const name = "table-20261204-135612.csv"
	for _, outcome := range []string{"saved", "canceled", "dialog failed", "write failed"} {
		t.Run(outcome, func(t *testing.T) {
			h := newHarness(t)
			h.a.now = func() time.Time { return time.Date(2026, 12, 4, 13, 56, 12, 0, time.Local) }
			var logs []string
			var wantLog string
			h.a.o.Logf = func(format string, args ...any) { logs = append(logs, fmt.Sprintf(format, args...)) }
			dir := t.TempDir()
			destination := filepath.Join(dir, "chosen.csv")
			switch outcome {
			case "saved":
				h.p.savePath = destination
			case "dialog failed":
				h.p.saveErr = errors.New("table contents")
				wantLog = "table save dialog failed (*errors.errorString)"
			case "write failed":
				h.p.savePath = filepath.Join(dir, "missing", "chosen.csv")
				wantLog = "table save failed (*fs.PathError)"
			}
			table := &view.ChatTable{Cells: [][]string{{"名称"}, {"two\nlines"}}}
			if h.a.current != nil {
				t.Fatal("test must save without an SSH connection")
			}
			h.a.do(view.Action{Kind: view.DoChatTableCSV, Table: table})
			h.a.workers.Wait()
			h.p.drain()
			if !slices.Equal(savedNames(h.p), []string{name}) {
				t.Fatalf("suggested filenames = %v", savedNames(h.p))
			}

			switch outcome {
			case "saved":
				data, err := os.ReadFile(destination)
				if err != nil || !bytes.Equal(data, mdtable.CSV(table.Cells)) {
					t.Fatalf("saved %q, %v", data, err)
				}
				want := []view.Notice{{Level: view.NoticeInfo, Text: view.NoticeDownloaded, Arg: destination, Key: "download_1"}}
				if !slices.Equal(h.a.m.Notices, want) || !h.a.downloads[destination] || len(logs) != 0 {
					t.Fatalf("notices = %+v, downloads = %v, logs = %v", h.a.m.Notices, h.a.downloads, logs)
				}
				h.a.do(view.Action{Kind: view.DoRevealDownload, Path: destination})
				h.a.workers.Wait()
				if !slices.Equal(revealedFiles(h.p), []string{destination}) {
					t.Fatalf("revealed files = %v", revealedFiles(h.p))
				}
			case "canceled":
				if len(h.a.m.Notices) != 0 || len(h.a.downloads) != 0 || len(logs) != 0 {
					t.Fatalf("canceled: notices = %+v, downloads = %v, logs = %v", h.a.m.Notices, h.a.downloads, logs)
				}
			default:
				want := []view.Notice{{Level: view.NoticeError, Text: view.NoticeSaveFailed, Arg: name}}
				if !slices.Equal(h.a.m.Notices, want) || len(h.a.downloads) != 0 || !slices.Equal(logs, []string{wantLog}) {
					t.Fatalf("failed: notices = %+v, downloads = %v, logs = %v", h.a.m.Notices, h.a.downloads, logs)
				}
			}
			if outcome != "saved" {
				if entries, err := os.ReadDir(dir); err != nil || len(entries) != 0 {
					t.Fatalf("files after %s = %v, %v", outcome, entries, err)
				}
			}
		})
	}
}
