package fonts

import (
	"encoding/binary"
	"slices"
	"strings"
	"testing"
	"testing/fstest"

	"github.com/egoist/mygo/i18n"
	"github.com/egoist/mygo/ui"
	"golang.org/x/image/font/sfnt"

	"phroura/internal/ui/theme"
)

// budget is the total size docs/DESIGN.md §6.1 allows the fonts.
const budget = 600 << 10

// table returns a table of a font by its tag.
func table(t *testing.T, data []byte, tag string) []byte {
	t.Helper()
	if len(data) < 12 {
		t.Fatal("not a font")
	}
	n := int(binary.BigEndian.Uint16(data[4:]))
	for i := range n {
		if 12+16*(i+1) > len(data) {
			break
		}
		rec := data[12+16*i:]
		if string(rec[:4]) == tag {
			off, size := binary.BigEndian.Uint32(rec[8:]), binary.BigEndian.Uint32(rec[12:])
			if uint64(off)+uint64(size) > uint64(len(data)) {
				t.Fatalf("table %s out of bounds", tag)
			}
			return data[off : off+size]
		}
	}
	t.Fatalf("no %s table", tag)
	return nil
}

// weightClass reads usWeightClass from a font's OS/2 table.
func weightClass(t *testing.T, data []byte) int {
	t.Helper()
	return int(binary.BigEndian.Uint16(table(t, data, "OS/2")[4:]))
}

// substitutions returns the feature tags of a font's GSUB table.
func substitutions(t *testing.T, data []byte) []string {
	t.Helper()
	gsub := table(t, data, "GSUB")
	list := gsub[binary.BigEndian.Uint16(gsub[6:]):]
	var tags []string
	for i := range int(binary.BigEndian.Uint16(list)) {
		tags = append(tags, string(list[2+6*i:2+6*i+4]))
	}
	return tags
}

// The subset keeps the features the interface turns on: tnum for numbers
// that change (§6.3), and calt, where JetBrains Mono's ligatures are, for
// the ligature setting (§11.1).
func TestFeatures(t *testing.T) {
	for _, face := range Faces {
		want := "tnum"
		if face.Family == theme.MonoFamily {
			want = "calt"
		}
		if tags := substitutions(t, face.Data()); !slices.Contains(tags, want) {
			t.Errorf("%s: GSUB has %v, no %s", face.File, tags, want)
		}
	}
}

func TestFaces(t *testing.T) {
	var total int
	var buf sfnt.Buffer
	for _, face := range Faces {
		data := face.Data()
		total += len(data)
		f, err := sfnt.Parse(data)
		if err != nil {
			t.Fatalf("%s: %v", face.File, err)
		}
		if got := weightClass(t, data); got != face.Weight {
			t.Errorf("%s: weight %d, want %d", face.File, got, face.Weight)
		}
		// The weights of a family group under its typographic family,
		// and no family-name record keeps the original name, which
		// would shadow the user's full Inter or JetBrains Mono (§6.1).
		if got, _ := f.Name(&buf, sfnt.NameIDTypographicFamily); got != face.Family {
			t.Errorf("%s: typographic family %q, want %q", face.File, got, face.Family)
		}
		for _, id := range []sfnt.NameID{sfnt.NameIDFamily, sfnt.NameIDFull, sfnt.NameIDPostScript, sfnt.NameIDTypographicFamily, sfnt.NameIDWWSFamily} {
			name, _ := f.Name(&buf, id)
			if strings.Contains(name, "Inter") || strings.Contains(name, "JetBrains") {
				t.Errorf("%s: name %d is %q, still the original family", face.File, id, name)
			}
		}
		if name, _ := f.Name(&buf, sfnt.NameIDFamily); !strings.HasPrefix(name, face.Family) {
			t.Errorf("%s: family %q, want it to start with %q", face.File, name, face.Family)
		}
	}
	if total > budget {
		t.Errorf("the fonts are %d bytes, over the %d of docs/DESIGN.md §6.1", total, budget)
	}
	for _, family := range []string{theme.SansFamily, theme.MonoFamily} {
		if !slices.ContainsFunc(Faces, func(f Face) bool { return f.Family == family && f.Weight == 400 }) {
			t.Errorf("no regular face of %s", family)
		}
	}
}

// The characters §6.1 keeps: Latin, Latin-1 and punctuation in both; box
// drawing, blocks, arrows and check marks in the terminal's. The
// interface font also has Latin Extended-A and every letter en-XA writes,
// so that its screenshots measure Inter rather than a fallback (§10 rule
// 8); the letters come from mygo's own pseudo-localization.
func TestCoverage(t *testing.T) {
	pseudo, err := i18n.NewCatalog(fstest.MapFS{"en.json": {Data: []byte(`{"x": "abcdefghijklmnopqrstuvwxyz ABCDEFGHIJKLMNOPQRSTUVWXYZ"}`)}}, "en")
	if err != nil {
		t.Fatal(err)
	}
	latin := "AZaz09 Àÿéüßñ“”‘’–—…•€™→ĄąĆćĘęŁłŃńŚśŹźŻżČčĎďĚěŇňŘřŠšŤťŮůŽž"
	sans := latin + pseudo.Format(i18n.PseudoAccents, "x", nil)
	mono := latin + "─│┌┐└┘├┤┬┴┼═║╭╮╯╰▀▄█░▒▓←↑↓↔✓✗❯●○■□▶≤≥≠"
	var buf sfnt.Buffer
	for _, face := range Faces {
		f, err := sfnt.Parse(face.Data())
		if err != nil {
			t.Fatal(err)
		}
		want := sans
		if face.Family == theme.MonoFamily {
			want = mono
		}
		var missing []string
		for _, r := range want {
			if r == ' ' {
				continue
			}
			if g, err := f.GlyphIndex(&buf, r); err != nil || g == 0 {
				missing = append(missing, string(r))
			}
		}
		if len(missing) > 0 {
			t.Errorf("%s lacks %s", face.File, strings.Join(missing, " "))
		}
	}
}

// OFL 1.1 asks for the copyright notices and the license to ship with the
// fonts.
func TestLicense(t *testing.T) {
	text := License()
	for _, want := range []string{
		"Copyright (c) 2016 The Inter Project Authors",
		"Copyright 2020 The JetBrains Mono Project Authors",
		"SIL OPEN FONT LICENSE Version 1.1",
	} {
		if !strings.Contains(text, want) {
			t.Errorf("OFL.txt lacks %q", want)
		}
	}
}

// Registered, the families are listed under the theme's names, with the
// right pitch. FontFamilies lists a registered font only under the name it
// was registered with, so it cannot show whether the font's own name
// became an alias too; TestFaces checks the name records for that. The
// registration writes a cache file on Linux, so the cache goes to a
// temporary directory.
func TestRegister(t *testing.T) {
	t.Setenv("XDG_CACHE_HOME", t.TempDir())
	if err := Register(); err != nil {
		if strings.Contains(err.Error(), "needs fontconfig") {
			t.Skip(err)
		}
		t.Fatal(err)
	}
	if err := Register(); err != nil {
		t.Fatalf("second call: %v", err)
	}
	families := ui.FontFamilies()
	find := func(name string) (ui.FontFamily, bool) {
		i := slices.IndexFunc(families, func(f ui.FontFamily) bool { return f.Name == name })
		if i < 0 {
			return ui.FontFamily{}, false
		}
		return families[i], true
	}
	for _, tc := range []struct {
		name string
		mono bool
	}{{theme.SansFamily, false}, {theme.MonoFamily, true}} {
		f, ok := find(tc.name)
		if !ok || !f.Registered {
			t.Errorf("%s not registered: %+v", tc.name, f)
			continue
		}
		if f.Monospaced != tc.mono {
			t.Errorf("%s: monospaced %v, want %v", tc.name, f.Monospaced, tc.mono)
		}
	}
}
