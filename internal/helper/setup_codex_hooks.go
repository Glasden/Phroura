package helper

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"unicode"
	"unicode/utf8"

	"phroura/internal/proto"
)

var setupCodexSafeHelper = regexp.MustCompile(`^[A-Za-z0-9_./+-]+$`)

func setupCodexCommand(helper string) string {
	if !setupCodexSafeHelper.MatchString(helper) {
		helper = "'" + strings.ReplaceAll(helper, "'", "'\\''") + "'"
	}
	return helper + " hook codex"
}

// setupCodexHookFile is Codex's hooks.json. The handler is frozen once
// released: any change to it voids the user's approval (ADR-0009).
func setupCodexHookFile(helper string) setupHookFile {
	command := setupCodexCommand(helper)
	quoted := setupJSONEncode(command)
	return setupHookFile{
		events: codexHookEvents, strict: true,
		owned: func(text string) bool { return strings.Contains(text, "phroura hook codex") || text == command },
		group: json.RawMessage(`{"hooks":[{"type":"command","command":` + string(quoted) + `,"timeout":3}]}`),
	}
}

func setupCodexHooks(old []byte, helper string) ([]byte, error) {
	if err := setupCodexJSONKeys(old); err != nil {
		return nil, err
	}
	return setupMergeHooks(old, setupCodexHookFile(helper))
}

// Unknown nested values stay raw, but duplicate keys still make JSON ambiguous.
func setupCodexJSONKeys(data []byte) error {
	data = bytes.TrimSpace(data)
	if len(data) == 0 {
		return errors.New(proto.SetupMessageInvalidTarget)
	}
	switch data[0] {
	case '{':
		object, err := setupReadObject(data)
		if err != nil {
			return err
		}
		for _, member := range object {
			if err := setupCodexJSONKeys(member.value); err != nil {
				return err
			}
		}
	case '[':
		var values []json.RawMessage
		if json.Unmarshal(data, &values) != nil {
			return errors.New(proto.SetupMessageInvalidTarget)
		}
		for _, value := range values {
			if err := setupCodexJSONKeys(value); err != nil {
				return err
			}
		}
	}
	return nil
}

var setupTOMLBasic = regexp.MustCompile(`^"(?:\\.|[^"\\])*"`)

// setupTOMLBasicString decodes a TOML basic string, quotes included, by
// TOML's escapes rather than Go's: \xHH is U+00HH, not a byte.
func setupTOMLBasicString(quoted string) (string, bool) {
	s := quoted[1 : len(quoted)-1]
	var b strings.Builder
	for i := 0; i < len(s); i++ {
		ch := s[i]
		if ch != '\\' {
			if ch < 0x20 && ch != '\t' || ch == 0x7f {
				return "", false
			}
			b.WriteByte(ch)
			continue
		}
		if i++; i == len(s) {
			return "", false
		}
		switch s[i] {
		case 'b':
			b.WriteByte('\b')
		case 't':
			b.WriteByte('\t')
		case 'n':
			b.WriteByte('\n')
		case 'f':
			b.WriteByte('\f')
		case 'r':
			b.WriteByte('\r')
		case 'e':
			b.WriteByte(0x1b)
		case '"', '\\':
			b.WriteByte(s[i])
		case 'x', 'u', 'U':
			n := map[byte]int{'x': 2, 'u': 4, 'U': 8}[s[i]]
			if i+n >= len(s) {
				return "", false
			}
			v, err := strconv.ParseUint(s[i+1:i+1+n], 16, 32)
			if err != nil || !utf8.ValidRune(rune(v)) {
				return "", false
			}
			b.WriteRune(rune(v))
			i += n
		default:
			return "", false
		}
	}
	return b.String(), true
}

// setupTOMLStringValue is the text of a single-line TOML string value.
func setupTOMLStringValue(value string) (string, bool) {
	switch {
	case len(value) >= 2 && value[0] == '\'' && strings.IndexByte(value[1:], '\'') == len(value)-2:
		return value[1 : len(value)-1], true
	case setupTOMLBasic.FindString(value) == value && value != "":
		return setupTOMLBasicString(value)
	}
	return "", false
}

// setupTOMLKey reads the key at the start of a line's clean text: its
// parts, bare or quoted, quotes decoded, and what follows it.
func setupTOMLKey(text string) (key []string, rest string, ok bool) {
	for {
		text = strings.TrimLeft(text, " \t")
		var part string
		switch {
		case strings.HasPrefix(text, `"`):
			quoted := setupTOMLBasic.FindString(text)
			if quoted == "" {
				return nil, "", false
			}
			if part, ok = setupTOMLBasicString(quoted); !ok {
				return nil, "", false
			}
			text = text[len(quoted):]
		case strings.HasPrefix(text, "'"):
			end := strings.IndexByte(text[1:], '\'')
			if end < 0 {
				return nil, "", false
			}
			part, text = text[1:end+1], text[end+2:]
		default:
			n := strings.IndexFunc(text, func(r rune) bool {
				return !(r >= 'A' && r <= 'Z' || r >= 'a' && r <= 'z' || r >= '0' && r <= '9' || r == '_' || r == '-')
			})
			if n < 0 {
				n = len(text)
			}
			if n == 0 {
				return nil, "", false
			}
			part, text = text[:n], text[n:]
		}
		key = append(key, part)
		text = strings.TrimLeft(text, " \t")
		if !strings.HasPrefix(text, ".") {
			return key, text, true
		}
		text = text[1:]
	}
}

// setupCodexConfig is what config.toml says of Codex's hooks. Settings in
// a form Codex does not write itself, as an inline table, are opaque: they
// may turn hooks off, so they leave approval unknown.
type setupCodexConfig struct {
	off    bool // [features] turns hooks off
	opaque bool
	trust  map[string]setupCodexTrust // by Codex's key of a handler
}

type setupCodexTrust struct{ hash, disabled, opaque bool }

// setupCodexReadConfig reads config.toml line by line, keys normalized,
// strings and multiline values skipped. It is no TOML decoder: a line it
// cannot read is an error, so that approval stays unknown.
func setupCodexReadConfig(data []byte) (setupCodexConfig, error) {
	c := setupCodexConfig{trust: map[string]setupCodexTrust{}}
	unreadable := errors.New(proto.SetupMessageInvalidTarget)
	state := setupTOMLState{}
	var table []string
	for _, line := range strings.Split(string(bytes.TrimPrefix(data, utf8BOM)), "\n") {
		clear := state.clear()
		clean, err := state.line(line)
		if err != nil {
			return c, err
		}
		text := strings.TrimSpace(clean)
		if !clear || text == "" {
			continue
		}
		if strings.HasPrefix(text, "[") {
			opener, closer := "[", "]"
			if strings.HasPrefix(text, "[[") {
				opener, closer = "[[", "]]"
			}
			key, rest, ok := setupTOMLKey(text[len(opener):])
			if !ok || rest != closer {
				return c, unreadable
			}
			table = key
			c.note(key, opener, "")
		} else {
			key, rest, ok := setupTOMLKey(text)
			if !ok || !strings.HasPrefix(rest, "=") {
				return c, unreadable
			}
			c.note(append(slices.Clone(table), key...), "", strings.TrimSpace(rest[1:]))
		}
		if c.off {
			return c, nil
		}
	}
	if !state.clear() {
		return c, unreadable
	}
	return c, nil
}

// note takes what a line sets at key: header is "[" or "[[" for a table
// header, "" for a key and its value's text. Each setting read is a
// boolean or a string, so a table, inline or not, at or under one is
// opaque; so is a table holding them given other than by a plain header,
// as Codex writes it. Inline hooks such as [[hooks.Stop]] are Codex's own
// and do not matter.
func (c *setupCodexConfig) note(key []string, header, value string) {
	depth := 4 // hooks.state.<key>.<setting>
	if key[0] == "features" {
		depth = 2
	}
	leaf := header == "" && len(key) == depth
	switch {
	case key[0] == "features" && len(key) == 1, key[0] == "hooks" && (len(key) == 1 || key[1] == "state" && len(key) == 2):
		c.opaque = c.opaque || header != "["
	case key[0] == "features" && (key[1] == "hooks" || key[1] == "codex_hooks"):
		c.off = c.off || leaf && value == "false"
		c.opaque = c.opaque || !leaf || value != "false" && value != "true"
	case key[0] != "hooks" || key[1] != "state":
	case len(key) == 3:
		c.mark(key[2], func(t *setupCodexTrust) { t.opaque = t.opaque || header != "[" })
	case key[3] == "trusted_hash":
		hash, ok := setupTOMLStringValue(value)
		c.mark(key[2], func(t *setupCodexTrust) {
			t.hash = t.hash || leaf && ok && hash != ""
			t.opaque = t.opaque || !leaf || !ok
		})
	case key[3] == "enabled":
		c.mark(key[2], func(t *setupCodexTrust) {
			t.disabled = t.disabled || leaf && value == "false"
			t.opaque = t.opaque || !leaf || value != "false" && value != "true"
		})
	}
}

func (c *setupCodexConfig) mark(key string, f func(*setupCodexTrust)) {
	t := c.trust[key]
	f(&t)
	c.trust[key] = t
}

// setupCodexApproval tells whether Codex runs the Phroura handlers in
// next, the hooks.json about to be written over old, from config.toml
// alone: it never computes Codex's hash, so it fails closed.
func setupCodexApproval(dir, helper string, old, next []byte) (string, string) {
	const unknown = proto.SetupMessageCodexUnknown
	const approve = proto.SetupMessageCodexApprove
	f, err := openRegularFile(path.Join(dir, "config.toml"))
	if os.IsNotExist(err) {
		return proto.SetupUntrusted, approve
	}
	if errors.Is(err, errNotRegularFile) {
		return proto.SetupError, proto.SetupMessageNotRegular
	}
	if err != nil {
		return proto.SetupUntrusted, unknown
	}
	data, err := io.ReadAll(io.LimitReader(f, (1<<20)+1))
	f.Close()
	if err != nil || len(data) > 1<<20 {
		return proto.SetupUntrusted, unknown
	}
	config, err := setupCodexReadConfig(data)
	if config.off {
		return proto.SetupConflict, proto.SetupMessageCodexHooksOff
	}
	if err != nil || config.opaque {
		return proto.SetupUntrusted, unknown
	}
	// /proc resolves directory symlinks without resolving hooks.json itself.
	d, err := openDirectory(dir)
	if err != nil {
		return proto.SetupUntrusted, unknown
	}
	realDir, err := os.Readlink(fmt.Sprintf("/proc/self/fd/%d", d.Fd()))
	d.Close()
	if err != nil || strings.ContainsAny(realDir, "\"\\'") || strings.ContainsFunc(realDir, unicode.IsControl) {
		return proto.SetupUntrusted, unknown
	}
	file := setupCodexHookFile(helper)
	before, err := setupCodexHandlers(old, file)
	if err != nil {
		return proto.SetupUntrusted, unknown
	}
	after, err := setupCodexHandlers(next, file)
	if err != nil {
		return proto.SetupUntrusted, unknown
	}
	missing := false
	for _, event := range codexHookEvents {
		at, ok := after[event.Name]
		if !ok {
			return proto.SetupUntrusted, unknown
		}
		var snake strings.Builder
		for i, ch := range event.Name {
			if i > 0 && unicode.IsUpper(ch) {
				snake.WriteByte('_')
			}
			snake.WriteRune(unicode.ToLower(ch))
		}
		trust := config.trust[fmt.Sprintf("%s:%s:%d:%d", path.Join(realDir, "hooks.json"), snake.String(), at[0], at[1])]
		if trust.opaque {
			return proto.SetupUntrusted, unknown
		}
		if trust.disabled {
			return proto.SetupUntrusted, proto.SetupMessageCodexOff
		}
		// A handler this write adds was approved by no one: the trust kept
		// at its place is a former handler's.
		had, ok := before[event.Name]
		missing = missing || !trust.hash || !ok || had != at
	}
	if missing {
		return proto.SetupUntrusted, approve
	}
	return "", ""
}

// setupCodexHandlers is where each event's Phroura handler sits in a
// hooks.json, as group and handler indices; events without one are left
// out.
func setupCodexHandlers(data []byte, file setupHookFile) (map[string][2]int, error) {
	root, err := setupReadObject(data)
	if err != nil {
		return nil, err
	}
	found := map[string][2]int{}
	if root.get("hooks") == nil {
		return found, nil
	}
	hooks, err := setupReadObject(root.get("hooks"))
	if err != nil {
		return nil, err
	}
	for _, event := range codexHookEvents {
		if hooks.get(event.Name) == nil {
			continue
		}
		_, group, handler, err := setupHookEntries(hooks.get(event.Name), file, event.Matcher)
		if err != nil {
			return nil, err
		}
		if group >= 0 {
			found[event.Name] = [2]int{group, handler}
		}
	}
	return found, nil
}
