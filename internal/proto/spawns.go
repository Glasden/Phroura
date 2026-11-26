package proto

import (
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"regexp"
	"strings"
	"time"
	"unicode/utf8"
)

const (
	presetsFileVersion   = 1
	maxPresetsFileBytes  = 1 << 20
	maxPublishedPresets  = 64
	maxVisibilityKinds   = 16
	maxVisibilityEntries = 64
	maxPresetCommand     = 4095
	maxPresetDescription = 200
	maxSpawnPlaces       = 256
)

// PresetsSetParams publishes the desktop's effective spawn presets (§6.30).
// A nil MaxRunning leaves the hard limit in effect.
type PresetsSetParams struct {
	Off      bool `json:"off"`
	Disabled bool `json:"disabled"`
	// ListDisabled: the desktop's method level for agent.presets is not auto.
	ListDisabled bool `json:"listDisabled"`
	// UnattendedOff: the desktop turned off spawning with no device online (§5.9).
	UnattendedOff bool `json:"unattendedOff"`
	// QuietRemindOff: the desktop turned off waking the coordinator after a
	// quiet half hour of background work (§7.8, ADR-0125).
	QuietRemindOff bool                `json:"quietRemindOff"`
	MaxRunning     *int                `json:"maxRunning,omitempty"`
	Visibility     map[string][]string `json:"visibility,omitempty"`
	// Places are the desktop's always-allowed locations on this server (ADR-0066).
	Places  []SpawnsPlace     `json:"places,omitempty"`
	Presets []PublishedPreset `json:"presets"`
}

// PublishedPreset is one compiled preset in presets.set and presets.json.
type PublishedPreset struct {
	Kind            string `json:"kind"`
	Name            string `json:"name"`
	Mode            string `json:"mode"`
	Level           string `json:"level"`
	Description     string `json:"description,omitempty"`
	Command         string `json:"command"`
	Resume          string `json:"resume,omitempty"`
	DelegateCommand string `json:"delegateCommand,omitempty"`
	DelegateResume  string `json:"delegateResume,omitempty"`
	System          string `json:"system,omitempty"`
	SystemPayload   string `json:"systemPayload,omitempty"`
	PresetFp        string `json:"presetFp,omitempty"`
	Model           string `json:"model,omitempty"`
	Effort          string `json:"effort,omitempty"`
}

// UnmarshalJSON rejects invalid UTF-8 before encoding/json can replace it
// with U+FFFD, which is itself valid in system text.
func (p *PublishedPreset) UnmarshalJSON(data []byte) error {
	if !utf8.Valid(data) {
		return Errorf(CodeInvalidParams, "invalid UTF-8 in published preset")
	}
	type wirePreset PublishedPreset
	return json.Unmarshal(data, (*wirePreset)(p))
}

func validSpawnPresetModeAndLevel(mode, level string) bool {
	return (mode == SpawnModeTUI || mode == SpawnModeExec) && (level == "auto" || level == RequestConfirm)
}

func (p *PublishedPreset) Validate() *Error {
	if !KnownAgent(p.Kind) || !ValidSpawnName(p.Name) {
		return Errorf(CodeInvalidParams, "invalid published preset kind or name")
	}
	if !validSpawnPresetModeAndLevel(p.Mode, p.Level) {
		return Errorf(CodeInvalidParams, "invalid published preset mode or level")
	}
	if !ValidInputLine(p.Description) || utf8.RuneCountInString(p.Description) > maxPresetDescription {
		return Errorf(CodeInvalidParams, "invalid published preset description")
	}
	if p.Command == "" {
		return Errorf(CodeInvalidParams, "published preset command is required")
	}
	for _, line := range []string{p.Command, p.Resume, p.DelegateCommand, p.DelegateResume} {
		if len(line) > maxPresetCommand || !ValidInputLine(line) {
			return Errorf(CodeInvalidParams, "invalid published preset command or resume")
		}
	}
	for _, system := range []string{p.System, p.SystemPayload} {
		if len(system) > MaxSpawnSystemBytes || !utf8.ValidString(system) || strings.ContainsRune(system, 0) {
			return Errorf(CodeInvalidParams, "invalid published preset system text")
		}
	}
	if p.PresetFp != "" && !ValidPresetFp(p.PresetFp) ||
		p.Model != "" && !ValidPresetModel(p.Model) ||
		p.Effort != "" && !ValidPresetEffort(p.Effort) {
		return Errorf(CodeInvalidParams, "invalid published preset fingerprint, model or effort")
	}
	return nil
}

func validPresetsMaxRunning(n *int) bool {
	return n == nil || *n >= 1 && *n <= MaxSpawnRunning
}

func validPresetsVisibility(visibility map[string][]string) bool {
	if len(visibility) > maxVisibilityKinds {
		return false
	}
	for caller, visible := range visibility {
		if !KnownAgent(caller) || len(visible) > maxVisibilityEntries {
			return false
		}
		for _, entry := range visible {
			kind, name, ok := strings.Cut(entry, "/")
			if !ok || !KnownAgent(kind) || !ValidSpawnName(name) {
				return false
			}
		}
	}
	return true
}

func (p *PresetsSetParams) validateFields() *Error {
	if !validPresetsMaxRunning(p.MaxRunning) || !validPresetsVisibility(p.Visibility) {
		return Errorf(CodeInvalidParams, "invalid published preset running limit or visibility")
	}
	if err := validateSpawnPlaces(p.Places); err != nil {
		return err
	}
	if len(p.Presets) > maxPublishedPresets || len(p.Presets) != 0 && (p.Off || p.Disabled) {
		return Errorf(CodeInvalidParams, "invalid number of published presets")
	}
	seen := make(map[[2]string]bool, len(p.Presets))
	for i := range p.Presets {
		preset := &p.Presets[i]
		if err := preset.Validate(); err != nil {
			return err
		}
		key := [2]string{preset.Kind, preset.Name}
		if seen[key] {
			return Errorf(CodeInvalidParams, "duplicate published preset")
		}
		seen[key] = true
	}
	return nil
}

func (p *PresetsSetParams) Validate() *Error {
	// The RFC 3339 timestamp has a fixed encoded length.
	_, err := EncodePresetsFile(*p, time.Time{})
	return err
}

type PresetsSetResult struct {
	Changed bool `json:"changed"`
}

// EncodePresetsFile validates and encodes a presets.json record, including
// its trailing newline. The caller checks connection tokens and writes the file.
func EncodePresetsFile(p PresetsSetParams, at time.Time) ([]byte, *Error) {
	if err := p.validateFields(); err != nil {
		return nil, err
	}
	if p.Presets == nil {
		p.Presets = []PublishedPreset{}
	}
	record := struct {
		Version int       `json:"version"`
		At      time.Time `json:"at"`
		PresetsSetParams
	}{Version: presetsFileVersion, At: at.UTC().Truncate(time.Second), PresetsSetParams: p}
	data, err := json.Marshal(record)
	if err != nil || len(data)+1 > maxPresetsFileBytes {
		return nil, Errorf(CodeInvalidParams, "published preset file cannot be encoded within 1 MiB")
	}
	return append(data, '\n'), nil
}

// ParsePresetsFile decodes presets.json after the caller has checked the file's
// type and ownership. Invalid optional settings and presets are skipped (§6.30).
func ParsePresetsFile(data []byte) (PresetsSetParams, bool) {
	var record struct {
		Version    int             `json:"version"`
		Off        json.RawMessage `json:"off"`
		Disabled   json.RawMessage `json:"disabled"`
		List       json.RawMessage `json:"listDisabled"`
		Unattended json.RawMessage `json:"unattendedOff"`
		Quiet      json.RawMessage `json:"quietRemindOff"`
		MaxRunning json.RawMessage `json:"maxRunning"`
		Visibility json.RawMessage `json:"visibility"`
		Places     json.RawMessage `json:"places"`
		Presets    json.RawMessage `json:"presets"`
	}
	var p PresetsSetParams
	if len(data) > maxPresetsFileBytes || json.Unmarshal(data, &record) != nil || record.Version != presetsFileVersion {
		return p, false
	}
	// Each raw value is decoded separately so a bad field cannot stop the rest.
	_ = json.Unmarshal(record.Off, &p.Off)
	_ = json.Unmarshal(record.Disabled, &p.Disabled)
	// Omitted is false; anything but a JSON boolean fails closed.
	if s := string(bytes.TrimSpace(record.List)); s != "" && s != "false" {
		p.ListDisabled = true
	}
	if s := string(bytes.TrimSpace(record.Unattended)); s != "" && s != "false" {
		p.UnattendedOff = true
	}
	// Only a JSON true turns the reminder off: a bad value reminds (ADR-0125).
	_ = json.Unmarshal(record.Quiet, &p.QuietRemindOff)
	var places []json.RawMessage
	if json.Unmarshal(record.Places, &places) == nil && len(places) <= maxSpawnPlaces {
		for _, raw := range places {
			var place SpawnsPlace
			if json.Unmarshal(raw, &place) == nil && validSpawnPlace(place) {
				p.Places = append(p.Places, place)
			}
		}
	}
	if json.Unmarshal(record.MaxRunning, &p.MaxRunning) != nil || !validPresetsMaxRunning(p.MaxRunning) {
		p.MaxRunning = nil
	}
	if json.Unmarshal(record.Visibility, &p.Visibility) != nil || !validPresetsVisibility(p.Visibility) {
		p.Visibility = nil
	}
	var entries []json.RawMessage
	if p.Off || p.Disabled || json.Unmarshal(record.Presets, &entries) != nil || len(entries) > maxPublishedPresets {
		return p, true
	}
	seen := make(map[[2]string]bool, len(entries))
	for _, raw := range entries {
		var preset PublishedPreset
		if json.Unmarshal(raw, &preset) != nil || preset.Validate() != nil {
			continue
		}
		key := [2]string{preset.Kind, preset.Name}
		if !seen[key] {
			p.Presets = append(p.Presets, preset)
			seen[key] = true
		}
	}
	return p, true
}

// TmuxLastInputParams identifies a tmux session on the serve's socket (§6.31).
type TmuxLastInputParams struct {
	Session string `json:"session"`
	ID      string `json:"id"`
	Created string `json:"created"`
}

func (p *TmuxLastInputParams) Validate() *Error {
	if !validTarget(p.Session) || !ValidTmuxSessionID(p.ID) || !validRFC3339(p.Created) {
		return Errorf(CodeInvalidParams, "invalid tmux session identity")
	}
	return nil
}

type TmuxLastInputResult struct {
	At string `json:"at,omitempty"`
}

// TmuxNoteInputParams reports terminal input in a session (§6.31).
type TmuxNoteInputParams struct {
	Session string `json:"session"`
}

func (p *TmuxNoteInputParams) Validate() *Error {
	if !validTarget(p.Session) {
		return Errorf(CodeInvalidParams, "invalid tmux session name")
	}
	return nil
}

type TmuxNoteInputResult struct{}

// SpawnsPlace is exactly one allowed repository or directory (§6.32).
type SpawnsPlace struct {
	Repo *string `json:"repo,omitempty"`
	Dir  *string `json:"dir,omitempty"`
}

var errSpawnPlace = errors.New("a spawn place is one object with only a repo or a dir string")

// UnmarshalJSON accepts only {"repo": "…"} or {"dir": "…"}. A key it does not
// know might narrow the place, and a null might be read as absent: such an
// entry is refused rather than read as the whole repository (ADR-0066).
func (place *SpawnsPlace) UnmarshalJSON(data []byte) error {
	// Read token by token: a map would let a repeated key hide the first.
	dec := json.NewDecoder(bytes.NewReader(data))
	if t, err := dec.Token(); err != nil || t != json.Delim('{') {
		return errSpawnPlace
	}
	keys := 0
	var key, value string
	for dec.More() {
		t, err := dec.Token()
		name, ok := t.(string)
		if err != nil || !ok {
			return errSpawnPlace
		}
		var raw json.RawMessage
		if keys++; keys > 1 || dec.Decode(&raw) != nil || bytes.Equal(bytes.TrimSpace(raw), []byte("null")) || json.Unmarshal(raw, &value) != nil {
			return errSpawnPlace
		}
		key = name
	}
	if _, err := dec.Token(); err != nil {
		return errSpawnPlace
	}
	switch key {
	case "repo":
		*place = SpawnsPlace{Repo: &value}
	case "dir":
		*place = SpawnsPlace{Dir: &value}
	default:
		return errSpawnPlace
	}
	return nil
}

func validSpawnPlace(place SpawnsPlace) bool {
	switch {
	case place.Repo != nil && place.Dir == nil && ValidUsagePath(*place.Repo):
	case place.Dir != nil && place.Repo == nil && ValidUsagePath(*place.Dir):
	default:
		return false
	}
	return true
}

func validateSpawnPlaces(places []SpawnsPlace) *Error {
	if len(places) > maxSpawnPlaces {
		return Errorf(CodeInvalidParams, "too many spawn places")
	}
	for _, place := range places {
		if !validSpawnPlace(place) {
			return Errorf(CodeInvalidParams, "spawn place needs exactly one clean absolute repo or dir")
		}
	}
	return nil
}

// SpawnsAcceptParams starts the phone stand-in. An old phone's trust records
// are unknown fields now and are ignored (ADR-0097).
type SpawnsAcceptParams struct {
	Places []SpawnsPlace `json:"places"`
}

func (p *SpawnsAcceptParams) Validate() *Error { return validateSpawnPlaces(p.Places) }

type SpawnsAcceptResult struct {
	Listening bool `json:"listening"`
}

type SpawnsStopParams struct{}

func (*SpawnsStopParams) Validate() *Error { return nil }

type SpawnsStopResult struct{}

// SpawnCardTextBytes is the per-field byte limit for prompt, system and
// systemPayload in spawns.pending (§6.32).
const SpawnCardTextBytes = 16 << 10

// CutSpawnCardText cuts UTF-8 text at a rune boundary to fit a spawn card.
// The bool reports whether the text was shortened.
func CutSpawnCardText(s string) (string, bool) {
	if len(s) <= SpawnCardTextBytes {
		return s, false
	}
	end := SpawnCardTextBytes
	for end > 0 && !utf8.RuneStart(s[end]) {
		end--
	}
	return s[:end], true
}

// SpawnsPendingChild holds the details shown on the phone's card (§6.32).
type SpawnsPendingChild struct {
	Name   string `json:"name"`
	Kind   string `json:"kind"`
	Preset string `json:"preset"`
	Mode   string `json:"mode"`
	Level  string `json:"level"`
	// Fp is the execution fingerprint (§5.8). Phones from before ADR-0097
	// fail to read a card without it; newer ones ignore it.
	Fp              string   `json:"fp,omitempty"`
	Command         string   `json:"command"`
	Resume          string   `json:"resume"`
	DelegateCommand string   `json:"delegateCommand"`
	DelegateResume  string   `json:"delegateResume"`
	SystemPayload   string   `json:"systemPayload"`
	System          string   `json:"system"`
	SystemCut       bool     `json:"systemCut"`
	Run             string   `json:"run"`
	CWD             string   `json:"cwd"`
	Worktree        string   `json:"worktree"`
	Repo            string   `json:"repo"`
	Others          []string `json:"others"`
	Prompt          string   `json:"prompt"`
	PromptBytes     int      `json:"promptBytes"`
	Round           int      `json:"round"`
	Replaces        string   `json:"replaces"`
	RecentInput     bool     `json:"recentInput"`
	Outside         bool     `json:"outside"`
	Writes          []string `json:"writes,omitempty"`
	Checks          []string `json:"checks,omitempty"`
}

type SpawnsPendingParams struct {
	RequestID string               `json:"requestId"`
	Session   string               `json:"session"`
	Agent     string               `json:"agent,omitempty"`
	Offered   bool                 `json:"offered"`
	Quiet     bool                 `json:"quiet"`
	ExpiresAt string               `json:"expiresAt"`
	Children  []SpawnsPendingChild `json:"children"`
}

func (p *SpawnsPendingParams) Validate() *Error {
	if err := validateSpawnRequestID(p.RequestID); err != nil {
		return err
	}
	if !validTarget(p.Session) || p.Agent != "" && !KnownAgent(p.Agent) || !validRFC3339(p.ExpiresAt) {
		return Errorf(CodeInvalidParams, "invalid spawn card session, agent or expiry")
	}
	if len(p.Children) == 0 || len(p.Children) > MaxSpawnChildren {
		return Errorf(CodeInvalidParams, "invalid number of spawn card children")
	}
	for _, c := range p.Children {
		if !KnownAgent(c.Kind) || !ValidSpawnName(c.Name) || !ValidSpawnName(c.Preset) ||
			!validSpawnPresetModeAndLevel(c.Mode, c.Level) || c.Fp != "" && !ValidPresetFp(c.Fp) {
			return Errorf(CodeInvalidParams, "invalid spawn card child")
		}
		if len(c.Run) > MaxSpawnLineBytes || !ValidInputLine(c.Run) {
			return Errorf(CodeInvalidParams, "invalid spawn card run command")
		}
		if len(c.Prompt) > SpawnCardTextBytes || len(c.System) > SpawnCardTextBytes ||
			len(c.SystemPayload) > SpawnCardTextBytes || c.PromptBytes < len(c.Prompt) {
			return Errorf(CodeInvalidParams, "invalid spawn card text length")
		}
	}
	return nil
}

// SpawnsAnswerParams answers a phone card. An old phone's trust is ignored (ADR-0097).
type SpawnsAnswerParams struct {
	RequestID   string `json:"requestId"`
	Allow       bool   `json:"allow"`
	AllowPlaces bool   `json:"allowPlaces"`
}

func (p *SpawnsAnswerParams) Validate() *Error { return validateSpawnRequestID(p.RequestID) }

type SpawnsAnswerResult struct {
	Places []SpawnsPlace `json:"places"`
}

// Reasons for spawns.ended (§6.32).
const (
	SpawnEndedReasonAllowed       = "allowed"
	SpawnEndedReasonDenied        = "denied"
	SpawnEndedReasonExpired       = "expired"
	SpawnEndedReasonCancelled     = "cancelled"
	SpawnEndedReasonDesktop       = "desktop"
	SpawnEndedReasonSessionClosed = "session_closed"
	SpawnEndedReasonOff           = "off"
	SpawnEndedReasonGone          = "gone"
	SpawnEndedReasonFailed        = "failed"
)

type SpawnsEndedParams struct {
	RequestID string `json:"requestId"`
	Reason    string `json:"reason"`
}

func (p *SpawnsEndedParams) Validate() *Error {
	// Unknown reasons also end a card (§6.32).
	return validateSpawnRequestID(p.RequestID)
}

type SpawnsStateParams struct {
	Listening bool   `json:"listening"`
	Reason    string `json:"reason"`
}

func (p *SpawnsStateParams) Validate() *Error {
	if p.Listening || p.Reason != "replaced" && p.Reason != "failed" {
		return Errorf(CodeInvalidParams, "invalid stopped spawn listener state")
	}
	return nil
}

// SpawnsOfferParams is the desktop's request to forward a batch (§6.32).
type SpawnsOfferParams struct {
	RequestID string           `json:"requestId"`
	Origin    Origin           `json:"origin"`
	Parent    *SpawnParentRef  `json:"parent,omitempty"`
	Params    AgentSpawnParams `json:"params"`
	Quiet     bool             `json:"quiet"`
}

// SpawnParentRef is the parent session the desktop resolved for a forwarded
// batch (§5.8). The phone's serve resolves the origin again and requires the
// same tmux session.
type SpawnParentRef struct {
	ID      string `json:"id"`
	Created string `json:"created"`
}

func (p *SpawnParentRef) validate() *Error {
	if p != nil && (!ValidTmuxSessionID(p.ID) || p.Created == "" || len(p.Created) > 64 || !ValidInputLine(p.Created)) {
		return Errorf(CodeInvalidParams, "invalid parent session")
	}
	return nil
}

func (p *SpawnsOfferParams) Validate() *Error {
	switch p.Origin.Via {
	case ViaCLI, ViaHook:
	default:
		return Errorf(CodeInvalidParams, "invalid origin via")
	}
	if err := p.Parent.validate(); err != nil {
		return err
	}
	return validateSpawnOffer(p.RequestID, &p.Params)
}

// Outcomes of spawns.offer and spawns.wait (§6.32).
const (
	SpawnOutcomePending = "pending"
	SpawnOutcomeAllowed = "allowed"
	SpawnOutcomeDenied  = "denied"
	SpawnOutcomeNone    = "none"
)

// Reasons for a none outcome in spawns.offer or spawns.wait (§6.32).
const (
	SpawnOfferReasonAbsent    = "absent"
	SpawnOfferReasonWithdrawn = "withdrawn"
	SpawnOfferReasonLost      = "lost"
	SpawnOfferReasonTooLarge  = "too_large"
)

// SpawnsOfferResult is shared by spawns.offer and spawns.wait. Result accompanies
// SpawnOutcomeAllowed; Reason accompanies SpawnOutcomeNone.
type SpawnsOfferResult struct {
	Outcome string            `json:"outcome"`
	Result  *AgentSpawnResult `json:"result,omitempty"`
	Reason  string            `json:"reason,omitempty"`
}

// SpawnOfferOutcome maps a phone reply to a channel B result (§6.32).
// Callers handle connection failures and keep waiting on pending replies.
func SpawnOfferOutcome(result json.RawMessage, err *Error) SpawnsOfferResult {
	if err != nil {
		switch err.Code {
		case CodeDenied:
			return SpawnsOfferResult{Outcome: SpawnOutcomeDenied}
		case CodeCancelled:
			return SpawnsOfferResult{Outcome: SpawnOutcomeNone, Reason: SpawnOfferReasonWithdrawn}
		default:
			return SpawnsOfferResult{Outcome: SpawnOutcomeNone, Reason: err.Reason()}
		}
	}
	var pending PendingResult
	if json.Unmarshal(result, &pending) == nil {
		if pending.Pending {
			return SpawnsOfferResult{Outcome: SpawnOutcomePending}
		}
		var spawned AgentSpawnResult
		if json.Unmarshal(result, &spawned) == nil && len(spawned.Children) > 0 {
			return SpawnsOfferResult{Outcome: SpawnOutcomeAllowed, Result: &spawned}
		}
	}
	return SpawnsOfferResult{Outcome: SpawnOutcomeNone, Reason: ReasonOf(CodeInternalError)}
}

type SpawnsWaitParams struct {
	RequestID string `json:"requestId"`
}

func (p *SpawnsWaitParams) Validate() *Error { return validateSpawnRequestID(p.RequestID) }

type SpawnsDecideParams struct {
	RequestID string `json:"requestId"`
	Allow     bool   `json:"allow"`
}

func (p *SpawnsDecideParams) Validate() *Error { return validateSpawnRequestID(p.RequestID) }

type SpawnsDecideResult struct {
	Claimed bool   `json:"claimed"`
	By      string `json:"by,omitempty"`
	Allow   *bool  `json:"allow,omitempty"`
}

// AgentSpawnOfferParams carries the original spawn request to phone.sock (§5.8).
type AgentSpawnOfferParams struct {
	RequestID string           `json:"requestId"`
	Parent    *SpawnParentRef  `json:"parent,omitempty"`
	Params    AgentSpawnParams `json:"params"`
	Quiet     bool             `json:"quiet"`
}

func (p *AgentSpawnOfferParams) Validate() *Error {
	if err := p.Parent.validate(); err != nil {
		return err
	}
	return validateSpawnOffer(p.RequestID, &p.Params)
}

func validateSpawnOffer(id string, params *AgentSpawnParams) *Error {
	if err := validateSpawnRequestID(id); err != nil {
		return err
	}
	if params.Wait != 0 {
		return Errorf(CodeInvalidParams, "a spawn offer cannot wait")
	}
	return params.Validate()
}

// RequestOfferedParams is the request.offered notification (§5.4).
type RequestOfferedParams struct {
	RequestID string `json:"requestId"`
}

func (p *RequestOfferedParams) Validate() *Error { return validateSpawnRequestID(p.RequestID) }

var requestID = regexp.MustCompile(`^rq_[0-9a-f]{32}$`)

// ValidRequestID reports whether s is a request ID in the form required by §5.8.
func ValidRequestID(s string) bool { return requestID.MatchString(s) }

func validateSpawnRequestID(id string) *Error {
	if !ValidRequestID(id) {
		return Errorf(CodeInvalidParams, "requestId must be rq_ followed by 32 lowercase hex digits")
	}
	return nil
}

// SpawnExecFp computes the execution fingerprint the phone stand-in uses to
// recheck an answered card against the current presets (§5.8).
func SpawnExecFp(kind, mode, command, resume, delegateCommand, delegateResume, systemPayload string) string {
	fields := []string{kind, mode, command, resume, delegateCommand, delegateResume, systemPayload}
	sum := sha256.Sum256([]byte(strings.Join(fields, "\x00")))
	return hex.EncodeToString(sum[:8])
}
