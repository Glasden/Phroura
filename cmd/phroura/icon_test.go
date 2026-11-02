package main

import (
	"bytes"
	"debug/pe"
	"encoding/binary"
	"image/png"
	"testing"
)

// The icon resource that scripts/appicon/build.py writes (DESIGN §9.18).
// mygo loads icon group 1 as the icon of its windows, so the group must be
// there with an image for each size Windows asks for.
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

	const rtIcon, rtGroupIcon = 3, 14
	group := resource(rtGroupIcon, 1)
	sizes := []int{16, 24, 32, 48, 64, 128, 256}
	if n := int(le.Uint16(group[4:])); n != len(sizes) {
		t.Fatalf("%d images, want %d", n, len(sizes))
	}
	for i, want := range sizes {
		e := group[6+14*i:]
		dim := int(e[0])
		if dim == 0 {
			dim = 256
		}
		img := resource(rtIcon, uint32(le.Uint16(e[12:])))
		if dim != want || int(le.Uint32(e[8:])) != len(img) {
			t.Errorf("image %d: %d px and %d bytes in the group, want %d px and %d bytes", i, dim, le.Uint32(e[8:]), want, len(img))
		}
		cfg, err := png.DecodeConfig(bytes.NewReader(img))
		if err != nil || cfg.Width != want || cfg.Height != want {
			t.Errorf("image %d: %dx%d PNG (%v), want %dx%d", i, cfg.Width, cfg.Height, err, want, want)
		}
	}
}
