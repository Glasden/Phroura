package fsx

import (
	"io"
	"io/fs"
	"os"
	"path"
	"strings"
	"syscall"
	"testing"
)

// TestUploadIntoUsesUmask: a file uploaded into a folder of the user's gets
// the mode the server's umask leaves, a name taken gets a suffix, and Upload
// itself still makes private files.
func TestUploadIntoUsesUmask(t *testing.T) {
	f := newFixture(t)
	mask := syscall.Umask(0)
	syscall.Umask(mask)
	if err := os.WriteFile(path.Join(f.home, "a.txt"), []byte("there"), 0o600); err != nil {
		t.Fatal(err)
	}
	open := func() (io.ReadCloser, error) { return io.NopCloser(strings.NewReader("data")), nil }
	c := f.client(t, 0)
	got, err := c.UploadInto(t.Context(), f.home, []UploadFile{{Name: "a.txt", Open: open}, {Name: "b.txt", Open: open}}, nil)
	if err != nil || len(got) != 2 || got[0].Name != "a-1.txt" || got[1].Name != "b.txt" || got[0].Size != 4 {
		t.Fatalf("uploaded %+v, %v", got, err)
	}
	for _, name := range []string{"a-1.txt", "b.txt"} {
		fi, err := os.Stat(path.Join(f.home, name))
		if err != nil || fi.Mode().Perm() != fs.FileMode(0o666&^mask) {
			t.Fatalf("%s: %v, %v, umask %03o", name, fi, err, mask)
		}
	}
	if data, _ := os.ReadFile(path.Join(f.home, "a.txt")); string(data) != "there" {
		t.Fatalf("written over: %q", data)
	}
	private, err := c.Upload(t.Context(), f.home, []UploadFile{{Name: "c.txt", Open: open}}, nil)
	if err != nil || len(private) != 1 {
		t.Fatal(err)
	}
	if fi, err := os.Stat(private[0].Path); err != nil || fi.Mode().Perm() != 0o600 {
		t.Fatalf("Upload's mode: %v, %v", fi, err)
	}
}
