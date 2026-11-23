package archtest

import (
	"go/ast"
	"go/parser"
	"go/token"
	"io/fs"
	"os"
	"path/filepath"
	"reflect"
	"strconv"
	"strings"
	"testing"
)

var listenerCalls = map[string]map[string]bool{
	"net":      {"Listen": true, "ListenTCP": true, "ListenPacket": true, "ListenUDP": true, "ListenIP": true, "ListenMulticastUDP": true, "ListenUnixgram": true},
	"net/http": {"ListenAndServe": true, "ListenAndServeTLS": true},
}

var listenerMethods = map[string]bool{
	"Listen": true, "ListenPacket": true, "ListenAndServe": true, "ListenAndServeTLS": true,
}

// Scan all platforms, including aliased and dot imports. Only tunnel and the
// helper's loopback_listen.go own production listeners; their tests check the
// actual bound addresses. Without
// type information, method names are checked in files importing net or net/http.
func localListenerCalls(root string) ([]string, error) {
	var violations []string
	for _, dir := range []string{"cmd", "internal"} {
		err := filepath.WalkDir(filepath.Join(root, dir), func(name string, entry fs.DirEntry, err error) error {
			if err != nil {
				return err
			}
			if name == filepath.Join(root, "internal", "tunnel") && entry.IsDir() {
				return filepath.SkipDir
			}
			// The helper's one listener hard-codes 127.0.0.1 and has its own
			// bound-address test (TestListenLoopbackOnly, ADR-0101).
			if name == filepath.Join(root, "internal", "helper", "loopback_listen.go") {
				return nil
			}
			if entry.IsDir() || !strings.HasSuffix(name, ".go") || strings.HasSuffix(name, "_test.go") {
				return nil
			}
			f, err := parser.ParseFile(token.NewFileSet(), name, nil, 0)
			if err != nil {
				return err
			}
			imports := map[string]string{}
			for _, imp := range f.Imports {
				pkg, err := strconv.Unquote(imp.Path.Value)
				if err != nil {
					return err
				}
				if listenerCalls[pkg] == nil {
					continue
				}
				alias := filepath.Base(pkg)
				if imp.Name != nil {
					alias = imp.Name.Name
				}
				imports[alias] = pkg
			}
			ast.Inspect(f, func(n ast.Node) bool {
				call, ok := n.(*ast.CallExpr)
				if !ok {
					return true
				}
				var pkg, method string
				switch fn := call.Fun.(type) {
				case *ast.SelectorExpr:
					method = fn.Sel.Name
					if id, ok := fn.X.(*ast.Ident); ok && id.Obj == nil {
						pkg = imports[id.Name]
					}
					if pkg == "" && len(imports) > 0 && listenerMethods[method] {
						violations = append(violations, name+": method."+method)
					}
				case *ast.Ident:
					if fn.Obj == nil {
						pkg, method = imports["."], fn.Name
					}
				}
				if listenerCalls[pkg][method] {
					violations = append(violations, name+": "+pkg+"."+method)
				}
				return true
			})
			return nil
		})
		if err != nil {
			return nil, err
		}
	}
	return violations, nil
}

func TestLocalListenersOnlyInTunnel(t *testing.T) {
	violations, err := localListenerCalls(moduleRoot(t))
	if err != nil {
		t.Fatal(err)
	}
	for _, v := range violations {
		t.Errorf("AGENTS.md invariant 5: %s; local listeners belong in internal/tunnel", v)
	}
}

func TestLocalListenersOnlyInTunnelSelfCheck(t *testing.T) {
	root := t.TempDir()
	sources := map[string]string{
		"cmd/bad_windows.go": `//go:build windows
package fake
import n "net"
func f() { n.Listen("tcp", ":80"); n.ListenTCP("tcp", nil); n.ListenPacket("udp", ":80"); n.ListenUDP("udp", nil); n.ListenIP("ip", nil); n.ListenMulticastUDP("udp", nil, nil); n.ListenUnixgram("unixgram", nil) }`,
		"internal/bad.go": `package fake
import web "net/http"
func f() { web.ListenAndServe(":80", nil); web.ListenAndServeTLS(":443", "", "", nil) }`,
		"internal/config.go": `package fake
import "net"
func f() { var lc net.ListenConfig; lc.Listen(nil, "tcp", ":8080"); lc.ListenPacket(nil, "udp", ":8080") }`,
		"internal/dot.go": `package fake
import . "net"
func f() { Listen("tcp", ":80") }`,
		"internal/good.go": `package fake
import "net"
func f() { net.Dial("tcp", ":80") }
func g(net struct{ Serve func() }) { net.Serve() }`,
		"internal/no_net.go": `package fake
func f(client interface{ Listen() }) { client.Listen() }`,
		"internal/server.go": `package fake
import "net/http"
func f() { (&http.Server{Addr: ":80"}).ListenAndServe(); (&http.Server{}).ListenAndServeTLS("", ""); (&http.Server{}).Serve(nil) }`,
		"internal/shadowed.go": `package fake
import "net"
func f(net struct{ Listen func() }) { net.Listen() }`,
		"internal/ignored_test.go": `package fake
import "net"
func f() { net.Listen("tcp", ":80") }`,
		"internal/tunnel/allowed.go": `package fake
import "net"
func f() { net.Listen("tcp", ":80") }`,
		"spikes/ignored.go": `package fake
import "net"
func f() { net.Listen("tcp", ":80") }`,
	}
	for name, source := range sources {
		full := filepath.Join(root, name)
		if err := os.MkdirAll(filepath.Dir(full), 0o700); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(full, []byte(source), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	got, err := localListenerCalls(root)
	var want []string
	for _, fn := range []string{"Listen", "ListenTCP", "ListenPacket", "ListenUDP", "ListenIP", "ListenMulticastUDP", "ListenUnixgram"} {
		want = append(want, filepath.Join(root, "cmd/bad_windows.go")+": net."+fn)
	}
	for _, fn := range []string{"ListenAndServe", "ListenAndServeTLS"} {
		want = append(want, filepath.Join(root, "internal/bad.go")+": net/http."+fn)
	}
	for _, fn := range []string{"Listen", "ListenPacket"} {
		want = append(want, filepath.Join(root, "internal/config.go")+": method."+fn)
	}
	want = append(want, filepath.Join(root, "internal/dot.go")+": net.Listen")
	for _, fn := range []string{"ListenAndServe", "ListenAndServeTLS"} {
		want = append(want, filepath.Join(root, "internal/server.go")+": method."+fn)
	}
	want = append(want, filepath.Join(root, "internal/shadowed.go")+": method.Listen")
	if err != nil || !reflect.DeepEqual(got, want) {
		t.Fatalf("listener scan: %v, %v; want %v", got, err, want)
	}
}
