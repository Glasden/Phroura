package helper

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"path"
	"strings"
	"unicode"

	"glaterm/internal/proto"
)

const tmuxSetupBegin = "# glaterm:begin"
const tmuxSetupEnd = "# glaterm:end"
const tmuxSetupLimit = 1 << 20

func tmuxSetupBlock() string {
	return tmuxSetupBegin + "\n# Managed by glaterm setup; this block is replaced on update.\n" + proto.TmuxRecommendedConfig() + "\n" + tmuxSetupEnd
}

// Offsets cover only the marker text, retaining indentation and the end
// marker's trailing whitespace/line ending outside the replacement.
func tmuxSetupMarkers(old []byte) (begin, end int, err error) {
	begin, end = -1, -1
	offset := 0
	for _, line := range bytes.SplitAfter(old, []byte("\n")) {
		text := strings.TrimSuffix(string(line), "\n")
		marker := strings.TrimSpace(text)
		if strings.Contains(text, tmuxSetupBegin) && marker != tmuxSetupBegin || strings.Contains(text, tmuxSetupEnd) && marker != tmuxSetupEnd {
			return -1, -1, errors.New("invalid markers")
		}
		if marker == tmuxSetupBegin {
			if begin >= 0 || end >= 0 {
				return -1, -1, errors.New("invalid markers")
			}
			begin = offset + strings.Index(text, tmuxSetupBegin)
		}
		if marker == tmuxSetupEnd {
			if begin < 0 || end >= 0 {
				return -1, -1, errors.New("invalid markers")
			}
			end = offset + strings.Index(text, tmuxSetupEnd) + len(tmuxSetupEnd)
		}
		offset += len(line)
	}
	if (begin < 0) != (end < 0) {
		return -1, -1, errors.New("invalid markers")
	}
	return
}

func tmuxSetupNext(old []byte, begin, end int) []byte {
	block := []byte(tmuxSetupBlock())
	if begin >= 0 {
		next := append(bytes.Clone(old[:begin]), block...)
		return append(next, old[end:]...)
	}
	next := bytes.Clone(old)
	if len(next) > 0 {
		if next[len(next)-1] != '\n' {
			next = append(next, '\n')
		}
		next = append(next, '\n')
	}
	return append(append(next, block...), '\n')
}

func tmuxCompatible(name, value string) bool {
	switch name {
	case "extended-keys":
		return value == "on" || value == "always"
	case "allow-passthrough":
		return value == "on" || value == "all"
	case "terminal-features":
		for _, item := range strings.FieldsFunc(value, func(r rune) bool { return r == '\n' || r == ' ' || r == '\t' }) {
			pattern, features, ok := strings.Cut(strings.Trim(item, "\"'"), ":")
			if ok && pattern == "xterm*" {
				for _, feature := range strings.Split(features, ":") {
					if feature == "extkeys" {
						return true
					}
				}
			}
		}
		return false
	default:
		return value == "on"
	}
}

// tmuxSetupWords reads logical statements without evaluating shell commands,
// source-file or if-shell. Continuations are removed before tokenization.
func tmuxSetupWords(config []byte) ([][]string, error) {
	text := strings.ReplaceAll(strings.ReplaceAll(string(config), "\\\r\n", ""), "\\\n", "")
	var statements [][]string
	var words []string
	var word strings.Builder
	started := false
	var quote rune
	finishWord := func() {
		if started {
			words = append(words, word.String())
			word.Reset()
			started = false
		}
	}
	finishStatement := func() {
		finishWord()
		if len(words) > 0 {
			statements = append(statements, words)
			words = nil
		}
	}
	runes := []rune(text)
	for i := 0; i < len(runes); i++ {
		r := runes[i]
		if r == '\\' && quote != '\'' {
			if i+1 == len(runes) {
				return nil, errors.New("invalid tmux statement")
			}
			i++
			word.WriteRune(runes[i])
			started = true
		} else if quote != 0 {
			if r == quote {
				quote = 0
			} else {
				word.WriteRune(r)
			}
		} else if r == '\'' || r == '"' {
			quote, started = r, true
		} else if r == '#' && !started {
			for i < len(runes) && runes[i] != '\n' {
				i++
			}
			finishStatement()
		} else if r == '\n' || r == ';' {
			finishStatement()
		} else if unicode.IsSpace(r) {
			finishWord()
		} else {
			word.WriteRune(r)
			started = true
		}
	}
	if quote != 0 {
		return nil, errors.New("invalid tmux statement")
	}
	finishStatement()
	return statements, nil
}

type tmuxSetupOption struct {
	name, value                 string
	unset, appendValue, indexed bool
}

func tmuxSetupParseOption(words []string) (o tmuxSetupOption, ok bool) {
	switch words[0] {
	case "set", "set-option", "setw", "set-window-option":
	default:
		return o, false
	}
	i := 1
	for i < len(words) && strings.HasPrefix(words[i], "-") {
		flags := words[i]
		i++
		if flags == "--" {
			break
		}
		for j := 1; j < len(flags); j++ {
			switch flags[j] {
			case 'u':
				o.unset = true
			case 'a':
				o.appendValue = true
			case 't':
				if j+1 == len(flags) {
					if i >= len(words) {
						return o, false
					}
					i++
				}
				// Everything after t in the same word is its target, not flags.
				j = len(flags)
			}
		}
	}
	if i >= len(words) {
		return o, false
	}
	o.name, _, o.indexed = strings.Cut(words[i], "[")
	if i+1 < len(words) {
		o.value = words[i+1]
	}
	return o, true
}

func tmuxSetupUserOptions(before, after []byte, hasBlock bool) (provided, conflicts map[string]bool, err error) {
	provided, conflicts = map[string]bool{}, map[string]bool{}
	tf := false
	for i, config := range [][]byte{before, after} {
		if hasBlock && i == 1 {
			tf = true
		}
		statements, err := tmuxSetupWords(config)
		if err != nil {
			return nil, nil, err
		}
		for _, words := range statements {
			statement, ok := tmuxSetupParseOption(words)
			if !ok {
				continue
			}
			for _, option := range proto.TmuxRecommended {
				if option.Name != statement.name {
					continue
				}
				compatible := tmuxCompatible(statement.name, statement.value)
				if statement.name == "terminal-features" {
					switch {
					case statement.unset:
						tf = false
					case statement.indexed || statement.appendValue:
						tf = tf || compatible
					default:
						tf = compatible
					}
				} else if statement.unset || !compatible {
					conflicts[statement.name] = true
				} else {
					provided[statement.name] = true
				}
			}
		}
	}
	if hasBlock {
		conflicts["terminal-features"] = !tf
	} else {
		provided["terminal-features"] = tf
	}
	return provided, conflicts, nil
}

// Setup must distinguish an absent default server from an inaccessible one.
// Other tmux operations retain their existing noTmuxServer behavior.
func tmuxSetupNoServer(out []byte) bool {
	text := string(out)
	return strings.Contains(text, "no server running") || strings.Contains(text, "error connecting to") &&
		(strings.Contains(text, "No such file or directory") || strings.Contains(text, "Connection refused"))
}

type tmuxSetupState struct {
	target         proto.SetupTarget
	resolved       string
	old            []byte
	begin, end     int
	ready, running bool
	effective      map[string]bool
}

func (c *cli) checkTmuxSetup(home string) (s tmuxSetupState) {
	s.target = proto.SetupTarget{Kind: proto.SetupTmux, Status: proto.SetupError, Action: proto.SetupNone, Options: []string{}}
	fail := func(message string) tmuxSetupState { s.target.Message = message; return s }
	executable, err := findExecutable(c.env, "tmux")
	if err != nil {
		s.target.Status, s.target.Message = proto.SetupSkipped, "tmux not installed"
		return s
	}
	version, err := runCommand(context.Background(), executable, "-V")
	if err != nil {
		return fail("could not determine tmux version")
	}
	var major, minor int
	versionText, ok := strings.CutPrefix(strings.TrimSpace(string(version)), "tmux ")
	if !ok {
		return fail("could not determine tmux version")
	}
	if versionText == "master" {
		major, minor = 3, 3
	} else if _, err := fmt.Sscanf(strings.TrimPrefix(versionText, "next-"), "%d.%d", &major, &minor); err != nil {
		return fail("could not determine tmux version")
	}
	if major < 3 || major == 3 && minor < 3 {
		s.target.Status, s.target.Message = proto.SetupSkipped, "tmux 3.3 or later required"
		return s
	}
	s.target.Path = path.Join(home, ".tmux.conf")
	candidates := []string{s.target.Path}
	if xdg := c.env.getenv("XDG_CONFIG_HOME"); path.IsAbs(xdg) {
		candidates = append(candidates, path.Join(xdg, "tmux/tmux.conf"))
	}
	candidates = append(candidates, path.Join(home, ".config/tmux/tmux.conf"))
	for _, name := range candidates {
		if _, err := os.Lstat(name); !os.IsNotExist(err) {
			s.target.Path = name
			break
		}
	}
	s.resolved, err = setupResolve(s.target.Path)
	if err != nil {
		return fail("cannot resolve target file or symbolic link")
	}
	missing := false
	info, err := os.Stat(s.resolved)
	if os.IsNotExist(err) {
		missing = true
	} else if err != nil {
		return fail("cannot read target file")
	} else {
		if !info.Mode().IsRegular() {
			return fail("target is not a regular file")
		}
		if info.Size() > tmuxSetupLimit {
			return fail("target file exceeds size limit")
		}
		f, err := os.Open(s.resolved)
		if err != nil {
			return fail("cannot read target file")
		}
		defer f.Close()
		s.old, err = io.ReadAll(io.LimitReader(f, tmuxSetupLimit+1))
		if err != nil {
			return fail("cannot read target file")
		}
		if len(s.old) > tmuxSetupLimit {
			return fail("target file exceeds size limit")
		}
	}
	s.begin, s.end, err = tmuxSetupMarkers(s.old)
	if err != nil {
		return fail("invalid glaterm tmux markers")
	}
	s.ready = s.begin >= 0 && string(s.old[s.begin:s.end]) == tmuxSetupBlock()
	before, after := s.old, []byte(nil)
	if s.begin >= 0 {
		before, after = s.old[:s.begin], s.old[s.end:]
	}
	provided, conflicts, err := tmuxSetupUserOptions(before, after, s.begin >= 0)
	if err != nil {
		return fail("could not parse tmux configuration")
	}
	for _, o := range proto.TmuxRecommended {
		if conflicts[o.Name] {
			s.target.Options = append(s.target.Options, o.Name)
		}
	}
	if len(s.target.Options) > 0 {
		s.target.Status, s.target.Message = proto.SetupConflict, "conflicting tmux options"
		return s
	}
	s.effective = map[string]bool{}
	for _, o := range proto.TmuxRecommended {
		scope := "-gv"
		if strings.Contains(o.Flags, "s") {
			scope = "-sv"
		}
		out, err := runCommand(context.Background(), executable, "-L", "default", "show-options", scope, o.Name)
		if err != nil && tmuxSetupNoServer(out) {
			s.running = false
			break
		}
		if err != nil && scope == "-gv" {
			out, err = runCommand(context.Background(), executable, "-L", "default", "show-options", "-sv", o.Name)
		}
		if err != nil && tmuxSetupNoServer(out) {
			s.running = false
			break
		}
		s.running = true
		if err != nil {
			return fail("could not read running tmux options")
		}
		s.effective[o.Name] = tmuxCompatible(o.Name, strings.TrimSpace(string(out)))
	}
	for _, o := range proto.TmuxRecommended {
		if !(s.ready || provided[o.Name]) || s.running && !s.effective[o.Name] {
			s.target.Options = append(s.target.Options, o.Name)
		}
	}
	s.target.Status, s.target.Message = proto.SetupOK, "already configured"
	if len(s.target.Options) > 0 || s.begin >= 0 && !s.ready {
		s.target.Status, s.target.Action, s.target.Message = proto.SetupMissing, proto.SetupUpdate, "configuration missing"
		if missing {
			s.target.Action, s.target.Message = proto.SetupCreate, "file missing"
		} else if s.begin >= 0 && !s.ready || tmuxFileReady(s.ready, provided) {
			s.target.Status, s.target.Message = proto.SetupOutdated, "update required"
		}
	}
	return s
}

func tmuxFileReady(block bool, provided map[string]bool) bool {
	for _, o := range proto.TmuxRecommended {
		if !block && !provided[o.Name] {
			return false
		}
	}
	return true
}

func (c *cli) setupTmux(home, mode string) proto.SetupTarget {
	s := c.checkTmuxSetup(home)
	if mode != proto.SetupApply || (s.target.Status != proto.SetupMissing && s.target.Status != proto.SetupOutdated) {
		return s.target
	}
	t := s.target
	if !s.ready {
		next := tmuxSetupNext(s.old, s.begin, s.end)
		if len(next) > tmuxSetupLimit {
			t.Status, t.Message, t.Options = proto.SetupError, "target file exceeds size limit", []string{}
			return t
		}
		if err := setupWrite(s.resolved, next); err != nil {
			t.Status, t.Message, t.Options = proto.SetupError, "cannot atomically write target file", []string{}
			return t
		}
		t.Changed = true
	}
	if s.running {
		for _, o := range proto.TmuxRecommended {
			if s.effective[o.Name] {
				continue
			}
			executable, err := findExecutable(c.env, "tmux")
			if err == nil {
				t.Changed = true
				_, err = runCommand(context.Background(), executable, "-L", "default", "set-option", o.Flags, o.Name, o.Value)
			}
			if err != nil {
				t.Status, t.Message, t.Options = proto.SetupError, "could not apply to the running tmux server", []string{}
				return t
			}
		}
	}
	checked := c.checkTmuxSetup(home).target
	checked.Changed, checked.Action = t.Changed, t.Action
	return checked
}
