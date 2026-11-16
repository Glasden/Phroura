package fsx

import (
	"context"
	"crypto/sha256"
	"errors"
	"io"
	"io/fs"
	"net"
	"os"
	"path"
	"syscall"
	"testing"
	"time"

	"github.com/pkg/sftp"
)

func TestSaveFileRejectsSpecialFiles(t *testing.T) {
	f := newFixture(t)
	if err := syscall.Mkfifo(path.Join(f.home, "fifo"), 0o600); err != nil {
		t.Fatal(err)
	}
	socket, err := net.Listen("unix", path.Join(f.home, "socket"))
	if err != nil {
		t.Fatal(err)
	}
	defer socket.Close()
	c := f.client(t, 0)
	for p, want := range map[string]Kind{f.home: Dir, path.Join(f.home, "fifo"): FIFO, path.Join(f.home, "socket"): Socket, "/dev/null": Device} {
		for _, compare := range []bool{false, true} {
			o := SaveOptions{}
			if compare {
				expect := sha256.Sum256(nil)
				o = SaveOptions{Expect: &expect, Max: 1}
			}
			ctx, cancel := context.WithTimeout(t.Context(), time.Second)
			_, err := c.SaveFile(ctx, p, nil, o)
			cancel()
			var nr *NotRegularError
			if !errors.As(err, &nr) || nr.Kind != want || errors.Is(err, ErrPartial) {
				t.Errorf("SaveFile(%q, compare=%v): %v, want kind %v", p, compare, err, want)
			}
		}
	}
}

func TestSaveFileReadOnly(t *testing.T) {
	if os.Geteuid() == 0 {
		t.Skip("root can write read-only files")
	}
	f := newFixture(t)
	p := path.Join(f.home, "readonly")
	if err := os.WriteFile(p, []byte("original"), 0o400); err != nil {
		t.Fatal(err)
	}
	if err := os.Chmod(p, 0o400); err != nil {
		t.Fatal(err)
	}
	_, err := f.client(t, 0).SaveFile(t.Context(), p, []byte("new"), SaveOptions{})
	if !errors.Is(err, ErrPermission) || errors.Is(err, ErrPartial) {
		t.Fatalf("read-only file: %v", err)
	}
	assertUploadContents(t, p, "original")
}

func TestSaveFileRechecksWriteHandle(t *testing.T) {
	f := newFixture(t)
	p := path.Join(f.home, "file")
	if err := os.WriteFile(p, []byte("old"), 0o600); err != nil {
		t.Fatal(err)
	}
	h := &writeHandlers{t: t, open: func(r *sftp.Request) (io.WriterAt, error) {
		file, err := os.OpenFile(r.Filepath, os.O_WRONLY|os.O_TRUNC, 0)
		if err != nil {
			return nil, err
		}
		if err := os.Remove(r.Filepath); err != nil {
			file.Close()
			return nil, err
		}
		if err := syscall.Mkfifo(r.Filepath, 0o600); err != nil {
			file.Close()
			return nil, err
		}
		// RequestServer implements FSTAT by calling Filelist for the path.
		// Its next FSTAT therefore reports the swapped type without blocking.
		return file, nil
	}}
	ctx, cancel := context.WithTimeout(t.Context(), time.Second)
	defer cancel()
	_, err := saveWriteClient(t, f, h).SaveFile(ctx, p, nil, SaveOptions{})
	var nr *NotRegularError
	if !errors.As(err, &nr) || nr.Kind != FIFO || !errors.Is(err, ErrPartial) {
		t.Fatalf("write handle changed type: %v", err)
	}
}

func TestSaveFileNewModeUsesUmask(t *testing.T) {
	f := newFixture(t)
	p := path.Join(f.home, "new")
	mask := syscall.Umask(0)
	syscall.Umask(mask)
	_, err := f.client(t, 0).SaveFile(t.Context(), p, nil, SaveOptions{})
	if err != nil {
		t.Fatal(err)
	}
	fi, err := os.Stat(p)
	if err != nil || fi.Mode().Perm() != fs.FileMode(0o666&^mask) {
		t.Fatalf("new mode: %v, %v, umask %03o", fi, err, mask)
	}
}
