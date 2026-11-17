package main

import (
	"bytes"
	"debug/pe"
	"encoding/binary"
	"image"
	"image/color"
	"image/png"
	"os"
	"testing"
	"unicode/utf16"
)

// The resources that scripts/appicon/build.py writes (DESIGN §9.18). mygo
// loads icon group 1 as the icon of its windows, and SetIcon group 2, so
// both must be there with an image for each size Windows asks for, and the
// badges 3 and 4.
func TestIconResource(t *testing.T) {
	f, err := pe.Open("rsrc_windows_amd64.syso")
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	if f.Machine != pe.IMAGE_FILE_MACHINE_AMD64 {
		t.Fatalf("machine %#x, want amd64", f.Machine)
	}
	s := f.Section(".rsrc")
	if s == nil {
		t.Fatal("no .rsrc section")
	}
	raw, err := s.Data()
	if err != nil {
		t.Fatal(err)
	}
	le := binary.LittleEndian
	// entries reads the ID entries of the directory at an offset.
	entries := func(at uint32) map[uint32]uint32 {
		n := uint32(le.Uint16(raw[at+14:]))
		m := map[uint32]uint32{}
		for i := range n {
			e := at + 16 + 8*i
			m[le.Uint32(raw[e:])] = le.Uint32(raw[e+4:])
		}
		return m
	}
	// resource returns the data of a type and ID, in any one language.
	resource := func(typ, id uint32) []byte {
		t.Helper()
		ids, ok := entries(0)[typ]
		if !ok || ids&0x80000000 == 0 {
			t.Fatalf("no resources of type %d", typ)
		}
		langs, ok := entries(ids &^ 0x80000000)[id]
		if !ok || langs&0x80000000 == 0 {
			t.Fatalf("no resource %d of type %d", id, typ)
		}
		l := entries(langs &^ 0x80000000)
		if len(l) != 1 {
			t.Fatalf("resource %d of type %d in %d languages", id, typ, len(l))
		}
		for _, e := range l {
			off, size := le.Uint32(raw[e:]), le.Uint32(raw[e+4:])
			return raw[off : off+size]
		}
		return nil
	}

	const rtIcon, rtGroupIcon, rtVersion = 3, 14, 16
	// images checks an icon group and returns its images, one per size.
	images := func(id uint32, sizes []int) []image.Image {
		t.Helper()
		group := resource(rtGroupIcon, id)
		if n := int(le.Uint16(group[4:])); n != len(sizes) {
			t.Fatalf("group %d: %d images, want %d", id, n, len(sizes))
		}
		out := make([]image.Image, len(sizes))
		for i, want := range sizes {
			e := group[6+14*i:]
			dim := int(e[0])
			if dim == 0 {
				dim = 256
			}
			data := resource(rtIcon, uint32(le.Uint16(e[12:])))
			if dim != want || int(le.Uint32(e[8:])) != len(data) {
				t.Errorf("group %d, image %d: %d px and %d bytes in the group, want %d px and %d bytes", id, i, dim, le.Uint32(e[8:]), want, len(data))
			}
			img, err := png.Decode(bytes.NewReader(data))
			if err != nil || img.Bounds().Dx() != want || img.Bounds().Dy() != want {
				t.Fatalf("group %d, image %d: not a %dx%d PNG (%v)", id, i, want, want, err)
			}
			out[i] = img
		}
		return out
	}
	sizes := []int{16, 24, 32, 48, 64, 128, 256}
	idle, lit := images(1, sizes), images(2, sizes)
	// The tray takes from the same groups the image for a small icon's size,
	// at each scale of the display: 100%, 125%, 150%, 200%, 250%, and past all.
	for _, group := range []uint32{1, 2} {
		for _, tc := range []struct{ size, want int }{{16, 16}, {20, 24}, {24, 24}, {32, 32}, {40, 48}, {512, 256}} {
			id, err := groupIconID(resource(rtGroupIcon, group), tc.size)
			if err != nil {
				t.Fatalf("group %d at %d: %v", group, tc.size, err)
			}
			img, err := png.Decode(bytes.NewReader(resource(rtIcon, uint32(id))))
			if err != nil || img.Bounds().Dx() != tc.want {
				t.Errorf("group %d at %d: image %d (%v), want %d px", group, tc.size, id, err, tc.want)
			}
		}
	}
	for _, short := range [][]byte{nil, {0, 0, 1, 0}, {0, 0, 1, 0, 0, 0}, {0, 0, 1, 0, 2, 0, 16}} {
		if _, err := groupIconID(short, 16); err == nil {
			t.Errorf("no error for the group %v", short)
		}
	}
	// The installer's icon, the "icon" of mygo.json, is the exe's at rest.
	installer, err := os.ReadFile("../../internal/ui/appicon/icon.png")
	if err != nil {
		t.Fatal(err)
	}
	largest, err := groupIconID(resource(rtGroupIcon, 1), 256)
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.Equal(installer, resource(rtIcon, uint32(largest))) {
		t.Error("internal/ui/appicon/icon.png is not the idle icon at 256 px: run scripts/appicon/build.py")
	}
	// Between the two only the flame, in the right half, changes, from
	// gray to the kiln's red: group 1 is what the window shows at rest.
	for i, size := range sizes {
		warmIdle, warmLit := 0, 0
		for y := range size {
			for x := range size {
				a, b := idle[i].At(x, y), lit[i].At(x, y)
				if x < size/2 && a != b {
					t.Fatalf("%d px: the icons differ at %d,%d, left of the flame", size, x, y)
				}
				warmIdle += warm(a)
				warmLit += warm(b)
			}
		}
		if warmIdle != 0 || warmLit == 0 {
			t.Errorf("%d px: %d warm pixels at rest and %d lit", size, warmIdle, warmLit)
		}
	}

	// The badge shows over the icon: clear around the dot, and the red of
	// the waiting state.
	for _, img := range images(3, []int{16, 20, 24, 32}) {
		size := img.Bounds().Dx()
		if _, _, _, a := img.At(0, 0).RGBA(); a != 0 {
			t.Errorf("%d px badge: the top left corner is not clear", size)
		}
		if warm(img.At(size*10/16, size*10/16)) != 1 {
			t.Errorf("%d px badge: the middle of the dot is not red", size)
		}
	}
	// The gray badge, for what happened unseen (ADR-0070): the same, in a
	// neutral gray that a dark taskbar shows as well as a light one.
	for _, img := range images(4, []int{16, 20, 24, 32}) {
		size := img.Bounds().Dx()
		if _, _, _, a := img.At(0, 0).RGBA(); a != 0 {
			t.Errorf("%d px gray badge: the top left corner is not clear", size)
		}
		mid := img.At(size*10/16, size*10/16)
		if r, g, b, a := mid.RGBA(); warm(mid) != 0 || a != 0xffff || g < 0x8000 || g > 0xc000 || max(r, b)-min(r, b) > 0x1000 {
			t.Errorf("%d px gray badge: the middle of the dot is %v, not a mid gray", size, mid)
		}
	}

	// The name Windows shows as the source of notifications, and no sign of
	// a `mygo build` app, which is the identifier: go build links this too.
	version := resource(rtVersion, 1)
	if int(le.Uint16(version)) != len(version) {
		t.Errorf("version info of %d bytes says %d", len(version), le.Uint16(version))
	}
	for _, want := range []string{"VS_VERSION_INFO", "FileDescription", "Phroura", "FileVersion"} {
		if !bytes.Contains(version, utf16z(want)) {
			t.Errorf("version info without %s", want)
		}
	}
	if bytes.Contains(version, utf16z("MyGoIdentifier")) {
		t.Error("version info with mygo's identifier")
	}
}

// warm is 1 for a pixel clearly more red than blue, as nothing is in the
// grays of the idle icon.
func warm(c color.Color) int {
	r, _, b, _ := c.RGBA()
	if r > b+0x3000 {
		return 1
	}
	return 0
}

func utf16z(s string) []byte {
	var out []byte
	for _, u := range utf16.Encode([]rune(s + "\x00")) {
		out = binary.LittleEndian.AppendUint16(out, u)
	}
	return out
}
