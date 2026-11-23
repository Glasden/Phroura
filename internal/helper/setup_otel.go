package helper

import (
	"bytes"
	"encoding/json"
	"errors"
	"regexp"
	"strconv"
	"strings"
	"sync"
	"unicode/utf8"

	"phroura/internal/proto"
)

var errSetupOTel = errors.New(proto.SetupMessageInvalidTarget)

const statsOTelConfigLimit = 8 << 10

type setupOTelPlanner func(old []byte, remove bool, config proto.StatsOTelConfig, render func(string) string) ([]byte, []proto.SetupChange, error)

func setupOTelTarget(home, name string, missing []byte, plan setupOTelPlanner) setupTarget {
	// The two preview directions and the eventual writer share one snapshot.
	load := sync.OnceValues(func() (proto.StatsOTelConfig, error) { return setupOTelConfig(home, false) })
	return setupTarget{
		Kind: proto.SetupOTel, Name: name, Optional: true, Missing: missing,
		Plan: func(old []byte, remove bool) ([]byte, []proto.SetupChange, error) {
			config, err := load()
			if err != nil {
				return nil, nil, err
			}
			return plan(old, remove, config, func(text string) string { return text })
		},
		Transform: func(old []byte) ([]byte, error) {
			original, err := load()
			if err != nil {
				return nil, err
			}
			config, err := setupOTelConfig(home, original.Port == 0)
			if err != nil {
				return nil, err
			}
			if original.Port != 0 && config != original {
				return nil, errors.New(proto.SetupMessageTargetChanged)
			}
			next, _, err := plan(old, false, original, func(text string) string {
				return proto.RenderSetupOTel(text, config)
			})
			return next, err
		},
	}
}

const claudeOTelStaticKeys = 4 // followed by the endpoint and the authorization header

var (
	claudeOTelEndpoint = regexp.MustCompile(`^http://127\.0\.0\.1:[0-9]+/v1/logs$`)
	claudeOTelHeader   = regexp.MustCompile(`^Authorization=Bearer [A-Za-z0-9_-]{43}$`)
)

// Match the literals around each placeholder and consume the stored value in
// place. Only the write path renders a template containing the receiver token.
func setupOTelMatches(value, template string, config proto.StatsOTelConfig) bool {
	for _, field := range [...]struct{ placeholder, value string }{
		{proto.SetupOTelPortPlaceholder, strconv.Itoa(config.Port)},
		{proto.SetupOTelTokenPlaceholder, config.Token},
	} {
		prefix, suffix, hasField := strings.Cut(template, field.placeholder)
		if !hasField {
			continue
		}
		if config.Port == 0 || !strings.HasPrefix(value, prefix) {
			return false
		}
		var ok bool
		value, ok = strings.CutPrefix(value[len(prefix):], field.value)
		if !ok {
			return false
		}
		template = suffix
	}
	return value == template
}

func setupClaudeOTel(old []byte, remove bool, config proto.StatsOTelConfig, render func(string) string) ([]byte, []proto.SetupChange, error) {
	root, err := scanSetupJSON(old)
	if err != nil || root.kind != '{' || !root.unique(false) {
		return nil, nil, errSetupOTel
	}
	env := root.get("env")
	if env != nil && (env.kind != '{' || !env.unique(false)) {
		return nil, nil, errSetupOTel
	}
	spec := proto.ClaudeOTelEnv()
	var nodes [len(spec)]*jsonSpan
	var values [len(spec)]string
	var matched [len(spec)]bool
	known := make(map[string]bool, len(spec))
	matches, missing := 0, 0
	for i, e := range spec {
		known[e.Key] = true
		n := env.get(e.Key)
		nodes[i] = n
		if n == nil {
			missing++
			continue
		}
		if n.kind != '"' || json.Unmarshal(old[n.start:n.end], &values[i]) != nil {
			return nil, nil, errSetupOTel
		}
		if setupOTelMatches(values[i], e.Value, config) {
			matched[i] = true
			matches++
		}
	}
	if remove {
		var changes []proto.SetupChange
		deleted := make(map[*jsonSpan]bool)
		for i, e := range spec {
			if !matched[i] {
				continue
			}
			ch := setupJSONChange(old, nodes[i], "/env/"+e.Key, proto.SetupOpKeep)
			ch.Reason = proto.SetupKeepModified
			if matches == len(spec) {
				ch.Op, ch.Reason, ch.Text = proto.SetupOpDelete, "", string(setupJSONEncode(e.Value))
				deleted[nodes[i]] = true
			}
			changes = append(changes, ch)
		}
		if len(deleted) == 0 {
			return old, changes, nil
		}
		next := setupEdits(old, setupJSONDeleteEdits(env, deleted))
		var preserved setupObject
		for _, n := range env.children {
			if !deleted[n] {
				preserved = append(preserved, setupMember{key: n.key, value: old[n.start:n.end]})
			}
		}
		actual, err := setupReadObject(next)
		if err != nil || !setupJSONEqual(actual.get("env"), preserved.raw()) {
			return nil, nil, errSetupOTel
		}
		return next, changes, nil
	}

	conflict := setupConflict(proto.SetupMessageClaudeOTelConflict)
	if env != nil {
		for _, n := range env.children {
			if strings.HasPrefix(n.key, "OTEL_") && !known[n.key] {
				return nil, nil, conflict
			}
		}
	}
	if matches == len(spec) {
		return old, nil, nil
	}
	var edits []setupEdit
	var changes []proto.SetupChange
	switch {
	case matches+missing == len(spec):
		var inserts []setupJSONInsert
		if env == nil {
			var written, template setupObject
			for _, e := range spec {
				written.set(e.Key, setupJSONEncode(render(e.Value)))
				template.set(e.Key, setupJSONEncode(e.Value))
			}
			inserts = append(inserts, setupJSONInsert{key: "env", raw: written.raw()})
			changes = append(changes, proto.SetupChange{Op: proto.SetupOpInsert, Line: setupLine(old, setupJSONAppendOffset(root)), Pointer: "/env", Text: setupJSONText(template.raw())})
			env = root
		} else {
			line := setupLine(old, setupJSONAppendOffset(env))
			for i, e := range spec {
				if nodes[i] == nil {
					inserts = append(inserts, setupJSONInsert{key: e.Key, raw: setupJSONEncode(render(e.Value))})
					changes = append(changes, proto.SetupChange{Op: proto.SetupOpInsert, Line: line, Pointer: "/env/" + e.Key, Text: string(setupJSONEncode(e.Value))})
				}
			}
		}
		edits = append(edits, setupJSONAppend(old, env, inserts))
	case missing == 0 && matched[0] && matched[1] && matched[2] && matched[3] &&
		claudeOTelEndpoint.MatchString(values[4]) && claudeOTelHeader.MatchString(values[5]):
		for i, e := range spec[claudeOTelStaticKeys:] {
			n := nodes[i+claudeOTelStaticKeys]
			edits = append(edits, setupEdit{n.start, n.end, setupJSONEncode(render(e.Value))})
			ch := setupJSONChange(old, n, "/env/"+e.Key, proto.SetupOpReplace)
			ch.Text = string(setupJSONEncode(e.Value))
			changes = append(changes, ch)
		}
	default:
		return nil, nil, conflict
	}
	next := setupEdits(old, edits)
	if !json.Valid(next) {
		return nil, nil, errSetupOTel
	}
	return next, changes, nil
}

func setupCodexOTel(old []byte, remove bool, config proto.StatsOTelConfig, render func(string) string) ([]byte, []proto.SetupChange, error) {
	bom := bytes.HasPrefix(old, utf8BOM)
	data := bytes.TrimPrefix(old, utf8BOM)
	begin, end, conflict, err := scanCodexOTel(data)
	if err != nil {
		return nil, nil, err
	}
	if !remove && conflict {
		return nil, nil, setupConflict(proto.SetupMessageCodexOTelConflict)
	}
	block := strings.TrimSuffix(proto.CodexOTelBlock, "\n")
	current := begin >= 0 && setupOTelMatches(strings.ReplaceAll(string(data[begin:end]), "\r\n", "\n"), block, config)
	if !remove && current {
		return old, nil, nil
	}
	next, changes := setupSpliceBlock(data, begin, end, block, render(block), true, remove)
	if remove && len(changes) > 0 {
		changes[0].Text = ""
		if current {
			changes[0].Text = proto.CodexOTelBlock
		}
	}
	if bom {
		next = append(bytes.Clone(utf8BOM), next...)
	}
	return next, changes, nil
}

func scanCodexOTel(data []byte) (begin, end int, conflict bool, err error) {
	if !utf8.Valid(data) {
		return -1, -1, false, errSetupOTel
	}
	begin, end = -1, -1
	state := setupTOMLState{}
	var table []string
	offset := 0
	for part := range bytes.SplitAfterSeq(data, []byte("\n")) {
		lineStart := offset
		offset += len(part)
		line := string(part)
		// Managed content is replaced or removed as a unit. Its marker
		// lines still have to be unique and in order.
		inside := begin >= 0 && end < 0
		clear := state.clear()
		var clean string
		if !inside {
			clean, err = state.line(line)
			if err != nil {
				return
			}
		}
		comment := line[len(clean):]
		if clear && (strings.Contains(comment, proto.CodexOTelBegin) || strings.Contains(comment, proto.CodexOTelEnd)) {
			marker := strings.TrimSuffix(strings.TrimSuffix(line, "\n"), "\r")
			switch {
			case marker == proto.CodexOTelBegin && begin < 0:
				begin = lineStart
			case marker == proto.CodexOTelEnd && inside:
				end = lineStart + len(marker)
			default:
				err = errSetupOTel
				return
			}
			continue
		}
		if inside || !clear || trimCodexTOMLLine(clean) == "" {
			continue
		}
		statement, ok := codexKeysStatement(clean, lineStart, table)
		if !ok {
			err = errSetupOTel
			return
		}
		if statement.header != "" || len(table) == 0 {
			conflict = conflict || statement.key[0] == "otel"
		}
		if statement.header != "" {
			table = statement.key
		}
	}
	if !state.clear() || (begin < 0) != (end < 0) {
		err = errSetupOTel
	}
	return
}
