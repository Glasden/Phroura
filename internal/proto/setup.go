package proto

import (
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"path"
	"strconv"
	"strings"
)

// SetupReport is the complete stdout of setup --json (protocol §7.6),
// including when the process exits with status 1.
type SetupReport struct {
	Mode    string        `json:"mode"`
	Targets []SetupTarget `json:"targets"`
}

// SetupTarget describes one file or a skipped/inaccessible directory.
// Message is diagnostic text, never configuration content.
type SetupTarget struct {
	Agent    string        `json:"agent"`
	Kind     string        `json:"kind"`
	Path     string        `json:"path"`
	Status   string        `json:"status"`
	Action   string        `json:"action"`
	Changed  bool          `json:"changed"`
	Message  string        `json:"message"`
	Options  []string      `json:"options,omitzero"`
	Running  *bool         `json:"running,omitempty"`
	Add      []SetupChange `json:"add,omitzero"`
	Remove   []SetupChange `json:"remove,omitzero"`
	Resolved string        `json:"resolved,omitempty"`
}

const (
	SetupRemove = "remove"
	SetupPath   = "path"
	SetupDelete = "delete"
	SetupApply  = "apply"
	SetupCheck  = "check"
	SetupDryRun = "dry-run"
	SetupTmux   = "tmux"
	SetupHooks  = "hooks"
	// SetupStatusline is Claude's statusLine wrapped in phroura statusline (ADR-0037),
	// reported only with --statusline.
	SetupStatusline = "statusline"
	SetupPlugin     = "plugin"
	// SetupKeys is the submit chords Chat sends with while the agent runs (ADR-0098),
	// reported only with --keys.
	SetupKeys = "keys"
	// SetupOTel configures the local stats receiver, reported only with --otel.
	SetupOTel      = "otel"
	SetupNotify    = "notify" // Codex's notify line in config.toml
	SetupRules     = "rules"  // Codex's owned rules/phroura.rules file
	SetupDocs      = "docs"
	SetupDirectory = "directory"
	SetupOK        = "ok"
	SetupMissing   = "missing"
	SetupOutdated  = "outdated"
	SetupUntrusted = "untrusted" // up to date, awaiting the user's approval in the agent
	SetupConflict  = "conflict"
	SetupSkipped   = "skipped"
	SetupError     = "error"
	SetupNone      = "none"
	SetupCreate    = "create"
	SetupUpdate    = "update"
)

// The changes of a file target (protocol §7.6 "变更", ADR-0010): ops and
// keep's reasons.
const (
	SetupOpInsert  = "insert"
	SetupOpCreate  = "create"
	SetupOpReplace = "replace"
	SetupOpDelete  = "delete"
	SetupOpRemove  = "remove"
	SetupOpMkdir   = "mkdir"
	SetupOpRmdir   = "rmdir"
	SetupOpRun     = "run"
	SetupOpKeep    = "keep"
	// SetupOpWrap makes the string at Pointer Text + its value + Suffix, and
	// SetupOpUnwrap takes them off again (ADR-0037).
	SetupOpWrap   = "wrap"
	SetupOpUnwrap = "unwrap"

	SetupKeepPosition = "position" // Codex: other groups follow; deleting would shift their approval keys
	SetupKeepShared   = "shared"   // Codex: the handler shares its group with others
	SetupKeepModified = "modified" // the installed configuration has user changes
	SetupKeepSymlink  = "symlink"  // the file to delete is a symbolic link
)

// SetupChange contains only positions and Phroura-owned text. Field order is
// also the canonical digest order shared by helper and terminal.
type SetupChange struct {
	Op      string `json:"op"`
	Line    int    `json:"line,omitempty"`
	Lines   int    `json:"lines,omitempty"`
	Pointer string `json:"pointer,omitempty"`
	Path    string `json:"path,omitempty"`
	Text    string `json:"text,omitempty"`
	Suffix  string `json:"suffix,omitempty"`
	Reason  string `json:"reason,omitempty"`
}

// Claude's statusLine as phroura setup writes it (protocol §7.6, ADR-0037): the
// user's command goes between the prefix and the suffix, on lines of its own, so
// that phroura statusline copies Claude's input to it unchanged. The command stands
// alone where there was no statusLine.
const (
	ClaudeStatuslinePrefix  = "{ $HOME/.phroura/bin/phroura statusline 2>/dev/null || cat; } | {\n"
	ClaudeStatuslineSuffix  = "\n}"
	ClaudeStatuslineCommand = "$HOME/.phroura/bin/phroura statusline >/dev/null 2>&1"
)

// ClaudeStatuslineWrapped reports whether command is one setup wrapped, and the
// user's command in it.
func ClaudeStatuslineWrapped(command string) (inner string, ok bool) {
	inner, ok = strings.CutPrefix(command, ClaudeStatuslinePrefix)
	if !ok {
		return "", false
	}
	inner, ok = strings.CutSuffix(inner, ClaudeStatuslineSuffix)
	return inner, ok && inner != ""
}

const SetupMaxChanges = 64
const SetupMaxText = 64 << 10

// SetupDigest hashes compact canonical JSON without HTML escaping or a newline.
// A nil slice has the same encoding as an empty array.
func SetupDigest(changes []SetupChange) string {
	if changes == nil {
		changes = []SetupChange{}
	}
	var b bytes.Buffer
	enc := json.NewEncoder(&b)
	enc.SetEscapeHTML(false)
	_ = enc.Encode(changes)
	sum := sha256.Sum256(bytes.TrimSuffix(b.Bytes(), []byte("\n")))
	return hex.EncodeToString(sum[:])
}

func ValidSetupChanges(changes []SetupChange) bool {
	if len(changes) > SetupMaxChanges {
		return false
	}
	for _, c := range changes {
		if len(c.Text) > SetupMaxText {
			return false
		}
	}
	return true
}

func (c *SetupChange) UnmarshalJSON(b []byte) error {
	if err := requireFields(b, "op"); err != nil {
		return err
	}
	var fields map[string]json.RawMessage
	if err := json.Unmarshal(b, &fields); err != nil {
		return err
	}
	for name, raw := range fields {
		switch strings.ToLower(name) {
		case "line", "lines", "pointer", "path", "text", "suffix", "reason":
			if bytes.Equal(bytes.TrimSpace(raw), []byte("null")) {
				return fmt.Errorf("setup report: null change field")
			}
		}
	}
	type plain SetupChange
	var v plain
	if err := json.Unmarshal(b, &v); err != nil {
		return err
	}
	if len(v.Text) > SetupMaxText {
		return fmt.Errorf("setup report: change text too long")
	}
	*c = SetupChange(v)
	return nil
}

// UnmarshalJSON requires every field of protocol §7.6, not null: a field
// left out would read as its zero value, as a target already done.
// Unknown fields are allowed.
func (r *SetupReport) UnmarshalJSON(b []byte) error {
	if err := requireFields(b, "mode", "targets"); err != nil {
		return err
	}
	type plain SetupReport
	var decoded plain
	if err := json.Unmarshal(b, &decoded); err != nil {
		return err
	}
	if decoded.Mode == SetupCheck || decoded.Mode == SetupDryRun {
		for _, t := range decoded.Targets {
			if t.Kind != SetupDirectory && (t.Add == nil || t.Remove == nil) {
				return fmt.Errorf("setup report: missing change arrays")
			}
		}
	}
	*r = SetupReport(decoded)
	return nil
}

// UnmarshalJSON requires every field of a target, as SetupReport does.
func (t *SetupTarget) UnmarshalJSON(b []byte) error {
	if err := requireFields(b, "agent", "kind", "path", "status", "action", "changed", "message"); err != nil {
		return err
	}
	type plain SetupTarget
	var decoded plain
	if err := json.Unmarshal(b, &decoded); err != nil {
		return err
	}
	var fields map[string]json.RawMessage
	if err := json.Unmarshal(b, &fields); err != nil {
		return err
	}
	for name, raw := range fields {
		if strings.EqualFold(name, "options") && (decoded.Kind != SetupTmux || !strings.HasPrefix(strings.TrimSpace(string(raw)), "[")) {
			return fmt.Errorf("setup report: invalid options field")
		}
	}
	for name, raw := range fields {
		switch strings.ToLower(name) {
		case "resolved":
			if bytes.Equal(bytes.TrimSpace(raw), []byte("null")) {
				return fmt.Errorf("setup report: null resolved field")
			}
		case "running":
			if decoded.Kind != SetupTmux || string(raw) != "true" && string(raw) != "false" {
				return fmt.Errorf("setup report: invalid running field")
			}
		case "add", "remove":
			if decoded.Kind == SetupDirectory || !strings.HasPrefix(strings.TrimSpace(string(raw)), "[") {
				return fmt.Errorf("setup report: invalid change array")
			}
		}
	}
	if decoded.Kind == SetupTmux && decoded.Running == nil {
		return fmt.Errorf("setup report: missing running field")
	}
	if !ValidTmuxOptions(decoded.Options) {
		return fmt.Errorf("setup report: invalid tmux options")
	}
	if !ValidSetupChanges(decoded.Add) || !ValidSetupChanges(decoded.Remove) {
		return fmt.Errorf("setup report: too many changes")
	}
	*t = SetupTarget(decoded)
	return nil
}

// requireFields reports whether the JSON object b has each of names, with
// a value other than null.
func requireFields(b []byte, names ...string) error {
	var fields map[string]json.RawMessage
	if err := json.Unmarshal(b, &fields); err != nil {
		return err
	}
	if fields == nil {
		return fmt.Errorf("setup report: not an object")
	}
	for _, n := range names {
		if v, ok := fields[n]; !ok || string(v) == "null" {
			return fmt.Errorf("setup report: %s missing", n)
		}
	}
	return nil
}

// TmuxOption is one recommended setting, shared by setup and its UI preview.
type TmuxOption struct{ Name, Flags, Value string }

var TmuxRecommended = []TmuxOption{
	{"extended-keys", "-s", "on"},
	{"terminal-features", "-as", "xterm*:extkeys"},
	{"allow-passthrough", "-g", "on"},
	{"set-clipboard", "-g", "on"},
	{"focus-events", "-g", "on"},
	{"mouse", "-g", "on"},
}

func TmuxRecommendedConfig() string {
	lines := make([]string, 0, len(TmuxRecommended))
	for _, o := range TmuxRecommended {
		value := o.Value
		if o.Name == "terminal-features" {
			value = "'" + value + "'"
		}
		lines = append(lines, "set "+o.Flags+" "+o.Name+" "+value)
	}
	return strings.Join(lines, "\n")
}

func ValidTmuxOptions(options []string) bool {
	seen := map[string]bool{}
	for _, name := range options {
		known := false
		for _, o := range TmuxRecommended {
			known = known || o.Name == name
		}
		if !known || seen[name] {
			return false
		}
		seen[name] = true
	}
	return true
}

// Setup messages are a closed set; never include parser or filesystem errors.
const (
	SetupMessageFileMissing          = "file missing"
	SetupMessageDirectoryMissing     = "directory missing"
	SetupMessageAgentNotRun          = "agy has not been run here"
	SetupMessageNamedHooksConflict   = "hooks.json has a phroura entry that phroura did not write"
	SetupMessageConfigurationMissing = "configuration missing"
	SetupMessageAlreadyConfigured    = "already configured"
	SetupMessageUpdateRequired       = "update required"
	SetupMessageChangedSinceCheck    = "changed since check"
	SetupMessageTargetChanged        = "target changed while writing"
	SetupMessageInvalidTarget        = "invalid target file"
	SetupMessageTooManyChanges       = "too many changes"
	SetupMessageAnotherConfig        = "another configuration file"
	SetupMessageCodexApprove         = "approve in Codex /hooks"
	SetupMessageCodexOff             = "turned off in Codex /hooks"
	SetupMessageCodexUnknown         = "cannot confirm approval in Codex config.toml"
	SetupMessageCodexHooksOff        = "hooks are turned off in Codex config.toml"
	SetupMessageCodexTopLevel        = "unsupported Codex hooks top-level key"
	SetupMessageCodexHookType        = "unsupported Codex hook type"
	SetupMessageCodexNotify          = "Codex notify has only one slot; merge the existing notify command manually"
	SetupMessageCodexRulesConflict   = "existing rules/phroura.rules was not written by phroura; rename or remove it"
	SetupMessagePiConflict           = "existing extensions/phroura.ts was not written by phroura; rename or remove it"
	SetupMessageOpenCodeConflict     = "existing plugins/phroura/tui.js was not written by phroura; rename or remove it"
	SetupMessageStatuslineConflict   = "statusLine is not a command"
	SetupMessageTmuxConflict         = "conflicting tmux options"
	SetupMessageTmuxMissing          = "tmux not installed"
	SetupMessageTmuxTooOld           = "tmux 3.3 or later required"
	SetupMessageTmuxVersion          = "could not determine tmux version"
	SetupMessageTmuxRead             = "could not read running tmux options"
	SetupMessageTmuxApply            = "could not apply to the running tmux server"
	SetupMessageSizeLimit            = "target file exceeds size limit"
	SetupMessageResolve              = "cannot resolve target file or symbolic link"
	SetupMessageNotRegular           = "target is not a regular file"
	SetupMessageRead                 = "cannot read target file"
	SetupMessageWrite                = "cannot atomically write target file"
	SetupMessageConfigured           = "configured"
	SetupMessageAbsoluteDirectory    = "absolute target directory unavailable"
	SetupMessageAccessDirectory      = "cannot access target directory"
	SetupMessageDocMarkers           = "invalid phroura documentation markers"
	SetupMessageTmuxMarkers          = "invalid phroura tmux markers"
	SetupMessageTmuxParse            = "could not parse tmux configuration"
)

// Claude plugin settings and owned paths, shared by helper and terminal (§7.6).
const (
	ClaudePluginDir          = ".phroura/claude-plugin"
	ClaudeMarketplaceKey     = "phroura"
	ClaudeEnabledPluginKey   = "phroura@phroura"
	ClaudeMarketplaces       = "extraKnownMarketplaces"
	ClaudeEnabledPlugins     = "enabledPlugins"
	ClaudeMarketplaceFile    = ".claude-plugin/marketplace.json"
	ClaudePluginManifestFile = "phroura/.claude-plugin/plugin.json"
	ClaudePluginHooksFile    = "phroura/hooks/hooks.json"
	ClaudePluginModuleFile   = "phroura/hooks/context.ts"
	SetupMessagePluginTaken  = "phroura marketplace is taken"
	SetupMessagePluginOff    = "plugin turned off in Claude"
)

// The keys targets' conflicts (§7.6, ADR-0098).
const (
	SetupMessageClaudeKeysTaken  = "ctrl+x ctrl+y is taken"           // Chat's ctrl+x ctrl+y does something else
	SetupMessageClaudeKeysPrefix = "ctrl+x is taken"                  // Chat's ctrl+x alone is bound
	SetupMessageCodexKeysPlace   = "cannot place keys in config.toml" // tui.keymap is written in a form we do not edit
	SetupMessageCodexKeysPrefix  = "ctrl-x is taken"                  // another tui.keymap action starts with ctrl-x
)

func ClaudePluginMarketplace(home string) any {
	return map[string]any{"source": map[string]string{"source": "directory", "path": path.Join(home, ClaudePluginDir)}}
}

// OTel setup templates use placeholders in reports and replace them on write (§7.6).
const (
	SetupMessageClaudeOTelConflict = "telemetry is already configured"
	SetupMessageCodexOTelConflict  = "otel is already configured in config.toml"
	SetupOTelTokenPlaceholder      = "<otel token>"
	SetupOTelPortPlaceholder       = "<otel port>"
	MinSetupOTelPort               = 20000
	MaxSetupOTelPort               = 32767

	StatsDir        = ".phroura/stats"
	StatsOTelFile   = StatsDir + "/otel.json"
	StatsRootsFile  = StatsDir + "/roots.json"
	StatsCursorFile = StatsDir + "/cursor.json"
	StatsPricesFile = ".phroura/prices.json"
	StatsSocketFile = ".phroura/run/stats.sock"
	StatsTokenFile  = ".phroura/run/stats.token"

	CodexOTelBegin = "# phroura:begin otel"
	CodexOTelEnd   = "# phroura:end otel"
	CodexOTelBlock = CodexOTelBegin + "\n" +
		"[otel]\n" +
		"log_user_prompt = false\n" +
		`exporter = { otlp-http = { endpoint = "http://127.0.0.1:` + SetupOTelPortPlaceholder + `/v1/logs", protocol = "json", headers = { authorization = "Bearer ` + SetupOTelTokenPlaceholder + `" } } }` + "\n" +
		CodexOTelEnd + "\n"
)

// ClaudeOTelEnv returns the ordered env entries used for Claude's OTel setup.
func ClaudeOTelEnv() [6]struct{ Key, Value string } {
	return [6]struct{ Key, Value string }{
		{"CLAUDE_CODE_ENABLE_TELEMETRY", "1"},
		{"OTEL_LOGS_EXPORTER", "otlp"},
		{"OTEL_METRICS_EXPORTER", "none"},
		{"OTEL_EXPORTER_OTLP_PROTOCOL", "http/json"},
		{"OTEL_EXPORTER_OTLP_LOGS_ENDPOINT", "http://127.0.0.1:" + SetupOTelPortPlaceholder + "/v1/logs"},
		{"OTEL_EXPORTER_OTLP_HEADERS", "Authorization=Bearer " + SetupOTelTokenPlaceholder},
	}
}

// RenderSetupOTel fills a write template using a validated configuration.
// Its result belongs in the agent's configuration file.
func RenderSetupOTel(template string, config StatsOTelConfig) string {
	return strings.NewReplacer(
		SetupOTelPortPlaceholder, strconv.Itoa(config.Port),
		SetupOTelTokenPlaceholder, config.Token,
	).Replace(template)
}
