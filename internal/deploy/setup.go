package deploy

import (
	"context"
	"encoding/hex"
	"encoding/json"
	"errors"
	"io"
	"path"
	"slices"
	"strings"
	"time"

	"golang.org/x/crypto/ssh"

	"phroura/internal/proto"
)

const setupTimeout = 30 * time.Second

// Both directions now carry owned text, potentially for 32 Claude roots.
// 4 MiB leaves room for ordinary previews and JSON escaping while bounding
// untrusted SSH output independently of each change's protocol limit.
const setupOutputLimit = 4 << 20

var ErrSetupReport = errors.New("invalid setup report")
var ErrSetupDirectories = errors.New("invalid setup options or directories")

// SetupOptions always supplies explicit directories for the selected agents.
// Home comes from hello, independently of the report, to constrain PATH targets.
type SetupOptions struct {
	Check                bool
	Tmux, Path, NoAgents bool
	Remove               bool
	// Statusline and Plugin add Claude's optional targets to a check. Writing
	// or removing with it handles those targets only: they share settings.json with
	// the hooks, and --expect goes by path.
	Statusline bool
	Plugin     bool
	Agents     []string
	Dirs       map[string][]string
	Expect     map[string]string
	Home       string
}

func RunSetup(ctx context.Context, client *ssh.Client, helperPath string, opts SetupOptions) (proto.SetupReport, error) {
	return runSetup(ctx, sshExecutor{client}, helperPath, opts)
}
func absoluteSetupDir(s string) bool {
	return proto.ValidSessionRoot(s) && path.IsAbs(s) && !strings.Contains(s, "*")
}
func setupSelected(o SetupOptions, kind string) bool {
	return !o.NoAgents && (len(o.Agents) == 0 || slices.Contains(o.Agents, kind))
}
func validSetupDirectories(o SetupOptions) bool {
	if o.Check && (o.Remove || len(o.Expect) > 0) || o.Path && !absoluteSetupDir(o.Home) || o.Home != "" && !absoluteSetupDir(o.Home) {
		return false
	}
	if o.NoAgents && (!(o.Tmux || o.Path) || len(o.Agents) > 0 || len(o.Dirs) > 0) {
		return false
	}
	if (o.Statusline || o.Plugin) && !validOptionalSetup(o) || o.Plugin && !absoluteSetupDir(o.Home) || !o.Check && o.Statusline && o.Plugin {
		return false
	}
	for _, kind := range o.Agents {
		spec, ok := proto.LookupAgent(kind)
		if !ok || len(spec.SetupFiles) == 0 {
			return false
		}
	}
	for kind := range o.Dirs {
		spec, ok := proto.LookupAgent(kind)
		if !ok || len(spec.SetupFiles) == 0 || !setupSelected(o, kind) {
			return false
		}
	}
	for _, spec := range proto.SetupAgents() {
		if !setupSelected(o, spec.Kind) {
			continue
		}
		dirs := o.Dirs[spec.Kind]
		if len(dirs) == 0 || len(dirs) > spec.SetupMaxDirs {
			return false
		}
		for _, dir := range dirs {
			if !absoluteSetupDir(dir) {
				return false
			}
		}
	}
	for name, digest := range o.Expect {
		sum, err := hex.DecodeString(digest)
		if !absoluteSetupDir(name) || name != path.Clean(name) || err != nil || len(sum) != 32 || digest != strings.ToLower(digest) {
			return false
		}
	}
	return true
}
func setupMode(o SetupOptions) string {
	if o.Check {
		return proto.SetupCheck
	}
	if o.Remove {
		return proto.SetupRemove
	}
	return proto.SetupApply
}

// A status-1 exit still carries a complete report. No server output is ever
// incorporated into an error message.
func runSetup(parent context.Context, ex executor, helper string, o SetupOptions) (r proto.SetupReport, err error) {
	if !absoluteSetupDir(helper) || !validSetupDirectories(o) {
		return r, ErrSetupDirectories
	}
	command := shellQuote(helper) + " setup --json"
	if o.Check {
		command += " --check"
	}
	if o.Remove {
		command += " --remove"
	}
	if o.Tmux {
		command += " --tmux"
	}
	if o.Path {
		command += " --path"
	}
	if o.Statusline {
		command += " --statusline"
		if !o.Check {
			command += " --no-hooks --no-docs"
		}
	}
	if o.Plugin {
		command += " --plugin"
		if !o.Check {
			command += " --no-hooks --no-docs"
		}
	}
	if o.NoAgents {
		command += " --no-agents"
	} else {
		for _, kind := range o.Agents {
			command += " --agent " + shellQuote(kind)
		}
		for _, spec := range proto.SetupAgents() {
			for _, dir := range o.Dirs[spec.Kind] {
				command += " --agent-dir " + shellQuote(spec.Kind+"="+dir)
			}
		}
	}
	names := make([]string, 0, len(o.Expect))
	for name := range o.Expect {
		names = append(names, name)
	}
	slices.Sort(names)
	for _, name := range names {
		command += " --expect " + shellQuote(name+"="+o.Expect[name])
	}
	ctx, cancel := context.WithTimeout(parent, setupTimeout)
	defer cancel()
	if ctx.Err() != nil {
		return r, ctx.Err()
	}
	out, execErr := ex.Run(ctx, command, setupOutputLimit)
	if ctx.Err() != nil {
		return r, ctx.Err()
	}
	if execErr != nil {
		var exit *ssh.ExitError
		if !errors.As(execErr, &exit) || exit.ExitStatus() != 1 {
			return r, &OpError{"setup exec", execErr}
		}
	}
	if len(out) > setupOutputLimit || json.Unmarshal(out, &r) != nil || !validSetupReport(r, o) {
		return proto.SetupReport{}, ErrSetupReport
	}
	return r, nil
}

func ValidSetupReport(r proto.SetupReport, o SetupOptions) bool { return validSetupReport(r, o) }

func validSetupReport(r proto.SetupReport, o SetupOptions) bool {
	if !validSetupDirectories(o) || r.Mode != setupMode(o) {
		return false
	}
	type directory struct{ agent, dir string }
	expected := map[directory]proto.AgentSpec{}
	maxTargets := 0
	for _, spec := range proto.SetupAgents() {
		if setupSelected(o, spec.Kind) {
			for _, dir := range o.Dirs[spec.Kind] {
				expected[directory{spec.Kind, path.Clean(dir)}] = spec
				maxTargets += len(SetupFilesOf(spec, o))
			}
		}
	}
	if o.Path {
		maxTargets += 2
	}
	if o.Tmux {
		maxTargets += 3
	}
	if len(r.Targets) > maxTargets {
		return false
	}
	seen := map[directory]map[string]bool{}
	paths := map[string]bool{}
	tmuxPaths := map[string]bool{}
	tmuxCount := 0
	for _, t := range r.Targets {
		if !slices.Contains([]string{proto.SetupOK, proto.SetupMissing, proto.SetupOutdated, proto.SetupUntrusted, proto.SetupConflict, proto.SetupSkipped, proto.SetupError}, t.Status) || !slices.Contains([]string{proto.SetupNone, proto.SetupCreate, proto.SetupUpdate, proto.SetupDelete}, t.Action) || t.Action == proto.SetupDelete && !o.Remove || o.Check && t.Changed || t.Status == proto.SetupUntrusted && (t.Kind != proto.SetupHooks || t.Agent != proto.AgentCodex) {
			return false
		}
		if o.Remove && !slices.Contains([]string{proto.SetupOK, proto.SetupSkipped, proto.SetupError, proto.SetupConflict}, t.Status) {
			return false
		}
		if t.Resolved != "" && (!absoluteSetupDir(t.Resolved) || t.Resolved != path.Clean(t.Resolved)) {
			return false
		}
		if t.Kind != proto.SetupTmux && (t.Options != nil || t.Running != nil) {
			return false
		}
		if t.Kind != proto.SetupDirectory {
			if o.Check && (t.Add == nil || t.Remove == nil) || !o.Check && !o.Remove && t.Add == nil || o.Remove && t.Remove == nil {
				return false
			}
		}
		configDir := ""
		switch t.Kind {
		case proto.SetupTmux:
			tmuxCount++
			if tmuxCount > 3 || !o.Tmux || t.Agent != "" || t.Running == nil || !proto.ValidTmuxOptions(t.Options) || tmuxPaths[t.Path] || t.Path != "" && (!absoluteSetupDir(t.Path) || t.Path != path.Clean(t.Path)) {
				return false
			}
			if t.Path == "" && (t.Status != proto.SetupSkipped && t.Status != proto.SetupError || t.Action != proto.SetupNone || *t.Running || len(t.Add) > 0 || len(t.Remove) > 0) {
				return false
			}
			// Candidates after the first are never written: they carry only
			// their removal preview, or the error that prevented reading them.
			other := t.Status == proto.SetupOK && t.Message == proto.SetupMessageAnotherConfig || t.Status == proto.SetupError
			if !o.Remove && tmuxCount > 1 && (!other || t.Action != proto.SetupNone || t.Changed || t.Options == nil || len(t.Options) > 0 || len(t.Add) > 0) {
				return false
			}
			tmuxPaths[t.Path] = true
		case proto.SetupPath:
			if !o.Path || t.Agent != "" || paths[t.Path] || t.Path != path.Join(o.Home, ".bashrc") && t.Path != path.Join(o.Home, ".zshrc") {
				return false
			}
			paths[t.Path] = true
		default:
			if !absoluteSetupDir(t.Path) || t.Path != path.Clean(t.Path) || !setupSelected(o, t.Agent) {
				return false
			}
			spec, ok := proto.LookupAgent(t.Agent)
			if !ok || len(spec.SetupFiles) == 0 {
				return false
			}
			name, file := spec.SetupFileOf(t.Kind)
			if t.Kind != proto.SetupDirectory && (!file || !slices.ContainsFunc(SetupFilesOf(spec, o), func(f proto.SetupFile) bool { return f.Kind == t.Kind })) {
				return false
			}
			var key directory
			found := false
			for _, dir := range o.Dirs[t.Agent] {
				dir = path.Clean(dir)
				if t.Kind == proto.SetupDirectory && t.Path == dir || file && t.Path == path.Join(dir, name) {
					key = directory{t.Agent, dir}
					configDir = dir
					found = true
					break
				}
			}
			if !found || seen[key][t.Kind] {
				return false
			}
			if seen[key] == nil {
				seen[key] = map[string]bool{}
			}
			seen[key][t.Kind] = true
			if t.Kind == proto.SetupDirectory && (t.Add != nil || t.Remove != nil || t.Resolved != "" || t.Changed || t.Action != proto.SetupNone || t.Status != proto.SetupSkipped && t.Status != proto.SetupError) {
				return false
			}
		}
		if !validSetupChanges(t, configDir, o.Home) {
			return false
		}
	}
	if o.Path && len(paths) != 2 || o.Tmux && !o.Remove && tmuxCount == 0 {
		return false
	}
	for key, spec := range expected {
		items := seen[key]
		if len(items) == 1 && items[proto.SetupDirectory] {
			continue
		}
		files := SetupFilesOf(spec, o)
		if len(items) != len(files) || items[proto.SetupDirectory] {
			return false
		}
		for _, file := range files {
			if !items[file.Kind] {
				return false
			}
		}
	}
	return true
}

// validOptionalSetup: a check may add the optional targets of the agents selected;
// writing or removing them is for one agent that has some, and nothing else.
func validOptionalSetup(o SetupOptions) bool {
	optional := func(kind string) bool {
		spec, _ := proto.LookupAgent(kind)
		return slices.ContainsFunc(spec.SetupFiles, func(f proto.SetupFile) bool { return f.Optional })
	}
	if o.NoAgents {
		return false
	}
	if !o.Check {
		return !o.Tmux && !o.Path && len(o.Agents) == 1 && optional(o.Agents[0])
	}
	for _, spec := range proto.SetupAgents() {
		if setupSelected(o, spec.Kind) && optional(spec.Kind) {
			return true
		}
	}
	return false
}

// SetupFilesOf is what a directory of spec reports with o: the optional files only
// when asked for, and nothing else when they are being written or removed.
func SetupFilesOf(spec proto.AgentSpec, o SetupOptions) []proto.SetupFile {
	var files []proto.SetupFile
	for _, f := range spec.SetupFiles {
		if f.Optional && (f.Kind == proto.SetupStatusline && o.Statusline || f.Kind == proto.SetupPlugin && o.Plugin) || !f.Optional && (o.Check || !o.Statusline && !o.Plugin) {
			files = append(files, f)
		}
	}
	return files
}

func validSetupChanges(t proto.SetupTarget, configDir, home string) bool {
	file := proto.LookupSetupFile(t.Agent, t.Kind)
	jsonFile := file.JSONPointers
	ownFile := t.Kind == proto.SetupDocs || file.Owned
	for direction, changes := range [][]proto.SetupChange{t.Add, t.Remove} {
		if !proto.ValidSetupChanges(changes) {
			return false
		}
		for _, c := range changes {
			if c.Line < 0 || c.Lines < 0 || c.Pointer != "" && !jsonFile || c.Reason != "" && c.Op != proto.SetupOpKeep || c.Suffix != "" && c.Op != proto.SetupOpWrap && c.Op != proto.SetupOpUnwrap {
				return false
			}
			switch c.Op {
			case proto.SetupOpInsert, proto.SetupOpCreate, proto.SetupOpReplace:
				if direction != 0 {
					return false
				}
			case proto.SetupOpDelete:
				if direction != 1 {
					return false
				}
			case proto.SetupOpRemove:
				if direction != 1 || !ownFile {
					return false
				}
			case proto.SetupOpMkdir, proto.SetupOpRmdir:
				if !ownFile || configDir == "" || c.Path == configDir || !absoluteSetupDir(c.Path) || c.Path != path.Clean(c.Path) || !strings.HasPrefix(c.Path, strings.TrimSuffix(configDir, "/")+"/") || c.Text != "" || c.Line != 0 || c.Lines != 0 || c.Pointer != "" || c.Op == proto.SetupOpMkdir && direction != 0 || c.Op == proto.SetupOpRmdir && direction != 1 {
					return false
				}
			case proto.SetupOpRun:
				if direction != 0 || t.Kind != proto.SetupTmux || c.Line != 0 || c.Lines != 0 || c.Pointer != "" {
					return false
				}
			case proto.SetupOpWrap, proto.SetupOpUnwrap:
				// Only the status line's fixed ends; the user's command is never in a report.
				if t.Kind != proto.SetupStatusline || c.Pointer == "" || c.Text != proto.ClaudeStatuslinePrefix || c.Suffix != proto.ClaudeStatuslineSuffix || c.Op == proto.SetupOpWrap && direction != 0 || c.Op == proto.SetupOpUnwrap && direction != 1 {
					return false
				}
			case proto.SetupOpKeep:
				if direction != 1 || c.Text != "" || !slices.Contains([]string{proto.SetupKeepPosition, proto.SetupKeepShared, proto.SetupKeepModified, proto.SetupKeepSymlink}, c.Reason) {
					return false
				}
			default:
				return false
			}
			if c.Path != "" && c.Op != proto.SetupOpMkdir && c.Op != proto.SetupOpRmdir {
				return false
			}
			if t.Kind == proto.SetupPlugin && !validPluginChange(c, home) {
				return false
			}
			if t.Kind == proto.SetupStatusline && !validStatuslineChange(c) {
				return false
			}
		}
	}
	return true
}

// validStatuslineChange: a status line change carries only Phroura's own
// text (ADR-0037): its fixed command, or the fixed ends around the user's
// command, never the user's command itself.
func validStatuslineChange(c proto.SetupChange) bool {
	value := []json.Token{json.Delim('{'), "type", "command", "command", proto.ClaudeStatuslineCommand, json.Delim('}')}
	switch c.Op {
	case proto.SetupOpWrap, proto.SetupOpUnwrap:
		return c.Pointer == "/statusLine/command"
	case proto.SetupOpInsert:
		return c.Pointer == "/statusLine" && jsonTokens(c.Text, value)
	case proto.SetupOpCreate:
		file := append([]json.Token{json.Delim('{'), "statusLine"}, value...)
		return c.Pointer == "" && jsonTokens(c.Text, append(file, json.Delim('}')))
	case proto.SetupOpDelete:
		return c.Pointer == "/statusLine" && (c.Text == "" || jsonTokens(c.Text, value))
	case proto.SetupOpKeep:
		return c.Pointer == "/statusLine"
	}
	return false
}

// jsonTokens reports whether text is one JSON value made of exactly want:
// no other key, no repeated one, nothing after it.
func jsonTokens(text string, want []json.Token) bool {
	d := json.NewDecoder(strings.NewReader(text))
	for _, w := range want {
		tok, err := d.Token()
		if err != nil || tok != w {
			return false
		}
	}
	_, err := d.Token()
	return err == io.EOF
}

func validPluginChange(c proto.SetupChange, home string) bool {
	if !absoluteSetupDir(home) || c.Suffix != "" || c.Reason != "" || c.Path != "" {
		return false
	}
	m := proto.ClaudePluginMarketplace(home)
	values := map[string]any{
		"/" + proto.ClaudeMarketplaces + "/" + proto.ClaudeMarketplaceKey:     m,
		"/" + proto.ClaudeEnabledPlugins + "/" + proto.ClaudeEnabledPluginKey: true,
		"/" + proto.ClaudeMarketplaces:                                        map[string]any{proto.ClaudeMarketplaceKey: m},
		"/" + proto.ClaudeEnabledPlugins:                                      map[string]bool{proto.ClaudeEnabledPluginKey: true},
	}
	var want any
	switch c.Op {
	case proto.SetupOpCreate:
		if c.Pointer != "" {
			return false
		}
		want = map[string]any{proto.ClaudeMarketplaces: map[string]any{proto.ClaudeMarketplaceKey: m}, proto.ClaudeEnabledPlugins: map[string]bool{proto.ClaudeEnabledPluginKey: true}}
	case proto.SetupOpInsert:
		var ok bool
		want, ok = values[c.Pointer]
		if !ok {
			return false
		}
	case proto.SetupOpDelete:
		if c.Pointer != "/"+proto.ClaudeMarketplaces+"/"+proto.ClaudeMarketplaceKey && c.Pointer != "/"+proto.ClaudeEnabledPlugins+"/"+proto.ClaudeEnabledPluginKey {
			return false
		}
		if c.Text == "" {
			return true
		}
		want = values[c.Pointer]
	default:
		return false
	}
	return exactPluginJSON(c.Text, want)
}

// Objects compare without depending on member order, while rejecting duplicate
// keys and any extra tokens, including extra fields inside the source object.
func exactPluginJSON(text string, want any) bool {
	encoded, err := json.Marshal(want)
	if err != nil {
		return false
	}
	var expected any
	if json.Unmarshal(encoded, &expected) != nil {
		return false
	}
	d := json.NewDecoder(strings.NewReader(text))
	var read func() (any, error)
	read = func() (any, error) {
		token, err := d.Token()
		if err != nil {
			return nil, err
		}
		if token == json.Delim('{') {
			object := map[string]any{}
			for d.More() {
				key, err := d.Token()
				if err != nil {
					return nil, err
				}
				name, ok := key.(string)
				if !ok {
					return nil, ErrSetupReport
				}
				if _, exists := object[name]; exists {
					return nil, ErrSetupReport
				}
				child, err := read()
				if err != nil {
					return nil, err
				}
				object[name] = child
			}
			if end, err := d.Token(); err != nil || end != json.Delim('}') {
				return nil, ErrSetupReport
			}
			return object, nil
		}
		if _, delimiter := token.(json.Delim); delimiter {
			return nil, ErrSetupReport
		}
		return token, nil
	}
	got, err := read()
	if err != nil {
		return false
	}
	if _, err := d.Token(); err != io.EOF {
		return false
	}
	a, err := json.Marshal(got)
	b, _ := json.Marshal(expected)
	return err == nil && string(a) == string(b)
}
