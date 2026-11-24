package helper

import (
	"bytes"
	"encoding/json"
	"strconv"

	"phroura/internal/proto"
)

func (agyAgent) ChatStep(line []byte) (step int64, user, ok bool) {
	if len(line) > proto.MaxChatLineBytes {
		return 0, false, false
	}
	// agy writes these three keys first. Avoid unmarshaling the body on
	// the initial index pass, which visits even records outside the page.
	header := line[:min(len(line), 128)]
	if fields, found := bytes.CutPrefix(header, []byte(`{"step_index":`)); found {
		raw, rest, _ := bytes.Cut(fields, []byte(`,"source":"`))
		if chatNonnegativeInteger(raw) {
			_, rest, found := bytes.Cut(rest, []byte(`"`))
			if kind, hasType := bytes.CutPrefix(rest, []byte(`,"type":"`)); found && hasType {
				value, _, closed := bytes.Cut(kind, []byte(`"`))
				if closed && !bytes.ContainsRune(value, '\\') {
					step, err := strconv.ParseInt(string(raw), 10, 64)
					if err == nil && json.Valid(line) {
						return step, bytes.Equal(value, []byte("USER_INPUT")), true
					}
				}
			}
		}
	}
	// Keys exactly as agy writes them: a struct would take STEP_INDEX too.
	var record map[string]json.RawMessage
	if json.Unmarshal(line, &record) != nil || !chatNonnegativeInteger(record["step_index"]) {
		return 0, false, false
	}
	step, err := strconv.ParseInt(string(bytes.TrimSpace(record["step_index"])), 10, 64)
	var kind string
	_ = json.Unmarshal(record["type"], &kind)
	return step, kind == "USER_INPUT", err == nil
}
