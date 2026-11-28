package archtest

import (
	"go/ast"
	"go/parser"
	"go/token"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"testing"
)

// delegationImports is all the delegation core may import from this module:
// what a harness can do reaches it through the capability tables in proto,
// never through the helper's adapters or the terminal (ADR-0027).
//
// gitview is the controlled git config view (ADR-0121): a leaf on the
// standard library that names no agent kind, used by the review integration.
var delegationImports = []string{"phroura/internal/proto", "phroura/internal/textsafe", "phroura/internal/gitview"}

// delegationKindUses lists what in src names an agent kind: a proto Agent*
// constant, a kind literal anywhere, or an import outside delegationImports.
func delegationKindUses(name string, src any) ([]string, error) {
	fset := token.NewFileSet()
	f, err := parser.ParseFile(fset, name, src, 0)
	if err != nil {
		return nil, err
	}
	var uses []string
	at := func(n ast.Node, what string) { uses = append(uses, fset.Position(n.Pos()).String()+": "+what) }
	for _, imp := range f.Imports {
		pkg, err := strconv.Unquote(imp.Path.Value)
		if err != nil {
			return nil, err
		}
		if strings.HasPrefix(pkg, "phroura/") && !slices.Contains(delegationImports, pkg) {
			at(imp, "imports "+pkg)
		}
	}
	ast.Inspect(f, func(n ast.Node) bool {
		// A selector's name is an Ident too: proto.AgentClaude counts once.
		switch n := n.(type) {
		case *ast.Ident:
			if agentKindConstant(n.Name) {
				at(n, "names "+n.Name)
			}
		case *ast.BasicLit:
			if agentKindLiteral(n) {
				at(n, "spells the kind "+n.Value)
			}
		}
		return true
	})
	return uses, nil
}

// TestDelegationCoreKindAgnostic: the delegation core decides verdicts,
// facts, checks and leases for every harness alike; what differs between them
// lives in proto.Agents and the adapters (ADR-0027).
func TestDelegationCoreKindAgnostic(t *testing.T) {
	dir := filepath.Join(moduleRoot(t), "internal", "delegation")
	entries, err := os.ReadDir(dir)
	if err != nil {
		t.Fatal(err)
	}
	files := 0
	for _, e := range entries {
		if e.IsDir() || !strings.HasSuffix(e.Name(), ".go") || strings.HasSuffix(e.Name(), "_test.go") {
			continue
		}
		files++
		uses, err := delegationKindUses(filepath.Join(dir, e.Name()), nil)
		if err != nil {
			t.Fatal(err)
		}
		for _, u := range uses {
			t.Errorf("ADR-0027: the delegation core %s; move it into proto.Agents or an adapter", u)
		}
	}
	if files == 0 {
		t.Fatal("no delegation sources found")
	}
}

func TestDelegationCoreKindAgnosticSelfCheck(t *testing.T) {
	for _, tc := range []struct {
		src  string
		want int
	}{
		{`package d; import "phroura/internal/proto"; var k = proto.AgentClaude`, 1},
		{`package d; func f(k string) bool { return k == "codex" }`, 1},
		{`package d; var argv = []string{"gemini", "-p"}`, 1},
		{`package d; import _ "phroura/internal/helper"`, 1},
		{`package d; import _ "phroura/internal/chana"`, 1},
		{`package d; import ("phroura/internal/proto"; "phroura/internal/textsafe"); var w = proto.WaitPoll; var s = textsafe.Line`, 0},
		{`package d; var s = "claude-ish"`, 0},
	} {
		uses, err := delegationKindUses("snippet.go", tc.src)
		if err != nil {
			t.Fatal(err)
		}
		if len(uses) != tc.want {
			t.Errorf("%s: got %v, want %d", tc.src, uses, tc.want)
		}
	}
}
