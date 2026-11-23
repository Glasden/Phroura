package helper

import (
	"bytes"
	"errors"
	"os"
	"path"
	"strings"

	"phroura/internal/proto"
)

const setupPathBegin = "# >>> phroura >>>"
const setupPathEnd = "# <<< phroura <<<"
const setupPathBlock = setupPathBegin + "\nexport PATH=\"$HOME/.phroura/bin:$PATH\"\n" + setupPathEnd

// Markers must occupy complete lines. PATH deliberately permits no indentation.
func setupMarkers(old []byte, beginMarker, endMarker string, strict bool) (begin, end int, err error) {
	begin, end = -1, -1
	offset := 0
	for _, line := range bytes.SplitAfter(old, []byte("\n")) {
		text := strings.TrimSuffix(strings.TrimSuffix(string(line), "\n"), "\r")
		marker := strings.TrimSpace(text)
		if strict {
			marker = text
		}
		if strings.Contains(text, beginMarker) && marker != beginMarker || strings.Contains(text, endMarker) && marker != endMarker {
			return -1, -1, errors.New(proto.SetupMessageInvalidTarget)
		}
		if marker == beginMarker {
			if begin >= 0 || end >= 0 {
				return -1, -1, errors.New(proto.SetupMessageInvalidTarget)
			}
			begin = offset + strings.Index(text, beginMarker)
		}
		if marker == endMarker {
			if begin < 0 || end >= 0 {
				return -1, -1, errors.New(proto.SetupMessageInvalidTarget)
			}
			end = offset + strings.Index(text, endMarker) + len(endMarker)
		}
		offset += len(line)
	}
	if (begin < 0) != (end < 0) {
		return -1, -1, errors.New(proto.SetupMessageInvalidTarget)
	}
	return
}
func setupBlockPlan(old []byte, beginMarker, endMarker, block string, gap, strict, remove bool) ([]byte, []proto.SetupChange, error) {
	begin, end, err := setupMarkers(old, beginMarker, endMarker, strict)
	if err != nil {
		return nil, nil, err
	}
	if !remove && begin >= 0 && string(old[begin:end]) == strings.ReplaceAll(block, "\n", setupNewline(old)) {
		return old, nil, nil
	}
	next, changes := setupSpliceBlock(old, begin, end, block, block, gap, remove)
	return next, changes, nil
}

// begin and end delimit the markers, excluding the final line ending.
func setupSpliceBlock(old []byte, begin, end int, block, content string, gap, remove bool) ([]byte, []proto.SetupChange) {
	nl := setupNewline(old)
	written := strings.ReplaceAll(content, "\n", nl)
	if remove {
		if begin < 0 {
			return old, nil
		}
		start := bytes.LastIndexByte(old[:begin], '\n') + 1
		stop := end
		if i := bytes.IndexByte(old[end:], '\n'); i >= 0 {
			stop = end + i + 1
		} else {
			stop = len(old)
		}
		ch := proto.SetupChange{Op: proto.SetupOpDelete, Line: setupLine(old, start), Lines: setupLines(old[start:stop])}
		contentEnd := stop
		if contentEnd > start && old[contentEnd-1] == '\n' {
			contentEnd--
			if contentEnd > start && old[contentEnd-1] == '\r' {
				contentEnd--
			}
		}
		if strings.ReplaceAll(string(old[start:contentEnd]), "\r\n", "\n") == block {
			ch.Text = block + "\n"
		}
		if gap && start > 0 {
			prev := bytes.LastIndexByte(old[:start-1], '\n') + 1
			if len(bytes.TrimSpace(old[prev:start])) == 0 {
				start = prev
				ch.Line--
				ch.Lines++
			}
		}
		return append(bytes.Clone(old[:start]), old[stop:]...), []proto.SetupChange{ch}
	}
	if begin >= 0 {
		next := append(bytes.Clone(old[:begin]), written...)
		next = append(next, old[end:]...)
		ch := proto.SetupChange{Op: proto.SetupOpReplace, Line: setupLine(old, begin), Lines: setupLine(old, end-1) - setupLine(old, begin) + 1, Text: block + "\n"}
		return next, []proto.SetupChange{ch}
	}
	next := bytes.Clone(old)
	if len(next) > 0 {
		if next[len(next)-1] != '\n' {
			next = append(next, nl...)
		}
		if gap {
			next = append(next, nl...)
		}
	}
	next = append(next, written...)
	next = append(next, nl...)
	return next, []proto.SetupChange{{Op: proto.SetupOpInsert, Line: setupLines(old) + 1, Text: block + "\n"}}
}
func setupDocsPlan(old []byte, remove bool) ([]byte, []proto.SetupChange, error) {
	return setupBlockPlan(old, setupBegin, setupEnd, setupBegin+"\n"+string(setupAgents)+setupEnd, true, false, remove)
}
func setupPathPlan(old []byte, remove bool) ([]byte, []proto.SetupChange, error) {
	return setupBlockPlan(old, setupPathBegin, setupPathEnd, setupPathBlock, false, true, remove)
}
func setupTmuxPlan(old []byte, remove bool) ([]byte, []proto.SetupChange, error) {
	return setupBlockPlan(old, tmuxSetupBegin, tmuxSetupEnd, tmuxSetupBlock(), true, false, remove)
}
func setupNotifyLine(helper string) string {
	return "notify = [" + string(setupJSONEncode(helper)) + `, "hook", "codex"]` + "\n"
}
func setupNotifyPlan(old []byte, helper string, remove bool) ([]byte, []proto.SetupChange, error) {
	if !remove {
		next, offset, err := setupCodexNotifyAt(old, helper)
		if err != nil {
			return nil, nil, err
		}
		if bytes.Equal(old, next) {
			return old, nil, nil
		}
		lineNumber := setupLines(old) + 1
		if offset < len(old) {
			lineNumber = setupLine(old, offset)
		}
		return next, []proto.SetupChange{{Op: proto.SetupOpInsert, Line: lineNumber, Text: setupNotifyLine(helper)}}, nil
	}
	state := setupTOMLState{}
	top, found := true, false
	start, removeStart, removeEnd := -1, -1, -1
	comment := false
	var text strings.Builder
	var change *proto.SetupChange
	offset := 0
	if bytes.HasPrefix(old, utf8BOM) {
		offset = len(utf8BOM)
	}
	for offset < len(old) {
		end := len(old)
		if i := bytes.IndexByte(old[offset:], '\n'); i >= 0 {
			end = offset + i + 1
		}
		line := string(old[offset:end])
		trim := strings.TrimSpace(line)
		if state.clear() {
			if strings.HasPrefix(trim, "[") {
				top = false
			}
			if top {
				key, rest, ok := setupTOMLKey(trim)
				if ok && len(key) == 1 && key[0] == "notify" && strings.HasPrefix(rest, "=") {
					if found {
						return nil, nil, errors.New(proto.SetupMessageInvalidTarget)
					}
					found = true
					start = offset
					text.Reset()
					comment = false
				}
			}
		}
		clean, err := state.line(line)
		if err != nil {
			return nil, nil, errors.New(proto.SetupMessageInvalidTarget)
		}
		if start >= 0 {
			comment = comment || clean != line
			text.WriteString(clean)
			text.WriteByte('\n')
			if state.clear() {
				parts := setupNotifyArray.FindStringSubmatch(text.String())
				ours := len(parts) == 4
				if ours {
					for i, want := range []string{helper, "hook", "codex"} {
						v, e := setupTOMLString(parts[i+1])
						ours = ours && e == nil && v == want
					}
				}
				if ours {
					ch := proto.SetupChange{Op: proto.SetupOpDelete, Line: setupLine(old, start), Lines: setupLines(old[start:end]), Text: setupNotifyLine(helper)}
					if comment {
						ch.Op = proto.SetupOpKeep
						ch.Reason = proto.SetupKeepModified
						ch.Text = ""
					}
					change = &ch
					removeStart, removeEnd = start, end
				}
				start = -1
			}
		}
		offset = end
	}
	if !state.clear() {
		return nil, nil, errors.New(proto.SetupMessageInvalidTarget)
	}
	if change == nil {
		return old, nil, nil
	}
	if change.Op == proto.SetupOpKeep {
		return old, []proto.SetupChange{*change}, nil
	}
	return append(bytes.Clone(old[:removeStart]), old[removeEnd:]...), []proto.SetupChange{*change}, nil
}

func setupPlanFile(old []byte, target setupTarget, remove bool) ([]byte, []proto.SetupChange, error) {
	if target.Plan != nil {
		return target.Plan(old, remove)
	}
	if remove {
		if !target.DeleteFile {
			return old, nil, nil
		}
		if target.Kind == proto.SetupRules && !codexRulesManaged(old) {
			return old, nil, nil
		}
		if target.Name == "extensions/phroura.ts" {
			marker, _, _ := bytes.Cut(piExtensionTemplate, []byte("\n"))
			first, _, _ := bytes.Cut(old, []byte("\n"))
			first = bytes.TrimSuffix(first, []byte("\r"))
			if !bytes.Equal(first, marker) {
				return old, nil, nil
			}
		}
		if target.Name == openCodePluginPath {
			if _, err := setupOpenCodePlugin(old); err != nil {
				return old, nil, nil
			}
		}
		ch := proto.SetupChange{Op: proto.SetupOpRemove, Lines: setupLines(old)}
		current := setupSkill
		if target.Name == "extensions/phroura.ts" {
			current = piExtension()
		}
		if target.Kind == proto.SetupRules {
			current = codexRules()
		}
		if target.Name == openCodePluginPath {
			current = openCodeTUIPlugin
		}
		if bytes.Equal(bytes.ReplaceAll(old, []byte("\r\n"), []byte("\n")), current) {
			ch.Text = string(current)
		}
		return nil, []proto.SetupChange{ch}, nil
	}
	next, err := target.Transform(old)
	if target.DeleteFile && err == nil {
		next = bytes.ReplaceAll(next, []byte("\n"), []byte(setupNewline(old)))
	}
	if err != nil {
		return nil, nil, err
	}
	if bytes.Equal(old, next) {
		return old, nil, nil
	}
	return next, []proto.SetupChange{{Op: proto.SetupOpReplace, Lines: setupLines(old), Text: strings.ReplaceAll(string(next), "\r\n", "\n")}}, nil
}

func setupMkdirs(name string) []proto.SetupChange {
	var dirs []string
	for dir := path.Dir(name); ; dir = path.Dir(dir) {
		if _, err := os.Stat(dir); err == nil || !os.IsNotExist(err) {
			break
		}
		dirs = append(dirs, dir)
	}
	var out []proto.SetupChange
	for i := len(dirs) - 1; i >= 0; i-- {
		out = append(out, proto.SetupChange{Op: proto.SetupOpMkdir, Path: dirs[i]})
	}
	return out
}
func setupRmdirs(name, relative string, boundary string) []proto.SetupChange {
	var out []proto.SetupChange
	root := setupConfigRoot(name, relative)
	child := path.Base(name)
	for dir, rel := path.Dir(name), path.Dir(relative); rel != "."; dir, rel = path.Dir(dir), path.Dir(rel) {
		if dir == boundary || !setupRealSubdir(root, dir) {
			break
		}
		entries, err := os.ReadDir(dir)
		if err != nil || len(entries) != 1 || entries[0].Name() != child {
			break
		}
		out = append(out, proto.SetupChange{Op: proto.SetupOpRmdir, Path: dir})
		child = path.Base(dir)
	}
	return out
}

// The configuration root itself may be a link. Every component below it must
// be a real directory, including ancestors of a candidate cleanup directory.
func setupConfigRoot(name, relative string) string {
	for range strings.Split(relative, "/") {
		name = path.Dir(name)
	}
	return name
}
func setupRealSubdir(root, dir string) bool {
	prefix := strings.TrimSuffix(root, "/") + "/"
	if dir == root || !strings.HasPrefix(dir, prefix) {
		return false
	}
	info, err := os.Stat(root)
	if err != nil || !info.IsDir() {
		return false
	}
	current := root
	for _, part := range strings.Split(strings.TrimPrefix(dir, prefix), "/") {
		if part == "" || part == "." || part == ".." {
			return false
		}
		current = path.Join(current, part)
		info, err = os.Lstat(current)
		if err != nil || !info.IsDir() || info.Mode()&os.ModeSymlink != 0 {
			return false
		}
	}
	return true
}

func setupCleanupBoundary(agent, name, relative string) string {
	spec, _ := proto.LookupAgent(agent)
	return path.Join(setupConfigRoot(name, relative), spec.SetupRequiredDir)
}
