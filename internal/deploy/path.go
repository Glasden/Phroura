package deploy

import (
	"bytes"
	"errors"
	"io"
	"io/fs"
	"os"
	"path"

	"github.com/pkg/sftp"
)

const pathMarker = "# >>> phroura >>>"
const pathBlock = pathMarker + "\nexport PATH=\"$HOME/.phroura/bin:$PATH\"\n# <<< phroura <<<\n"

// PathResult names rc files relative to home. Missing lists absent files;
// Pending lists existing files without a marker during the read-only check.
type PathResult struct{ Added, Existing, Missing, Pending []string }

// PathState inspects the existing shell rc files without changing them.
func PathState(sc *sftp.Client, home string) (PathResult, error) { return shellPath(sc, home, false) }

// AddToPath appends protocol §3's block to existing rc files, following symlinks.
func AddToPath(sc *sftp.Client, home string) (PathResult, error) { return shellPath(sc, home, true) }

func shellPath(sc *sftp.Client, home string, add bool) (r PathResult, err error) {
	for _, name := range []string{".bashrc", ".zshrc"} {
		p := path.Join(home, name)
		fi, err := sc.Stat(p)
		if errors.Is(err, fs.ErrNotExist) {
			r.Missing = append(r.Missing, name)
			continue
		}
		if err != nil {
			return r, &OpError{"PATH stat", err}
		}
		if !fi.Mode().IsRegular() {
			return r, &OpError{"PATH stat", errors.New("rc file is not regular")}
		}
		b, err := readLimited(sc, p, 1<<20)
		if err != nil {
			return r, &OpError{"PATH read", err}
		}
		marked := false
		for _, line := range bytes.Split(b, []byte("\n")) {
			if string(bytes.TrimSuffix(line, []byte("\r"))) == pathMarker {
				marked = true
				break
			}
		}
		if marked {
			r.Existing = append(r.Existing, name)
			continue
		}
		if !add {
			r.Pending = append(r.Pending, name)
			continue
		}
		block := pathBlock
		if len(b) > 0 && b[len(b)-1] != '\n' {
			block = "\n" + block
		}
		f, err := sc.OpenFile(p, os.O_WRONLY|os.O_APPEND)
		if err != nil {
			return r, &OpError{"PATH open", err}
		}
		// pkg/sftp's in-process server ignores APPEND and uses the client's
		// offset. Seek also preserves existing content with those servers.
		if _, err := f.Seek(0, io.SeekEnd); err != nil {
			f.Close()
			return r, &OpError{"PATH seek", err}
		}
		_, err = f.Write([]byte(block))
		closeErr := f.Close()
		if err != nil {
			return r, &OpError{"PATH append", err}
		}
		if closeErr != nil {
			return r, &OpError{"PATH close", closeErr}
		}
		r.Added = append(r.Added, name)
	}
	return r, nil
}
