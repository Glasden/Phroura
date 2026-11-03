package localsave

import (
	"context"
	"errors"
	"io"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
)

func TestSaveUniqueNamesAndConcurrentDownloads(t *testing.T) {
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, "report.pdf"), []byte("original"), 0o600); err != nil {
		t.Fatal(err)
	}
	var wg sync.WaitGroup
	paths := make(chan string, 4)
	for i := 0; i < 4; i++ {
		wg.Go(func() {
			p, err := SaveUnique(context.Background(), dir, "r<e>port.pdf", func(w io.Writer) error { _, err := io.WriteString(w, "complete"); return err })
			if err != nil {
				t.Error(err)
				return
			}
			paths <- p
		})
	}
	wg.Wait()
	close(paths)
	seen := map[string]bool{}
	for p := range paths {
		if seen[p] {
			t.Fatal("duplicate download path")
		}
		seen[p] = true
	}
	for _, name := range []string{"report (1).pdf", "report (2).pdf", "report (3).pdf", "report (4).pdf"} {
		p := filepath.Join(dir, name)
		if !seen[p] {
			t.Errorf("missing %s", name)
		}
		if b, err := os.ReadFile(p); err != nil || string(b) != "complete" {
			t.Fatalf("bad download: %q %v", b, err)
		}
	}
	if b, err := os.ReadFile(filepath.Join(dir, "report.pdf")); err != nil || string(b) != "original" {
		t.Fatal("overwrote existing download")
	}
	entries, _ := os.ReadDir(dir)
	for _, e := range entries {
		if strings.HasPrefix(e.Name(), ".phroura-download-") {
			t.Fatal("temporary file survived")
		}
	}
}

func TestSaveUniqueFailureDoesNotPublish(t *testing.T) {
	dir := t.TempDir()
	_, err := SaveUnique(context.Background(), dir, "a", func(w io.Writer) error { io.WriteString(w, "partial"); return errors.New("failure") })
	if err == nil {
		t.Fatal("ignored failure")
	}
	entries, _ := os.ReadDir(dir)
	if len(entries) != 0 {
		t.Fatal("published incomplete file")
	}
}
