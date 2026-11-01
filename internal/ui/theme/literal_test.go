package theme

import (
	"go/ast"
	"go/parser"
	"go/token"
	"io/fs"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
)

const mygoUI = "github.com/egoist/mygo/ui"

// colorConstructors are the functions of mygo's ui package that make a
// color from components (checked against the locked version).
var colorConstructors = map[string]bool{"Hex": true, "RGB": true, "RGBA": true, "Oklch": true}

// repoRoot finds the module root above this package.
func repoRoot(t *testing.T) string {
	t.Helper()
	dir, err := os.Getwd()
	if err != nil {
		t.Fatal(err)
	}
	for {
		if _, err := os.Stat(filepath.Join(dir, "go.mod")); err == nil {
			return dir
		}
		parent := filepath.Dir(dir)
		if parent == dir {
			t.Fatal("go.mod not found")
		}
		dir = parent
	}
}

// exempt reports whether a directory, relative to the root, may write
// color literals: the theme package itself, spikes (not held to product
// standards), and directories Go ignores.
func exempt(rel string) bool {
	rel = filepath.ToSlash(rel)
	if rel == "internal/ui/theme" || strings.HasPrefix(rel, "internal/ui/theme/") {
		return true
	}
	if rel == "spikes" || strings.HasPrefix(rel, "spikes/") || rel == "dist" || strings.HasPrefix(rel, "dist/") {
		return true
	}
	for _, part := range strings.Split(rel, "/") {
		if part == "testdata" || part == "vendor" || part == "node_modules" ||
			(len(part) > 1 && (part[0] == '.' || part[0] == '_')) {
			return true
		}
	}
	return false
}

// docs/DESIGN.md §4.1 and §12 level 1 ②: outside the theme package no code
// writes a color literal. Colors come from the tokens (theme.Of(c)).
func TestNoColorLiteralsOutsideTheme(t *testing.T) {
	root := repoRoot(t)
	var files int
	err := filepath.WalkDir(root, func(path string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		rel, _ := filepath.Rel(root, path)
		if d.IsDir() {
			if rel != "." && exempt(rel) {
				return filepath.SkipDir
			}
			return nil
		}
		if !strings.HasSuffix(path, ".go") {
			return nil
		}
		files++
		for _, v := range colorLiterals(t, path) {
			t.Errorf("%s:%d: color literal %s outside internal/ui/theme; take it from the tokens", rel, v.line, v.expr)
		}
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	if files == 0 {
		t.Fatal("scanned no Go files")
	}
}

type violation struct {
	line int
	expr string
}

// colorLiterals returns the color literals of one file: calls of mygo's
// color constructors whose arguments are all literals, and ui.Color
// composite literals with literal fields.
func colorLiterals(t *testing.T, path string) []violation {
	t.Helper()
	fset := token.NewFileSet()
	f, err := parser.ParseFile(fset, path, nil, parser.SkipObjectResolution)
	if err != nil {
		t.Fatalf("%s: %v", path, err)
	}
	// The names the file gives mygo's ui package; "." for a dot import.
	names := map[string]bool{}
	for _, imp := range f.Imports {
		p, _ := strconv.Unquote(imp.Path.Value)
		if p != mygoUI {
			continue
		}
		name := "ui"
		if imp.Name != nil {
			name = imp.Name.Name
		}
		names[name] = true
	}
	if len(names) == 0 {
		return nil
	}
	fromUI := func(e ast.Expr, want func(string) bool) bool {
		switch e := e.(type) {
		case *ast.SelectorExpr:
			x, ok := e.X.(*ast.Ident)
			return ok && names[x.Name] && want(e.Sel.Name)
		case *ast.Ident:
			return names["."] && want(e.Name)
		}
		return false
	}
	var out []violation
	ast.Inspect(f, func(n ast.Node) bool {
		switch n := n.(type) {
		case *ast.CallExpr:
			if fromUI(n.Fun, func(s string) bool { return colorConstructors[s] }) && len(n.Args) > 0 && allLiteral(n.Args) {
				out = append(out, violation{fset.Position(n.Pos()).Line, render(n.Fun) + "(…)"})
			}
		case *ast.CompositeLit:
			if n.Type != nil && fromUI(n.Type, func(s string) bool { return s == "Color" }) && len(n.Elts) > 0 && allLiteral(n.Elts) {
				out = append(out, violation{fset.Position(n.Pos()).Line, render(n.Type) + "{…}"})
			}
		}
		return true
	})
	return out
}

// allLiteral reports whether every expression is a constant literal
// (numbers, strings, negations, key: literal pairs).
func allLiteral(es []ast.Expr) bool {
	for _, e := range es {
		if !literal(e) {
			return false
		}
	}
	return true
}

func literal(e ast.Expr) bool {
	switch e := e.(type) {
	case *ast.BasicLit:
		return true
	case *ast.UnaryExpr:
		return literal(e.X)
	case *ast.ParenExpr:
		return literal(e.X)
	case *ast.BinaryExpr:
		return literal(e.X) && literal(e.Y)
	case *ast.KeyValueExpr:
		return literal(e.Value)
	}
	return false
}

func render(e ast.Expr) string {
	switch e := e.(type) {
	case *ast.SelectorExpr:
		return render(e.X) + "." + e.Sel.Name
	case *ast.Ident:
		return e.Name
	}
	return "?"
}

// The scanner itself: it must catch each form and leave computed colors
// alone.
func TestColorLiteralScanner(t *testing.T) {
	src := `package p

import (
	"github.com/egoist/mygo/ui"
	m "github.com/egoist/mygo/ui"
)

var (
	a = ui.Hex("#fff")             // literal
	b = m.RGB(1, 2, 3)             // literal through an alias
	c = ui.RGBA(0, 0, 0, .5)       // literal
	d = ui.Color{R: 1, G: 2, A: 255} // literal
	e = ui.RGB(r, g, b)            // computed: fine
	f = ui.Color{R: r}             // computed: fine
	g = ui.Transparent             // not a literal
	h = ui.RGBA(0, 0, 0, -(.5))    // literal
)
`
	dir := t.TempDir()
	path := filepath.Join(dir, "p.go")
	if err := os.WriteFile(path, []byte(src), 0o600); err != nil {
		t.Fatal(err)
	}
	var lines []int
	for _, v := range colorLiterals(t, path) {
		lines = append(lines, v.line)
	}
	want := []int{9, 10, 11, 12, 16}
	if len(lines) != len(want) {
		t.Fatalf("found literals on lines %v, want %v", lines, want)
	}
	for i := range want {
		if lines[i] != want[i] {
			t.Fatalf("found literals on lines %v, want %v", lines, want)
		}
	}
	for _, rel := range []string{"internal/ui/theme", "internal/ui/theme/colorx", "spikes/01-mainlink/app", "internal/x/testdata"} {
		if !exempt(rel) {
			t.Errorf("%s should be exempt", rel)
		}
	}
	for _, rel := range []string{"internal/ui", "internal/ui/themes", "cmd/glaterm"} {
		if exempt(rel) {
			t.Errorf("%s should be scanned", rel)
		}
	}
}
