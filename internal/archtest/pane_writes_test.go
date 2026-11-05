package archtest

import (
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"testing"
)

// Include indexed and tuple assignments so renames and bulk restores cannot
// bypass the model's stack synchronization. Comparisons do not match.
var paneWrite = regexp.MustCompile(`\.(Shown|Mounted)(\[[^\]\n]*\])?(\s*,\s*[a-zA-Z_][a-zA-Z0-9_.]*(\[[^\]\n]*\])?)*\s*=[^=]`)

func TestPaneWritesStayInModel(t *testing.T) {
	root := moduleRoot(t)
	for _, dir := range []string{"internal/app", "internal/ui/view"} {
		err := filepath.WalkDir(filepath.Join(root, dir), func(name string, entry os.DirEntry, err error) error {
			if err != nil {
				return err
			}
			if entry.IsDir() || !strings.HasSuffix(name, ".go") || strings.HasSuffix(name, "_test.go") || name == filepath.Join(root, "internal/ui/view/panes.go") {
				return nil
			}
			data, err := os.ReadFile(name)
			if err != nil {
				return err
			}
			for _, loc := range paneWrite.FindAllIndex(data, -1) {
				t.Errorf("%s:%d: tab writes must go through view/panes.go", name, 1+strings.Count(string(data[:loc[0]]), "\n"))
			}
			return nil
		})
		if err != nil {
			t.Fatal(err)
		}
	}
}

func TestPaneWritePattern(t *testing.T) {
	for _, code := range []string{"m.Shown = name", "m.Mounted[i] = name", "m.Mounted, m.Shown = tabs, shown", "m.Mounted = append(m.Mounted, name)"} {
		if !paneWrite.MatchString(code) {
			t.Errorf("missed %s", code)
		}
	}
	for _, code := range []string{"m.Shown == name", "name == m.Shown", "m.Mounted[i] == name", "edit(m.Shown, func(s *Session) { s.Read = true })"} {
		if paneWrite.MatchString(code) {
			t.Errorf("matched comparison %s", code)
		}
	}
}
