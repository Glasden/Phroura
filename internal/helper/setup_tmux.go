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

	"phroura/internal/proto"
)

const tmuxSetupBegin = "# phroura:begin"
const tmuxSetupEnd = "# phroura:end"
const tmuxSetupLimit = 1 << 20

func tmuxSetupBlock() string {
	return tmuxSetupBegin + "\n# Managed by phroura setup; this block is replaced on update.\n" + proto.TmuxRecommendedConfig() + "\n" + tmuxSetupEnd
}

// Offsets cover only the marker text, retaining indentation and the end
// marker's trailing whitespace/line ending outside the replacement.
func tmuxSetupMarkers(old []byte) (begin, end int, err error) {
	return setupMarkers(old, tmuxSetupBegin, tmuxSetupEnd, false)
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
				return nil, errors.New(proto.SetupMessageInvalidTarget)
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
		return nil, errors.New(proto.SetupMessageInvalidTarget)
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

// Setup must distinguish an absent default server from an inaccessible one, as a
// snapshot must (tmuxRunner.snapshot). Other tmux operations retain their existing
// noTmuxServer behavior.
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
	info           os.FileInfo
	loaded         bool
	effective      map[string]bool
}

func (c *cli) tmuxSetupCandidates(home string) []string {
	names := []string{path.Join(home, ".tmux.conf")}
	if xdg := c.env.getenv("XDG_CONFIG_HOME"); path.IsAbs(xdg) {
		names = append(names, path.Join(xdg, "tmux/tmux.conf"))
	}
	names = append(names, path.Join(home, ".config/tmux/tmux.conf"))
	var result []string
	seen := map[string]bool{}
	for _, n := range names {
		if !seen[n] {
			seen[n] = true
			result = append(result, n)
		}
	}
	return result
}
func (c *cli) checkTmuxSetup(home string) (s tmuxSetupState) {
	s.target = proto.SetupTarget{Kind: proto.SetupTmux, Status: proto.SetupError, Action: proto.SetupNone, Options: []string{}}
	defer func() { running := s.running; s.target.Running = &running }()
	candidates := c.tmuxSetupCandidates(home)
	existing := ""
	for _, name := range candidates {
		if _, err := os.Lstat(name); !os.IsNotExist(err) {
			existing = name
			break
		}
	}
	s.target.Path = existing
	fail := func(message string) tmuxSetupState { s.target.Message = message; return s }
	executable, err := findExecutable(c.env, "tmux")
	if err != nil {
		s.target.Status, s.target.Message = proto.SetupSkipped, proto.SetupMessageTmuxMissing
		return s
	}
	version, err := runCommand(context.Background(), executable, "-V")
	if err != nil {
		return fail(proto.SetupMessageTmuxVersion)
	}
	var major, minor int
	versionText, ok := strings.CutPrefix(strings.TrimSpace(string(version)), "tmux ")
	if !ok {
		return fail(proto.SetupMessageTmuxVersion)
	}
	if versionText == "master" {
		major, minor = 3, 3
	} else if _, err := fmt.Sscanf(strings.TrimPrefix(versionText, "next-"), "%d.%d", &major, &minor); err != nil {
		return fail(proto.SetupMessageTmuxVersion)
	}
	if major < 3 || major == 3 && minor < 3 {
		s.target.Status, s.target.Message = proto.SetupSkipped, proto.SetupMessageTmuxTooOld
		return s
	}
	if existing == "" {
		s.target.Path = candidates[0]
	}
	s.resolved, err = setupResolve(s.target.Path)
	if link, e := os.Lstat(s.target.Path); e == nil && link.Mode()&os.ModeSymlink != 0 {
		s.target.Resolved = setupRealFile(s.resolved)
	}
	if err != nil {
		return fail(proto.SetupMessageResolve)
	}
	missing := false
	info, err := os.Stat(s.resolved)
	s.info = info
	if os.IsNotExist(err) {
		missing = true
	} else if err != nil {
		return fail(proto.SetupMessageRead)
	} else {
		if !info.Mode().IsRegular() {
			return fail(proto.SetupMessageNotRegular)
		}
		if info.Size() > tmuxSetupLimit {
			return fail(proto.SetupMessageSizeLimit)
		}
		f, err := openRegularFile(s.resolved)
		if errors.Is(err, errNotRegularFile) {
			return fail(proto.SetupMessageNotRegular)
		}
		if err != nil {
			return fail(proto.SetupMessageRead)
		}
		defer f.Close()
		s.old, err = io.ReadAll(io.LimitReader(f, tmuxSetupLimit+1))
		if err != nil {
			return fail(proto.SetupMessageRead)
		}
		if len(s.old) > tmuxSetupLimit {
			return fail(proto.SetupMessageSizeLimit)
		}
	}
	s.loaded = true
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
			return fail(proto.SetupMessageTmuxRead)
		}
		s.effective[o.Name] = tmuxCompatible(o.Name, strings.TrimSpace(string(out)))
	}
	s.begin, s.end, err = tmuxSetupMarkers(s.old)
	if err != nil {
		return fail(proto.SetupMessageTmuxMarkers)
	}
	s.ready = s.begin >= 0 && string(s.old[s.begin:s.end]) == strings.ReplaceAll(tmuxSetupBlock(), "\n", setupNewline(s.old))
	before, after := s.old, []byte(nil)
	if s.begin >= 0 {
		before, after = s.old[:s.begin], s.old[s.end:]
	}
	provided, conflicts, err := tmuxSetupUserOptions(before, after, s.begin >= 0)
	if err != nil {
		return fail(proto.SetupMessageTmuxParse)
	}
	for _, o := range proto.TmuxRecommended {
		if conflicts[o.Name] {
			s.target.Options = append(s.target.Options, o.Name)
		}
	}
	if len(s.target.Options) > 0 {
		s.target.Status, s.target.Message = proto.SetupConflict, proto.SetupMessageTmuxConflict
		return s
	}
	for _, o := range proto.TmuxRecommended {
		if !(s.ready || provided[o.Name]) || s.running && !s.effective[o.Name] {
			s.target.Options = append(s.target.Options, o.Name)
		}
	}
	s.target.Status, s.target.Message = proto.SetupOK, proto.SetupMessageAlreadyConfigured
	if len(s.target.Options) > 0 || s.begin >= 0 && !s.ready {
		s.target.Status, s.target.Action, s.target.Message = proto.SetupMissing, proto.SetupUpdate, proto.SetupMessageConfigurationMissing
		if missing {
			s.target.Action, s.target.Message = proto.SetupCreate, proto.SetupMessageFileMissing
		} else if s.begin >= 0 && !s.ready || tmuxFileReady(s.ready, provided) {
			s.target.Status, s.target.Message = proto.SetupOutdated, proto.SetupMessageUpdateRequired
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
	return c.setupTmuxTargets(home, mode, nil)[0]
}

func (c *cli) setupTmuxTargets(home, mode string, expectations map[string]string) []proto.SetupTarget {
	s := c.checkTmuxSetup(home)
	candidates := c.tmuxSetupCandidates(home)
	if mode == proto.SetupRemove {
		var result []proto.SetupTarget
		for _, name := range candidates {
			resolved, err := setupResolve(name)
			if err != nil {
				if _, e := os.Lstat(name); e == nil {
					t := setupFile("", name, mode, setupTarget{Kind: proto.SetupTmux, Plan: setupTmuxPlan}, expectations[name])
					t.Running = s.target.Running
					t.Options = []string{}
					result = append(result, t)
				}
				continue
			}
			data, err := setupReadLimited(resolved)
			if err != nil {
				if !os.IsNotExist(err) {
					t := setupFile("", name, mode, setupTarget{Kind: proto.SetupTmux, Plan: setupTmuxPlan}, expectations[name])
					t.Running = s.target.Running
					t.Options = []string{}
					result = append(result, t)
				}
				continue
			}
			if !bytes.Contains(data, []byte(tmuxSetupBegin)) && !bytes.Contains(data, []byte(tmuxSetupEnd)) {
				continue
			}
			t := setupFile("", name, mode, setupTarget{Kind: proto.SetupTmux, Plan: setupTmuxPlan}, expectations[name])
			t.Running = s.target.Running
			t.Options = []string{}
			result = append(result, t)
		}
		return result
	}
	t := s.target
	check := mode == proto.SetupCheck || mode == proto.SetupDryRun
	t.Add = []proto.SetupChange{}
	if check {
		t.Remove = []proto.SetupChange{}
	}
	// The reverse plan is independent of tmux's executable, conflicts and
	// runtime values. No command is executed while computing it.
	var removals []proto.SetupChange
	if t.Path != "" {
		old := s.old
		var readErr error
		if !s.loaded {
			resolved, err := setupResolve(t.Path)
			if err != nil {
				readErr = err
			} else {
				old, readErr = setupReadLimited(resolved)
			}
		}
		if readErr != nil && !os.IsNotExist(readErr) {
			t.Status, t.Message = proto.SetupError, setupMessage(readErr)
		} else if readErr == nil {
			var err error
			_, removals, err = setupTmuxPlan(old, true)
			if err != nil {
				t.Status, t.Message = proto.SetupError, proto.SetupMessageInvalidTarget
			}
		}
	}
	if check && t.Status != proto.SetupError {
		t.Remove = append(t.Remove, removals...)
	}
	var next []byte
	var additions []proto.SetupChange
	if t.Status == proto.SetupMissing || t.Status == proto.SetupOutdated {
		if !s.ready {
			var err error
			next, additions, err = setupTmuxPlan(s.old, false)
			if err != nil {
				t.Status, t.Message = proto.SetupError, setupMessage(err)
			}
			if s.info == nil {
				additions = []proto.SetupChange{{Op: proto.SetupOpCreate, Text: tmuxSetupBlock() + "\n"}}
			}
			if len(next) > tmuxSetupLimit {
				t.Status, t.Message, t.Options = proto.SetupError, proto.SetupMessageSizeLimit, []string{}
			}
		}
		if s.running {
			for _, o := range proto.TmuxRecommended {
				if !s.effective[o.Name] {
					value := o.Value
					if !setupCodexSafeHelper.MatchString(value) {
						value = "'" + strings.ReplaceAll(value, "'", "'\\''") + "'"
					}
					additions = append(additions, proto.SetupChange{Op: proto.SetupOpRun, Text: "tmux set-option " + o.Flags + " " + o.Name + " " + value})
				}
			}
		}
	}
	if !proto.ValidSetupChanges(additions) || !proto.ValidSetupChanges(removals) {
		t.Status, t.Message = proto.SetupError, proto.SetupMessageTooManyChanges
		t.Add = []proto.SetupChange{}
		if check {
			t.Remove = []proto.SetupChange{}
		}
	}
	if check && t.Status != proto.SetupError {
		t.Add = append(t.Add, additions...)
	}
	if t.Status == proto.SetupError && check {
		t.Remove = []proto.SetupChange{}
	}
	if mode == proto.SetupApply {
		if want, ok := expectations[t.Path]; ok && proto.SetupDigest(additions) != want {
			t.Status, t.Message, t.Action = proto.SetupConflict, proto.SetupMessageChangedSinceCheck, proto.SetupNone
		} else if t.Status == proto.SetupMissing || t.Status == proto.SetupOutdated {
			failed := false
			if next != nil {
				if err := setupWriteChecked(s.resolved, next, s.info); err != nil {
					t.Status, t.Message, t.Options = proto.SetupError, setupMessage(err), []string{}
					failed = true
				} else {
					t.Changed = true
					for _, ch := range additions {
						if ch.Op != proto.SetupOpRun {
							t.Add = append(t.Add, ch)
						}
					}
				}
			}
			if !failed && s.running {
				for _, o := range proto.TmuxRecommended {
					if s.effective[o.Name] {
						continue
					}
					executable, err := findExecutable(c.env, "tmux")
					if err == nil {
						_, err = runCommand(context.Background(), executable, "-L", "default", "set-option", o.Flags, o.Name, o.Value)
					}
					if err != nil {
						t.Status, t.Message, t.Options = proto.SetupError, proto.SetupMessageTmuxApply, []string{}
						failed = true
						break
					}
					t.Changed = true
					for _, ch := range additions {
						if ch.Op == proto.SetupOpRun && strings.Contains(ch.Text, " "+o.Name+" ") {
							t.Add = append(t.Add, ch)
						}
					}
				}
			}
			if !failed {
				checked := c.checkTmuxSetup(home).target
				checked.Changed, checked.Action, checked.Add = t.Changed, t.Action, t.Add
				t = checked
			}
		}
	}
	result := []proto.SetupTarget{t}
	for _, name := range candidates {
		if name == t.Path {
			continue
		}
		resolved, err := setupResolve(name)
		if err != nil {
			continue
		}
		old, err := setupReadLimited(resolved)
		if err != nil {
			if !os.IsNotExist(err) {
				extra := proto.SetupTarget{Kind: proto.SetupTmux, Path: name, Status: proto.SetupError, Action: proto.SetupNone, Message: setupMessage(err), Running: t.Running, Options: []string{}, Add: []proto.SetupChange{}}
				if check {
					extra.Remove = []proto.SetupChange{}
				}
				result = append(result, extra)
			}
			continue
		}
		if !bytes.Contains(old, []byte(tmuxSetupBegin)) && !bytes.Contains(old, []byte(tmuxSetupEnd)) {
			continue
		}
		extra := setupFile("", name, mode, setupTarget{Kind: proto.SetupTmux, Plan: func(old []byte, remove bool) ([]byte, []proto.SetupChange, error) {
			if remove {
				return setupTmuxPlan(old, true)
			}
			return old, nil, nil
		}}, expectations[name])
		extra.Running = t.Running
		extra.Options = []string{}
		if extra.Status == proto.SetupOK {
			extra.Status, extra.Action, extra.Message = proto.SetupOK, proto.SetupNone, proto.SetupMessageAnotherConfig
		}
		if !check {
			extra.Add = []proto.SetupChange{}
			extra.Remove = nil
		}
		result = append(result, extra)
	}
	return result
}

func setupReadLimited(name string) ([]byte, error) {
	f, err := openRegularFile(name)
	if err != nil {
		return nil, err
	}
	defer f.Close()
	info, err := f.Stat()
	if err != nil {
		return nil, err
	}
	if !info.Mode().IsRegular() {
		return nil, errors.New(proto.SetupMessageNotRegular)
	}
	data, err := io.ReadAll(io.LimitReader(f, tmuxSetupLimit+1))
	if err != nil {
		return nil, err
	}
	if len(data) > tmuxSetupLimit {
		return nil, errors.New(proto.SetupMessageSizeLimit)
	}
	return data, nil
}
