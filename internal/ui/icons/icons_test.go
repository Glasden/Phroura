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
	"regexp"
	"slices"
	"strings"
	"sync"
	"testing"

	"github.com/egoist/mygo/ui"
)

type manifestIcon struct {
	name, ident string
	brand       bool
}

func manifest(t *testing.T) []manifestIcon {
	t.Helper()
	var names []manifestIcon
	seenNames, seenIdents := map[string]bool{}, map[string]bool{}
	validName := regexp.MustCompile(`^[a-z][a-z0-9]*(?:-[a-z0-9]+)*$`)
	validIdent := regexp.MustCompile(`^[A-Z][A-Za-z0-9]*$`)
	for _, filename := range []string{"names.txt", "brands.txt"} {
		data, err := os.ReadFile(filename)
		if err != nil {
			t.Fatal(err)
		}
		count := 0
		for _, line := range strings.Split(string(data), "\n") {
			line, _, _ = strings.Cut(line, "#")
			fields := strings.Fields(line)
			if len(fields) == 0 {
				continue
			}
			brand := filename == "brands.txt"
			if (!brand && len(fields) != 1) || (brand && len(fields) != 2) {
				t.Fatalf("invalid entry in %s: %q", filename, line)
			}
			name := fields[0]
			var ident string
			if brand {
				ident = fields[1]
			} else {
				for _, part := range strings.Split(name, "-") {
					if part == "" {
						t.Fatalf("invalid icon name %q", name)
					}
					ident += strings.ToUpper(part[:1]) + part[1:]
				}
			}
			if !validName.MatchString(name) || !validIdent.MatchString(ident) {
				t.Fatalf("invalid icon name / Go identifier: %q / %q", name, ident)
			}
			if seenNames[name] || seenIdents[ident] {
				t.Fatalf("duplicate filename / Go identifier: %q / %q", name, ident)
			}
			seenNames[name], seenIdents[ident] = true, true
			names = append(names, manifestIcon{name, ident, brand})
			count++
		}
		if count == 0 {
			t.Fatalf("empty %s", filename)
		}
	}
	if len(names) > 65535 {
		t.Fatal("too many icons for Name")
	}
	return names
}

// Type-check only the generated file: every Name constant, including its
// spelling and numeric value, must agree with both manifests in order.
func TestManifest(t *testing.T) {
	want := manifest(t)
	for _, count := range []int{len(iconNames), len(svgSHA256)} {
		if count != len(want)+1 {
			t.Fatal("generated tables differ in size from manifests")
		}
	}
	if got := Names(); len(got) != len(want) {
		t.Fatalf("Names() has %d entries, want %d", len(got), len(want))
	} else {
		for i, n := range got {
			if n != Name(i+1) || n.String() != want[i].name {
				t.Errorf("Names()[%d] = %d (%s), want %d (%s)", i, n, n, i+1, want[i].name)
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
		if got := constants[name.ident]; got != int64(i+1) {
			t.Errorf("constant %s = %d, want %d", name.ident, got, i+1)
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
		wantFiles = append(wantFiles, name.name+".svg")
	}
	slices.Sort(wantFiles)
	if !slices.Equal(gotFiles, wantFiles) {
		t.Errorf("svg files = %v, want %v", gotFiles, wantFiles)
	}
}

func TestAssets(t *testing.T) {
	manifest := manifest(t)
	for _, n := range Names() {
		t.Run(n.String(), func(t *testing.T) {
			brand := manifest[int(n)-1].brand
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
					if brand && root {
						switch el.Name.Local {
						case "g", "path", "circle", "ellipse", "rect", "line", "polyline", "polygon":
						default:
							t.Errorf("unsupported brand SVG element %v", el.Name)
						}
						if el.Name.Space != "http://www.w3.org/2000/svg" {
							t.Errorf("unexpected brand element namespace %q", el.Name.Space)
						}
					}
					attrs := map[string]string{}
					for _, attr := range el.Attr {
						attrs[attr.Name.Local] = attr.Value
						if !brand && attr.Name.Local == "class" {
							t.Error("class attribute was not stripped")
						}
						if brand {
							switch attr.Name.Local {
							case "fill", "stroke":
								if attr.Value != "currentColor" && attr.Value != "none" {
									t.Errorf("non-monochrome %s = %q", attr.Name.Local, attr.Value)
								}
							case "style", "color", "stop-color":
								t.Errorf("unsupported brand SVG attribute %q", attr.Name.Local)
							}
						}
					}
					if root {
						continue
					}
					root = true
					if el.Name.Local != "svg" || el.Name.Space != "http://www.w3.org/2000/svg" {
						t.Errorf("unexpected root %v", el.Name)
					}
					wantAttrs := map[string]string{
						"viewBox": "0 0 24 24", "stroke-width": "1.5",
						"fill": "none", "stroke": "currentColor",
						"stroke-linecap": "round", "stroke-linejoin": "round",
					}
					if brand {
						wantAttrs = map[string]string{"viewBox": "0 0 24 24", "fill": "currentColor"}
						for _, attr := range []string{"width", "height", "style"} {
							if _, exists := attrs[attr]; exists {
								t.Errorf("brand root %s was not stripped", attr)
							}
						}
					}
					for attr, want := range wantAttrs {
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
	for _, n := range []Name{0, Name(len(iconNames)), 65535} {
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
	lobe, err := os.ReadFile("LICENSE-lobe-icons")
	if err != nil {
		t.Fatal(err)
	}
	if want := string(data) + "\n--- lobe-icons (@lobehub/icons-static-svg) ---\n\n" + string(lobe); License() != want {
		t.Error("embedded licenses differ from disk or source separator / order is incorrect")
	}
	if got := fmt.Sprintf("%x", sha256.Sum256(lobe)); got != "add9d7531d1b21646317a8958e38fc727506fa39d24bdecb44154d943c82753a" {
		t.Errorf("lobe-icons license sha256 = %s, want pinned upstream LICENSE", got)
	}
	for _, want := range []string{
		"ISC License", "Lucide Icons and Contributors",
		"Permission to use, copy, modify, and/or distribute",
		"THE SOFTWARE IS PROVIDED \"AS IS\"", "The MIT License (MIT)", "Cole Bemis",
		"MIT License", "Copyright (c) 2023 LobeHub",
	} {
		if !strings.Contains(License(), want) {
			t.Errorf("LICENSE lacks %q", want)
		}
	}
}

// One labeled 16px icon per cell, including both brands, with inherited
// text color on light and dark backgrounds. PHROURA_SHOTS optionally exports the sheet for visual review.
func TestRender(t *testing.T) {
	for _, mode := range []string{"light", "dark"} {
		t.Run(mode, func(t *testing.T) { renderIcons(t, mode == "dark") })
	}
}

func renderIcons(t *testing.T, dark bool) {
	t.Helper()
	// Cells of 24 and gaps of 8 in a padding of 8: as many rows as the icons take.
	const width, perRow = 368, (368 - 16 + 8) / 32
	height := 16 + (len(Names())+perRow-1)/perRow*32 - 8
	tt := ui.NewTester(func(c *ui.Context) {
		c.SetTheme(ui.LightTheme())
		if dark {
			c.SetTheme(ui.DarkTheme())
		}
		ui.Row(c).Fill().Wrap().Padding(8).Gap(8).
			Background(c.Theme().Background).TextColor(c.Theme().Text).Children(func() {
			for _, n := range Names() {
				ui.Box(c).Size(24, 24).Center().Children(func() {
					Icon(c, n, 16).Label(n.String())
				})
			}
		})
	}, width, height)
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
				if (!dark && pixel.R < background.R && pixel.G < background.G && pixel.B < background.B) ||
					(dark && pixel.R > background.R && pixel.G > background.G && pixel.B > background.B) {
					painted = true
				}
			}
		}
		if !painted {
			t.Errorf("%s: no pixels in the inherited text color direction in icon bounds", n)
		}
	}
	if dir := os.Getenv("PHROURA_SHOTS"); dir != "" {
		filename := "icons-preview.png"
		if dark {
			filename = "icons-preview-dark.png"
		}
		f, err := os.Create(filepath.Join(dir, filename))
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
