//go:build linux

package helper

import (
	"context"
	"errors"
	"math"
	"os"
	"path"
	"reflect"
	"strings"
	"sync"
	"testing"
	"time"

	"phroura/internal/proto"
)

const agyUsageFixture = `{"conversation_id": "", "status": "SUCCESS", "response": "Gemini Models\tWeekly Limit Remaining\t92%\t2026-11-28T10:14:39Z\nGemini Models\tFive Hour Limit Remaining\t100%\t2026-11-22T14:50:52Z\nClaude and GPT models\tWeekly Limit Remaining\t100%\t2026-11-29T10:04:24Z\nClaude and GPT models\tFive Hour Limit Remaining\t100%\t2026-11-22T15:04:24Z\n", "duration_seconds": 0, "num_turns": 0, "usage": {"input_tokens": 0, "output_tokens": 0, "thinking_tokens": 0, "cache_read_tokens": 0, "total_tokens": 0}, "command": {"name": "usage", "data": {"description": "Within each group, models share a weekly limit and a 5-hour limit. Quota is consumed proportionally to the cost of the tokens. Thus, limits will last longer with shorter tasks or using more cost-effective models. The 5-hour limit smooths out aggregate demand to fairly distribute global capacity across all users, while your weekly limit is tied directly to your individual tier.", "groups": [{"name": "Gemini Models", "description": "Models within this group: Gemini 4 Neon, Gemini 4 Carbon, Gemini 4 Argon, Gemini 4 Hydrogen, Orchestrator (Neon), Orchestrator (Carbon), Gemini 3.8 Flash", "buckets": [{"id": "gemini-weekly", "name": "Weekly Limit Remaining", "description": "You have used some of your weekly limit, it will fully refresh in 6 days.", "window": "weekly", "remaining_fraction": 0.918747067451477, "reset_time": "2026-11-28T10:14:39Z"}, {"id": "gemini-5h", "name": "Five Hour Limit Remaining", "window": "5h", "remaining_fraction": 1, "reset_time": "2026-11-22T14:50:52Z"}]}, {"name": "Claude and GPT models", "description": "Models within this group: Claude Opus 5.5, Claude Sonnet 5.5, GPT-OSS 120B", "buckets": [{"id": "3p-weekly", "name": "Weekly Limit Remaining", "window": "weekly", "remaining_fraction": 1, "reset_time": "2026-11-29T10:04:24Z"}, {"id": "3p-5h", "name": "Five Hour Limit Remaining", "window": "5h", "remaining_fraction": 1, "reset_time": "2026-11-22T15:04:24Z"}]}]}}}`
const agyCreditsFixture = `{"conversation_id": "", "status": "SUCCESS", "response": "Remaining credits\t0\n", "duration_seconds": 0, "num_turns": 0, "usage": {"input_tokens": 0, "output_tokens": 0, "thinking_tokens": 0, "cache_read_tokens": 0, "total_tokens": 0}, "command": {"name": "credits", "data": {"remaining_credits": 0}}}`

const agyUsageVersionCommand = "--version"
const agyUsageCommand = "-p /usage --output-format json"
const agyCreditsCommand = "-p /credits --output-format json"

func agyUsagePrint(s string) string { return "printf '%s' " + shellQuote(s) + "\n" }

func writeAgyUsageScript(t *testing.T, env Env, preamble, version, usage, credits string) {
	t.Helper()
	writeAgentModelScript(t, path.Join(env.getenv("PATH"), "agy"),
		"printf '%s\\n' \"$*\" >> \"$HOME/calls\"\n"+preamble+"\ncase \"$*\" in\n"+
			shellQuote(agyUsageVersionCommand)+")\n"+version+";;\n"+
			shellQuote(agyUsageCommand)+")\n"+usage+";;\n"+
			shellQuote(agyCreditsCommand)+")\n"+credits+";;\n"+
			"*) exit 1 ;;\nesac\n")
}

func readAgyUsageCalls(t *testing.T, env Env) []string {
	t.Helper()
	data, err := os.ReadFile(path.Join(env.getenv("HOME"), "calls"))
	if err != nil {
		t.Fatal(err)
	}
	return strings.Split(strings.TrimSuffix(string(data), "\n"), "\n")
}

func TestServeUsageProbeAgy(t *testing.T) {
	env := agentModelTestEnv(t, map[string]string{
		"TMUX": "remove", "TMUX_PANE": "remove", "TMUX_PANE_TEST": "keep", "PROBE_TEST": "inherited",
	})
	env.Now = func() time.Time {
		return time.Date(2026, 11, 22, 12, 30, 42, 123456789, time.FixedZone("offset", 3600))
	}
	preamble := "[ \"$(/bin/pwd)\" = \"$HOME\" ] && [ -z \"${TMUX+x}\" ] && [ -z \"${TMUX_PANE+x}\" ] || exit 1\n" +
		"[ \"$TMUX_PANE_TEST\" = keep ] && [ \"$PROBE_TEST\" = inherited ] || exit 1\n" +
		"if read -r line; then exit 1; fi\nprintf 'probe-stderr-sentinel' >&2\n"
	writeAgyUsageScript(t, env, preamble, agyUsagePrint(" 1.5.14+build \nignored\n"), agyUsagePrint(agyUsageFixture), agyUsagePrint(agyCreditsFixture))
	peer := newServePeer(t, env)
	peer.hello(t)
	var got proto.UsageProbeResult
	if err := peer.call(proto.MethodUsageProbe, proto.UsageProbeParams{Agent: proto.AgentAgy}, &got); err != nil {
		t.Fatal(err)
	}
	u := got.Usage
	if !got.Valid(proto.AgentAgy) || u == nil || u.Home != path.Join(env.getenv("HOME"), ".gemini") || u.At != "2026-11-22T11:30:42Z" {
		t.Fatalf("usage = %+v, reason = %q", u, got.Reason)
	}
	if len(u.Groups) != 2 || u.Groups[0].Name != "Gemini Models" || u.Groups[1].Name != "Claude and GPT models" ||
		len(u.Limits) != 2 || !reflect.DeepEqual(u.Limits, u.Groups[0].Limits) || len(u.Groups[1].Limits) != 2 ||
		u.Limits[0] != (proto.UsageLimit{Window: 300, Used: 0, ResetsAt: "2026-11-22T14:50:52Z"}) ||
		u.Limits[1].Window != 10080 || math.Abs(u.Limits[1].Used-8.1252932548523) > 1e-9 || u.Limits[1].ResetsAt != "2026-11-28T10:14:39Z" ||
		u.Groups[1].Limits[0] != (proto.UsageLimit{Window: 300, Used: 0, ResetsAt: "2026-11-22T15:04:24Z"}) ||
		u.Groups[1].Limits[1] != (proto.UsageLimit{Window: 10080, Used: 0, ResetsAt: "2026-11-29T10:04:24Z"}) {
		t.Fatalf("limits = %+v, groups = %+v", u.Limits, u.Groups)
	}
	if u.Credits == nil || u.Credits.Balance == nil || *u.Credits.Balance != 0 {
		t.Fatalf("credits = %+v, want zero balance", u.Credits)
	}
	// Kept as agy's status line keeps it, for usage.read and the status bar:
	// the first group's windows, of no session (ADR-0114).
	var read proto.UsageReadResult
	if err := peer.call(proto.MethodUsageRead, proto.UsageReadParams{}, &read); err != nil {
		t.Fatal(err)
	}
	if len(read.Usage) != 1 || read.Usage[0].Agent != proto.AgentAgy || read.Usage[0].Home != u.Home || read.Usage[0].At != u.At ||
		!reflect.DeepEqual(read.Usage[0].Limits, u.Limits) || read.Usage[0].Groups != nil || read.Usage[0].Credits != nil {
		t.Fatalf("read after the ask: %+v", read.Usage)
	}
	kept, err := os.ReadDir(path.Join(env.getenv("HOME"), ".phroura", "run", "usage"))
	if err != nil {
		t.Fatal(err)
	}
	for _, e := range kept {
		if strings.HasPrefix(e.Name(), "agy-session-") {
			t.Fatalf("kept a session: %s", e.Name())
		}
	}
	if logs := peer.logs.String(); strings.Contains(logs, "probe-stderr-sentinel") || strings.Contains(logs, env.getenv("PATH")) {
		t.Fatal("command details reached logs")
	}
	requireCode(t, peer.call(proto.MethodUsageProbe, proto.UsageProbeParams{Agent: proto.AgentCodex}, nil), proto.CodeUnsupported)
	requireCode(t, peer.call(proto.MethodUsageProbe, proto.UsageProbeParams{Agent: "unregistered"}, nil), proto.CodeInvalidParams)
}

func TestAgyUsageProbeFailures(t *testing.T) {
	for _, tc := range []struct {
		name, version, usage, credits, reason string
		versionOnly                           bool
		versionTimeout, queryTimeout          time.Duration
	}{
		{name: "missing", reason: proto.UsageProbeMissing},
		{name: "old version", version: agyUsagePrint("1.1.10"), reason: proto.UsageProbeUnsupported, versionOnly: true},
		{name: "unreadable version", version: agyUsagePrint("agy version unknown\n1.5.14\n"), reason: proto.UsageProbeUnsupported, versionOnly: true},
		{name: "version exit", version: agyUsagePrint("1.5.14") + "exit 1\n", reason: proto.UsageProbeFailed, versionOnly: true},
		{name: "version timeout", version: "/bin/sleep 30 &\nwait\n", reason: proto.UsageProbeFailed, versionOnly: true, versionTimeout: 250 * time.Millisecond},
		{name: "api key", usage: "exit 2\n", reason: proto.UsageProbeAPIKey},
		{name: "usage exit", usage: agyUsagePrint(agyUsageFixture) + "exit 1\n", reason: proto.UsageProbeFailed},
		{name: "query timeout", usage: "/bin/sleep 30 &\nwait\n", reason: proto.UsageProbeFailed, queryTimeout: 250 * time.Millisecond},
		{name: "overflow", usage: agyUsagePrint(agyUsageFixture) + "printf '%*s' 262145 ''\n", reason: proto.UsageProbeFailed},
		{name: "overflow and exit 2", usage: "printf '%*s' 262145 ''\nexit 2\n", reason: proto.UsageProbeFailed},
		{name: "turned", usage: agyUsagePrint(strings.Replace(agyUsageFixture, `"num_turns": 0`, `"num_turns": 1`, 1)), reason: proto.UsageProbeFailed},
		{name: "missing turns", usage: agyUsagePrint(strings.Replace(agyUsageFixture, `"num_turns": 0,`, "", 1)), reason: proto.UsageProbeFailed},
		{name: "wrong command", usage: agyUsagePrint(strings.Replace(agyUsageFixture, `"name": "usage"`, `"name": "other"`, 1)), reason: proto.UsageProbeFailed},
		{name: "wrong status", usage: agyUsagePrint(strings.Replace(agyUsageFixture, `"SUCCESS"`, `"ERROR"`, 1)), reason: proto.UsageProbeFailed},
		{name: "no groups", usage: agyUsagePrint(`{"status":"SUCCESS","num_turns":0,"command":{"name":"usage","data":{"groups":[]}}}`), reason: proto.UsageProbeFailed},
		{name: "credits exit", credits: agyUsagePrint(agyCreditsFixture) + "exit 2\n"},
		{name: "credits timeout", credits: "/bin/sleep 30 &\nwait\n", queryTimeout: time.Second},
		{name: "credits wrong command", credits: agyUsagePrint(strings.Replace(agyCreditsFixture, `"name": "credits"`, `"name": "other"`, 1))},
	} {
		t.Run(tc.name, func(t *testing.T) {
			env := agentModelTestEnv(t, nil)
			if tc.reason != proto.UsageProbeMissing {
				version, usage, credits := tc.version, tc.usage, tc.credits
				if version == "" {
					version = agyUsagePrint("1.5.14")
				}
				if usage == "" {
					usage = agyUsagePrint(agyUsageFixture)
				}
				if credits == "" {
					credits = agyUsagePrint(agyCreditsFixture)
				}
				writeAgyUsageScript(t, env, "", version, usage, credits)
			}
			versionTimeout, queryTimeout := tc.versionTimeout, tc.queryTimeout
			if versionTimeout == 0 {
				versionTimeout = 5 * time.Second
			}
			if queryTimeout == 0 {
				queryTimeout = 5 * time.Second
			}
			got := probeAgyUsage(context.Background(), env, versionTimeout, queryTimeout)
			if got.Reason != tc.reason || !got.Valid(proto.AgentAgy) {
				t.Fatalf("result = %+v, want reason %q", got, tc.reason)
			}
			if tc.reason == "" && (got.Usage == nil || len(got.Usage.Groups) != 2 || got.Usage.Credits != nil) {
				t.Fatalf("usage = %+v, want valid usage without credits", got.Usage)
			}
			if tc.versionOnly {
				if calls := readAgyUsageCalls(t, env); !reflect.DeepEqual(calls, []string{agyUsageVersionCommand}) {
					t.Fatalf("commands = %q, want version only", calls)
				}
			}
		})
	}
}

func TestAgyUsageVersionSupported(t *testing.T) {
	for _, tc := range []struct {
		out  string
		want bool
	}{
		{"1.1.10", false},
		{"1.1.11", true},
		{" 1.1.11-rc.1\r\nother output", true},
		{"1.1.11+build", true},
		{"1.0.99", false},
		{"1.10.0", true},
		{"2.0.0", true},
		{"agy 1.5.14", false},
		{"1.5", false},
		{"1.5.14.1", false},
		{"1.5.14-", false},
		{"1.5.14 garbage", false},
		{"\n1.5.14", false},
	} {
		if got := agyUsageVersionSupported([]byte(tc.out)); got != tc.want {
			t.Errorf("version %q: supported = %t, want %t", tc.out, got, tc.want)
		}
	}
}

func TestAgyUsageProbeGroupsAndLimits(t *testing.T) {
	const fiveHour = `{"window":"5h","remaining_fraction":0.75,"reset_time":"2026-11-22T15:00:00.999+01:00"}`
	const populated = `{"name":"Valid","buckets":[
		{"window":"daily","remaining_fraction":1,"reset_time":"2026-11-22T00:00:00Z"},
		{"window":"weekly","remaining_fraction":1,"reset_time":"bad"},
		{"window":"weekly","remaining_fraction":-0.1,"reset_time":"2026-11-29T00:00:00Z"},
		{"window":"weekly","remaining_fraction":1.1,"reset_time":"2026-11-29T00:00:00Z"},
		{"window":"weekly","remaining_fraction":null,"reset_time":"2026-11-29T00:00:00Z"},
		{"window":"weekly","remaining_amount":27,"reset_time":"2026-11-29T00:00:00Z"},
		{"window":"weekly","remaining_fraction":"1","reset_time":"2026-11-29T00:00:00Z"},
		{"window":"weekly","remaining_fraction":0,"reset_time":"2026-11-29T00:00:00Z"},
		` + fiveHour + `,
		{"window":"5h","remaining_fraction":1,"reset_time":"2026-11-22T15:00:01Z"}]}`
	const header = `{"status":"SUCCESS","num_turns":0,"command":{"name":"usage","data":{"groups":[`
	const footer = `]}}}`
	want := []proto.UsageLimit{{Window: 300, Used: 25, ResetsAt: "2026-11-22T14:00:00Z"}, {Window: 10080, Used: 100, ResetsAt: "2026-11-29T00:00:00Z"}}
	env := agentModelTestEnv(t, nil)
	writeAgyUsageScript(t, env, "", agyUsagePrint("1.1.11"), agyUsagePrint(header+populated+footer), agyUsagePrint(agyCreditsFixture))
	got := (agyAgent{}).ProbeUsage(context.Background(), env)
	if got.Usage == nil || len(got.Usage.Groups) != 1 || !reflect.DeepEqual(got.Usage.Limits, want) || !reflect.DeepEqual(got.Usage.Groups[0].Limits, want) {
		t.Fatalf("usage = %+v, want one group with limits %v", got.Usage, want)
	}
	got.Usage.Limits[0].Used = 50
	if got.Usage.Groups[0].Limits[0].Used != 25 {
		t.Fatal("top-level limits and group limits share storage")
	}

	const ignored = `{"name":"Control\u0001","buckets":[` + fiveHour + `]},{"name":"Empty","buckets":[false]},7,`
	groups := parseAgyUsageGroups([]byte(header + ignored + populated +
		strings.Repeat(`,{"name":"Following","buckets":[`+fiveHour+`]}`, 3) +
		`,{"name":"After cap","buckets":[` + fiveHour + `]}` + footer))
	if len(groups) != proto.MaxUsageGroups || groups[0].Name != "Valid" || groups[len(groups)-1].Name != "Following" {
		t.Fatalf("groups = %+v, want first four valid groups", groups)
	}
}

func TestAgyUsageProbeCreditsBalance(t *testing.T) {
	for _, tc := range []struct {
		json string
		want bool
	}{
		{"0", true}, {"52.5", true}, {"1e12", true}, {"1e400", false}, {"1000000000001", false},
		{"-1", false}, {`"20"`, false}, {"null", false}, {"false", false},
	} {
		got := parseAgyUsageCredits([]byte(strings.Replace(agyCreditsFixture, `"remaining_credits": 0`, `"remaining_credits": `+tc.json, 1)))
		if (got != nil) != tc.want || got != nil && !got.Valid() {
			t.Errorf("balance input %s: credits = %+v", tc.json, got)
		}
	}
}

// Conn.Call enters the response wait only after writing the request. Signal
// that point so the follow-up barrier cannot overtake the second probe.
type agyUsageCallContext struct {
	context.Context
	onWait func()
}

func (c agyUsageCallContext) Done() <-chan struct{} {
	c.onWait()
	return c.Context.Done()
}

func TestServeUsageProbeConcurrent(t *testing.T) {
	env := agentModelTestEnv(t, nil)
	home := env.getenv("HOME")
	waitForRelease := "while [ ! -f \"$HOME/release\" ]; do /bin/sleep 0.01; done\n"
	writeAgyUsageScript(t, env, "", agyUsagePrint("1.5.14"),
		": > \"$HOME/usage-started\"\n"+waitForRelease+agyUsagePrint(agyUsageFixture),
		": > \"$HOME/credits-started\"\n"+waitForRelease+agyUsagePrint(agyCreditsFixture))
	peer := newServePeer(t, env)
	peer.hello(t)
	params := proto.UsageProbeParams{Agent: proto.AgentAgy}

	firstCtx, cancel := context.WithCancel(peer.ctx)
	defer cancel()
	first := make(chan error, 1)
	go func() { first <- peer.conn.Call(firstCtx, proto.MethodUsageProbe, params, nil) }()
	deadline := time.Now().Add(3 * time.Second)
	for {
		_, usageErr := os.Stat(path.Join(home, "usage-started"))
		_, creditsErr := os.Stat(path.Join(home, "credits-started"))
		if usageErr == nil && creditsErr == nil {
			break
		}
		if time.Now().After(deadline) {
			t.Fatal("usage and credits did not both start before either was released")
		}
		time.Sleep(10 * time.Millisecond)
	}

	cancel()
	select {
	case err := <-first:
		if !errors.Is(err, context.Canceled) {
			t.Fatalf("first wait = %v, want canceled", err)
		}
	case <-time.After(3 * time.Second):
		t.Fatal("first caller did not stop waiting")
	}

	waiting := make(chan struct{})
	second := make(chan error, 1)
	var got proto.UsageProbeResult
	go func() {
		ctx := agyUsageCallContext{Context: peer.ctx, onWait: sync.OnceFunc(func() { close(waiting) })}
		second <- peer.conn.Call(ctx, proto.MethodUsageProbe, params, &got)
	}()
	select {
	case <-waiting:
	case <-time.After(3 * time.Second):
		t.Fatal("second probe did not reach the connection")
	}
	barrier, cancelBarrier := context.WithTimeout(peer.ctx, 3*time.Second)
	defer cancelBarrier()
	if err := peer.conn.Call(barrier, proto.MethodLaunchGet, proto.LaunchGetParams{}, nil); err != nil {
		t.Fatalf("later request blocked behind a probe: %v", err)
	}
	writeTestFile(t, path.Join(home, "release"), "")
	select {
	case err := <-second:
		if err != nil || got.Usage == nil || !got.Valid(proto.AgentAgy) {
			t.Fatalf("second probe = %+v, %v", got, err)
		}
	case <-time.After(3 * time.Second):
		t.Fatal("second probe did not return")
	}
	counts := make(map[string]int)
	for _, call := range readAgyUsageCalls(t, env) {
		counts[call]++
	}
	want := map[string]int{agyUsageVersionCommand: 1, agyUsageCommand: 1, agyCreditsCommand: 1}
	if !reflect.DeepEqual(counts, want) {
		t.Fatalf("command counts = %v, want %v", counts, want)
	}
}
