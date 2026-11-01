package helperbin

import (
	"bytes"
	"debug/elf"
	"testing"
)

func TestBuilds(t *testing.T) {
	builds := Builds()
	for arch, machine := range map[string]elf.Machine{"amd64": elf.EM_X86_64, "arm64": elf.EM_AARCH64} {
		t.Run(arch, func(t *testing.T) {
			b, ok := builds[arch]
			if !ok {
				t.Skip("helper build is absent")
			}
			f, err := elf.NewFile(bytes.NewReader(b))
			if err != nil {
				t.Fatal(err)
			}
			defer f.Close()
			if f.Machine != machine {
				t.Fatalf("machine %v, want %v", f.Machine, machine)
			}
			for _, p := range f.Progs {
				if p.Type == elf.PT_INTERP {
					t.Fatal("helper has a dynamic interpreter")
				}
			}
		})
	}
}
