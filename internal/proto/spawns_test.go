package proto

import (
	"bytes"
	"encoding/json"
	"fmt"
	"os"
	"reflect"
	"slices"
	"strings"
	"testing"
	"time"
	"unicode/utf8"
)

const spawnOfferVectorID = "rq_9f2c4e1a7b3d5f60819a2b3c4d5e6f70"

func TestSpawnsProtocolVectors(t *testing.T) {
	for _, section := range []struct {
		start, end string
		values     []any
	}{
		{"### 5.8 ", "## 6. ", []any{
			&AgentSpawnOfferParams{}, &PendingResult{}, &AgentSpawnResult{},
		}},
		{"### 6.30 ", "### 6.31 ", []any{&PresetsSetParams{}, &PresetsSetResult{}}},
		{"### 6.31 ", "### 6.32 ", []any{
			&TmuxLastInputParams{}, &TmuxLastInputResult{}, &TmuxLastInputResult{},
			&TmuxNoteInputParams{}, &TmuxNoteInputResult{},
		}},
		{"### 6.32 ", "### 6.33 ", []any{
			&SpawnsAcceptParams{}, &SpawnsAcceptResult{},
			&SpawnsStopParams{}, &SpawnsStopResult{},
			&SpawnsPendingParams{}, &SpawnsAnswerParams{}, &SpawnsAnswerResult{},
			&SpawnsEndedParams{}, &SpawnsStateParams{},
			&SpawnsOfferParams{}, &SpawnsOfferResult{}, &SpawnsOfferResult{}, &SpawnsOfferResult{}, &SpawnsOfferResult{},
			&SpawnsWaitParams{}, &SpawnsOfferResult{},
			&SpawnsDecideParams{}, &SpawnsDecideResult{}, &SpawnsDecideResult{},
		}},
	} {
		t.Run(strings.TrimSpace(section.start), func(t *testing.T) {
			vectors := chatSectionVectors(t, section.start, section.end)
			if len(vectors) != len(section.values) {
				t.Fatalf("vectors = %d, want %d", len(vectors), len(section.values))
			}
			for i, raw := range vectors {
				checkChatVector(t, raw, section.values[i])
			}
		})
	}
}

func TestRequestOfferedVector(t *testing.T) {
	doc, err := os.ReadFile("../../docs/protocol.md")
	if err != nil {
		t.Fatal(err)
	}
	_, section, ok := strings.Cut(string(doc), "### 5.4 ")
	if !ok {
		t.Fatal("missing section 5.4")
	}
	section, _, ok = strings.Cut(section, "### 5.5 ")
	if !ok {
		t.Fatal("missing section 5.5")
	}
	for _, line := range strings.Split(section, "\n") {
		if !strings.Contains(line, `"method":"request.offered"`) {
			continue
		}
		// Section 5.4 uses short IDs for illustration.
		line = strings.Replace(line, "rq_7", spawnOfferVectorID, 1)
		m, err := NewReader(strings.NewReader(line + "\n")).Read()
		if err != nil || m.Method != NotifyRequestOffered || !m.IsNotification() {
			t.Fatalf("request.offered notification: %v, %v", m, err)
		}
		checkChatVector(t, m.Params, &RequestOfferedParams{})
		return
	}
	t.Fatal("missing request.offered vector")
}

func TestSpawnsChannelBMethods(t *testing.T) {
	methods := []string{
		MethodPresetsSet, MethodTmuxLastInput, MethodTmuxNoteInput, MethodSpawnsAccept, MethodSpawnsStop,
		MethodSpawnsAnswer, MethodSpawnsOffer, MethodSpawnsWait, MethodSpawnsDecide,
	}
	want := []string{
		"presets.set", "tmux.lastInput", "tmux.noteInput", "spawns.accept", "spawns.stop",
		"spawns.answer", "spawns.offer", "spawns.wait", "spawns.decide",
	}
	if !slices.Equal(methods, want) {
		t.Fatalf("methods = %v, want %v", methods, want)
	}
	i := slices.Index(ChannelBMethods, MethodPresetsSet)
	if i < 0 || i+len(methods) > len(ChannelBMethods) || !slices.Equal(ChannelBMethods[i:i+len(methods)], methods) {
		t.Fatalf("new methods missing or out of order: %v", ChannelBMethods)
	}
}

func TestSpawnExecFp(t *testing.T) {
	if fp := SpawnExecFp(AgentCodex, SpawnModeTUI, "codex", "", "", "", ""); fp != "764831e2936bfc3a" {
		t.Fatalf("fingerprint = %s, want 764831e2936bfc3a", fp)
	}
}

func checkInvalidSpawnParams(t *testing.T, p interface{ Validate() *Error }) {
	t.Helper()
	if err := p.Validate(); err == nil || err.Code != CodeInvalidParams {
		t.Fatalf("Validate() = %v, want invalid_params", err)
	}
}

func testPublishedPreset() PublishedPreset {
	return PublishedPreset{Kind: AgentCodex, Mode: SpawnModeTUI, Level: "auto", Name: "impl", Command: "codex"}
}

func TestPublishedPresetValidation(t *testing.T) {
	for _, tt := range []struct {
		name   string
		change func(*PublishedPreset)
	}{
		{"kind", func(p *PublishedPreset) { p.Kind = AgentOther }},
		{"name", func(p *PublishedPreset) { p.Name = strings.Repeat("a", 33) }},
		{"mode", func(p *PublishedPreset) { p.Mode = "gui" }},
		{"level", func(p *PublishedPreset) { p.Level = "disabled" }},
		{"description too long", func(p *PublishedPreset) { p.Description = strings.Repeat("中", 201) }},
		{"description multiline", func(p *PublishedPreset) { p.Description = "first\nsecond" }},
		{"command required", func(p *PublishedPreset) { p.Command = "" }},
		{"command too long", func(p *PublishedPreset) { p.Command = strings.Repeat("x", 4096) }},
		{"resume too long", func(p *PublishedPreset) { p.Resume = strings.Repeat("x", 4096) }},
		{"delegate command too long", func(p *PublishedPreset) { p.DelegateCommand = strings.Repeat("x", 4096) }},
		{"delegate resume too long", func(p *PublishedPreset) { p.DelegateResume = strings.Repeat("x", 4096) }},
		{"command control", func(p *PublishedPreset) { p.Command = "a\nb" }},
		{"resume control", func(p *PublishedPreset) { p.Resume = "a\rb" }},
		{"delegate command control", func(p *PublishedPreset) { p.DelegateCommand = "a\t" }},
		{"delegate resume invalid UTF-8", func(p *PublishedPreset) { p.DelegateResume = "\xff" }},
		{"system too long", func(p *PublishedPreset) { p.System = strings.Repeat("x", (64<<10)+1) }},
		{"payload too long", func(p *PublishedPreset) { p.SystemPayload = strings.Repeat("x", (64<<10)+1) }},
		{"system invalid UTF-8", func(p *PublishedPreset) { p.System = "\xff" }},
		{"payload invalid UTF-8", func(p *PublishedPreset) { p.SystemPayload = "\xff" }},
		{"system NUL", func(p *PublishedPreset) { p.System = "a\x00b" }},
		{"payload NUL", func(p *PublishedPreset) { p.SystemPayload = "a\x00b" }},
		{"presetFp", func(p *PublishedPreset) { p.PresetFp = "3F2A9C1D0B4E6F70" }},
		{"model", func(p *PublishedPreset) { p.Model = strings.Repeat("x", 129) }},
		{"effort", func(p *PublishedPreset) { p.Effort = strings.Repeat("x", 17) }},
	} {
		t.Run(tt.name, func(t *testing.T) {
			p := testPublishedPreset()
			tt.change(&p)
			checkInvalidSpawnParams(t, &p)
			checkInvalidSpawnParams(t, &PresetsSetParams{Presets: []PublishedPreset{p}})
		})
	}
	p := testPublishedPreset()
	p.Description = strings.Repeat("中", 200)
	p.Command = strings.Repeat("x", 4095)
	p.System = strings.Repeat("x", (64<<10)-1) + "\n"
	if err := p.Validate(); err != nil {
		t.Fatal(err)
	}
}

func TestPublishedPresetWireUTF8(t *testing.T) {
	var p PresetsSetParams
	raw := `{"presets":[{"kind":"codex","name":"impl","mode":"tui","level":"auto","command":"codex","system":"`
	if err := json.Unmarshal([]byte(raw+"\xff"+`"}]}`), &p); err == nil {
		t.Fatal("accepted invalid UTF-8 on the wire")
	}
	if err := json.Unmarshal([]byte(raw+"\ufffd"+`"}]}`), &p); err != nil {
		t.Fatal(err)
	}
	if err := p.Validate(); err != nil {
		t.Fatal(err)
	}
}

func TestPresetsSetValidation(t *testing.T) {
	preset := testPublishedPreset()
	largeVisibility := make(map[string][]string)
	for i := range 17 {
		largeVisibility[fmt.Sprint(i)] = []string{"codex/impl"}
	}
	largeFile := make([]PublishedPreset, 16)
	payload := strings.Repeat("x", 64<<10)
	for i := range largeFile {
		largeFile[i] = preset
		largeFile[i].Name = fmt.Sprintf("preset-%d", i)
		largeFile[i].SystemPayload = payload
	}
	for _, tt := range []struct {
		name string
		p    PresetsSetParams
	}{
		{"zero running limit", PresetsSetParams{MaxRunning: new(0)}},
		{"negative running limit", PresetsSetParams{MaxRunning: new(-1)}},
		{"running limit above hard limit", PresetsSetParams{MaxRunning: new(MaxSpawnRunning + 1)}},
		{"too many visibility kinds", PresetsSetParams{Visibility: largeVisibility}},
		{"too many visibility entries", PresetsSetParams{Visibility: map[string][]string{AgentClaude: slices.Repeat([]string{"codex/impl"}, 65)}}},
		{"visibility caller", PresetsSetParams{Visibility: map[string][]string{"bogus": {"codex/impl"}}}},
		{"visibility preset kind", PresetsSetParams{Visibility: map[string][]string{AgentClaude: {"bogus/impl"}}}},
		{"visibility preset name", PresetsSetParams{Visibility: map[string][]string{AgentClaude: {"codex/impl/test"}}}},
		{"visibility missing separator", PresetsSetParams{Visibility: map[string][]string{AgentClaude: {"impl"}}}},
		{"too many presets", PresetsSetParams{Presets: make([]PublishedPreset, 65)}},
		{"off with presets", PresetsSetParams{Off: true, Presets: []PublishedPreset{preset}}},
		{"disabled with presets", PresetsSetParams{Disabled: true, Presets: []PublishedPreset{preset}}},
		{"duplicate preset", PresetsSetParams{Presets: []PublishedPreset{preset, preset}}},
		{"encoded file too large", PresetsSetParams{Presets: largeFile}},
	} {
		t.Run(tt.name, func(t *testing.T) { checkInvalidSpawnParams(t, &tt.p) })
	}
	if err := (&PresetsSetParams{MaxRunning: new(8)}).Validate(); err != nil {
		t.Fatal(err)
	}
}

func TestPresetsFileRoundTrip(t *testing.T) {
	p := PresetsSetParams{
		ListDisabled: true,
		MaxRunning:   new(4),
		Visibility:   map[string][]string{AgentClaude: {"codex/impl"}},
		Presets:      []PublishedPreset{testPublishedPreset()},
	}
	at := time.Date(2026, 11, 22, 9, 1, 12, 999, time.FixedZone("offset", 3600))
	data, err := EncodePresetsFile(p, at)
	if err != nil {
		t.Fatal(err)
	}
	var header struct {
		Version int    `json:"version"`
		At      string `json:"at"`
	}
	if err := json.Unmarshal(data, &header); err != nil {
		t.Fatal(err)
	}
	if header.Version != 1 || header.At != "2026-11-22T08:01:12Z" || bytes.Count(data, []byte("\n")) != 1 || data[len(data)-1] != '\n' {
		t.Fatalf("unexpected record %s", data)
	}
	got, ok := ParsePresetsFile(data)
	if !ok || !got.ListDisabled || got.MaxRunning == nil || *got.MaxRunning != *p.MaxRunning ||
		!slices.Equal(got.Visibility[AgentClaude], p.Visibility[AgentClaude]) || !slices.Equal(got.Presets, p.Presets) {
		t.Fatalf("ParsePresetsFile() = %+v, %v", got, ok)
	}
	if data, err := EncodePresetsFile(PresetsSetParams{Off: true}, at); err != nil || !bytes.Contains(data, []byte(`"presets":[]`)) {
		t.Fatalf("encoding empty presets = %s, %v", data, err)
	}
}

func TestParsePresetsFileSkipsInvalidFieldsAndEntries(t *testing.T) {
	raw := `{"version":1, "at":9, "off":"true", "disabled":[], "listDisabled":"false", "maxRunning":0,
		"visibility":{"claude":["nonsense"]}, "presets":[
		null, {"kind":"codex","name":"invalid","mode":"tui","level":"disabled","command":"codex"},
		{"kind":"codex","name":"typed","mode":"tui","level":"auto","command":9},
		{"kind":"codex","name":"invalid-utf8","mode":"tui","level":"auto","command":"codex","system":"INVALID_UTF8"},
		{"kind":"codex","name":"nul-system","mode":"tui","level":"auto","command":"codex","system":"a\u0000b"},
		{"kind":"codex","name":"nul-payload","mode":"tui","level":"auto","command":"codex","systemPayload":"a\u0000b"},
		{"kind":"codex","name":"impl","mode":"tui","level":"auto","command":"codex"},
		{"kind":"codex","name":"impl","mode":"tui","level":"confirm","command":"duplicate"},
		{"kind":"claude","name":"impl","mode":"exec","level":"confirm","command":"claude"}
	]}`
	data := []byte(strings.Replace(raw, "INVALID_UTF8", "\xff", 1))
	got, ok := ParsePresetsFile(data)
	if !ok || got.Off || got.Disabled || !got.ListDisabled || got.MaxRunning != nil || got.Visibility != nil ||
		len(got.Presets) != 2 || got.Presets[0] != testPublishedPreset() || got.Presets[1].Kind != AgentClaude {
		t.Fatalf("ParsePresetsFile() = %+v, %v", got, ok)
	}
	if err := got.Validate(); err != nil {
		t.Fatalf("decoded presets did not validate: %v", err)
	}
	preset, err := json.Marshal(testPublishedPreset())
	if err != nil {
		t.Fatal(err)
	}
	for _, raw := range []string{
		fmt.Sprintf(`{"version":1,"off":true,"presets":[%s]}`, preset),
		fmt.Sprintf(`{"version":1,"disabled":true,"presets":[%s]}`, preset),
		`{"version":1,"presets":"bad"}`,
		`{"version":1,"presets":[` + strings.Repeat("null,", 64) + `null]}`,
	} {
		if got, ok := ParsePresetsFile([]byte(raw)); !ok || len(got.Presets) != 0 {
			t.Errorf("expected no presets for %s, got %+v, %v", raw, got, ok)
		}
	}
}

func TestParsePresetsFileRejectsInvalidFile(t *testing.T) {
	for _, raw := range []string{"", "null", "[]", `{"version":`, `{"version":"1"}`, `{"version":2}`, `{}`, `{"version":1}{}`} {
		if _, ok := ParsePresetsFile([]byte(raw)); ok {
			t.Errorf("accepted %q", raw)
		}
	}
	data := []byte(`{"version":1}`)
	data = append(data, bytes.Repeat([]byte{' '}, (1<<20)-len(data))...)
	if _, ok := ParsePresetsFile(data); !ok {
		t.Fatal("rejected a file of exactly 1 MiB")
	}
	if _, ok := ParsePresetsFile(append(data, '\n')); ok {
		t.Fatal("accepted a file larger than 1 MiB")
	}
}

func TestSpawnsAcceptValidation(t *testing.T) {
	for _, tt := range []struct {
		name string
		p    SpawnsAcceptParams
	}{
		{"too many places", SpawnsAcceptParams{Places: make([]SpawnsPlace, 257)}},
		{"both place types", SpawnsAcceptParams{Places: []SpawnsPlace{{Repo: new("/r"), Dir: new("/d")}}}},
		{"both types with one empty", SpawnsAcceptParams{Places: []SpawnsPlace{{Repo: new(""), Dir: new("/d")}}}},
		{"no place type", SpawnsAcceptParams{Places: []SpawnsPlace{{}}}},
		{"empty repo", SpawnsAcceptParams{Places: []SpawnsPlace{{Repo: new("")}}}},
		{"relative dir", SpawnsAcceptParams{Places: []SpawnsPlace{{Dir: new("relative")}}}},
		{"unclean repo", SpawnsAcceptParams{Places: []SpawnsPlace{{Repo: new("/a/../b")}}}},
		{"place too long", SpawnsAcceptParams{Places: []SpawnsPlace{{Dir: new("/" + strings.Repeat("x", 4096))}}}},
		{"control in dir", SpawnsAcceptParams{Places: []SpawnsPlace{{Dir: new("/a\x00")}}}},
		{"invalid UTF-8 in repo", SpawnsAcceptParams{Places: []SpawnsPlace{{Repo: new("/a\xff")}}}},
	} {
		t.Run(tt.name, func(t *testing.T) { checkInvalidSpawnParams(t, &tt.p) })
	}
	p := SpawnsAcceptParams{Places: []SpawnsPlace{{Dir: new("/" + strings.Repeat("x", 4095))}}}
	if err := p.Validate(); err != nil {
		t.Fatal(err)
	}
}

func TestTmuxLastInputValidation(t *testing.T) {
	for _, p := range []TmuxLastInputParams{
		{Session: "bad:pane", ID: "$5", Created: "2026-11-04T09:40:00Z"},
		{Session: "ph-auth-1", ID: "%5", Created: "2026-11-04T09:40:00Z"},
		{Session: "ph-auth-1", ID: "$5", Created: "invalid"},
		{Session: "ph-auth-1", ID: "$5"},
	} {
		checkInvalidSpawnParams(t, &p)
	}
}

func TestTmuxNoteInputValidation(t *testing.T) {
	for _, name := range []string{"", "bad:pane", "bad.window", "ph\nname", strings.Repeat("a", 257)} {
		checkInvalidSpawnParams(t, &TmuxNoteInputParams{Session: name})
	}
}

func TestSpawnsRequestIDs(t *testing.T) {
	if !ValidRequestID(spawnOfferVectorID) {
		t.Fatal("rejected full request ID")
	}
	for _, id := range []string{
		"", "rq_7", strings.ToUpper(spawnOfferVectorID), "rq_" + strings.Repeat("A", 32),
		"rq_" + strings.Repeat("g", 32), spawnOfferVectorID + "0", spawnOfferVectorID + "\n",
	} {
		if ValidRequestID(id) {
			t.Errorf("accepted %q", id)
		}
	}
	for _, p := range []interface{ Validate() *Error }{
		&AgentSpawnOfferParams{RequestID: "rq_7", Params: *spawnParams(nil)},
		&SpawnsOfferParams{RequestID: "rq_7", Origin: Origin{Via: ViaCLI}, Params: *spawnParams(nil)},
		&SpawnsPendingParams{RequestID: "rq_7"},
		&SpawnsAnswerParams{RequestID: "rq_7"},
		&SpawnsEndedParams{RequestID: "rq_7", Reason: "expired"},
		&SpawnsWaitParams{RequestID: "rq_7"},
		&SpawnsDecideParams{RequestID: "rq_7"},
		&RequestOfferedParams{RequestID: "rq_7"},
	} {
		checkInvalidSpawnParams(t, p)
	}
}

func TestSpawnOfferValidation(t *testing.T) {
	params := *spawnParams(nil)
	parent := &SpawnParentRef{ID: "$3", Created: "2026-10-31T12:00:00Z"}
	for _, via := range []string{ViaCLI, ViaHook} {
		p := SpawnsOfferParams{RequestID: spawnOfferVectorID, Origin: Origin{Via: via}, Parent: parent, Params: params}
		if err := p.Validate(); err != nil {
			t.Fatal(err)
		}
	}
	for _, via := range []string{ViaOffer, "invalid"} {
		checkInvalidSpawnParams(t, &SpawnsOfferParams{RequestID: spawnOfferVectorID, Origin: Origin{Via: via}, Params: params})
	}
	for _, parent := range []*SpawnParentRef{
		{ID: "%3", Created: parent.Created},
		{ID: parent.ID},
		{ID: parent.ID, Created: "created\n"},
	} {
		checkInvalidSpawnParams(t, &SpawnsOfferParams{RequestID: spawnOfferVectorID, Origin: Origin{Via: ViaCLI}, Parent: parent, Params: params})
		checkInvalidSpawnParams(t, &AgentSpawnOfferParams{RequestID: spawnOfferVectorID, Parent: parent, Params: params})
	}
	for _, params := range []AgentSpawnParams{{}, {Children: params.Children, Wait: 1}} {
		checkInvalidSpawnParams(t, &SpawnsOfferParams{RequestID: spawnOfferVectorID, Origin: Origin{Via: ViaCLI}, Params: params})
		checkInvalidSpawnParams(t, &AgentSpawnOfferParams{RequestID: spawnOfferVectorID, Params: params})
	}
}

func TestSpawnOfferOutcome(t *testing.T) {
	vectors := chatSectionVectors(t, "### 5.8 ", "### 5.9 ")
	if len(vectors) != 3 {
		t.Fatalf("vectors = %d, want 3", len(vectors))
	}
	var spawned AgentSpawnResult
	if err := json.Unmarshal(vectors[2], &spawned); err != nil {
		t.Fatal(err)
	}
	failedChild := SpawnedChild{Name: "auth", Error: &SpawnChildError{Reason: "not_found", Message: "session lost"}}
	for _, tt := range []struct {
		name    string
		reply   json.RawMessage
		err     *Error
		outcome string
		reason  string
		result  *AgentSpawnResult
	}{
		{name: "pending", reply: vectors[1], outcome: SpawnOutcomePending},
		{name: "allowed", reply: vectors[2], outcome: SpawnOutcomeAllowed, result: &spawned},
		{
			name: "allowed with child error", outcome: SpawnOutcomeAllowed,
			reply:  json.RawMessage(`{"children":[{"name":"auth","error":{"reason":"not_found","message":"session lost"}}],"wait":"poll"}`),
			result: &AgentSpawnResult{Children: []SpawnedChild{failedChild}, Wait: WaitPoll},
		},
		{name: "denied", err: Errorf(CodeDenied, "user denied"), outcome: SpawnOutcomeDenied},
		{name: "withdrawn", err: Errorf(CodeCancelled, "desktop claimed"), outcome: SpawnOutcomeNone, reason: SpawnOfferReasonWithdrawn},
		{name: "busy", err: Errorf(CodeBusy, "card exists"), outcome: SpawnOutcomeNone, reason: "busy"},
		{name: "expired", err: Errorf(CodeExpired, "card expired"), outcome: SpawnOutcomeNone, reason: "expired"},
		{name: "too large", err: Errorf(CodeTooLarge, "card too large"), outcome: SpawnOutcomeNone, reason: SpawnOfferReasonTooLarge},
		{name: "data reason", err: Errorf(CodeInternalError, "error").With("reason", "future_reason"), outcome: SpawnOutcomeNone, reason: "future_reason"},
		{name: "code fallback", err: &Error{Code: CodeNotReady}, outcome: SpawnOutcomeNone, reason: "not_ready"},
		{name: "no result", outcome: SpawnOutcomeNone, reason: "internal_error"},
		{name: "malformed JSON", reply: json.RawMessage(`{"children":`), outcome: SpawnOutcomeNone, reason: "internal_error"},
		{name: "wrong child type", reply: json.RawMessage(`{"children":true}`), outcome: SpawnOutcomeNone, reason: "internal_error"},
		{name: "empty children", reply: json.RawMessage(`{"children":[]}`), outcome: SpawnOutcomeNone, reason: "internal_error"},
		{name: "unrelated result", reply: json.RawMessage(`{}`), outcome: SpawnOutcomeNone, reason: "internal_error"},
		{name: "null result", reply: json.RawMessage(`null`), outcome: SpawnOutcomeNone, reason: "internal_error"},
	} {
		t.Run(tt.name, func(t *testing.T) {
			got := SpawnOfferOutcome(tt.reply, tt.err)
			if got.Outcome != tt.outcome || got.Reason != tt.reason {
				t.Fatalf("outcome = %q, reason = %q, want %q and %q", got.Outcome, got.Reason, tt.outcome, tt.reason)
			}
			if !reflect.DeepEqual(got.Result, tt.result) {
				t.Fatalf("result = %+v, want %+v", got.Result, tt.result)
			}
		})
	}
}

func TestCutSpawnCardText(t *testing.T) {
	const limit = 16 << 10
	exact := strings.Repeat("é", limit/2)
	beforeRune := strings.Repeat("a", limit-1)
	for _, tt := range []struct {
		name, text, want string
		cut              bool
	}{
		{name: "empty"},
		{name: "exact limit", text: exact, want: exact},
		{name: "cut between runes", text: exact + "界", want: exact, cut: true},
		{name: "cut before a split rune", text: beforeRune + "界", want: beforeRune, cut: true},
	} {
		t.Run(tt.name, func(t *testing.T) {
			got, cut := CutSpawnCardText(tt.text)
			if got != tt.want || cut != tt.cut || !utf8.ValidString(got) {
				t.Fatalf("got %d bytes, cut %t, valid UTF-8 %t, want %d bytes and cut %t", len(got), cut, utf8.ValidString(got), len(tt.want), tt.cut)
			}
		})
	}
}

func TestSpawnCardTextValidation(t *testing.T) {
	const limit = 16 << 10
	atLimit := strings.Repeat("é", limit/2)
	overLimit := atLimit + "a"
	child := SpawnsPendingChild{
		Name: "auth", Kind: AgentCodex, Preset: "impl", Mode: SpawnModeTUI, Level: RequestConfirm,
		Run: strings.Repeat("x", 4095), System: atLimit, SystemPayload: atLimit, SystemCut: true,
		Prompt: atLimit, PromptBytes: limit + 1,
	}
	p := SpawnsPendingParams{RequestID: spawnOfferVectorID, Session: "ph-proj-2", ExpiresAt: "2026-11-22T08:11:00Z", Children: []SpawnsPendingChild{child}}
	if err := p.Validate(); err != nil {
		t.Fatal(err)
	}
	p.Children[0].Run = ""
	p.Children[0].PromptBytes = len(child.Prompt)
	if err := p.Validate(); err != nil {
		t.Fatal(err)
	}
	for _, tt := range []struct {
		name   string
		change func(*SpawnsPendingChild)
	}{
		{"run too long", func(c *SpawnsPendingChild) { c.Run += "x" }},
		{"run multiline", func(c *SpawnsPendingChild) { c.Run = "codex\nclaude" }},
		{"system too long", func(c *SpawnsPendingChild) { c.System = overLimit }},
		{"payload too long", func(c *SpawnsPendingChild) { c.SystemPayload = overLimit }},
		{"prompt too long", func(c *SpawnsPendingChild) { c.Prompt = overLimit }},
		{"original prompt byte count too small", func(c *SpawnsPendingChild) { c.PromptBytes = limit - 1 }},
	} {
		t.Run(tt.name, func(t *testing.T) {
			p.Children[0] = child
			tt.change(&p.Children[0])
			checkInvalidSpawnParams(t, &p)
		})
	}
}

func TestSpawnsNotificationValidation(t *testing.T) {
	preset := testPublishedPreset()
	child := SpawnsPendingChild{
		Name: "auth", Kind: preset.Kind, Preset: preset.Name, Mode: preset.Mode, Level: preset.Level,
	}
	for _, change := range []func(*SpawnsPendingParams){
		func(p *SpawnsPendingParams) { p.Session = "" },
		func(p *SpawnsPendingParams) { p.Agent = "bogus" },
		func(p *SpawnsPendingParams) { p.ExpiresAt = "invalid" },
		func(p *SpawnsPendingParams) { p.Children = nil },
		func(p *SpawnsPendingParams) { p.Children = slices.Repeat(p.Children, MaxSpawnChildren+1) },
		func(p *SpawnsPendingParams) { p.Children[0].Name = "x/y" },
		func(p *SpawnsPendingParams) { p.Children[0].Kind = "bogus" },
		func(p *SpawnsPendingParams) { p.Children[0].Preset = "x/y" },
		func(p *SpawnsPendingParams) { p.Children[0].Mode = "invalid" },
		func(p *SpawnsPendingParams) { p.Children[0].Level = "disabled" },
	} {
		p := SpawnsPendingParams{RequestID: spawnOfferVectorID, Session: "ph-proj-2", ExpiresAt: "2026-11-22T08:11:00Z", Children: []SpawnsPendingChild{child}}
		change(&p)
		checkInvalidSpawnParams(t, &p)
	}
	checkInvalidSpawnParams(t, &SpawnsStateParams{Listening: true, Reason: "replaced"})
	checkInvalidSpawnParams(t, &SpawnsStateParams{Reason: "invalid"})
	if err := (&SpawnsEndedParams{RequestID: spawnOfferVectorID, Reason: "future-reason"}).Validate(); err != nil {
		t.Fatalf("unknown end reason must still end the card: %v", err)
	}
}

func TestSpawnsDecideUnclaimedResult(t *testing.T) {
	checkChatVector(t, json.RawMessage(`{"claimed":false,"by":"phone","allow":false}`), &SpawnsDecideResult{})
	checkChatVector(t, json.RawMessage(`{"claimed":false}`), &SpawnsDecideResult{})
}

func TestParsePresetsFileUnattendedOffFailsClosed(t *testing.T) {
	for raw, want := range map[string]bool{
		"":                       false,
		`,"unattendedOff":false`: false,
		`,"unattendedOff":true`:  true,
		`,"unattendedOff":null`:  true,
		`,"unattendedOff":"no"`:  true,
	} {
		p, ok := ParsePresetsFile([]byte(`{"version":1,"at":"2026-11-22T08:00:00Z"` + raw + `,"presets":[]}`))
		if !ok || p.UnattendedOff != want {
			t.Errorf("%q: ok=%v unattendedOff=%v, want %v", raw, ok, p.UnattendedOff, want)
		}
	}
}

func TestParsePresetsFileQuietRemindOffFailsOpen(t *testing.T) {
	for raw, want := range map[string]bool{
		"":                        false,
		`,"quietRemindOff":false`: false,
		`,"quietRemindOff":true`:  true,
		`,"quietRemindOff":null`:  false,
		`,"quietRemindOff":"yes"`: false,
		`,"quietRemindOff":1`:     false,
	} {
		p, ok := ParsePresetsFile([]byte(`{"version":1,"at":"2026-11-26T08:00:00Z"` + raw + `,"presets":[]}`))
		if !ok || p.QuietRemindOff != want {
			t.Errorf("%q: ok=%v quietRemindOff=%v, want %v", raw, ok, p.QuietRemindOff, want)
		}
	}
}

func TestPresetsPlaces(t *testing.T) {
	repo, dir := "/home/u/proj/.git", "/srv/scratch"
	p := PresetsSetParams{Places: []SpawnsPlace{{Repo: &repo}, {Dir: &dir}}, Presets: []PublishedPreset{testPublishedPreset()}}
	data, err := EncodePresetsFile(p, time.Date(2026, 11, 22, 8, 0, 0, 0, time.UTC))
	if err != nil {
		t.Fatal(err)
	}
	got, ok := ParsePresetsFile(data)
	if !ok || len(got.Places) != 2 || *got.Places[0].Repo != repo || *got.Places[1].Dir != dir {
		t.Fatalf("ParsePresetsFile() = %+v, %v", got, ok)
	}
	for _, bad := range [][]SpawnsPlace{make([]SpawnsPlace, 257), {{}}, {{Repo: new("relative")}}, {{Repo: &repo, Dir: &dir}}} {
		p.Places = bad
		if err := p.Validate(); err == nil {
			t.Errorf("accepted places %+v", bad)
		}
	}
	// A null, an unknown key or both keys: the entry may mean something
	// narrower, so it is skipped rather than read as the whole place.
	raw := `{"version":1,"places":[null,{"repo":"/a"},{"dir":"rel"},{"repo":"/b","dir":"/c"},{"repo":"/e","dir":null},{"repo":null},{"repo":"/f","only":"x"},{},{"dir":null,"dir":"/g"},{"dir":"/d"},7],"presets":[]}`
	got, ok = ParsePresetsFile([]byte(raw))
	if !ok || len(got.Places) != 2 || *got.Places[0].Repo != "/a" || *got.Places[1].Dir != "/d" {
		t.Fatalf("invalid places were not skipped: %+v, %v", got.Places, ok)
	}
	got, ok = ParsePresetsFile([]byte(`{"version":1,"places":"bad","presets":[]}`))
	if !ok || got.Places != nil {
		t.Fatalf("places of the wrong type = %+v, %v", got.Places, ok)
	}
}

func TestParsePresetsFileListDisabledFailsClosed(t *testing.T) {
	for raw, want := range map[string]bool{
		"":                      false,
		`,"listDisabled":false`: false,
		`,"listDisabled":true`:  true,
		`,"listDisabled":null`:  true,
		`,"listDisabled":"no"`:  true,
	} {
		p, ok := ParsePresetsFile([]byte(`{"version":1,"at":"2026-11-22T08:00:00Z"` + raw + `,"presets":[]}`))
		if !ok || p.ListDisabled != want {
			t.Errorf("%q: ok=%v listDisabled=%v, want %v", raw, ok, p.ListDisabled, want)
		}
	}
}

func TestSpawnPlaceDecodingIsStrict(t *testing.T) {
	for _, raw := range []string{
		`{"places":[{"repo":"/a","dir":null}]}`,
		`{"places":[{"repo":"/a","worktree":"x"}]}`,
		`{"places":[{"dir":null}]}`,
		`{"places":[{}]}`,
		`{"places":[{"repo":null,"repo":"/srv/r"}]}`,
		`{"places":[{"repo":"/a","repo":"/b"}]}`,
		`{"places":[{"":"x","repo":"/a"}]}`,
		`{"places":[{"repo":"/a"} ]}x`,
	} {
		var p SpawnsAcceptParams
		if err := json.Unmarshal([]byte(raw), &p); err == nil {
			t.Errorf("accepted %s as %+v", raw, p)
		}
	}
	var p SpawnsAcceptParams
	if err := json.Unmarshal([]byte(`{"places":[{"repo":"/a"},{"dir":"/b"}]}`), &p); err != nil || p.Validate() != nil ||
		*p.Places[0].Repo != "/a" || p.Places[0].Dir != nil || *p.Places[1].Dir != "/b" || p.Places[1].Repo != nil {
		t.Fatalf("valid places = %+v, %v", p, err)
	}
}

func TestSpawnCardFingerprintIsOptional(t *testing.T) {
	card := SpawnsPendingParams{
		RequestID: "rq_9f2c4e1a7b3d5f60819a2b3c4d5e6f70", Session: "ph-proj-2", ExpiresAt: "2026-11-22T08:11:00Z",
		Children: []SpawnsPendingChild{{Name: "auth", Kind: "codex", Preset: "impl", Mode: "tui", Level: "auto", CWD: "/home/u/proj"}},
	}
	for fp, ok := range map[string]bool{"": true, "9c1d0b4e6f703f2a": true, "zz": false} {
		card.Children[0].Fp = fp
		if err := card.Validate(); (err == nil) != ok {
			t.Errorf("fp %q: %v", fp, err)
		}
	}
}
