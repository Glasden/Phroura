package helper

import (
	"bytes"
	"path"
	"slices"
	"strings"
	"time"
	"unicode/utf8"

	"phroura/internal/proto"
)

const (
	codexKeysPlacement = setupConflict(proto.SetupMessageCodexKeysPlace)
	codexPrefixTaken   = setupConflict(proto.SetupMessageCodexKeysPrefix)
	codexKeysHeader    = "[tui.keymap.composer]"
)

var codexComposerPath = []string{"tui", "keymap", "composer"}

type codexKeyAction struct{ name, fallback, chord string }

var codexKeyActions = [2]codexKeyAction{
	{"submit", proto.CodexSubmitDefault, proto.CodexSubmitKey},
	{"queue", proto.CodexQueueDefault, proto.CodexQueueKey},
}

func (a codexKeyAction) suffix() string { return `, "` + a.chord + `"` }

func (a codexKeyAction) line(depth int) string {
	name := a.name
	if depth < len(codexComposerPath) {
		name = strings.Join(codexComposerPath[depth:], ".") + "." + name
	}
	return name + ` = ["` + a.fallback + `"` + a.suffix() + "]\n"
}

type codexKeysTable struct {
	start, end, insert int
}

type codexTOMLStatement struct {
	start, end         int
	key                []string
	header             string
	clean              string
	comment, multiline bool
}

type codexKeyValue struct {
	codexTOMLStatement
	values []string
	// Closing bracket and final comma offsets are relative to the start
	// of the line, with comments removed and all other bytes preserved.
	close, comma int
}

type codexKeys struct {
	tables                                            [3]*codexKeysTable
	values                                            [2]*codexKeyValue
	dottedComposer, placementConflict, prefixConflict bool
	withdrawConflict, escapeConflict                  bool
}

const codexTOMLWhitespace = " \t\r\n"

func readCodexKeys(data []byte) (codexKeys, error) {
	var cfg codexKeys
	if !utf8.Valid(data) {
		return cfg, errInvalidKeys
	}
	var current *codexKeysTable
	var table []string
	var pending *codexTOMLStatement
	var body strings.Builder
	state := setupTOMLState{}
	offset := len(data) - len(bytes.TrimPrefix(data, utf8BOM))
	for part := range bytes.SplitAfterSeq(data[offset:], []byte("\n")) {
		if len(part) == 0 {
			break
		}
		line := string(part)
		end := offset + len(part)
		clean, err := state.line(line)
		if err != nil {
			return cfg, errInvalidKeys
		}
		if pending != nil {
			pending.multiline = true
		}
		if pending == nil && trimCodexTOMLLine(clean) != "" {
			statement, ok := codexKeysStatement(clean, offset, table)
			if !ok {
				return cfg, errInvalidKeys
			}
			pending = &statement
			if statement.header != "" {
				if current != nil {
					current.end = offset
				}
				current = nil
				table = statement.key
				if statement.header == "[" && len(table) <= len(codexComposerPath) && slices.Equal(table, codexComposerPath[:len(table)]) {
					if cfg.tables[len(table)-1] != nil {
						return cfg, errInvalidKeys
					}
					current = &codexKeysTable{start: offset, end: len(data), insert: end}
					cfg.tables[len(table)-1] = current
				}
			}
		}
		// Insertion follows the last nonblank physical line, including
		// a comment or the closing line of a multiline value.
		if current != nil && trimCodexTOMLLine(line) != "" {
			current.insert = end
		}
		if pending != nil {
			body.WriteString(clean)
			pending.comment = pending.comment || clean != line
			if state.clear() {
				pending.end, pending.clean = end, body.String()
				if err := cfg.note(*pending, len(table)); err != nil {
					return cfg, err
				}
				pending = nil
				body.Reset()
			}
		}
		offset = end
	}
	if !state.clear() {
		return cfg, errInvalidKeys
	}
	return cfg, nil
}

func trimCodexTOMLLine(text string) string {
	return strings.TrimLeft(strings.TrimRight(text, codexTOMLWhitespace), " \t")
}

func codexKeysStatement(clean string, offset int, table []string) (codexTOMLStatement, bool) {
	stmt := codexTOMLStatement{start: offset}
	text := trimCodexTOMLLine(clean)
	if strings.HasPrefix(text, "[") {
		opener, closer := "[", "]"
		if strings.HasPrefix(text, "[[") {
			opener, closer = "[[", "]]"
		}
		key, rest, ok := setupTOMLKey(text[len(opener):])
		stmt.key, stmt.header = key, opener
		return stmt, ok && rest == closer
	}
	key, rest, ok := setupTOMLKey(text)
	stmt.key = append(slices.Clone(table), key...)
	return stmt, ok && strings.HasPrefix(rest, "=") && strings.Trim(rest[1:], codexTOMLWhitespace) != ""
}

func (cfg *codexKeys) note(stmt codexTOMLStatement, tableDepth int) error {
	key := stmt.key
	// Assignments to any ancestor, and array tables there, prevent
	// placing a normal composer setting.
	if len(key) <= len(codexComposerPath) && slices.Equal(key, codexComposerPath[:len(key)]) {
		cfg.placementConflict = cfg.placementConflict || stmt.header != "["
	}
	if len(key) < 2 || !slices.Equal(key[:2], codexComposerPath[:2]) {
		return nil
	}
	if stmt.header == "" && tableDepth == 0 && len(key) > 3 && slices.Equal(key[:3], codexComposerPath) {
		cfg.dottedComposer = true
	}
	i := -1
	if len(key) >= 4 && slices.Equal(key[:3], codexComposerPath) {
		i = slices.IndexFunc(codexKeyActions[:], func(a codexKeyAction) bool { return a.name == key[3] })
	}
	if i >= 0 && (stmt.header != "" || len(key) != 4) {
		cfg.placementConflict = true
		return nil
	}
	if stmt.header != "" {
		return nil
	}
	_, rest, ok := setupTOMLKey(stmt.clean)
	if !ok || !strings.HasPrefix(rest, "=") {
		return errInvalidKeys
	}
	value := rest[1:]
	for binding := range codexKeyBindings(value) {
		keys := strings.Fields(strings.ToLower(binding))
		if i < 0 && len(keys) > 0 && keys[0] == "ctrl-x" {
			cfg.prefixConflict = true
		}
		for _, key := range keys {
			switch key {
			case "shift-left", "ctrl-u", "backspace":
				cfg.withdrawConflict = true
			case "esc", "escape":
				cfg.escapeConflict = true
			}
		}
	}
	if i < 0 {
		return nil
	}
	if cfg.values[i] != nil {
		return errInvalidKeys
	}
	entry := &codexKeyValue{codexTOMLStatement: stmt}
	cfg.values[i] = entry
	if stmt.multiline {
		cfg.placementConflict = true
		return nil
	}
	begin := len(stmt.clean) - len(value)
	values, close, comma, ok := codexKeyArray(value)
	if !ok {
		cfg.placementConflict = true
		return nil
	}
	entry.values, entry.close, entry.comma = values, begin+close, begin+comma
	for _, key := range values {
		if codexComposerKeyConflicts(key, i) {
			cfg.prefixConflict = true
		}
	}
	return nil
}

// Read a single-line nonempty array of strings, retaining splice positions.
func codexKeyArray(value string) (values []string, close, comma int, ok bool) {
	at := 0
	skip := func() {
		at = len(value) - len(strings.TrimLeft(value[at:], " \t"))
	}
	skip()
	if at == len(value) || value[at] != '[' {
		return
	}
	at++
	for {
		skip()
		quoted := codexQuotedKey(value[at:])
		if quoted == "" {
			return
		}
		key, valid := setupTOMLStringValue(quoted)
		if !valid {
			return
		}
		values = append(values, key)
		at += len(quoted)
		skip()
		if at == len(value) || value[at] != ',' && value[at] != ']' {
			return
		}
		if value[at] == ']' {
			close = at
			ok = strings.Trim(value[at+1:], codexTOMLWhitespace) == ""
			return
		}
		comma = at
		at++
	}
}

func codexQuotedKey(text string) string {
	if strings.HasPrefix(text, "'") {
		if end := strings.IndexByte(text[1:], '\''); end >= 0 {
			return text[:end+2]
		}
		return ""
	}
	return setupTOMLBasic.FindString(text)
}

// Keymap actions use strings or arrays of strings. Scan their values rather
// than comments or quoted TOML keys, including values split across lines.
func codexKeyBindings(value string) func(func(string) bool) {
	return func(yield func(string) bool) {
		for {
			at := strings.IndexAny(value, "\"'")
			if at < 0 {
				return
			}
			value = value[at:]
			quoted := codexQuotedKey(value)
			if quoted == "" {
				value = value[1:]
				continue
			}
			key, valid := setupTOMLStringValue(quoted)
			value = value[len(quoted):]
			follows := strings.TrimLeft(value, codexTOMLWhitespace)
			if valid && !strings.HasPrefix(follows, "=") && !strings.HasPrefix(follows, ".") && !yield(key) {
				return
			}
		}
	}
}

// Within submit and queue an unrelated chord may safely share ctrl-x.
// A binding to the prefix itself or to either reserved sequence blocks setup.
func codexComposerKeyConflicts(key string, index int) bool {
	if key == codexKeyActions[index].chord {
		return false
	}
	normalized := strings.Join(strings.Fields(strings.ToLower(key)), " ")
	if normalized == "ctrl-x" {
		return true
	}
	for _, a := range codexKeyActions {
		if normalized == a.chord || strings.HasPrefix(normalized, a.chord+" ") {
			return true
		}
	}
	return false
}

func (cfg codexKeys) ready() bool {
	if cfg.placementConflict || cfg.prefixConflict {
		return false
	}
	for i, a := range codexKeyActions {
		if cfg.values[i] == nil || !slices.Contains(cfg.values[i].values, a.chord) {
			return false
		}
	}
	return true
}

func setupCodexKeys(old []byte, remove bool) ([]byte, []proto.SetupChange, error) {
	cfg, err := readCodexKeys(old)
	if err != nil {
		return nil, nil, err
	}
	if remove {
		return removeCodexKeys(old, cfg)
	}
	if cfg.placementConflict {
		return nil, nil, codexKeysPlacement
	}
	if cfg.prefixConflict {
		return nil, nil, codexPrefixTaken
	}
	if cfg.ready() {
		return old, nil, nil
	}
	var inserts []codexKeyAction
	var edits []setupEdit
	var changes []proto.SetupChange
	for i, a := range codexKeyActions {
		value := cfg.values[i]
		if value == nil {
			inserts = append(inserts, a)
		} else if !slices.Contains(value.values, a.chord) {
			close := value.start + value.close
			// Append at the end of the last element; preserve padding
			// before the closing bracket and any trailing comment.
			at := len(bytes.TrimRight(old[value.start:close], " \t")) + value.start
			edits = append(edits, setupEdit{at, at, []byte(a.suffix())})
			changes = append(changes, proto.SetupChange{Op: proto.SetupOpWrap, Line: setupLine(old, value.start), Suffix: a.suffix()})
		}
	}
	if len(inserts) != 0 {
		depth := len(cfg.tables)
		for depth > 0 && cfg.tables[depth-1] == nil {
			depth--
		}
		at, prefix, text := len(old), "", ""
		if depth > 0 {
			at = cfg.tables[depth-1].insert
		} else {
			if cfg.dottedComposer {
				return nil, nil, codexKeysPlacement
			}
			depth = len(codexComposerPath)
			text = codexKeysHeader + "\n"
			if len(bytes.TrimSpace(bytes.TrimPrefix(old, utf8BOM))) > 0 && !codexEndsInBlankLine(old) {
				prefix = "\n"
			}
		}
		for _, a := range inserts {
			text += a.line(depth)
		}
		if at > len(old)-len(bytes.TrimPrefix(old, utf8BOM)) && old[at-1] != '\n' {
			prefix = "\n" + prefix
		}
		written := strings.ReplaceAll(prefix+text, "\n", setupNewline(old))
		edits = append(edits, setupEdit{at, at, []byte(written)})
		line := setupLine(old, at)
		if at == len(old) {
			line = setupLines(old) + 1
			if bytes.Equal(old, utf8BOM) {
				line = 1
			}
		}
		changes = append(changes, proto.SetupChange{Op: proto.SetupOpInsert, Line: line, Text: text})
	}
	next := setupEdits(old, edits)
	parsed, err := readCodexKeys(next)
	if err != nil || !parsed.ready() {
		return nil, nil, errInvalidKeys
	}
	sortCodexKeyChanges(changes)
	return next, changes, nil
}

func codexEndsInBlankLine(old []byte) bool {
	last := bytes.TrimSuffix(old, []byte("\n"))
	at := bytes.LastIndexByte(last, '\n')
	return at >= 0 && len(bytes.TrimSpace(last[at+1:])) == 0
}

func removeCodexKeys(old []byte, cfg codexKeys) ([]byte, []proto.SetupChange, error) {
	var edits []setupEdit
	var changes []proto.SetupChange
	for i, a := range codexKeyActions {
		value := cfg.values[i]
		if value == nil || len(value.values) < 2 || value.values[len(value.values)-1] != a.chord {
			continue
		}
		change := proto.SetupChange{Line: setupLine(old, value.start)}
		switch {
		case value.comment:
			change.Op, change.Lines, change.Reason = proto.SetupOpKeep, 1, proto.SetupKeepModified
		case len(value.values) == 2 && value.values[0] == a.fallback:
			change.Op, change.Lines = proto.SetupOpDelete, 1
			line := strings.TrimSuffix(strings.TrimSuffix(string(old[value.start:value.end]), "\n"), "\r") + "\n"
			for depth := 1; depth <= len(codexComposerPath); depth++ {
				if line == a.line(depth) {
					change.Text = line
				}
			}
			edits = append(edits, setupEdit{value.start, value.end, nil})
		default:
			change.Op, change.Suffix = proto.SetupOpUnwrap, a.suffix()
			last := old[value.start+value.comma+1 : value.start+value.close]
			at := len(bytes.TrimRight(last, " \t")) + value.start + value.comma + 1
			edits = append(edits, setupEdit{value.start + value.comma, at, nil})
		}
		changes = append(changes, change)
	}
	table := cfg.tables[len(cfg.tables)-1]
	if table != nil && len(edits) != 0 {
		part := setupEdits(old[:table.end], editsWithin(edits, table.start, table.end))
		if first, after, ok := bytes.Cut(part[table.start:], []byte("\n")); ok && string(bytes.TrimSuffix(first, []byte("\r"))) == codexKeysHeader && len(bytes.TrimSpace(after)) == 0 {
			end := table.start + len(first) + 1
			edits = append(edits, setupEdit{table.start, end, nil})
			changes = append(changes, proto.SetupChange{Op: proto.SetupOpDelete, Line: setupLine(old, table.start), Lines: 1, Text: codexKeysHeader + "\n"})
			if table.end == len(old) && table.start > 0 && old[table.start-1] == '\n' {
				start := bytes.LastIndexByte(old[:table.start-1], '\n') + 1
				if len(bytes.Trim(old[start:table.start], codexTOMLWhitespace)) == 0 {
					edits = append(edits, setupEdit{start, table.start, nil})
					line := strings.TrimSuffix(strings.TrimSuffix(string(old[start:table.start]), "\n"), "\r") + "\n"
					changes = append(changes, proto.SetupChange{Op: proto.SetupOpDelete, Line: setupLine(old, start), Lines: 1, Text: line})
				}
			}
		}
	}
	if len(edits) == 0 {
		return old, changes, nil
	}
	next := setupEdits(old, edits)
	if _, err := readCodexKeys(next); err != nil {
		return nil, nil, err
	}
	sortCodexKeyChanges(changes)
	return next, changes, nil
}

func editsWithin(edits []setupEdit, start, end int) []setupEdit {
	var selected []setupEdit
	for _, edit := range edits {
		if edit.start >= start && edit.end <= end {
			selected = append(selected, edit)
		}
	}
	return selected
}

func sortCodexKeyChanges(changes []proto.SetupChange) {
	slices.SortStableFunc(changes, func(a, b proto.SetupChange) int { return a.Line - b.Line })
}

func (a codexAgent) ReadSteerConfig(env Env, cache *steerConfigCache, name string, pid int) agentSteerState {
	entry := cache.read(name, a.Kind(), steerConfigSource{
		resolvePath:     true,
		missingDefaults: true,
		parse: func(data []byte) agentSteerState {
			state := agentSteerState{Steer: proto.SteerSetup}
			if cfg, err := readCodexKeys(data); err == nil {
				state.SendNow, state.Withdraw = !cfg.escapeConflict, !cfg.withdrawConflict
				if cfg.ready() {
					state.Steer = proto.SteerReady
				}
			}
			return state
		},
	})
	if entry.state.Steer == proto.SteerReady {
		home, err := env.homeDir()
		if err == nil && path.IsAbs(home) && env.Getuid != nil {
			at := cache.codexSteerTimestamp(home, entry.real, env)
			if !at.IsZero() {
				start, ok := steerProcessStartedAt(env, pid)
				if !ok {
					entry.state.Steer = proto.SteerSetup
				} else if start.Before(at) {
					entry.state.Steer = proto.SteerRestart
				}
			}
		}
	}
	return entry.state
}

func finishCodexKeysSetup(home, mode string, result proto.SetupTarget, now func() time.Time) {
	switch {
	case mode == proto.SetupApply && result.Changed && result.Status == proto.SetupOK:
		updateSteerRecord(home, setupRealFile(result.Path), now().UTC().Format(time.RFC3339))
	case mode == proto.SetupRemove && (result.Status == proto.SetupOK || result.Status == proto.SetupSkipped):
		updateSteerRecord(home, setupKeysRealPath(result.Path), "")
	}
}
