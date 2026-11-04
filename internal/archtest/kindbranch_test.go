package archtest

import (
	"fmt"
	"go/ast"
	"go/parser"
	"go/token"
	"io/fs"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"testing"

	"phroura/internal/proto"
)

// Only decrease these budgets. Move kind-specific knowledge into adapters.
var kindBranchBudget = map[string]int{
	"internal/deploy/setup.go":         1, // Codex hook approval status validation.
	"internal/helper/sessions.go":      2, // Claude and Codex transcript candidate scanning.
	"internal/helper/setup.go":         2, // Legacy --claude-dir and --codex-dir aliases.
	"internal/ui/view/setupchanges.go": 3, // Codex setup, removal and hook approval copy.
}

// agentKinds are the kinds in proto.Agents: one added there is guarded here
// with nothing else to change.
var agentKinds = func() map[string]bool {
	kinds := map[string]bool{}
	for _, spec := range proto.Agents {
		kinds[spec.Kind] = true
	}
	return kinds
}()

// agentKindConstant reads proto's naming, AgentPi for "pi", which
// TestAgentKindConstants checks.
func agentKindConstant(name string) bool {
	kind, ok := strings.CutPrefix(name, "Agent")
	return ok && agentKinds[strings.ToLower(kind)]
}

func agentKindLiteral(expr ast.Expr) bool {
	lit, ok := ast.Unparen(expr).(*ast.BasicLit)
	if !ok || lit.Kind != token.STRING {
		return false
	}
	value, err := strconv.Unquote(lit.Value)
	return err == nil && agentKinds[value]
}

// agentKindMember reports a kind literal among what a membership test looks
// for: the value itself, or an element of the list written in place. A list
// on its own is not a branch, argv lists hold "codex" too.
func agentKindMember(expr ast.Expr) bool {
	if list, ok := ast.Unparen(expr).(*ast.CompositeLit); ok {
		return slices.ContainsFunc(list.Elts, agentKindLiteral)
	}
	return agentKindLiteral(expr)
}

// membershipCall reports the calls that compare their arguments with each
// other, as == does.
func membershipCall(call *ast.CallExpr) bool {
	sel, ok := call.Fun.(*ast.SelectorExpr)
	if !ok {
		return false
	}
	pkg, ok := sel.X.(*ast.Ident)
	if !ok || pkg.Obj != nil {
		return false
	}
	return pkg.Name == "slices" && (sel.Sel.Name == "Contains" || sel.Sel.Name == "Index") || pkg.Name == "strings" && sel.Sel.Name == "EqualFold"
}

// Parse source on every platform, including files excluded by build tags.
// src may be an in-memory snippet; nil reads the file from disk.
func kindBranches(name string, src any) ([]string, error) {
	rel := filepath.ToSlash(name)
	if strings.HasSuffix(rel, "_test.go") || rel == "internal/proto/agents.go" {
		return nil, nil
	}
	// An adapter may use a kind freely, but a name for it would carry it past
	// this check into the code the adapter is there to keep it out of.
	adapter := rel == "internal/ui/view/agents.go" || filepath.ToSlash(filepath.Dir(rel)) == "internal/helper" && strings.HasPrefix(filepath.Base(rel), "agent_")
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
	protoConstant := func(sel *ast.SelectorExpr) bool {
		id, ok := sel.X.(*ast.Ident)
		return ok && id.Obj == nil && protoImports[id.Name] && agentKindConstant(sel.Sel.Name)
	}
	ast.Inspect(f, func(n ast.Node) bool {
		if adapter {
			if spec, ok := n.(*ast.ValueSpec); ok {
				for _, value := range spec.Values {
					sel, isSelector := ast.Unparen(value).(*ast.SelectorExpr)
					if agentKindLiteral(value) || isSelector && protoConstant(sel) {
						add(value, "a name for an agent kind")
					}
				}
			}
			return true
		}
		switch n := n.(type) {
		case *ast.SelectorExpr:
			selectorNames[n.Sel] = true
			if protoConstant(n) {
				add(n, "reference to proto."+n.Sel.Name)
			}
		case *ast.Ident:
			if !selectorNames[n] && (filepath.ToSlash(filepath.Dir(name)) == "internal/proto" || protoImports["."] && n.Obj == nil) && agentKindConstant(n.Name) {
				add(n, "reference to "+n.Name)
			}
		case *ast.ValueSpec:
			for _, value := range n.Values {
				if agentKindLiteral(value) {
					add(value, "a name for an agent kind")
				}
			}
		case *ast.KeyValueExpr:
			// A map's key: a struct field's is an identifier.
			if agentKindLiteral(n.Key) {
				add(n, "agent kind literal key")
			}
		case *ast.CallExpr:
			if membershipCall(n) && slices.ContainsFunc(n.Args, agentKindMember) {
				add(n, "agent kind literal membership")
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

// Every kind's constant in proto reads as one, so that agentKindConstant covers
// a new agent by itself.
func TestAgentKindConstants(t *testing.T) {
	f, err := parser.ParseFile(token.NewFileSet(), filepath.Join(moduleRoot(t), "internal/proto/agents.go"), nil, 0)
	if err != nil {
		t.Fatal(err)
	}
	found := map[string]bool{}
	ast.Inspect(f, func(n ast.Node) bool {
		spec, ok := n.(*ast.ValueSpec)
		if !ok {
			return true
		}
		for i, value := range spec.Values {
			if !agentKindLiteral(value) {
				continue
			}
			found[ast.Unparen(value).(*ast.BasicLit).Value] = true
			if !agentKindConstant(spec.Names[i].Name) {
				t.Errorf("%s does not read as a kind's constant", spec.Names[i].Name)
			}
		}
		return true
	})
	if len(found) != len(agentKinds) || len(found) == 0 {
		t.Errorf("found constants for %v, want one for each of %v", found, agentKinds)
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
		{"internal/mapkey.go", `package fake
var m = map[string]int{"claude": 1, "codex": 2}`, 2},
		{"internal/member.go", `package fake
import ("slices"; "strings")
func f(k string, l []string) {
	_ = slices.Contains(l, "pi")
	_ = slices.Contains([]string{"claude", "hook"}, k)
	_ = slices.Index(l, "codex")
	_ = strings.EqualFold(k, "gemini")
}`, 4},
		{"internal/named.go", `package fake
const c = "claude"
var d = "pi"`, 2},
		{"internal/good.go", `package fake
import ("slices"; "strings")
import "phroura/internal/proto"
type row struct{ Kind, Name string }
var kinds = []string{"hook", "codex", proto.AgentOther}
var r = row{Kind: "x", Name: "claude"}
func f(k string, l []string) {
	_ = k == "hook"; _ = "other" != k; switch k { case "hook": }
	_ = slices.Contains(l, "hook"); _ = strings.EqualFold(k, "other"); _ = strings.Contains(k, "pi")
}`, 0},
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
func kind() string { return proto.AgentPi }`, 0},
		{"internal/proto/agents.go", `package proto; const AgentPi = "pi"; var kind = AgentPi`, 0},
		{"internal/ui/view/agents.go", `package fake
import "phroura/internal/proto"
var table = []string{proto.AgentPi}`, 0},
		// An adapter's name for a kind would take it past this check.
		{"internal/helper/agent_alias.go", `package fake
import "phroura/internal/proto"
const kind = proto.AgentPi
const other = "codex"`, 2},
		{"internal/ui/view/agents.go", `package fake
import "phroura/internal/proto"
const AgentClaude = proto.AgentClaude`, 1},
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
