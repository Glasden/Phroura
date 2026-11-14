package textsafe

import (
	"encoding/json"
	"os"
	"testing"
)

// The same file is read by mobile/core/test/textsafe_test.dart. inputUtf8 keeps
// the original invalid UTF-8 bytes that JSON strings cannot represent.
type textVector struct {
	Name, Input, Line, Block, Want string
	InputUTF8                      []byte `json:"inputUtf8"`
	Max                            int
	Runes                          []rune
	Hidden                         []Hidden
}

func (v textVector) source() string {
	if v.InputUTF8 != nil {
		return string(v.InputUTF8)
	}
	return v.Input
}

type textVectors struct {
	Clean, Truncate, MiddlePath, Limits, Code, Pasted, Reading []textVector
}

func sharedVectors(t *testing.T) textVectors {
	t.Helper()
	data, err := os.ReadFile("testdata/vectors.json")
	if err != nil {
		t.Fatal(err)
	}
	var vectors textVectors
	if err := json.Unmarshal(data, &vectors); err != nil {
		t.Fatal(err)
	}
	return vectors
}
