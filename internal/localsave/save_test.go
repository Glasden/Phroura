package localsave

import (
	"context"
	"errors"
	"io"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestName(t *testing.T) {
	for in, want := range map[string]string{
		"file.txt": "file.txt", "a\x00\n<>:\"/\\|?*b.  ": "ab", "... ": "download", "": "download",
		"con": "_con", "NUL.txt": "_NUL.txt", "COM1.exe": "_COM1.exe", "lpt9": "_lpt9", "COM¹": "_COM¹",
		"COM0": "COM0", "LPT10.txt": "LPT10.txt", "con .txt": "_con .txt", "控制.txt": "控制.txt",
	} {
		if got := Name(in); got != want {
			t.Errorf("Name(%q) = %q, want %q", in, got, want)
		}
	}
}

func TestSaveReplacesOnlyAfterComplete(t *testing.T) {
	dir := t.TempDir()
	destination := filepath.Join(dir, "report")
	if err := os.WriteFile(destination, []byte("old"), 0o600); err != nil {
		t.Fatal(err)
	}
	err := Save(context.Background(), destination, func(w io.Writer) error {
		if b, err := os.ReadFile(destination); err != nil || string(b) != "old" {
			t.Fatal("destination changed before completion")
		}
		_, err := io.WriteString(w, "new")
		return err
	})
	if err != nil {
		t.Fatal(err)
	}
	if b, err := os.ReadFile(destination); err != nil || string(b) != "new" {
		t.Fatalf("saved %q, %v", b, err)
	}
	entries, err := os.ReadDir(dir)
	if err != nil || len(entries) != 1 {
		t.Fatalf("temporary file survived: %v, %v", entries, err)
	}
}

func TestSaveFailureCleanup(t *testing.T) {
	for _, failure := range []string{"write", "rename", "cancel", "missing-parent"} {
		t.Run(failure, func(t *testing.T) {
			dir := t.TempDir()
			destination := filepath.Join(dir, "report")
			if failure == "rename" {
				if err := os.Mkdir(destination, 0o700); err != nil {
					t.Fatal(err)
				}
			} else if failure == "missing-parent" {
				destination = filepath.Join(dir, "missing", "report")
			} else if err := os.WriteFile(destination, []byte("old"), 0o600); err != nil {
				t.Fatal(err)
			}
			ctx, cancel := context.WithCancel(context.Background())
			defer cancel()
			err := Save(ctx, destination, func(w io.Writer) error {
				if _, err := io.WriteString(w, "partial"); err != nil {
					return err
				}
				if failure == "cancel" {
					cancel()
					return nil
				}
				if failure == "write" {
					return errors.New("failed writer")
				}
				return nil
			})
			if err == nil {
				t.Fatal("failure succeeded")
			}
			entries, err := os.ReadDir(dir)
			want := 1
			if failure == "missing-parent" {
				want = 0
			}
			if err != nil || len(entries) != want {
				t.Fatalf("temporary file survived: %v, %v", entries, err)
			}
			if failure == "write" || failure == "cancel" {
				if b, err := os.ReadFile(destination); err != nil || string(b) != "old" {
					t.Fatal("failed save damaged destination")
				}
			}
		})
	}
}

// A long name is cut to what NTFS takes, its extension kept.
func TestNameLength(t *testing.T) {
	long := "CON." + strings.Repeat("a", 251)
	if got := Name(long); utf16Len(got) > maxName || !strings.HasPrefix(got, "_CON.") {
		t.Errorf("Name(CON.a…) = %d units: %q", utf16Len(got), got)
	}
	report := strings.Repeat("报", 300) + ".pdf"
	if got := Name(report); utf16Len(got) > maxName || !strings.HasSuffix(got, ".pdf") {
		t.Errorf("Name(报….pdf) = %d units", utf16Len(got))
	}
	emoji := strings.Repeat("😀", 200)
	if got := Name(emoji); utf16Len(got) > maxName || got == "" {
		t.Errorf("Name(😀…) = %d units", utf16Len(got))
	}
}
