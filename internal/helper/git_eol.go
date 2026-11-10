package helper

import "strings"

// git config -z separates a key from its value with LF. A key without LF is
// boolean true; an explicitly empty value is false. The last occurrence wins.
func gitEOLConfig(out []byte) (autocrlf, eol string, ok bool) {
	if len(out) == 0 {
		return "", "", true
	}
	if out[len(out)-1] != 0 {
		return "", "", false
	}
	for _, entry := range strings.Split(string(out[:len(out)-1]), "\x00") {
		key, value, hasValue := strings.Cut(entry, "\n")
		if !hasValue {
			value = "true"
		}
		switch key {
		case "core.autocrlf":
			autocrlf = value
		case "core.eol":
			eol = value
		default:
			return "", "", false
		}
	}
	return autocrlf, eol, true
}

// Model convert_attrs/output_eol in Git's convert.c on Linux. AUTO may decline
// conversion based on the content or index; treating it as possible is safer
// than offering a discard hunk that can rewrite every line ending.
func gitWorktreeMayAddCR(text, crlf, eol, autocrlf, coreEOL string) bool {
	type action int
	const (
		undefined action = iota
		binary
		textual
		auto
		textInput
		textCRLF
		autoInput
		autoCRLF
	)
	attr := func(value string) action {
		switch value {
		case "set":
			return textual
		case "unset":
			return binary
		case "auto":
			return auto
		case "input":
			return textInput
		default:
			return undefined
		}
	}
	// Git accepts input case-insensitively, then parses boolean spellings.
	input := strings.EqualFold(autocrlf, "input")
	crlfConfig := true
	switch strings.ToLower(autocrlf) {
	case "", "false", "no", "off", "0", "input":
		crlfConfig = false
	}
	textEOLIsCRLF := crlfConfig || !input && strings.EqualFold(coreEOL, "crlf")
	a := attr(text)
	if a == undefined {
		a = attr(crlf)
	}
	if a != binary {
		switch eol {
		case "lf":
			if a == auto {
				a = autoInput
			} else {
				a = textInput
			}
		case "crlf":
			if a == auto {
				a = autoCRLF
			} else {
				a = textCRLF
			}
		}
	}
	if a == textual {
		if textEOLIsCRLF {
			a = textCRLF
		} else {
			a = textInput
		}
	}
	if a == undefined {
		switch {
		case input:
			a = autoInput
		case crlfConfig:
			a = autoCRLF
		default:
			a = binary
		}
	}
	return a == textCRLF || a == autoCRLF || a == auto && textEOLIsCRLF
}
