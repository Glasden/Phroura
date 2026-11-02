// Package localsave saves downloaded files on the local filesystem.
package localsave

import (
	"context"
	"io"
	"os"
	"path/filepath"
	"strings"
	"unicode"
)

// Name makes an untrusted suggested filename usable on Windows.
func Name(name string) string {
	name = strings.Map(func(r rune) rune {
		if unicode.IsControl(r) || strings.ContainsRune(`<>:"/\|?*`, r) {
			return -1
		}
		return r
	}, name)
	name = strings.TrimRight(name, ". ")
	if name == "" {
		return "download"
	}
	stem, _, _ := strings.Cut(name, ".")
	stem = strings.ToUpper(strings.TrimRight(stem, " "))
	reserved := stem == "CON" || stem == "PRN" || stem == "AUX" || stem == "NUL" || stem == "CLOCK$" || stem == "CONIN$" || stem == "CONOUT$"
	if suffix, ok := strings.CutPrefix(stem, "COM"); ok {
		reserved = reserved || strings.Contains("123456789¹²³", suffix) && len([]rune(suffix)) == 1
	}
	if suffix, ok := strings.CutPrefix(stem, "LPT"); ok {
		reserved = reserved || strings.Contains("123456789¹²³", suffix) && len([]rune(suffix)) == 1
	}
	if reserved {
		name = "_" + name
	}
	return name
}

// Save publishes a complete, synced file by renaming a temporary sibling over
// the user-chosen destination. A failed write leaves the destination intact.
func Save(ctx context.Context, destination string, write func(io.Writer) error) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	f, err := os.CreateTemp(filepath.Dir(destination), ".glaterm-download-*")
	if err != nil {
		return err
	}
	defer os.Remove(f.Name())
	defer f.Close()
	if err := write(f); err != nil {
		return err
	}
	if err := ctx.Err(); err != nil {
		return err
	}
	if err := f.Sync(); err != nil {
		return err
	}
	if err := f.Close(); err != nil {
		return err
	}
	if err := ctx.Err(); err != nil {
		return err
	}
	if err := os.Rename(f.Name(), destination); err != nil {
		return err
	}
	markInternet(destination)
	return nil
}
