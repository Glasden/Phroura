package proto

import (
	"encoding/json"
	"reflect"
	"strconv"
	"strings"
	"testing"
)

// JSON values are the examples of protocol.md §5.5, §6.5, §6.12 and §7.7. The
// document's IDs are shortened, as it says; Validate wants a real one, so the
// test swaps it in before it validates.
func TestSpawnVectors(t *testing.T) {
	tests := []struct {
		raw   string
		value any
	}{
		{`{"children":[{"kind":"codex","preset":"impl","cwd":"/home/u/wt/auth","name":"auth","resume":"8f3c2a","prompt":"实现登录接口…"}],"wait":60}`, &AgentSpawnParams{}},
		{`{"children":[{"id":"sp_1a2b","session":"ph-auth-1","name":"auth","mode":"exec"}]}`, &AgentSpawnResult{}},
		{`{"children":[{"name":"auth","error":{"reason":"not_found","message":"…"}}]}`, &AgentSpawnResult{}},
		{`{"presets":[{"name":"default","kind":"codex","mode":"tui","level":"confirm","description":""},{"name":"impl","kind":"codex","mode":"exec","level":"auto","description":"实现任务"}]}`, &AgentPresetsResult{}},
		{`{"cwd":"/home/u/wt/auth/../auth","parentCwd":"/home/u/proj"}`, &AgentCheckCwdParams{}},
		{`{"cwd":"/home/u/wt/auth","sameRepo":true,"worktree":"/home/u/wt/auth","repo":"/home/u/proj/.git","sessions":["ph-proj-2"]}`, &AgentCheckCwdResult{}},
		{`{"id":"sp_1a2b","session":"ph-auth-1","cwd":"/home/u/wt/auth","kind":"codex","preset":"impl","mode":"exec","input":"codex exec --skip-git-repo-check -o \"$PHROURA_RESULT_FILE\" - < \"$PHROURA_PROMPT_FILE\"","prompt":"实现登录接口…","system":"只改列出的文件。","parent":"$3","parentName":"ph-web-1","parentSocket":"/tmp/tmux-1000/default","resume":"8f3c2a","name":"auth","cols":120,"rows":40}`, &AgentLaunchParams{}},
		{`{"id":"sp_1a2b","session":"ph-auth-1","tmuxId":"$7","created":"2026-11-04T10:00:00Z"}`, &AgentLaunchResult{}},
		{`{"id":"sp_1a2b","parent":"$3","name":"auth","preset":"impl","state":"starting","reason":"no_signal"}`, &TmuxSpawn{}},
		{`{"e":"1a2b3c","at":"2026-11-04T10:00:03Z","via":"hook","event":"Stop","state":"idle","turnEnd":true,"sessionId":"01a1","turnId":"01a1","transcript":"/home/u/.codex/sessions/x.jsonl","reply":true}`, &SpawnEvent{}},
		{`{"e":"1a2b3d","at":"2026-11-04T10:00:03Z","via":"serve","event":"state","state":"closed","reason":"session_closed"}`, &SpawnEvent{}},
		{`{"code":0,"at":"2026-11-04T10:00:03Z"}`, &SpawnExit{}},
		{`{"id":"sp_1a2b","state":"idle","session":"ph-auth-1","agentSessionId":"01a1","turn":1,"reply":"…","replyTruncated":false,"subagents":false,"background":false,"reason":""}`, &SpawnJoinResult{}},
		{`{"children":[{"id":"sp_1a2b","name":"auth","session":"ph-auth-1","kind":"codex","mode":"exec","state":"running","reason":"","parent":"$3","created":"2026-11-04T10:00:00Z"}]}`, &SpawnChildrenResult{}},
	}
	for _, tc := range tests {
		if err := json.Unmarshal([]byte(tc.raw), tc.value); err != nil {
			t.Fatalf("%s: %v", tc.raw, err)
		}
		// The two-way check first, so that it sees the document's ID.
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
		if l, ok := tc.value.(*AgentLaunchParams); ok {
			l.ID = "sp_0123456789abcdef"
		}
		if v, ok := tc.value.(interface{ Validate() *Error }); ok {
			if e := v.Validate(); e != nil {
				t.Errorf("%s: %v", tc.raw, e)
			}
		}
	}
}

func TestSpawnStartedEvent(t *testing.T) {
	code := 130
	raw, err := json.Marshal(SpawnEvent{E: "1", At: "t", Via: SpawnViaSpawn, Event: SpawnEventExited, Code: &code, Suspended: true})
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(raw), `"code":130`) || !strings.Contains(string(raw), `"suspended":true`) {
		t.Fatalf("exited line = %s", raw)
	}
	zero := 0
	raw, err = json.Marshal(SpawnEvent{Code: &zero})
	if err != nil || !strings.Contains(string(raw), `"code":0`) {
		t.Fatalf("a zero exit code must stay on the line: %s, %v", raw, err)
	}
}

func spawnParams(mutate func(*AgentSpawnChild)) *AgentSpawnParams {
	c := AgentSpawnChild{Kind: AgentCodex, CWD: "/home/u/proj", Prompt: "do it"}
	if mutate != nil {
		mutate(&c)
	}
	return &AgentSpawnParams{Children: []AgentSpawnChild{c}}
}

func TestAgentSpawnValidate(t *testing.T) {
	bad := map[string]func(*AgentSpawnChild){
		"kind":          func(c *AgentSpawnChild) { c.Kind = "nope" },
		"preset":        func(c *AgentSpawnChild) { c.Preset = "a b" },
		"relative cwd":  func(c *AgentSpawnChild) { c.CWD = "proj" },
		"tilde cwd":     func(c *AgentSpawnChild) { c.CWD = "~/proj" },
		"nul cwd":       func(c *AgentSpawnChild) { c.CWD = "/a\x00b" },
		"name space":    func(c *AgentSpawnChild) { c.Name = "a b" },
		"name dollar":   func(c *AgentSpawnChild) { c.Name = "$x" },
		"name long":     func(c *AgentSpawnChild) { c.Name = strings.Repeat("a", 33) },
		"resume":        func(c *AgentSpawnChild) { c.Resume = "a b;rm" },
		"no prompt":     func(c *AgentSpawnChild) { c.Prompt = "" },
		"long prompt":   func(c *AgentSpawnChild) { c.Prompt = strings.Repeat("a", MaxSpawnPromptBytes+1) },
		"nul prompt":    func(c *AgentSpawnChild) { c.Prompt = "a\x00b" },
		"binary prompt": func(c *AgentSpawnChild) { c.Prompt = "a\xffb" },
	}
	for name, mutate := range bad {
		if e := spawnParams(mutate).Validate(); e == nil || e.Code != CodeInvalidParams {
			t.Errorf("%s: %v, want invalid_params", name, e)
		}
	}
	// The prompt's limit is in bytes, not characters (§4.3).
	wide := strings.Repeat("字", MaxSpawnPromptBytes/3+1)
	if e := spawnParams(func(c *AgentSpawnChild) { c.Prompt = wide }).Validate(); e == nil {
		t.Error("a prompt over the limit in bytes passed")
	}
	if e := spawnParams(func(c *AgentSpawnChild) { c.Prompt = strings.Repeat("a", MaxSpawnPromptBytes) }).Validate(); e != nil {
		t.Errorf("a prompt at the limit: %v", e)
	}
	if e := spawnParams(nil).Validate(); e != nil {
		t.Errorf("minimal: %v", e)
	}
	if e := (&AgentSpawnParams{}).Validate(); e == nil {
		t.Error("no children passed")
	}
	nine := &AgentSpawnParams{}
	for range MaxSpawnChildren + 1 {
		nine.Children = append(nine.Children, spawnParams(nil).Children[0])
	}
	if e := nine.Validate(); e == nil {
		t.Error("nine children passed")
	}
	twice := &AgentSpawnParams{Children: []AgentSpawnChild{{Kind: AgentCodex, CWD: "/a", Name: "x", Prompt: "p"}, {Kind: AgentCodex, CWD: "/b", Name: "x", Prompt: "p"}}}
	if e := twice.Validate(); e == nil {
		t.Error("the same name twice in a batch passed")
	}
	big := &AgentSpawnParams{}
	for i := range MaxSpawnChildren {
		big.Children = append(big.Children, AgentSpawnChild{Kind: AgentCodex, CWD: "/a", Name: "n" + strconv.Itoa(i), Prompt: strings.Repeat("a", MaxSpawnPromptBytes)})
	}
	if e := big.Validate(); e == nil {
		t.Error("children over the total limit passed")
	}
	if e := (&AgentSpawnParams{Children: spawnParams(nil).Children, Wait: MaxWait + 1}).Validate(); e == nil {
		t.Error("wait over the limit passed")
	}
	if got := (AgentSpawnChild{}).PresetName(); got != DefaultSpawnPreset {
		t.Errorf("PresetName = %q", got)
	}
}

func TestAgentLaunchValidate(t *testing.T) {
	good := func() *AgentLaunchParams {
		return &AgentLaunchParams{ID: "sp_0123456789abcdef", Session: "ph-auth-1", CWD: "/home/u/wt", Kind: AgentCodex, Preset: "impl", Mode: SpawnModeExec,
			Input: "codex exec -", Prompt: "p", Parent: "$3", ParentName: "ph-web-1", ParentSocket: "/tmp/tmux-1000/default", Name: "auth"}
	}
	if e := good().Validate(); e != nil {
		t.Fatal(e)
	}
	bad := map[string]func(*AgentLaunchParams){
		"long system":   func(p *AgentLaunchParams) { p.System = strings.Repeat("a", MaxSpawnSystemBytes+1) },
		"nul system":    func(p *AgentLaunchParams) { p.System = "a\x00b" },
		"binary system": func(p *AgentLaunchParams) { p.System = "a\xffb" },
		"short id":      func(p *AgentLaunchParams) { p.ID = "sp_1a2b" },
		"traversal":     func(p *AgentLaunchParams) { p.ID = "../../x" },
		"session":       func(p *AgentLaunchParams) { p.Session = "a.b" },
		"dollar":        func(p *AgentLaunchParams) { p.Session = "a$b" },
		"backslash":     func(p *AgentLaunchParams) { p.Session = `a\b` },
		"cwd":           func(p *AgentLaunchParams) { p.CWD = "x" },
		"kind":          func(p *AgentLaunchParams) { p.Kind = "nope" },
		"preset":        func(p *AgentLaunchParams) { p.Preset = "" },
		"mode":          func(p *AgentLaunchParams) { p.Mode = "other" },
		"no input":      func(p *AgentLaunchParams) { p.Input = "" },
		"two lines":     func(p *AgentLaunchParams) { p.Input = "a\nb" },
		"parent":        func(p *AgentLaunchParams) { p.Parent = "3" },
		"parent name":   func(p *AgentLaunchParams) { p.ParentName = "" },
		"socket":        func(p *AgentLaunchParams) { p.ParentSocket = "tmux" },
		"resume":        func(p *AgentLaunchParams) { p.Resume = "$(x)" },
		"name":          func(p *AgentLaunchParams) { p.Name = "" },
		"cols":          func(p *AgentLaunchParams) { p.Cols = -1 },
		"rows":          func(p *AgentLaunchParams) { p.Rows = MaxTmuxWindowSize + 1 },
		"prompt":        func(p *AgentLaunchParams) { p.Prompt = "" },
		"agy system and prompt": func(p *AgentLaunchParams) {
			p.Kind, p.System, p.Prompt = AgentAgy, strings.Repeat("s", MaxSpawnSystemBytes), strings.Repeat("p", MaxSpawnPromptBytes-MaxSpawnSystemBytes+1)
		},
	}
	// Only a first run of a kind with SpawnSystemInPrompt puts the system in the prompt.
	for name, mutate := range map[string]func(*AgentLaunchParams){
		"codex":      func(p *AgentLaunchParams) {},
		"agy resume": func(p *AgentLaunchParams) { p.Kind, p.Resume = AgentAgy, "8f3c2a" },
		"agy at the limit": func(p *AgentLaunchParams) {
			p.Kind, p.Prompt = AgentAgy, strings.Repeat("p", MaxSpawnPromptBytes-MaxSpawnSystemBytes)
		},
	} {
		p := good()
		p.System, p.Prompt = strings.Repeat("s", MaxSpawnSystemBytes), strings.Repeat("p", MaxSpawnPromptBytes)
		mutate(p)
		if e := p.Validate(); e != nil {
			t.Errorf("%s: %v", name, e)
		}
	}
	if got := SpawnPromptWithSystem("S", "R"); got != SpawnSystemHead+"\n\nS\n\nR" {
		t.Errorf("SpawnPromptWithSystem = %q", got)
	}
	for name, mutate := range bad {
		p := good()
		mutate(p)
		if e := p.Validate(); e == nil || e.Code != CodeInvalidParams {
			t.Errorf("%s: %v, want invalid_params", name, e)
		}
	}
}

func TestValidSpawnID(t *testing.T) {
	for _, id := range []string{"sp_0123456789abcdef", "sp_" + strings.Repeat("a", 64)} {
		if !ValidSpawnID(id) {
			t.Errorf("%q should pass", id)
		}
	}
	for _, id := range []string{"", "sp_", "sp_1a2b", "sp_0123456789ABCDEF", "sp_0123456789abcdef/..", "x_0123456789abcdef", "sp_" + strings.Repeat("a", 65)} {
		if ValidSpawnID(id) {
			t.Errorf("%q should not pass", id)
		}
	}
}

func TestSpawnRunningStates(t *testing.T) {
	for state, want := range map[string]bool{
		SpawnStateStarting: true, SpawnStateRunning: true, SpawnStateWaiting: true,
		SpawnStateIdle: false, SpawnStateExited: false, SpawnStateInterrupted: false, SpawnStateClosed: false, SpawnStateFailed: false,
	} {
		if got := SpawnRunning(state); got != want {
			t.Errorf("SpawnRunning(%s) = %v", state, got)
		}
	}
}

func TestSpawnTurnEventFields(t *testing.T) {
	for _, phase := range []string{SpawnPhaseStart, SpawnPhaseInterrupt, SpawnPhaseSubagentStart, SpawnPhaseSubagentStop} {
		e := SpawnEvent{E: "1a2b3c", At: "2026-11-04T10:00:03Z", Via: SpawnViaHook, Event: "native", Phase: phase, Fallback: true}
		b, err := json.Marshal(e)
		if err != nil {
			t.Fatal(err)
		}
		var got SpawnEvent
		if err := json.Unmarshal(b, &got); err != nil || got != e {
			t.Fatal(got, err)
		}
		if !strings.Contains(string(b), `"phase":"`+phase+`"`) || !strings.Contains(string(b), `"fallback":true`) {
			t.Fatal(string(b))
		}
	}
	b, err := json.Marshal(SpawnEvent{})
	if err != nil || strings.Contains(string(b), `"phase"`) || strings.Contains(string(b), `"fallback"`) {
		t.Fatal(string(b), err)
	}
}
