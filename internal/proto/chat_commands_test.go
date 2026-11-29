package proto

import (
	"encoding/json"
	"os"
	"reflect"
	"regexp"
	"slices"
	"strings"
	"testing"
)

func TestChatCommandsProtocolVectors(t *testing.T) {
	counts := map[string]int{}
	for _, raw := range chatSectionVectors(t, "### 6.39 ", "### 6.40 ") {
		var fields map[string]json.RawMessage
		if err := json.Unmarshal(raw, &fields); err != nil {
			t.Fatal(err)
		}
		var v any = &ChatCommandsResult{}
		kind := "result"
		if fields["session"] != nil {
			v, kind = &ChatCommandsParams{}, "params"
		}
		counts[kind]++
		checkChatVector(t, raw, v)
	}
	if want := map[string]int{"params": 1, "result": 5}; !reflect.DeepEqual(counts, want) {
		t.Fatalf("got %v vectors, want %v; review section coverage", counts, want)
	}
}

func TestChatFilesProtocolVectors(t *testing.T) {
	counts := map[string]int{}
	for _, raw := range chatSectionVectors(t, "### 6.40 ", "### 6.41 ") {
		var fields map[string]json.RawMessage
		if err := json.Unmarshal(raw, &fields); err != nil {
			t.Fatal(err)
		}
		var v any = &ChatFilesResult{}
		kind := "result"
		if fields["session"] != nil {
			v, kind = &ChatFilesParams{}, "params"
		}
		counts[kind]++
		checkChatVector(t, raw, v)
	}
	if want := map[string]int{"params": 1, "result": 2}; !reflect.DeepEqual(counts, want) {
		t.Fatalf("got %v vectors, want %v; review section coverage", counts, want)
	}
	for _, method := range []string{MethodChatCommands, MethodChatFiles} {
		if !slices.Contains(ChannelBMethods, method) {
			t.Errorf("%s is not a channel B method", method)
		}
	}
}

func TestChatCommandAgents(t *testing.T) {
	for _, s := range Agents {
		var builtins []ChatBuiltin
		if s.ChatCommands != nil {
			builtins = s.ChatCommands.Builtins
			if len(builtins) == 0 || !s.ChatSend || s.ChatCommands.Version == "" {
				t.Errorf("%s: ChatCommands %+v", s.Kind, s.ChatCommands)
			}
		}
		if s.ChatFiles != (s.ChatFileInsert == ChatFileInsertMention || s.ChatFileInsert == ChatFileInsertPath) || !s.ChatFiles && s.ChatFileInsert != "" {
			t.Errorf("%s: ChatFiles %v, ChatFileInsert %q", s.Kind, s.ChatFiles, s.ChatFileInsert)
		}
		seen := map[string]bool{}
		for _, b := range builtins {
			c := b.Command()
			if s.ChatCommands.UnknownPasses {
				if b.Running != "" || b.Args != "" {
					t.Errorf("claude %s: running and args are the plugin's", b.Name)
				}
				c.Running = ChatCommandQueued
			}
			if !c.Valid() {
				t.Errorf("%s %s: invalid as listed: %+v", s.Kind, b.Name, c)
			}
			for k, v := range b.ArgKinds {
				if k == "" || !validChatCommandKind(v) {
					t.Errorf("%s %s: argument class %q %q", s.Kind, b.Name, k, v)
				}
			}
			for _, n := range append([]string{b.Name}, b.Aliases...) {
				if seen[n] {
					t.Errorf("%s: %s named twice", s.Kind, n)
				}
				seen[n] = true
			}
		}
	}
}

var (
	appendixName  = regexp.MustCompile("`([a-z0-9:-]+)`(?:（([^）]*)）)?")
	appendixTick  = regexp.MustCompile("`([^`]+)`")
	appendixArgs  = map[string]string{"无": ChatArgsNone, "可选": ChatArgsOptional, "必填": ChatArgsRequired}
	appendixAlias = regexp.MustCompile("（[^）]*）")
)

// appendixNames reads "`a`（`b`）、`c`" as builtins of one class.
func appendixNames(text string) []ChatBuiltin {
	var out []ChatBuiltin
	for _, m := range appendixName.FindAllStringSubmatch(text, -1) {
		b := ChatBuiltin{Name: m[1]}
		for _, a := range appendixTick.FindAllStringSubmatch(m[2], -1) {
			b.Aliases = append(b.Aliases, a[1])
		}
		out = append(out, b)
	}
	return out
}

func appendixSection(t *testing.T, start, end string) string {
	t.Helper()
	doc, err := os.ReadFile("../../docs/protocol.md")
	if err != nil {
		t.Fatal(err)
	}
	_, section, ok := strings.Cut(string(doc), start)
	if !ok {
		t.Fatalf("missing %s", start)
	}
	if end != "" {
		section, _, _ = strings.Cut(section, end)
	}
	return section
}

// The tables of appendix F are what proto holds, in order (ADR-0131).
func TestChatBuiltinsMatchAppendixF(t *testing.T) {
	type row struct {
		Name, Args, Kind, ArgKind, Picker, Running string
		Aliases                                    []string
	}
	norm := func(b ChatBuiltin) row {
		c := b.Command()
		return row{Name: b.Name, Aliases: b.Aliases, Args: b.Args, Kind: b.Kind, ArgKind: c.ArgKind, Picker: b.Picker, Running: b.Running}
	}
	compare := func(kind string, want []row) {
		t.Helper()
		var got []row
		spec, _ := LookupAgent(kind)
		for _, b := range spec.ChatCommands.Builtins {
			got = append(got, norm(b))
		}
		if len(got) != len(want) {
			t.Errorf("%s: %d built-ins, appendix F has %d", kind, len(got), len(want))
		}
		for i := range min(len(got), len(want)) {
			if !reflect.DeepEqual(got[i], want[i]) {
				t.Errorf("%s row %d: proto %+v, appendix F %+v", kind, i, got[i], want[i])
			}
		}
	}

	// F.1: lists of names by class.
	version := func(kind string) string {
		spec, _ := LookupAgent(kind)
		return spec.ChatCommands.Version
	}
	claude := appendixSection(t, "### F.1 Claude（"+version(AgentClaude)+"）", "### F.2 ")
	var want []row
	class := ""
	for _, line := range strings.Split(claude, "\n") {
		top := strings.HasPrefix(line, "- ")
		sub := strings.HasPrefix(line, "  - ")
		switch {
		case top && strings.HasPrefix(line, "- **`panel`，带参数也是**："):
			class = "panel"
		case top && strings.HasPrefix(line, "- **`panel`，带参数是 `run`**："):
			class = "panel/run"
		case top && strings.HasPrefix(line, "- **有原生选择器**"):
			class = "picker"
			continue
		case top && strings.HasPrefix(line, "- **`prompt`**"):
			class = "prompt"
			continue
		case top && strings.HasPrefix(line, "- **`plan`**："):
			m := regexp.MustCompile("^- \\*\\*`plan`\\*\\*：`(\\w+)`.*带参数是 `(\\w+)`；参数恰好是 `(\\w+)` 时是 `(\\w+)`").FindStringSubmatch(line)
			if m == nil {
				t.Fatalf("F.1 plan: %s", line)
			}
			b := ChatBuiltin{Name: "plan", Kind: m[1], ArgKind: m[2], ArgKinds: map[string]string{m[3]: m[4]}}
			if got, _ := claudeCommands.Lookup("plan"); !reflect.DeepEqual(got, b) {
				t.Errorf("claude plan: proto %+v, appendix F %+v", got, b)
			}
			want = append(want, norm(b))
			continue
		case top:
			class = ""
			continue
		case !sub:
			continue
		}
		_, text, _ := strings.Cut(line, "：")
		var bs []ChatBuiltin
		switch {
		case top && class == "panel":
			bs = appendixNames(text)
			for i := range bs {
				bs[i].Kind = ChatCommandPanel
			}
		case top && class == "panel/run":
			bs = appendixNames(text)
			for i := range bs {
				bs[i].Kind, bs[i].ArgKind = ChatCommandPanel, ChatCommandRun
			}
		case sub && class == "picker":
			names := appendixNames(line)
			picker := strings.TrimPrefix(appendixTick.FindAllStringSubmatch(line, -1)[1][1], "picker: ")
			bs = []ChatBuiltin{{Name: names[0].Name, Kind: ChatCommandPanel, ArgKind: ChatCommandRun, Picker: picker}}
		case sub && class == "prompt":
			bs = appendixNames(text)
			for i := range bs {
				bs[i].Kind = ChatCommandPrompt
			}
		}
		for _, b := range bs {
			want = append(want, norm(b))
		}
	}
	compare(AgentClaude, want)

	// F.2 and F.3: tables.
	table := func(section string, running bool) []row {
		var out []row
		for _, line := range strings.Split(section, "\n") {
			if !strings.HasPrefix(line, "| `") {
				continue
			}
			cells := strings.Split(line, "|")
			cells = cells[1 : len(cells)-1]
			for i := range cells {
				cells[i] = strings.TrimSpace(cells[i])
			}
			args, ok := appendixArgs[cells[1]]
			if !ok {
				t.Fatalf("args %q: %s", cells[1], line)
			}
			r := row{Args: args, Kind: strings.Trim(cells[2], "`"), Running: ChatCommandNo}
			for _, tick := range appendixTick.FindAllStringSubmatch(cells[3], -1) {
				if p, ok := strings.CutPrefix(tick[1], "picker: "); ok {
					r.Picker = p
				} else if r.ArgKind == "" {
					r.ArgKind = tick[1]
				}
			}
			if running {
				r.Running = strings.Trim(cells[4], "`")
			}
			names := appendixNames(cells[0])
			if len(appendixTick.FindAllString(appendixAlias.ReplaceAllString(cells[0], ""), -1)) > 1 {
				// One row for several names: none has aliases.
				for _, n := range names {
					r.Name = n.Name
					out = append(out, r)
				}
				continue
			}
			r.Name, r.Aliases = names[0].Name, names[0].Aliases
			if b, _ := agyCommands.Lookup(r.Name); !running {
				for k := range b.ArgKinds {
					if !strings.Contains(cells[3], "`"+k+"`") {
						t.Errorf("agy %s: argument %q is not in appendix F", r.Name, k)
					}
				}
			}
			out = append(out, r)
		}
		return out
	}
	compare(AgentCodex, table(appendixSection(t, "### F.2 Codex（"+version(AgentCodex)+"，", "### F.3 "), true))
	compare(AgentAgy, table(appendixSection(t, "### F.3 agy（"+version(AgentAgy)+"）", ""), false))
}

func TestCheckChatCommand(t *testing.T) {
	codexList := []ChatCommand{{Name: "demo", Prefix: ChatSkillPrefix, Kind: ChatCommandPrompt, Source: ChatSourceProject, Running: ChatCommandQueued}}
	for _, b := range codexBuiltins {
		codexList = append(codexList, b.Command())
	}
	claudeList := []ChatCommand{
		{Name: "compact", Kind: ChatCommandRun, Source: ChatSourceBuiltin, Running: ChatCommandQueued},
		{Name: "rename", Kind: ChatCommandRun, Source: ChatSourceBuiltin, Running: ChatCommandNow},
		{Name: "vim", Kind: ChatCommandPanel, Source: ChatSourceBuiltin, Running: ChatCommandNow},
		{Name: "demo", Kind: ChatCommandPrompt, Source: ChatSourceUser, Running: ChatCommandQueued},
	}
	agyList := []ChatCommand{
		{Name: "demo", Kind: ChatCommandPrompt, Source: ChatSourceProject, Running: ChatCommandNo},
		{Name: "swarm", Kind: ChatCommandPrompt, Source: ChatSourceBuiltin, Running: ChatCommandNo},
	}
	for _, c := range []struct {
		agent, text string
		list        []ChatCommand
		unlisted    bool
		running     string
		busy        bool
		out, reason string
		kind        string
		skill       bool
	}{
		{agent: AgentCodex, text: "/compact", list: codexList, out: "/compact ", kind: ChatCommandRun},
		{agent: AgentCodex, text: "/compact foo", list: codexList, reason: ChatReasonCommand, kind: ChatCommandRun},
		{agent: AgentCodex, text: "/model", list: codexList, reason: ChatReasonCommand, kind: ChatCommandPanel},
		{agent: AgentCodex, text: "/model gpt-5.5", list: codexList, reason: ChatReasonCommand, kind: ChatCommandRun},
		{agent: AgentCodex, text: "/status", list: codexList, reason: ChatReasonCommand, kind: ChatCommandView},
		{agent: AgentCodex, text: "/nosuch", list: codexList, reason: ChatReasonCommand},
		{agent: AgentCodex, text: "/review the parser", list: codexList, kind: ChatCommandPrompt},
		{agent: AgentCodex, text: "  /clean", list: codexList, out: "  /clean ", kind: ChatCommandRun},
		{agent: AgentCodex, text: "/compact", list: codexList, running: ChatRunningStep, busy: true, reason: ChatReadyRunning, kind: ChatCommandRun},
		{agent: AgentCodex, text: "/compact", list: codexList, running: ChatRunningStep, out: "/compact ", kind: ChatCommandRun},
		{agent: AgentCodex, text: "/stop", list: codexList, running: ChatRunningStep, busy: true, out: "/stop ", kind: ChatCommandRun},
		{agent: AgentCodex, text: "/stop", list: codexList, running: ChatRunningTurn, busy: true, reason: ChatReasonCommand, kind: ChatCommandRun},
		{agent: AgentCodex, text: "/compact", unlisted: true, out: "/compact ", kind: ChatCommandRun},
		{agent: AgentCodex, text: "$demo fix it", list: codexList, skill: true},
		{agent: AgentCodex, text: "please $demo, now", list: codexList, skill: true},
		{agent: AgentCodex, text: "$demo fix it", list: codexList, running: ChatRunningStep, busy: true, skill: true, reason: ChatReasonTurn},
		{agent: AgentCodex, text: "$demo fix it", list: codexList, running: ChatRunningTurn, busy: true, skill: true},
		{agent: AgentCodex, text: "cost$demo and $HOME and $demos", list: codexList},
		{agent: AgentCodex, text: "echo $HOME", unlisted: true, skill: true},
		{agent: AgentCodex, text: "costs $ 5 or $", unlisted: true},
		{agent: AgentClaude, text: "/dem", list: claudeList, kind: ChatCommandRun},
		{agent: AgentClaude, text: "/dem", unlisted: true, running: ChatRunningStep, busy: true, kind: ChatCommandRun},
		{agent: AgentClaude, text: "/model", list: claudeList, reason: ChatReasonCommand, kind: ChatCommandPanel},
		{agent: AgentClaude, text: "/model opus", list: claudeList, reason: ChatReasonCommand, kind: ChatCommandRun},
		{agent: AgentClaude, text: "/fast on", list: claudeList, reason: ChatReasonCommand, kind: ChatCommandRun},
		{agent: AgentClaude, text: "/plan", list: claudeList, kind: ChatCommandRun},
		{agent: AgentClaude, text: "/plan open", list: claudeList, reason: ChatReasonCommand, kind: ChatCommandPanel},
		{agent: AgentClaude, text: "/plan open the parser", list: claudeList, kind: ChatCommandPrompt},
		{agent: AgentClaude, text: "/quit", list: claudeList, reason: ChatReasonCommand, kind: ChatCommandPanel},
		{agent: AgentClaude, text: "/vim", list: claudeList, reason: ChatReasonCommand, kind: ChatCommandPanel},
		{agent: AgentClaude, text: "/compact", list: claudeList, running: ChatRunningStep, busy: true, kind: ChatCommandRun},
		{agent: AgentClaude, text: "/demo go", list: claudeList, running: ChatRunningTurn, busy: true, kind: ChatCommandPrompt},
		{agent: AgentClaude, text: "/compact", list: claudeList, out: "/compact", kind: ChatCommandRun},
		{agent: AgentClaude, text: "$demo", list: claudeList},
		{agent: AgentAgy, text: "/clear", list: agyList, out: "/clear ", kind: ChatCommandRun},
		{agent: AgentAgy, text: "/new", list: agyList, out: "/new ", kind: ChatCommandRun},
		{agent: AgentAgy, text: "/clear x", list: agyList, reason: ChatReasonCommand, kind: ChatCommandRun},
		{agent: AgentAgy, text: "/demo", list: agyList, out: "/demo ", kind: ChatCommandPrompt},
		{agent: AgentAgy, text: "/demo", list: agyList, running: ChatRunningStep, busy: true, reason: ChatReadyRunning, kind: ChatCommandPrompt},
		{agent: AgentAgy, text: "/clear", list: agyList, running: ChatRunningTurn, busy: true, reason: ChatReadyRunning, kind: ChatCommandRun},
		{agent: AgentAgy, text: "/dem", list: agyList, reason: ChatReasonCommand},
		{agent: AgentAgy, text: "/demo /nosuch go", list: agyList, reason: ChatReasonCommand, kind: ChatCommandPrompt},
		{agent: AgentAgy, text: "/demo /swarm go /nosuch", list: agyList, kind: ChatCommandPrompt},
		{agent: AgentAgy, text: "/swarm board", list: agyList, reason: ChatReasonCommand, kind: ChatCommandPanel},
		{agent: AgentAgy, text: "/swarm build the board", list: agyList, kind: ChatCommandPrompt},
		{agent: AgentAgy, text: "/skills reload", list: agyList, kind: ChatCommandRun},
		{agent: AgentAgy, text: "/skills", list: agyList, reason: ChatReasonCommand, kind: ChatCommandPanel},
		{agent: AgentAgy, text: "/skills list", list: agyList, reason: ChatReasonCommand, kind: ChatCommandPanel},
		{agent: AgentAgy, text: "/btw why", list: agyList, reason: ChatReasonCommand, kind: ChatCommandPanel},
		{agent: AgentAgy, text: "/add-dir /srv/x", list: agyList, kind: ChatCommandRun},
		{agent: AgentAgy, text: "/effort high", list: agyList, reason: ChatReasonCommand, kind: ChatCommandRun},
		{agent: AgentAgy, text: "/demo", unlisted: true, reason: ChatReasonCommand},
		{agent: AgentAgy, text: "/goal ship it", unlisted: true, kind: ChatCommandPrompt},
		{agent: AgentPi, text: "/anything", out: "/anything"},
	} {
		spec, _ := LookupAgent(c.agent)
		out, v := spec.CheckChatCommand(c.text, c.list, !c.unlisted, c.running, c.busy)
		if c.out == "" {
			c.out = c.text
		}
		if out != c.out || v != (ChatCommandVerdict{Reason: c.reason, Kind: c.kind, Skill: c.skill}) {
			t.Errorf("%s %q running=%q busy=%v: %q %+v", c.agent, c.text, c.running, c.busy, out, v)
		}
	}
}

func TestChatCommandSendable(t *testing.T) {
	model, _ := codexCommands.Lookup("model")
	compact, _ := codexCommands.Lookup("compact")
	review, _ := codexCommands.Lookup("review")
	stop, _ := codexCommands.Lookup("stop")
	skills, _ := agyCommands.Lookup("skills")
	for _, c := range []struct {
		c    ChatCommand
		args string
		busy bool
		want bool
	}{
		{model.Command(), "", false, false},
		{model.Command(), "gpt-5.5", false, false},
		{compact.Command(), "", false, true},
		{compact.Command(), "now", false, false},
		{compact.Command(), "", true, false},
		{review.Command(), "", false, false},
		{review.Command(), "the parser", false, true},
		{stop.Command(), "", true, true},
		{skills.Command(), "", false, false},
		{skills.Command(), "reload", false, true},
		{ChatCommand{Name: "x", Kind: "later", Source: ChatSourceUser, Running: ChatCommandNow}, "", false, false},
		{ChatCommand{Name: "x", Kind: ChatCommandPrompt, Source: ChatSourceUser, Running: "later"}, "", true, false},
	} {
		if got := c.c.Sendable(c.args, c.busy); got != c.want {
			t.Errorf("%s %q busy=%v: %v", c.c.Name, c.args, c.busy, got)
		}
	}
	if stop.Command().Aliases[0] != "clean" || model.Command().ArgKind != ChatCommandRun || compact.Command().ArgKind != "" {
		t.Error("listing a built-in")
	}
}

func TestChatCommandsValidation(t *testing.T) {
	ok := ChatCommand{Name: "demo", Kind: ChatCommandPrompt, Source: ChatSourceProject, Running: ChatCommandQueued}
	for _, c := range []ChatCommand{
		{Name: "/demo", Kind: ChatCommandPrompt, Source: ChatSourceUser, Running: ChatCommandNow},
		{Name: "a b", Kind: ChatCommandPrompt, Source: ChatSourceUser, Running: ChatCommandNow},
		{Name: "a\x1b", Kind: ChatCommandPrompt, Source: ChatSourceUser, Running: ChatCommandNow},
		{Name: strings.Repeat("a", MaxChatCommandNameBytes+1), Kind: ChatCommandPrompt, Source: ChatSourceUser, Running: ChatCommandNow},
		{Name: "a", Prefix: "#", Kind: ChatCommandPrompt, Source: ChatSourceUser, Running: ChatCommandNow},
		{Name: "a", Kind: ChatCommandPrompt, Source: "web", Running: ChatCommandNow},
		{Name: "a", Kind: ChatCommandPrompt, Source: ChatSourceUser, Running: ""},
		{Name: "a", Kind: ChatCommandPrompt, Source: ChatSourceUser, Running: ChatCommandNow, Plugin: "p"},
		{Name: "a", Kind: ChatCommandRun, ArgKind: ChatCommandPrompt, Args: ChatArgsNone, Source: ChatSourceUser, Running: ChatCommandNow},
		{Name: "a", Kind: ChatCommandRun, Aliases: []string{"a"}, Source: ChatSourceUser, Running: ChatCommandNow},
		{Name: "a", Kind: ChatCommandRun, Picker: "theme", Source: ChatSourceUser, Running: ChatCommandNow},
		{Name: "a", Kind: ChatCommandRun, Hint: strings.Repeat("h", MaxChatCommandHintBytes+1), Source: ChatSourceUser, Running: ChatCommandNow},
	} {
		if c.Valid() {
			t.Errorf("valid: %+v", c)
		}
	}
	for _, r := range []ChatCommandsResult{
		{Reason: ChatReadyNoAgent, Complete: true},
		{Reason: "background"},
		{Commands: []ChatCommand{ok}, Complete: true, Missing: ChatCommandsMissingFailed},
		{Commands: []ChatCommand{ok}, Complete: false},
		{Commands: []ChatCommand{ok}, Complete: false, Missing: "later"},
		{Commands: []ChatCommand{ok}, Complete: true, At: "2026-11-29T10:41:20+08:00"},
		{Commands: make([]ChatCommand, MaxChatCommands+1), Complete: true},
	} {
		if r.Validate() == nil {
			t.Errorf("valid: %+v", r)
		}
	}
	b, _ := json.Marshal(ChatCommandsResult{Missing: ChatCommandsMissingPlugin})
	if string(b) != `{"commands":[],"complete":false,"missing":"plugin"}` {
		t.Errorf("empty list: %s", b)
	}
	if (&ChatCommandsParams{Session: "ph-web-1", Agent: AgentCodex}).Validate() != nil || (&ChatCommandsParams{Session: "a:b"}).Validate() == nil {
		t.Error("params")
	}
	for _, i := range []ChatInvoke{{Name: "demo"}, {Name: "demo", Prefix: "$"}} {
		if !i.Valid() {
			t.Errorf("invalid %+v", i)
		}
	}
	if (ChatInvoke{Name: "/demo"}).Valid() || (ChatInvoke{Name: "demo", Prefix: "/"}).Valid() ||
		ValidChatRowInvokes(make([]ChatInvoke, MaxChatRowInvokes+1)) || ValidChatRowFiles(make([]string, MaxChatRowFiles+1)) {
		t.Error("row invokes")
	}
	for _, f := range []string{"", "a\nb", strings.Repeat("a", MaxChatRowFileBytes+1), "\xff"} {
		if ValidChatRowFile(f) {
			t.Errorf("valid row file %q", f)
		}
	}
	if !ValidChatRowFile("/abs/a b.go") || !ValidChatRowFile("../up.go") {
		t.Error("row files are as written")
	}
}

func TestChatFilesValidation(t *testing.T) {
	for _, p := range []ChatFilesParams{
		{Session: "s", Agent: AgentClaude, Query: strings.Repeat("a", MaxChatFilesQueryBytes+1)},
		{Session: "s", Agent: AgentClaude, Query: "a\tb"},
		{Session: "s", Agent: AgentClaude, Query: "\xff"},
		{Session: "s", Agent: AgentClaude, Limit: MaxChatFilesLimit + 1},
		{Session: "s", Agent: AgentClaude, Limit: -1},
	} {
		if p.Validate() == nil {
			t.Errorf("valid: %+v", p)
		}
	}
	if p := (ChatFilesParams{Session: "s", Agent: AgentClaude}); p.Validate() != nil || p.EffectiveLimit() != DefaultChatFilesLimit {
		t.Error("an empty query lists everything")
	}
	good := ChatFile{Path: "src/app.go", Match: []int{0, 4}}
	for _, f := range []ChatFile{
		{Path: "/src/app.go"}, {Path: "../app.go"}, {Path: "./app.go"}, {Path: "src//app.go"}, {Path: "src/"},
		{Path: "src", Dir: true}, {Path: "a\x00b"}, {Path: "app.go", Match: []int{6}}, {Path: "app.go", Match: []int{2, 1}},
	} {
		if f.Valid() {
			t.Errorf("valid: %+v", f)
		}
	}
	for _, r := range []ChatFilesResult{
		{Root: "rel", Files: []ChatFile{good}},
		{Root: "/a/", Files: []ChatFile{good}},
		{Root: "/a", Files: []ChatFile{good, good}},
		{Root: "/a", Files: make([]ChatFile, MaxChatFilesLimit+1)},
		{Reason: ChatReadyNoAgent, Root: "/a"},
	} {
		if r.Validate() == nil {
			t.Errorf("valid: %+v", r)
		}
	}
	claude, _ := LookupAgent(AgentClaude)
	codex, _ := LookupAgent(AgentCodex)
	for _, c := range []struct {
		spec       AgentSpec
		path, want string
	}{
		{claude, "src/app.go", "@src/app.go"},
		{claude, "my docs/a.md", `@"my docs/a.md"`},
		{claude, "src/", "@src/"},
		{codex, "src/app.go", "src/app.go"},
		{codex, "my docs/a.md", "`my docs/a.md`"},
		{codex, "a`b.md", "``a`b.md``"},
	} {
		if got := c.spec.ChatFileText(c.path); got != c.want {
			t.Errorf("%s %q: %q", c.spec.Kind, c.path, got)
		}
	}
}

func TestChatCommandRefused(t *testing.T) {
	for _, c := range []struct {
		agent, text string
		want        bool
	}{
		{AgentCodex, "/compact", false},
		{AgentCodex, "/status", true},
		{AgentCodex, "/model gpt-5.5", true},
		{AgentCodex, "/nosuch", true},
		{AgentCodex, "$demo go", false},
		{AgentCodex, "plain", false},
		{AgentClaude, "/dem", false},
		{AgentClaude, "/vim", true},
		{AgentClaude, "/demo go", false},
		{AgentAgy, "/demo", false},
		{AgentAgy, "/skills", true},
		{AgentAgy, "/clear now", true},
		{AgentPi, "/anything", false},
	} {
		spec, _ := LookupAgent(c.agent)
		if got := spec.ChatCommandRefused(c.text); got != c.want {
			t.Errorf("%s %q: %v", c.agent, c.text, got)
		}
	}
}
