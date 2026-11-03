package helper

import (
	"bytes"
	"io"
	"sort"
	"unicode/utf8"
)

type secretReplacement struct {
	value []byte
	name  string
}
type secretRedactor struct {
	w            io.Writer
	replacements []secretReplacement
	pending      []byte
}

func newSecretRedactor(w io.Writer, values map[string]string) *secretRedactor {
	r := &secretRedactor{w: w}
	for name, value := range values {
		if utf8.RuneCountInString(value) >= 6 {
			r.replacements = append(r.replacements, secretReplacement{[]byte(value), name})
		}
	}
	sort.Slice(r.replacements, func(i, j int) bool {
		a, b := r.replacements[i], r.replacements[j]
		if len(a.value) != len(b.value) {
			return len(a.value) > len(b.value)
		}
		return a.name < b.name
	})
	return r
}
func (r *secretRedactor) Write(b []byte) (int, error) {
	r.pending = append(r.pending, b...)
	if err := r.drain(false); err != nil {
		return 0, err
	}
	return len(b), nil
}
func (r *secretRedactor) drain(final bool) error {
	var output []byte
	consumed := 0
	for consumed < len(r.pending) {
		matched := false
		for _, replacement := range r.replacements {
			if bytes.HasPrefix(r.pending[consumed:], replacement.value) {
				output = append(output, []byte("[REDACTED:"+replacement.name+"]")...)
				consumed += len(replacement.value)
				matched = true
				break
			}
		}
		if !matched {
			// Keep only a trailing prefix that could become a secret on the next write.
			if !final {
				partial := false
				for _, replacement := range r.replacements {
					tail := r.pending[consumed:]
					if len(tail) < len(replacement.value) && bytes.HasPrefix(replacement.value, tail) {
						partial = true
						break
					}
				}
				if partial {
					break
				}
			}
			output = append(output, r.pending[consumed])
			consumed++
		}
	}
	copy(r.pending, r.pending[consumed:])
	clear(r.pending[len(r.pending)-consumed:])
	r.pending = r.pending[:len(r.pending)-consumed]
	if len(output) > 0 {
		n, err := r.w.Write(output)
		if err != nil {
			return err
		}
		if n != len(output) {
			return io.ErrShortWrite
		}
	}
	return nil
}
func (r *secretRedactor) Flush() error {
	err := r.drain(true)
	clear(r.pending)
	r.pending = nil
	for i := range r.replacements {
		clear(r.replacements[i].value)
	}
	r.replacements = nil
	return err
}
