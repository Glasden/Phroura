package archtest

import (
	"fmt"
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

// Only decrease these budgets. Move kind-specific knowledge into adapters.
var kindBranchBudget = map[string]int{
	"internal/deploy/setup.go":         1, // Codex hook approval status validation.
	"internal/helper/sessions.go":      2, // Claude and Codex transcript candidate scanning.
	"internal/helper/setup.go":         2, // Legacy --claude-dir and --codex-dir aliases.
	"internal/ui/view/setupchanges.go": 3, // Codex setup, removal and hook approval copy.
}

func agentKindConstant(name string) bool {
	switch name {
	case "AgentClaude", "AgentCodex", "AgentGemini", "AgentPi":
		return true
	}
	return false
}

func agentKindLiteral(expr ast.Expr) bool {
	lit, ok := ast.Unparen(expr).(*ast.BasicLit)
	if !ok || lit.Kind != token.STRING {
		return false
	}
	value, err := strconv.Unquote(lit.Value)
	if err != nil {
		return false
	}
	switch value {
	case "claude", "codex", "gemini", "pi":
		return true
	}
	return false
}

// Parse source on every platform, including files excluded by build tags.
// src may be an in-memory snippet; nil reads the file from disk.
func kindBranches(name string, src any) ([]string, error) {
	rel := filepath.ToSlash(name)
	if strings.HasSuffix(rel, "_test.go") || rel == "internal/proto/agents.go" || rel == "internal/ui/view/agents.go" || filepath.ToSlash(filepath.Dir(rel)) == "internal/helper" && strings.HasPrefix(filepath.Base(rel), "agent_") {
		return nil, nil
	}
	fset := token.NewFileSet()
	f, err := parser.ParseFile(fset, name, src, 0)
	if err != nil {
		return nil, err
	}
	protoImports := map[string]bool{}
	for _, imp := range f.Imports {
		pkg, err := strconv.Unquote(imp.Path.Value)
		if err != nil {
			return nil, err
		}
		if pkg == "phroura/internal/proto" {
			alias := "proto"
			if imp.Name != nil {
				alias = imp.Name.Name
			}
			protoImports[alias] = true
		}
	}
	var violations []string
	selectorNames := map[*ast.Ident]bool{}
	add := func(n ast.Node, reason string) {
		violations = append(violations, fmt.Sprintf("%s: %s", fset.Position(n.Pos()), reason))
	}
	ast.Inspect(f, func(n ast.Node) bool {
		switch n := n.(type) {
		case *ast.SelectorExpr:
			selectorNames[n.Sel] = true
			if id, ok := n.X.(*ast.Ident); ok && id.Obj == nil && protoImports[id.Name] && agentKindConstant(n.Sel.Name) {
				add(n, "reference to proto."+n.Sel.Name)
			}
		case *ast.Ident:
			if !selectorNames[n] && (filepath.ToSlash(filepath.Dir(name)) == "internal/proto" || protoImports["."] && n.Obj == nil) && agentKindConstant(n.Name) {
				add(n, "reference to "+n.Name)
			}
		case *ast.BinaryExpr:
			if (n.Op == token.EQL || n.Op == token.NEQ) && (agentKindLiteral(n.X) || agentKindLiteral(n.Y)) {
				add(n, "agent kind literal comparison")
			}
		case *ast.CaseClause:
			for _, expr := range n.List {
				if agentKindLiteral(expr) {
					add(expr, "agent kind literal case")
				}
			}
		}
		return true
	})
	return violations, nil
}

func TestKindBranches(t *testing.T) {
	root := moduleRoot(t)
	counts := map[string]int{}
	for _, dir := range []string{"internal", "cmd"} {
		err := filepath.WalkDir(filepath.Join(root, dir), func(name string, entry fs.DirEntry, err error) error {
			if err != nil {
				return err
			}
			if entry.IsDir() || !strings.HasSuffix(name, ".go") || strings.HasSuffix(name, "_test.go") {
				return nil
			}
			rel, err := filepath.Rel(root, name)
			if err != nil {
				return err
			}
			rel = filepath.ToSlash(rel)
			source, err := os.ReadFile(name)
			if err != nil {
				return err
			}
			violations, err := kindBranches(rel, source)
			if err != nil {
				return err
			}
			counts[rel] = len(violations)
			if len(violations) > kindBranchBudget[rel] {
				t.Errorf("%s: %d agent kind branches exceed budget %d; write an adapter (ADR-0009), do not increase the budget:\n%s", rel, len(violations), kindBranchBudget[rel], strings.Join(violations, "\n"))
			}
			return nil
		})
		if err != nil {
			t.Fatal(err)
		}
	}
	for name, budget := range kindBranchBudget {
		if budget <= 0 || counts[name] < budget {
			t.Errorf("%s: agent kind branches decreased to %d from %d; reduce the budget or remove the entry if zero", name, counts[name], budget)
		}
	}
}

func TestKindBranchesSelfCheck(t *testing.T) {
	for _, tc := range []struct {
		name, source string
		want         int
	}{
		{"internal/refs.go", `package fake
import "phroura/internal/proto"
var kinds = []string{proto.AgentClaude, proto.AgentCodex, proto.AgentGemini, proto.AgentPi, proto.AgentOther}`, 4},
		{"internal/proto/refs.go", `package proto
var kinds = []string{AgentClaude, AgentCodex, AgentGemini, AgentPi, AgentOther}`, 4},
		{"internal/alias.go", `package fake
import p "phroura/internal/proto"
var kind = p.AgentPi`, 1},
		{"internal/dot.go", `package fake
import . "phroura/internal/proto"
var kind = AgentPi`, 1},
		{"internal/equal.go", "package fake\nfunc f(k string) { _ = k == \"claude\"; _ = \"codex\" == k; _ = k != `gemini`; _ = (`pi`) != k }", 4},
		{"cmd/cases_windows.go", `//go:build windows
package fake
func f(k string) { switch k { case "claude", "codex": case "gemini": case "pi": } }`, 4},
		{"internal/boolean.go", `package fake
func f(k string) { switch { case k == "pi": } }`, 1},
		{"internal/good.go", `package fake
import "phroura/internal/proto"
var kinds = []string{"hook", "codex", proto.AgentOther}
func f(k string) { _ = k == "hook"; _ = "other" != k; switch k { case "hook": } }`, 0},
		{"internal/unrelated.go", `package fake
import proto "unrelated/proto"
var kind = proto.AgentPi`, 0},
		{"internal/shadow.go", `package fake
import "phroura/internal/proto"
func f(proto struct{ AgentPi string }) { _ = proto.AgentPi }`, 0},
		{"internal/ignored_test.go", `package fake
import "phroura/internal/proto"
var kind = proto.AgentPi`, 0},
		{"internal/helper/agent_fake.go", `package fake
import "phroura/internal/proto"
var kind = proto.AgentPi`, 0},
		{"internal/proto/agents.go", `package proto; var kind = AgentPi`, 0},
		{"internal/ui/view/agents.go", `package fake
import "phroura/internal/proto"
var kind = proto.AgentPi`, 0},
		{"internal/helper/nested/agent_fake.go", `package fake
import "phroura/internal/proto"
var kind = proto.AgentPi`, 1},
	} {
		t.Run(tc.name, func(t *testing.T) {
			got, err := kindBranches(tc.name, tc.source)
			if err != nil || len(got) != tc.want {
				t.Fatalf("kind branches = %v, %v; want %d", got, err, tc.want)
			}
		})
	}
}
