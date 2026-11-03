package localsave

import (
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"
)

// SaveUnique writes once, then publishes without replacing any existing file,
// including a destination concurrently created by another download or program.
func SaveUnique(ctx context.Context, dir, name string, write func(io.Writer) error) (string, error) {
	if err := ctx.Err(); err != nil {
		return "", err
	}
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return "", err
	}
	f, err := os.CreateTemp(dir, ".phroura-download-*")
	if err != nil {
		return "", err
	}
	defer os.Remove(f.Name())
	defer f.Close()
	if err = write(f); err != nil {
		return "", err
	}
	if err = f.Sync(); err != nil {
		return "", err
	}
	if err = f.Close(); err != nil {
		return "", err
	}
	name = Name(name)
	ext := filepath.Ext(name)
	stem := strings.TrimSuffix(name, ext)
	for i := 0; ; i++ {
		if err := ctx.Err(); err != nil {
			return "", err
		}
		next := name
		if i > 0 {
			next = fmt.Sprintf("%s (%d)%s", stem, i, ext)
		}
		destination := filepath.Join(dir, next)
		err = publishUnique(f.Name(), destination)
		if err != nil {
			if _, statErr := os.Lstat(destination); statErr == nil {
				continue
			}
		}
		if errors.Is(err, os.ErrExist) {
			continue
		}
		if err != nil {
			return "", err
		}
		markInternet(destination)
		return destination, nil
	}
}
