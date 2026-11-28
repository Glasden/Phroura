package proto

import (
	"encoding/json"
	"reflect"
	"strings"
	"testing"
)

// JSON values are the delegation examples of protocol.md §5.5, §6.12 and §7.8,
// with the document's shortened IDs and hashes swapped for real ones before
// Validate, as TestSpawnVectors does.
func TestDelegationVectors(t *testing.T) {
	tests := []struct {
		raw   string
		value any
	}{
		{`{"children":[{"kind":"codex","preset":"impl","cwd":"/home/u/wt/auth","name":"auth","resume":"8f3c2a","prompt":"实现登录接口…","round":2,"prev":"sp_0f9e","msgKey":"9c1d","writes":["internal/auth/**"],"checks":["go test ./internal/auth"]}],"wait":60}`, &AgentSpawnParams{}},
		{`{"children":[{"id":"sp_1a2b","session":"ph-auth-1","name":"auth","mode":"exec","presetFp":"3f2a","model":"gpt-6.1-sol","effort":"high"}],"wait":"background"}`, &AgentSpawnResult{}},
		{`{"id":"sp_1a2b","session":"ph-auth-1","cwd":"/home/u/wt/auth","kind":"codex","preset":"impl","mode":"exec","input":"codex exec --skip-git-repo-check -o \"$PHROURA_RESULT_FILE\" - < \"$PHROURA_PROMPT_FILE\"","prompt":"实现登录接口…","system":"只改列出的文件。","parent":"$3","parentName":"ph-web-1","parentSocket":"/tmp/tmux-1000/default","resume":"8f3c2a","name":"auth","cols":120,"rows":40,"round":2,"prev":"sp_0f9e","msgKey":"9c1d","writes":["internal/helper/chat_ready*.go"],"checks":["go vet ./internal/helper"],"presetFp":"3f2a","model":"gpt-6.1-sol","effort":"high","replace":{"tmuxId":"$5","created":"2026-11-04T09:40:00Z"}}`, &AgentLaunchParams{}},
		{`{"at":"2026-11-08T10:00:00Z","root":"/home/u/proj","format":"sha1","head":"a1b2c3d","branch":"main","dirty":{"docs/DESIGN.md":"5e1c","old.txt":"-"}}`, &FactsSnapshot{}},
		{`{"name":"chat-ready","round":2,"id":"sp_1a2b","verdict":"unmet","delegate":{"preset":"impl","kind":"codex","mode":"tui","model":"gpt-6.1-sol","effort":"high","cwd":"/home/u/wt/telescopefish","session":"ph-telescopefish-3","delivery":"launched","presetChanged":null},"claim":{"status":"done","summary":"…","reply":"","replyBytes":6812,"replyTruncated":false},"facts":{"startedAt":"2026-11-08T10:00:00Z","settledAt":"2026-11-08T10:11:02Z","seconds":662,"interim":false,"userTurns":0,"checks":[{"cmd":"go vet ./internal/helper","exit":1,"seconds":3.1,"timedOut":false,"tail":"chat_ready.go:88: unreachable code"}],"git":{"head":{"start":"a1b2c3d","end":"a1b2c3d","commits":0,"rewritten":false},"changed":[{"path":"internal/helper/chat_ready.go","status":"M","added":9,"deleted":3}],"outsideWrites":[],"sharedWith":[],"othersWrites":[],"dirtyAtStart":["docs/DESIGN.md"],"shared":true,"partial":false,"late":false},"gitError":""},"next":["phroura send chat-ready <brief>","phroura await chat-ready --recheck","phroura close chat-ready"]}`, &DelegationEnvelope{}},
	}
	for _, tc := range tests {
		if err := json.Unmarshal([]byte(tc.raw), tc.value); err != nil {
			t.Fatalf("%s: %v", tc.raw, err)
		}
		out, err := json.Marshal(tc.value)
		if err != nil {
			t.Fatal(err)
		}
		var a, b any
		if err := json.Unmarshal([]byte(tc.raw), &a); err != nil {
			t.Fatal(err)
		}
		if err := json.Unmarshal(out, &b); err != nil {
			t.Fatal(err)
		}
		if !reflect.DeepEqual(a, b) {
			t.Errorf("round trip\n got %s\nwant %s", out, tc.raw)
		}
		switch v := tc.value.(type) {
		case *AgentSpawnParams:
			v.Children[0].Prev, v.Children[0].MsgKey = "sp_0123456789abcdef", strings.Repeat("9c", 16)
		case *AgentLaunchParams:
			v.ID, v.Prev, v.MsgKey, v.PresetFp = "sp_0123456789abcdee", "sp_0123456789abcdef", strings.Repeat("9c", 16), strings.Repeat("3f", 8)
		}
		if v, ok := tc.value.(interface{ Validate() *Error }); ok {
			if e := v.Validate(); e != nil {
				t.Errorf("%s: %v", tc.raw, e)
			}
		}
	}
}

func TestDelegationSpawnValidate(t *testing.T) {
	valid := func() AgentSpawnParams {
		return AgentSpawnParams{Children: []AgentSpawnChild{{Kind: "codex", CWD: "/w", Name: "auth", Prompt: "p", Round: 1, Writes: []string{"a/**"}, Checks: []string{"go test ./..."}}}}
	}
	if p := valid(); p.Validate() != nil {
		t.Fatal(p.Validate())
	}
	bad := map[string]func(c *AgentSpawnChild){
		"writes without round": func(c *AgentSpawnChild) { c.Round = 0 },
		"no name":              func(c *AgentSpawnChild) { c.Name = "" },
		"sp_ name":             func(c *AgentSpawnChild) { c.Name = "sp_auth" },
		"negative round":       func(c *AgentSpawnChild) { c.Round = -1 },
		"prev in round 1":      func(c *AgentSpawnChild) { c.Prev = "sp_0123456789abcdef" },
		"round 2 without prev": func(c *AgentSpawnChild) { c.Round, c.Resume = 2, "01a1" },
		"round 2 without resume": func(c *AgentSpawnChild) {
			c.Round, c.Prev = 2, "sp_0123456789abcdef"
		},
		"bad prev": func(c *AgentSpawnChild) { c.Round, c.Prev, c.Resume = 2, "sp_x", "01a1" },
		"bad key":  func(c *AgentSpawnChild) { c.MsgKey = "XYZ" },
		"absolute": func(c *AgentSpawnChild) { c.Writes = []string{"/etc/**"} },
		"dotdot":   func(c *AgentSpawnChild) { c.Writes = []string{"a/../b"} },
		"dot":      func(c *AgentSpawnChild) { c.Writes = []string{"./a"} },
		"pattern":  func(c *AgentSpawnChild) { c.Writes = []string{"a/[b"} },
		"empty seg": func(c *AgentSpawnChild) {
			c.Writes = []string{"a//b"}
		},
		"too many writes": func(c *AgentSpawnChild) { c.Writes = make([]string, MaxDelegationWrites+1) },
		"check newline":   func(c *AgentSpawnChild) { c.Checks = []string{"go test\nrm -rf /"} },
		"check blank":     func(c *AgentSpawnChild) { c.Checks = []string{"  "} },
		"check long":      func(c *AgentSpawnChild) { c.Checks = []string{strings.Repeat("a", MaxDelegationCheckBytes+1)} },
		"too many checks": func(c *AgentSpawnChild) { c.Checks = make([]string, MaxDelegationChecks+1) },
	}
	for name, mutate := range bad {
		p := valid()
		mutate(&p.Children[0])
		if p.Validate() == nil {
			t.Errorf("%s: accepted", name)
		}
	}
	good := map[string]func(c *AgentSpawnChild){
		"round 2":   func(c *AgentSpawnChild) { c.Round, c.Prev, c.Resume = 2, "sp_0123456789abcdef", "01a1" },
		"read-only": func(c *AgentSpawnChild) { c.Writes = nil },
		"dir":       func(c *AgentSpawnChild) { c.Writes = []string{"docs/"} },
		"glob":      func(c *AgentSpawnChild) { c.Writes = []string{"internal/helper/chat_ready*.go", "**/*_test.go"} },
		"plain":     func(c *AgentSpawnChild) { c.Round, c.Writes, c.Checks, c.Name = 0, nil, nil, "" },
	}
	for name, mutate := range good {
		p := valid()
		mutate(&p.Children[0])
		if err := p.Validate(); err != nil {
			t.Errorf("%s: %v", name, err)
		}
	}
}

func TestDelegationLaunchValidate(t *testing.T) {
	valid := func() AgentLaunchParams {
		return AgentLaunchParams{ID: "sp_0123456789abcdee", Session: "ph-a-1", CWD: "/w", Kind: "codex", Preset: "impl", Mode: SpawnModeTUI, Input: "codex", Prompt: "p", Parent: "$3", ParentName: "ph-w-1", Name: "auth",
			Round: 2, Prev: "sp_0123456789abcdef", PresetFp: "0123456789abcdef", Model: "gpt-6.1-sol", Effort: "high",
			Replace: &SpawnReplace{TmuxID: "$5", Created: "2026-11-04T09:40:00Z"}}
	}
	if p := valid(); p.Validate() != nil {
		t.Fatal(p.Validate())
	}
	bad := map[string]func(p *AgentLaunchParams){
		"fp without round":     func(p *AgentLaunchParams) { p.Round, p.Prev, p.Replace = 0, "", nil },
		"replace without prev": func(p *AgentLaunchParams) { p.Round, p.Prev = 1, "" },
		"bad replace id":       func(p *AgentLaunchParams) { p.Replace.TmuxID = "5" },
		"bad replace time":     func(p *AgentLaunchParams) { p.Replace.Created = "yesterday" },
		"bad fp":               func(p *AgentLaunchParams) { p.PresetFp = "3F2A" },
		"bad model":            func(p *AgentLaunchParams) { p.Model = "a b" },
		"bad effort":           func(p *AgentLaunchParams) { p.Effort = "HIGH" },
		"sp_ name":             func(p *AgentLaunchParams) { p.Name = "sp_a" },
	}
	for name, mutate := range bad {
		p := valid()
		mutate(&p)
		if p.Validate() == nil {
			t.Errorf("%s: accepted", name)
		}
	}
}

func TestVerdictSettled(t *testing.T) {
	for _, v := range []string{VerdictDone, VerdictClaimed, VerdictUnmet, VerdictPartial, VerdictQuestion, VerdictFailed, VerdictNoReport, VerdictNoReply, VerdictInterrupted, VerdictCrashed, VerdictClosed} {
		if !VerdictSettled(v) {
			t.Errorf("%s not settled", v)
		}
	}
	for _, v := range []string{VerdictWorking, VerdictNeedsUser, ""} {
		if VerdictSettled(v) {
			t.Errorf("%q settled", v)
		}
	}
}

// The problems name the rule broken and, for a limit, the size and the limit;
// the CLI prints them so that a parent agent can fix a brief without reading
// the source.
func TestDelegationProblems(t *testing.T) {
	for _, tt := range []struct{ pattern, want string }{
		{"src/**", ""}, {"docs/", ""}, {"a/**/b?.[ch]", ""},
		{"", "empty pattern"},
		{strings.Repeat("a", 300), "300 bytes, at most 256"},
		{"a\tb", "has a control character"},
		{"/root", "absolute; make it relative to cwd"},
		{"a//b", "has an empty segment"},
		{"a/../b", "has a . or .. segment"},
		{"a/./b", "has a . or .. segment"},
		{"[", "malformed glob"},
	} {
		if got := WritesPatternProblem(tt.pattern); got != tt.want {
			t.Errorf("WritesPatternProblem(%q) = %q, want %q", tt.pattern, got, tt.want)
		}
		if ValidWritesPattern(tt.pattern) != (tt.want == "") {
			t.Errorf("ValidWritesPattern(%q) disagrees with its problem", tt.pattern)
		}
	}
	for _, tt := range []struct{ check, want string }{
		{"cd frontend && npx vitest run", ""},
		{strings.Repeat("x", MaxDelegationCheckBytes), ""},
		{" ", "empty command"},
		{strings.Repeat("x", 2431), "2431 bytes, at most 1024; split it into several checks"},
		{"echo\tx", "has a tab, line break or other control character"},
	} {
		if got := CheckCommandProblem(tt.check); got != tt.want {
			t.Errorf("CheckCommandProblem(%.20q) = %q, want %q", tt.check, got, tt.want)
		}
		if ValidCheckCommand(tt.check) != (tt.want == "") {
			t.Errorf("ValidCheckCommand(%.20q) disagrees with its problem", tt.check)
		}
	}
}

// This is §7.8's review example, with full spawn IDs in place of ellipses.
func TestDelegationReviewVector(t *testing.T) {
	const raw = `{
		"review": {
			"verdict": "fix",
			"blocks": [
				{"name": "auth", "id": "sp_9d1e0123456789ab", "round": 1, "verdict": "pass", "delegation": "done", "reasons": [], "findings": []},
				{"name": "store", "id": "sp_4c7a0123456789ab", "round": 2, "verdict": "fix", "delegation": "done", "reasons": ["reviewer: fix"],
				 "findings": [{"id": "store-1", "text": "internal/store/refresh.go:40 the token is written before the lock is taken"}], "findingsMore": 0},
				{"name": "api", "id": "sp_0b3f0123456789ab", "round": 1, "verdict": "excluded", "delegation": "question", "reasons": ["question"], "findings": []}
			],
			"cross": [], "crossMore": 0,
			"integration": {"path": "/home/u/proj/.phroura/worktrees/auth-review", "start": "a1b2c3d…", "applied": ["auth", "store"], "error": ""},
			"gates": [{"name": "verdict", "ok": true, "detail": "done"}, {"name": "trees", "ok": true, "detail": ""}, {"name": "integration", "ok": true, "detail": ""}]
		}
	}`
	var env DelegationEnvelope
	if err := json.Unmarshal([]byte(raw), &env); err != nil {
		t.Fatal(err)
	}
	if env.Review == nil || env.Review.Verdict != ReviewFix || len(env.Review.Blocks) != 3 ||
		env.Review.Blocks[0].Verdict != ReviewPass || env.Review.Blocks[1].Verdict != ReviewFix ||
		env.Review.Blocks[2].Verdict != ReviewExcluded {
		t.Fatalf("review = %#v", env.Review)
	}
	for _, block := range env.Review.Blocks {
		if !ValidSpawnID(block.ID) {
			t.Errorf("invalid full ID %q", block.ID)
		}
	}
	wire, err := json.Marshal(env)
	if err != nil {
		t.Fatal(err)
	}
	var want, got map[string]any
	if err := json.Unmarshal([]byte(raw), &want); err != nil {
		t.Fatal(err)
	}
	if err := json.Unmarshal(wire, &got); err != nil {
		t.Fatal(err)
	}
	// A zero remainder is equivalent to an absent optional remainder.
	blocks := want["review"].(map[string]any)["blocks"].([]any)
	delete(blocks[1].(map[string]any), "findingsMore")
	if !reflect.DeepEqual(got["review"], want["review"]) {
		t.Errorf("review did not round trip: %s", wire)
	}

	env.Review.Blocks[0].Carried, env.Review.Blocks[0].Since, env.Review.Blocks[0].FindingsMore = true, 2, 3
	wire, err = json.Marshal(env)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(wire), `"findingsMore":3,"carried":true,"since":2`) {
		t.Errorf("carry and remainder fields missing: %s", wire)
	}
	env.Review = nil
	wire, err = json.Marshal(env)
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(string(wire), `"review":`) {
		t.Errorf("absent review present in envelope: %s", wire)
	}
}
