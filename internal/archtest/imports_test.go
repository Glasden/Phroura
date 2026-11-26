package archtest

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"go/parser"
	"go/token"
	"io"
	"io/fs"
	"os"
	"os/exec"
	"path/filepath"
	"reflect"
	"sort"
	"strconv"
	"strings"
	"testing"
	"time"
)

// Add future packages that handle server paths to this table.
var serverPathDirs = []string{
	"internal/proto",
	"internal/chana",
	"internal/chanb",
	"internal/delegation",
	"internal/deploy",
	"internal/devupdate",
	"internal/fsx",
	"internal/app",
	"internal/gitview",
	"internal/helper",
	"internal/spawnrules",
	"internal/textsafe",
	"cmd/phroura-helper",
}

// Before expanding this whitelist, confirm that invariant 7 still holds.
var helperPackages = map[string]bool{
	"phroura/cmd/phroura-helper":  true,
	"phroura/internal/delegation": true,
	"phroura/internal/gitview":    true,
	"phroura/internal/helper":     true,
	"phroura/internal/proto":      true,
	"phroura/internal/spawnrules": true,
	"phroura/internal/textsafe":   true,
	"phroura/internal/version":    true,
}

func moduleRoot(t *testing.T) string {
	t.Helper()
	dir, err := os.Getwd()
	if err != nil {
		t.Fatal(err)
	}
	for {
		if _, err := os.Stat(filepath.Join(dir, "go.mod")); err == nil {
			return dir
		} else if !os.IsNotExist(err) {
			t.Fatal(err)
		}
		parent := filepath.Dir(dir)
		if parent == dir {
			t.Fatal("cannot find module root: no go.mod in ancestors")
		}
		dir = parent
	}
}

// Scan source directly so build tags and the host platform cannot hide imports.
func filepathImports(dir string) ([]string, error) {
	var violations []string
	files := 0
	err := filepath.WalkDir(dir, func(name string, entry fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if entry.IsDir() || !strings.HasSuffix(name, ".go") || strings.HasSuffix(name, "_test.go") {
			return nil
		}
		files++
		file, err := parser.ParseFile(token.NewFileSet(), name, nil, parser.ImportsOnly)
		if err != nil {
			return err
		}
		for _, imp := range file.Imports {
			importPath, err := strconv.Unquote(imp.Path.Value)
			if err != nil {
				return err
			}
			if importPath == "path/filepath" {
				violations = append(violations, name)
			}
		}
		return nil
	})
	if err == nil && files == 0 {
		err = fmt.Errorf("no non-test Go files found in %s", dir)
	}
	return violations, err
}

func TestServerPathImports(t *testing.T) {
	root := moduleRoot(t)
	for _, dir := range serverPathDirs {
		t.Run(dir, func(t *testing.T) {
			violations, err := filepathImports(filepath.Join(root, dir))
			if err != nil {
				t.Fatal(err)
			}
			for _, name := range violations {
				t.Errorf("R1 / AGENTS.md invariant 1: %s imports path/filepath; use path for server paths", name)
			}
		})
	}
}

func TestServerPathImportsSelfCheck(t *testing.T) {
	dir := t.TempDir()
	for name, source := range map[string]string{
		"bad_windows.go":  "//go:build windows\n\npackage fake\nimport _ \"path/filepath\"\n",
		"good.go":         "package fake\nimport _ \"path\"\n",
		"ignored_test.go": "package fake\nimport _ \"path/filepath\"\n",
	} {
		if err := os.WriteFile(filepath.Join(dir, name), []byte(source), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	got, err := filepathImports(dir)
	want := []string{filepath.Join(dir, "bad_windows.go")}
	if err != nil || !reflect.DeepEqual(got, want) {
		t.Fatalf("R1 self-check: got %v, %v; want %v", got, err, want)
	}
}

type listedPackage struct {
	ImportPath string
	Standard   bool
	Imports    []string
}

type dependencyViolation struct {
	Package   string
	Importers []string
}

func forbiddenDependencies(packages []listedPackage) []dependencyViolation {
	importers := make(map[string][]string)
	for _, pkg := range packages {
		for _, imported := range pkg.Imports {
			importers[imported] = append(importers[imported], pkg.ImportPath)
		}
	}
	var violations []dependencyViolation
	for _, pkg := range packages {
		if !pkg.Standard && !helperPackages[pkg.ImportPath] {
			sort.Strings(importers[pkg.ImportPath])
			violations = append(violations, dependencyViolation{pkg.ImportPath, importers[pkg.ImportPath]})
		}
	}
	sort.Slice(violations, func(i, j int) bool { return violations[i].Package < violations[j].Package })
	return violations
}

func TestHelperDependencies(t *testing.T) {
	goPath, err := exec.LookPath("go")
	if err != nil {
		t.Skip("go is not available on PATH")
	}
	root := moduleRoot(t)
	for _, arch := range []string{"amd64", "arm64"} {
		t.Run(arch, func(t *testing.T) {
			ctx, cancel := context.WithTimeout(context.Background(), time.Minute)
			defer cancel()
			cmd := exec.CommandContext(ctx, goPath, "list", "-deps", "-json", "./cmd/phroura-helper")
			cmd.Dir = root
			for _, env := range os.Environ() {
				key, _, _ := strings.Cut(env, "=")
				if key != "GOOS" && key != "GOARCH" && key != "CGO_ENABLED" {
					cmd.Env = append(cmd.Env, env)
				}
			}
			cmd.Env = append(cmd.Env, "GOOS=linux", "GOARCH="+arch, "CGO_ENABLED=0")
			var stderr bytes.Buffer
			cmd.Stderr = &stderr
			output, err := cmd.Output()
			if err != nil {
				t.Fatalf("R2 / invariant 7: go list for linux/%s: %v\n%s", arch, err, &stderr)
			}
			var packages []listedPackage
			decoder := json.NewDecoder(bytes.NewReader(output))
			foundHelper := false
			for {
				var pkg listedPackage
				if err := decoder.Decode(&pkg); err == io.EOF {
					break
				} else if err != nil {
					t.Fatal(err)
				}
				packages = append(packages, pkg)
				foundHelper = foundHelper || pkg.ImportPath == "phroura/cmd/phroura-helper"
			}
			if !foundHelper {
				t.Fatal("R2 / invariant 7: go list did not include phroura/cmd/phroura-helper")
			}
			for _, v := range forbiddenDependencies(packages) {
				t.Errorf("R2 / AGENTS.md invariant 7 / DESIGN section 10: forbidden dependency %s; directly imported by %v", v.Package, v.Importers)
			}
		})
	}
}

func TestHelperDependenciesSelfCheck(t *testing.T) {
	packages := []listedPackage{
		{ImportPath: "fmt", Standard: true},
		{ImportPath: "phroura/cmd/phroura-helper", Imports: []string{"phroura/internal/helper"}},
		{ImportPath: "phroura/internal/helper", Imports: []string{"fmt", "phroura/internal/proto", "phroura/internal/ui/locales"}},
		{ImportPath: "phroura/internal/proto"},
		{ImportPath: "phroura/internal/version"},
		{ImportPath: "phroura/internal/ui/locales", Imports: []string{"example.org/i18n"}},
		{ImportPath: "example.org/i18n"},
	}
	want := []dependencyViolation{
		{"example.org/i18n", []string{"phroura/internal/ui/locales"}},
		{"phroura/internal/ui/locales", []string{"phroura/internal/helper"}},
	}
	if got := forbiddenDependencies(packages); !reflect.DeepEqual(got, want) {
		t.Fatalf("R2 self-check: got %v; want %v", got, want)
	}
}
