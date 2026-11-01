package icons

import (
	"bytes"
	"crypto/sha256"
	"encoding/xml"
	"fmt"
	"go/ast"
	"go/constant"
	"go/parser"
	"go/token"
	"go/types"
	"image/png"
	"io"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"testing"

	"github.com/egoist/mygo/ui"
)

func manifest(t *testing.T) []string {
	t.Helper()
	data, err := os.ReadFile("names.txt")
	if err != nil {
		t.Fatal(err)
	}
	var names []string
	seen := map[string]bool{}
	for _, line := range strings.Split(string(data), "\n") {
		name := strings.TrimSpace(line)
		if name == "" || strings.HasPrefix(name, "#") {
			continue
		}
		if seen[name] {
			t.Fatalf("duplicate name %q", name)
		}
		seen[name] = true
		names = append(names, name)
	}
	if len(names) == 0 {
		t.Fatal("empty names.txt")
	}
	return names
}

// Type-check only the generated file: every Name constant, including its
// spelling and numeric value, must agree with the single manifest.
func TestManifest(t *testing.T) {
	want := manifest(t)
	for _, count := range []int{len(lucideNames), len(svgSHA256)} {
		if count != len(want)+1 {
			t.Fatal("generated tables differ in size from names.txt")
		}
	}
	if got := Names(); len(got) != len(want) {
		t.Fatalf("Names() has %d entries, want %d", len(got), len(want))
	} else {
		for i, n := range got {
			if n != Name(i+1) || n.String() != want[i] {
				t.Errorf("Names()[%d] = %d (%s), want %d (%s)", i, n, n, i+1, want[i])
			}
		}
		got[0] = 0
		if Names()[0] != 1 {
			t.Error("Names exposes mutable shared state")
		}
	}
	fset := token.NewFileSet()
	source, err := parser.ParseFile(fset, "icons_gen.go", nil, 0)
	if err != nil {
		t.Fatal(err)
	}
	var config types.Config
	pkg, err := config.Check("icons", fset, []*ast.File{source}, nil)
	if err != nil {
		t.Fatal(err)
	}
	nameType := pkg.Scope().Lookup("Name").Type()
	constants := map[string]int64{}
	for _, ident := range pkg.Scope().Names() {
		c, ok := pkg.Scope().Lookup(ident).(*types.Const)
		if ok && types.Identical(c.Type(), nameType) {
			value, ok := constant.Int64Val(c.Val())
			if !ok {
				t.Fatalf("%s is not an integer", ident)
			}
			constants[ident] = value
		}
	}
	if len(constants) != len(want) {
		t.Fatalf("%d Name constants, want %d", len(constants), len(want))
	}
	for i, name := range want {
		var ident strings.Builder
		for _, part := range strings.Split(name, "-") {
			ident.WriteString(strings.ToUpper(part[:1]) + part[1:])
		}
		if got := constants[ident.String()]; got != int64(i+1) {
			t.Errorf("constant %s = %d, want %d", ident.String(), got, i+1)
		}
	}
	entries, err := os.ReadDir("svg")
	if err != nil {
		t.Fatal(err)
	}
	var gotFiles, wantFiles []string
	for _, entry := range entries {
		if entry.IsDir() {
			t.Errorf("unexpected directory svg/%s", entry.Name())
		}
		gotFiles = append(gotFiles, entry.Name())
	}
	for _, name := range want {
		wantFiles = append(wantFiles, name+".svg")
	}
	slices.Sort(wantFiles)
	if !slices.Equal(gotFiles, wantFiles) {
		t.Errorf("svg files = %v, want %v", gotFiles, wantFiles)
	}
}

func TestAssets(t *testing.T) {
	for _, n := range Names() {
		t.Run(n.String(), func(t *testing.T) {
			path := "svg/" + n.String() + ".svg"
			data, err := os.ReadFile(path)
			if err != nil {
				t.Fatal(err)
			}
			embedded, err := files.ReadFile(path)
			if err != nil || !bytes.Equal(embedded, data) {
				t.Fatalf("embedded %s differs from disk: %v", path, err)
			}
			if got := fmt.Sprintf("%x", sha256.Sum256(data)); got != svgSHA256[n] {
				t.Errorf("sha256 = %s, want %s; regenerate instead of editing SVGs", got, svgSHA256[n])
			}
			if bytes.ContainsRune(data, '\r') || !bytes.HasSuffix(data, []byte("\n")) || bytes.HasSuffix(data, []byte("\n\n")) {
				t.Error("expected LF line endings and exactly one final newline")
			}
			decoder := xml.NewDecoder(bytes.NewReader(data))
			root := false
			for {
				tok, err := decoder.Token()
				if err == io.EOF {
					break
				}
				if err != nil {
					t.Fatal(err)
				}
				switch el := tok.(type) {
				case xml.Comment:
					t.Error("XML comment was not stripped")
				case xml.StartElement:
					attrs := map[string]string{}
					for _, attr := range el.Attr {
						attrs[attr.Name.Local] = attr.Value
						if attr.Name.Local == "class" {
							t.Error("class attribute was not stripped")
						}
					}
					if root {
						continue
					}
					root = true
					if el.Name.Local != "svg" || el.Name.Space != "http://www.w3.org/2000/svg" {
						t.Errorf("unexpected root %v", el.Name)
					}
					for attr, want := range map[string]string{
						"viewBox": "0 0 24 24", "stroke-width": "1.5",
						"fill": "none", "stroke": "currentColor",
						"stroke-linecap": "round", "stroke-linejoin": "round",
					} {
						if got := attrs[attr]; got != want {
							t.Errorf("%s = %q, want %q", attr, got, want)
						}
					}
				}
			}
			if !root {
				t.Fatal("missing SVG root")
			}
			svg, err := ui.ParseSVG(data)
			if err != nil {
				t.Fatal(err)
			}
			if w, h := svg.Size(); w != 24 || h != 24 {
				t.Errorf("SVG size = %g × %g, want 24 × 24", w, h)
			}
		})
	}
}

func TestSVGCache(t *testing.T) {
	for _, n := range Names() {
		var results [8]*ui.SVG
		var wg sync.WaitGroup
		for i := range results {
			wg.Go(func() { results[i] = SVG(n) })
		}
		wg.Wait()
		for _, got := range results {
			if got == nil || got != SVG(n) {
				t.Errorf("%s: concurrent SVG calls did not return the same pointer", n)
			}
		}
	}
}

func TestInvalidName(t *testing.T) {
	for _, n := range []Name{0, Name(len(lucideNames)), 65535} {
		t.Run(n.String(), func(t *testing.T) {
			if want := fmt.Sprintf("Name(%d)", uint16(n)); n.String() != want {
				t.Errorf("String() = %q, want %q", n.String(), want)
			}
			defer func() {
				if message := fmt.Sprint(recover()); !strings.Contains(message, "invalid "+n.String()) {
					t.Errorf("SVG panic = %q, want reason for invalid %s", message, n)
				}
			}()
			SVG(n)
		})
	}
}

func TestLicense(t *testing.T) {
	data, err := os.ReadFile("LICENSE")
	if err != nil {
		t.Fatal(err)
	}
	if string(data) != License() {
		t.Error("embedded license differs from disk")
	}
	for _, want := range []string{
		"ISC License", "Lucide Icons and Contributors",
		"Permission to use, copy, modify, and/or distribute",
		"THE SOFTWARE IS PROVIDED \"AS IS\"", "The MIT License (MIT)", "Cole Bemis",
	} {
		if !strings.Contains(License(), want) {
			t.Errorf("LICENSE lacks %q", want)
		}
	}
}

// One labeled 16px icon per cell, with inherited dark text on a light
// background. GLATERM_SHOTS optionally exports the sheet for visual review.
func TestRender(t *testing.T) {
	tt := ui.NewTester(func(c *ui.Context) {
		c.SetTheme(ui.LightTheme())
		ui.Row(c).Fill().Wrap().Padding(8).Gap(8).
			Background(c.Theme().Background).TextColor(c.Theme().Text).Children(func() {
			for _, n := range Names() {
				ui.Box(c).Size(24, 24).Center().Children(func() {
					Icon(c, n, 16).Label(n.String())
				})
			}
		})
	}, 368, 224)
	img := tt.Image()
	if img == nil {
		t.Fatal("no rendered image")
	}
	background := img.RGBAAt(0, 0)
	for _, n := range Names() {
		r, ok := tt.Find(n.String())
		if !ok || r.W != 16 || r.H != 16 {
			t.Errorf("%s: icon bounds = %v, found %v; want 16 × 16", n, r, ok)
			continue
		}
		painted := false
		for y := int(r.Y); y < int(r.Y+r.H); y++ {
			for x := int(r.X); x < int(r.X+r.W); x++ {
				pixel := img.RGBAAt(x, y)
				if pixel.R < background.R && pixel.G < background.G && pixel.B < background.B {
					painted = true
				}
			}
		}
		if !painted {
			t.Errorf("%s: no dark pixels in icon bounds", n)
		}
	}
	if dir := os.Getenv("GLATERM_SHOTS"); dir != "" {
		f, err := os.Create(filepath.Join(dir, "icons-preview.png"))
		if err != nil {
			t.Fatal(err)
		}
		if err := png.Encode(f, img); err != nil {
			f.Close()
			t.Fatal(err)
		}
		if err := f.Close(); err != nil {
			t.Fatal(err)
		}
	}
}
