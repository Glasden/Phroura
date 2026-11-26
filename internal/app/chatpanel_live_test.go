package app

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"os/exec"
	"os/user"
	"path"
	"path/filepath"
	"runtime"
	"slices"
	"sort"
	"strings"
	"testing"
	"time"

	"github.com/egoist/mygo/ui"
	"golang.org/x/crypto/ssh"

	"phroura/internal/deploy"
	"phroura/internal/proto"
	"phroura/internal/sshx"
	"phroura/internal/ui/locales"
	"phroura/internal/ui/theme"
	"phroura/internal/ui/uitest"
	"phroura/internal/ui/view"
)

// liveRig is what a level 3 rig set up for TestChatPanelLive: the agent running in a
// session of a private tmux server, and where to look for what came of the answers.
type liveRig struct {
	Agent   string `json:"agent"`
	Sock    string `json:"sock"`
	Session string `json:"session"`
	Work    string `json:"work"`
	// Mock is the mock model's request log, Scripts its scripts, Cfg the agent's
	// configuration directory (Claude's rig).
	Mock    string `json:"mock"`
	Scripts string `json:"scripts"`
	Cfg     string `json:"cfg"`
	// Path goes before serve's PATH, for an agent whose binary serve looks up.
	Path string `json:"path"`
	// RunBase is where under the home the run and bin directories go, as the
	// agent's hooks were pointed at them; a new one when empty.
	RunBase string `json:"run_base"`
	// Tmux is the tmux binary of the rig's server, for what a case sets up in the
	// terminal itself, as the user would there.
	Tmux string `json:"tmux"`
}

// liveChat is this window, headless, on a real serve over this machine's sshd.
type liveChat struct {
	t   *testing.T
	a   *App
	p   *fakePlatform
	tt  *ui.Tester
	rig liveRig
	tx  locales.Messages
	// shots counts the screens noteFallback kept; inFallback: the prompt was in the
	// terminal at the last frame.
	shots      int
	inFallback bool
	// lastSend, lastSaid: what the Chat said of sending at the last frame.
	lastSend, lastSaid view.ChatSend
}

// TestChatPanelLive drives the Chat's prompt panel (ADR-0124) against a real agent, at
// verification level 3: the window headless, over SSH to this machine's sshd as
// TestIntegration does, the helper built from this tree deployed and serving with a
// private home, the agent in the private tmux server a rig set up. PHROURA_L3_CHAT
// names the rig's JSON (liveRig); testdata/l3chat sets the rigs up. Keys are pressed
// in the window as a user would.
func TestChatPanelLive(t *testing.T) {
	file := os.Getenv("PHROURA_L3_CHAT")
	if file == "" {
		t.Skip("set PHROURA_L3_CHAT to a level 3 rig's JSON")
	}
	raw, err := os.ReadFile(file)
	if err != nil {
		t.Fatal(err)
	}
	var rig liveRig
	if err := json.Unmarshal(raw, &rig); err != nil {
		t.Fatal(err)
	}
	l := startLiveChat(t, rig)
	switch rig.Agent {
	case proto.AgentClaude:
		l.claude()
	case proto.AgentAgy:
		l.agy()
	default:
		t.Fatalf("no cases for %q", rig.Agent)
	}
}

func startLiveChat(t *testing.T, rig liveRig) *liveChat {
	t.Helper()
	home, err := os.UserHomeDir()
	if err != nil {
		t.Fatal(err)
	}
	u, err := user.Current()
	if err != nil {
		t.Fatal(err)
	}
	keyPath := os.Getenv("PHROURA_IT_KEY")
	if keyPath == "" {
		keyPath = path.Join(home, ".ssh", "phroura_test_ed25519")
	}
	cfg, err := sshx.ParseConfig(strings.NewReader(fmt.Sprintf("Host it\n HostName 127.0.0.1\n User %s\n IdentityFile %s\n", u.Username, keyPath)), home)
	if err != nil {
		t.Fatal(err)
	}
	dial := func(ctx context.Context) (*ssh.Client, error) {
		return sshx.Dial(ctx, cfg, cfg.Lookup("it"), sshx.DialOptions{})
	}
	ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
	defer cancel()
	cleanupClient, err := dial(ctx)
	if err != nil {
		t.Fatal(err)
	}
	runBase := rig.RunBase
	if runBase == "" {
		runBase = fmt.Sprintf(".phroura-l3-chat-%d", time.Now().UnixNano())
	}
	serveHome := path.Join(home, runBase, "home")
	serveWrapper := path.Join(home, runBase, "serve-home.sh")
	t.Cleanup(func() {
		if _, err := remote(cleanupClient, "rm -rf -- "+shellQuote(path.Join(home, runBase))); err != nil {
			t.Errorf("remove the private run directory: %v", err)
		}
		cleanupClient.Close()
	})
	bin := filepath.Join(t.TempDir(), "phroura-helper")
	build := exec.Command("go", "build", "-o", bin, "./cmd/phroura-helper")
	build.Dir = "../.."
	build.Env = append(os.Environ(), "CGO_ENABLED=0", "GOOS=linux", "GOARCH="+runtime.GOARCH)
	if out, err := build.CombinedOutput(); err != nil {
		t.Fatalf("build helper: %v\n%s", err, out)
	}
	helperBuild, err := os.ReadFile(bin)
	if err != nil {
		t.Fatal(err)
	}
	lines := []string{"#!/bin/sh", "HOME=" + shellQuote(serveHome) + "; export HOME"}
	if rig.Path != "" {
		lines = append(lines, "PATH="+shellQuote(rig.Path)+":$PATH; export PATH")
	}
	p := &fakePlatform{}
	a := New(Options{Host: "it", Session: rig.Session, Platform: p, Dial: dial, RunDir: path.Join(runBase, "run"),
		TmuxSocket: rig.Sock, Logf: t.Logf, BinDir: path.Join(runBase, "bin"),
		Deploy: func(ctx context.Context, client *ssh.Client, progress func(deploy.Progress)) (deploy.Result, error) {
			r, err := deploy.Ensure(ctx, client, deploy.Options{Builds: map[string][]byte{runtime.GOARCH: helperBuild}, BinDir: path.Join(runBase, "bin"), Progress: progress})
			if err != nil {
				return r, err
			}
			var script []string
			for _, line := range append(lines, "exec "+shellQuote(r.Path)+` "$@"`) {
				script = append(script, shellQuote(line))
			}
			if _, err := remote(client, "mkdir -p -m 700 "+shellQuote(serveHome)+" && printf '%s\\n' "+strings.Join(script, " ")+" > "+shellQuote(serveWrapper)+" && chmod 700 "+shellQuote(serveWrapper)); err != nil {
				return deploy.Result{}, fmt.Errorf("serve wrapper: %w", err)
			}
			r.Path = serveWrapper
			return r, nil
		},
	})
	t.Cleanup(func() { a.Shutdown(); a.Teardown(8 * time.Second) })
	quietRight(a)
	tt := uitest.New(t, uitest.Env{Dark: true, Locale: "en"}, 1440, 880, func(c *ui.Context, _ *theme.Tokens) { view.Window(c, a.Model()); a.AfterFrame() })
	l := &liveChat{t: t, a: a, p: p, tt: tt, rig: rig, tx: locales.In("en")}
	a.Start()
	l.until("connected, the helper ready", time.Minute, func() bool {
		if a.m.Host.State == view.ConnDisconnected {
			t.Fatalf("connection failed, problem %d", a.m.Host.Problem)
		}
		tab := a.terminals[rig.Session]
		return tab != nil && tab.term != nil && a.m.ChannelA == view.ChanAReady && a.m.Helper.State == view.HelperReady
	})
	return l
}

// step runs a frame at the wall clock's time: the app stamps prompts with it.
func (l *liveChat) step() {
	l.p.drain()
	l.noteFallback()
	if p := l.pane(); p != nil && (p.Send != l.lastSend || p.PromptSaid != l.lastSaid) {
		l.t.Logf("send %v -> %v, said %v -> %v", l.lastSend, p.Send, l.lastSaid, p.PromptSaid)
		l.lastSend, l.lastSaid = p.Send, p.PromptSaid
	}
	if d := time.Since(l.tt.Now()); d > 0 {
		l.tt.Advance(d)
	}
	l.tt.Frame()
}

func (l *liveChat) until(what string, timeout time.Duration, ok func() bool) {
	l.t.Helper()
	deadline := time.Now().Add(timeout)
	for !ok() {
		if time.Now().After(deadline) {
			l.t.Logf("screen at the timeout:\n%s", l.tmux("capture-pane", "-p", "-t", "="+l.rig.Session+":"))
			l.t.Fatalf("timed out: %s; %s", what, l.diag())
		}
		l.step()
		time.Sleep(10 * time.Millisecond)
	}
}

// tmux runs a command on the rig's tmux server.
func (l *liveChat) tmux(args ...string) string {
	bin := l.rig.Tmux
	if bin == "" {
		bin = "tmux"
	}
	cmd := exec.Command(bin, append([]string{"-S", l.rig.Sock}, args...)...)
	for _, kv := range os.Environ() {
		if !strings.HasPrefix(kv, "TMUX=") && !strings.HasPrefix(kv, "TMUX_PANE=") {
			cmd.Env = append(cmd.Env, kv)
		}
	}
	out, err := cmd.Output()
	if err != nil {
		l.t.Fatalf("tmux %v: %v", args, err)
	}
	return string(out)
}

// screenHas waits for the agent's screen to show s.
func (l *liveChat) screenHas(s string, timeout time.Duration) bool {
	end := time.Now().Add(timeout)
	for time.Now().Before(end) {
		if strings.Contains(l.tmux("capture-pane", "-p", "-t", "="+l.rig.Session+":"), s) {
			return true
		}
		l.wait(200 * time.Millisecond)
	}
	return false
}

// noteFallback keeps the agent's screen, in PHROURA_L3_SHOTS, each time the Chat
// falls back to the terminal for a prompt: what the panel couldn't read.
func (l *liveChat) noteFallback() {
	dir := os.Getenv("PHROURA_L3_SHOTS")
	p := l.pane()
	if dir == "" || p == nil {
		return
	}
	pr := &p.Prompt
	fallback := pr.Open && !pr.Native()
	if fallback && !l.inFallback {
		l.shots++
		target := "=" + l.rig.Session + ":"
		screen := l.tmux("capture-pane", "-p", "-t", target)
		cursor := l.tmux("display-message", "-p", "-t", target, "#{pane_width}x#{pane_height}, cursor #{cursor_x},#{cursor_y} shown #{cursor_flag}, bracketed paste #{bracket_paste_flag}, focus #{pane_focus_in}")
		name := filepath.Join(dir, fmt.Sprintf("fallback-%02d.txt", l.shots))
		_ = os.WriteFile(name, []byte(fmt.Sprintf("box %d, waiting %q, since %v; %s\n\n%s", pr.Box, pr.Waiting, time.Since(pr.Since).Round(time.Millisecond), strings.TrimSpace(cursor), screen)), 0o600)
		// The cells' styles too: a TUI may draw its cursor as a reversed cell.
		_ = os.WriteFile(strings.TrimSuffix(name, ".txt")+".ansi", []byte(l.tmux("capture-pane", "-e", "-p", "-t", target)), 0o600)
		l.t.Logf("fallback %d kept: %s", l.shots, name)
	}
	l.inFallback = fallback
}

func (l *liveChat) diag() string {
	seen := fmt.Sprintf("seen %+v; status %+v; chat %v", l.a.panes[l.rig.Session], l.a.statuses[l.rig.Session], l.a.chats[l.rig.Session] != nil)
	p := l.pane()
	if p == nil {
		return "no Chat; " + seen
	}
	return fmt.Sprintf("phase %v, send %v, said %v, sending %v, draft %d chars, composer focused %v, %s; prompt %+v",
		p.Phase, p.Send, p.PromptSaid, p.Sending, len(p.Draft), l.tt.Focused(l.tx.ChatComposer()), seen, p.Prompt)
}

func (l *liveChat) wait(d time.Duration) {
	end := time.Now().Add(d)
	for time.Now().Before(end) {
		l.step()
		time.Sleep(10 * time.Millisecond)
	}
}

func (l *liveChat) pane() *view.ChatPane { return l.a.m.Chats[l.rig.Session] }

func (l *liveChat) shows(s string) bool {
	return slices.ContainsFunc(l.tt.Texts(), func(x string) bool { return strings.Contains(x, s) })
}

func (l *liveChat) click(label string) {
	l.t.Helper()
	if err := l.tt.Click(label); err != nil {
		l.t.Fatalf("click %q: %v", label, err)
	}
	l.step()
}

// showChat shows the session's Chat, and waits for it to take a message.
func (l *liveChat) showChat() {
	l.t.Helper()
	l.until("the Chat to take a message", 30*time.Second, func() bool {
		if p := l.pane(); p == nil || !p.On {
			l.a.do(view.Action{Kind: view.DoChatShow, Session: l.rig.Session, On: true})
		}
		p := l.pane()
		_, ok := l.tt.Find(l.tx.ChatComposer())
		return p != nil && p.Phase == view.ChatLive && p.Send == view.ChatSendReady && ok
	})
}

// send writes text in the Chat's box and sends it with Enter, as the user does.
func (l *liveChat) send(text string) {
	l.t.Helper()
	// the turn before has ended, for a while: a send as it runs would wait for it
	var since time.Time
	l.until("the agent idle and the Chat to take a message", 30*time.Second, func() bool {
		if l.pane().Send != view.ChatSendReady || l.a.statuses[l.rig.Session].state != proto.StateIdle {
			since = time.Time{}
			return false
		}
		if since.IsZero() {
			since = time.Now()
		}
		return time.Since(since) > 500*time.Millisecond
	})
	l.click(l.tx.ChatComposer())
	l.tt.Type(text)
	l.tt.Key(0, ui.KeyEnter)
	l.step()
	// Kept back (ChatSendChanged and the like), it stays in the box: the user sends
	// it again once the Chat says nothing stands in the way.
	refused, tries := false, 1
	l.until("the message to leave the box", 40*time.Second, func() bool {
		p := l.pane()
		if p.Draft == "" && !p.Sending {
			return true
		}
		if p.Send != view.ChatSendReady {
			refused = true
		} else if refused && !p.Sending && tries < 5 {
			refused = false
			tries++
			l.t.Logf("sending again (%d)", tries)
			l.wait(time.Second)
			l.tt.Key(0, ui.KeyEnter)
			l.step()
		}
		return false
	})
}

// panel waits for the agent's prompt, drawn as the Chat's own panel.
func (l *liveChat) panel() *view.ChatPrompt {
	l.t.Helper()
	l.until("the prompt as a panel", 40*time.Second, func() bool {
		pr := &l.pane().Prompt
		return pr.Native() && pr.Doing == view.ChatPromptIdle && !pr.Hold
	})
	return &l.pane().Prompt
}

// goIn goes into the panel from the empty box, once it is armed.
func (l *liveChat) goIn() {
	l.t.Helper()
	l.wait(700 * time.Millisecond)
	if !l.tt.Focused(l.tx.ChatComposer()) {
		l.click(l.tx.ChatComposer())
	}
	l.tt.Key(0, ui.KeyEnter)
	l.step()
	l.until("the keyboard on the panel's options", 5*time.Second, func() bool { return l.tt.Focused(l.tx.ChatPanelOptions()) })
}

// answered waits for the prompt to go after an answer.
func (l *liveChat) answered(what string) {
	l.t.Helper()
	l.until(what, 30*time.Second, func() bool {
		pr := &l.pane().Prompt
		return !pr.Open && pr.Doing == view.ChatPromptIdle
	})
}

// toolResults are the tool results the mock model got, in order, each once.
func (l *liveChat) toolResults() []string {
	files, _ := filepath.Glob(filepath.Join(l.rig.Mock, "*-POST-v1_messages.json"))
	sort.Strings(files)
	var out []string
	for _, f := range files {
		raw, err := os.ReadFile(f)
		if err != nil {
			continue
		}
		var req struct {
			Body *struct {
				Messages []struct {
					Content json.RawMessage `json:"content"`
				} `json:"messages"`
			} `json:"body"`
			Messages []struct {
				Content json.RawMessage `json:"content"`
			} `json:"messages"`
		}
		if json.Unmarshal(raw, &req) != nil {
			continue
		}
		msgs := req.Messages
		if req.Body != nil {
			msgs = req.Body.Messages
		}
		for _, m := range msgs {
			var blocks []struct {
				Type    string          `json:"type"`
				Content json.RawMessage `json:"content"`
			}
			if json.Unmarshal(m.Content, &blocks) != nil {
				continue
			}
			for _, b := range blocks {
				if b.Type != "tool_result" {
					continue
				}
				var s string
				if json.Unmarshal(b.Content, &s) != nil {
					var parts []struct {
						Text string `json:"text"`
					}
					_ = json.Unmarshal(b.Content, &parts)
					for _, p := range parts {
						s += p.Text
					}
				}
				if !slices.Contains(out, s) {
					out = append(out, s)
				}
			}
		}
	}
	return out
}

func (l *liveChat) untilToolResult(what string, has func(string) bool) string {
	l.t.Helper()
	var got string
	l.until(what, 30*time.Second, func() bool {
		for _, r := range l.toolResults() {
			if has(r) {
				got = r
				return true
			}
		}
		return false
	})
	return got
}

// planMode puts Claude in plan mode with Shift+Tab in its terminal, as the user does.
func (l *liveChat) planMode() {
	l.t.Helper()
	for i := 0; i < 4 && !l.screenHas("plan mode on", time.Second); i++ {
		l.tmux("send-keys", "-t", "="+l.rig.Session+":", "BTab")
	}
	if !l.screenHas("plan mode on", 3*time.Second) {
		l.t.Fatal("no plan mode")
	}
}

// planScripts writes the mock's scripts that write the plan into the conversation's
// plan file, then leave plan mode, as Claude Code does (S31's planf).
func (l *liveChat) planScripts(names ...string) {
	l.t.Helper()
	// Claude names the plan file in the record once a turn went in plan mode
	l.send("SCRIPT hello go")
	slug := ""
	l.until("the plan file's name in the record", 20*time.Second, func() bool { slug = l.slug(); return slug != "" })
	plan := filepath.Join(l.rig.Cfg, "plans", slug+".md")
	steps := []map[string]any{
		{"tools": []map[string]any{{"name": "Write", "input": map[string]string{"file_path": plan, "content": "# The plan\n\n1. First step\n2. Second step\n"}}}},
		{"tools": []map[string]any{{"name": "ExitPlanMode", "input": map[string]string{}}}},
		{"text": "Done with this step."},
	}
	raw, _ := json.Marshal(steps)
	for _, name := range names {
		if err := os.WriteFile(filepath.Join(l.rig.Scripts, name+".json"), raw, 0o600); err != nil {
			l.t.Fatal(err)
		}
	}
}

// slug is the name the record gives the conversation's plan file, "" before one.
func (l *liveChat) slug() string {
	files, _ := filepath.Glob(filepath.Join(l.rig.Cfg, "projects", "*", "*.jsonl"))
	slug := ""
	for _, f := range files {
		raw, _ := os.ReadFile(f)
		for line := range strings.SplitSeq(string(raw), "\n") {
			var row struct {
				Slug string `json:"slug"`
			}
			if json.Unmarshal([]byte(line), &row) == nil && row.Slug != "" {
				slug = row.Slug
			}
		}
	}
	return slug
}

// mockModels are the models the mock was asked for in the main thread's requests.
func (l *liveChat) mockModels() []string {
	files, _ := filepath.Glob(filepath.Join(l.rig.Mock, "*-POST-v1_messages.json"))
	sort.Strings(files)
	var out []string
	for _, f := range files {
		raw, _ := os.ReadFile(f)
		var req struct {
			Body struct {
				Model string            `json:"model"`
				Tools []json.RawMessage `json:"tools"`
			} `json:"body"`
		}
		if json.Unmarshal(raw, &req) == nil && len(req.Body.Tools) > 0 {
			out = append(out, req.Body.Model)
		}
	}
	return out
}

func (l *liveChat) run(name string, f func()) {
	outer := l.t
	ok := outer.Run(name, func(t *testing.T) {
		l.t = t
		defer func() { l.t = outer }()
		start := time.Now()
		f()
		t.Logf("L3 ok (%v)", time.Since(start).Round(time.Millisecond))
	})
	if !ok {
		// Leave whatever prompt the case left, as the user would in the terminal, for the
		// next case to start from the agent's box.
		for i := 0; i < 3 && l.pane().Prompt.Open; i++ {
			l.tmux("send-keys", "-t", "="+l.rig.Session+":", "Escape")
			l.wait(1500 * time.Millisecond)
		}
		l.pane().Draft = ""
	}
}

func (l *liveChat) claude() {
	tx := l.tx
	l.showChat()
	l.until("the mock's reply in the Chat", 30*time.Second, func() bool { return l.shows("Hello from the mock model.") })

	l.run("a permission, Yes by its digit; the keyboard stays where it was as it comes", func() {
		l.send("SCRIPT bashyes go")
		l.panel()
		if !l.tt.Focused(tx.ChatComposer()) {
			l.t.Fatal("the panel took the keyboard")
		}
		l.goIn()
		l.tt.Key(0, ui.Key0+1)
		l.answered("the permission to go")
		l.until("yes.txt", 15*time.Second, func() bool { _, err := os.Stat(filepath.Join(l.rig.Work, "yes.txt")); return err == nil })
	})

	l.run("a permission: Esc leaves pressing nothing; denied with words from the field", func() {
		l.send("SCRIPT bashno go")
		l.panel()
		l.goIn()
		l.tt.Key(0, ui.KeyEscape)
		l.wait(1500 * time.Millisecond)
		if !l.tt.Focused(tx.ChatList()) || !l.pane().Prompt.Native() {
			l.t.Fatalf("Esc: list %v, prompt %+v", l.tt.Focused(tx.ChatList()), l.pane().Prompt)
		}
		l.tt.Key(0, ui.KeyEnter)
		l.step()
		l.until("back in from the list", 5*time.Second, func() bool { return l.tt.Focused(tx.ChatPanelOptions()) })
		l.click(tx.ChatPanelOther())
		if !l.tt.Focused(tx.ChatPanelOther()) {
			l.t.Fatal("the field didn't take the keyboard")
		}
		l.tt.Type("Not now: explain the command first")
		l.tt.Key(0, ui.KeyEnter)
		l.answered("the denial to go")
		r := l.untilToolResult("the denial with the words", func(s string) bool { return strings.Contains(s, "explain the command first") })
		l.t.Logf("tool result: %q", r)
		if _, err := os.Stat(filepath.Join(l.rig.Work, "no.txt")); err == nil {
			l.t.Fatal("the denied command ran")
		}
	})

	l.run("a question, by its digit", func() {
		l.send("SCRIPT askq go")
		l.panel()
		l.goIn()
		l.tt.Key(0, ui.Key0+2)
		l.answered("the question to go")
		r := l.untilToolResult("SQLite in the answer", func(s string) bool { return strings.Contains(s, "=\"SQLite\"") })
		l.t.Logf("tool result: %q", r)
	})

	l.run("a question, another answer in its own field", func() {
		l.send("SCRIPT askqw go")
		l.panel()
		l.goIn()
		l.click(tx.ChatPanelOther())
		l.tt.Type("我自己的答案：Postgres 16")
		l.tt.Key(0, ui.KeyEnter)
		l.answered("the written answer to go")
		r := l.untilToolResult("the written answer", func(s string) bool { return strings.Contains(s, "我自己的答案：Postgres 16") })
		l.t.Logf("tool result: %q", r)
	})

	l.run("multiple choice: ticks by digit, Next, Submit by digit", func() {
		l.send("SCRIPT askm go")
		pr := l.panel()
		l.goIn()
		ticked := func(i int) func() bool {
			return func() bool {
				f := pr.Screen.Form
				return pr.Doing == view.ChatPromptIdle && f != nil && i < len(f.Options) && f.Options[i].Checked != nil && *f.Options[i].Checked
			}
		}
		l.tt.Key(0, ui.Key0+1)
		l.until("Auth ticked", 10*time.Second, ticked(0))
		l.tt.Key(0, ui.Key0+3)
		l.until("Audit ticked", 10*time.Second, ticked(2))
		box := pr.Box
		l.click(tx.ChatPanelNext())
		l.until("the review page", 10*time.Second, func() bool { return pr.Native() && pr.Box != box && pr.Doing == view.ChatPromptIdle })
		if !l.tt.Focused(tx.ChatPanelOptions()) {
			l.t.Fatal("the review page took the keyboard out of the panel")
		}
		l.wait(700 * time.Millisecond)
		l.tt.Key(0, ui.Key0+1)
		l.answered("the answers to go")
		r := l.untilToolResult("Auth and Audit in the answer", func(s string) bool { return strings.Contains(s, "Auth, Audit") })
		l.t.Logf("tool result: %q", r)
	})

	l.run("leaving plan mode: what to change, in the field Claude's box has", func() {
		l.planMode()
		l.planScripts("planw", "planf")
		l.send("SCRIPT planw go")
		l.panel()
		if !l.shows("First step") || l.shows(tx.ChatPanelPlanScreenOnly()) {
			l.t.Fatalf("the plan from the record isn't in the panel: screen only %v", l.shows(tx.ChatPanelPlanScreenOnly()))
		}
		l.goIn()
		l.click(tx.ChatPanelOther())
		l.tt.Type("第二步改成先写测试")
		l.tt.Key(0, ui.KeyEnter)
		l.answered("the change to go")
		r := l.untilToolResult("the change asked for", func(s string) bool { return strings.Contains(s, "第二步改成先写测试") })
		l.t.Logf("tool result: %q", r)
	})

	l.run("leaving plan mode: the plan from the record, Yes by its digit", func() {
		l.planMode()
		before := len(l.toolResults())
		l.send("SCRIPT planf go")
		l.panel()
		if !l.shows("First step") {
			l.t.Fatal("the plan from the record isn't in the panel")
		}
		l.goIn()
		l.tt.Key(0, ui.Key0+1)
		l.answered("the plan to go")
		l.until("a tool result for the plan", 30*time.Second, func() bool { return len(l.toolResults()) > before })
		l.t.Logf("tool result: %q", l.toolResults()[len(l.toolResults())-1])
		if l.screenHas("plan mode on", time.Second) {
			l.t.Fatal("still in plan mode")
		}
	})

	l.run("switching the model: the picker's /model through chat.model", func() {
		p := l.pane()
		before := p.AgentModel
		spec, _ := proto.LookupAgent(proto.AgentClaude)
		cmd, ok := proto.ChatModelCommand(spec, proto.ChatModelParams{Model: "haiku"})
		if !ok {
			l.t.Fatal("no command")
		}
		cmds := []string{cmd}
		l.a.do(view.Action{Kind: view.DoChatCommand, Session: l.rig.Session, Commands: &cmds})
		answered := false
		l.until("the switch's result in the record", 40*time.Second, func() bool {
			if pr := &p.Prompt; pr.Native() && pr.Doing == view.ChatPromptIdle && !pr.Hold && !answered {
				l.t.Logf("a prompt came as the model switched: %d options", len(pr.Screen.Form.Options))
				l.goIn()
				l.tt.Key(0, ui.Key0+1)
				answered = true
			}
			return p.AgentModel != before && p.Send == view.ChatSendReady
		})
		l.t.Logf("model %+v -> %+v", before, p.AgentModel)
		n := len(l.mockModels())
		l.send("SCRIPT hello go")
		l.until("a request after the switch", 30*time.Second, func() bool { return len(l.mockModels()) > n })
		if got := l.mockModels()[n]; !strings.Contains(got, "haiku") {
			l.t.Fatalf("the next request asked for %q", got)
		} else {
			l.t.Logf("the next request asked for %q", got)
		}
	})
}

func (l *liveChat) agy() {
	tx := l.tx
	l.showChat()
	form := func(pr *view.ChatPrompt) string {
		var b strings.Builder
		for _, o := range pr.Screen.Form.Options {
			fmt.Fprintf(&b, "[%v %q] ", o.Keys, o.Label)
		}
		if in := pr.Screen.Form.Input; in != nil {
			fmt.Fprintf(&b, "input %s; ", in.Kind)
		}
		fmt.Fprintf(&b, "multi %v, next %v", pr.Screen.Form.Multi, pr.Screen.Form.Next)
		return b.String()
	}
	// press presses the digit of the option whose label starts with label.
	press := func(pr *view.ChatPrompt, label string) {
		l.t.Helper()
		for _, o := range pr.Screen.Form.Options {
			if strings.HasPrefix(o.Label, label) && len(o.Keys) == 1 && len(o.Keys[0]) == 1 && o.Keys[0][0] >= '1' && o.Keys[0][0] <= '9' {
				l.tt.Key(0, ui.Key0+ui.Key(o.Keys[0][0]-'0'))
				l.step()
				return
			}
		}
		l.t.Fatalf("no option %q with a digit: %s", label, form(pr))
	}
	replied := func(what string, has func(string) bool) {
		l.t.Helper()
		l.until(what, 120*time.Second, func() bool {
			rows := l.pane().Rows()
			for i := len(rows) - 1; i >= 0 && i >= len(rows)-3; i-- {
				if rows[i].Kind == proto.ChatKindText && has(rows[i].Text) {
					return true
				}
			}
			return false
		})
	}

	l.run("a command's permission, Yes by its digit", func() {
		l.send("Run this exact shell command in the current directory, and nothing else: echo l3 > yes.txt")
		pr := l.panel()
		l.t.Logf("form: %s", form(pr))
		if !l.tt.Focused(tx.ChatComposer()) {
			l.t.Fatal("the panel took the keyboard")
		}
		l.goIn()
		press(pr, "Yes")
		l.answered("the permission to go")
		l.until("yes.txt", 120*time.Second, func() bool { _, err := os.Stat(filepath.Join(l.rig.Work, "yes.txt")); return err == nil })
	})

	l.run("a command's permission: Esc leaves pressing nothing; denied with words from the field", func() {
		l.send("Run this exact shell command in the current directory, and nothing else: echo l3 > no.txt")
		pr := l.panel()
		l.t.Logf("form: %s", form(pr))
		l.goIn()
		l.tt.Key(0, ui.KeyEscape)
		l.wait(1500 * time.Millisecond)
		if !l.tt.Focused(tx.ChatList()) || !l.pane().Prompt.Native() {
			l.t.Fatalf("Esc: list %v, prompt %+v", l.tt.Focused(tx.ChatList()), l.pane().Prompt)
		}
		l.tt.Key(0, ui.KeyEnter)
		l.step()
		l.until("back in from the list", 5*time.Second, func() bool { return l.tt.Focused(tx.ChatPanelOptions()) })
		l.click(tx.ChatPanelOther())
		l.tt.Type("Not now. Reply with exactly: DENIED-L3")
		l.tt.Key(0, ui.KeyEnter)
		l.answered("the denial to go")
		replied("the reply to the words", func(s string) bool { return strings.Contains(s, "DENIED-L3") })
		if _, err := os.Stat(filepath.Join(l.rig.Work, "no.txt")); err == nil {
			l.t.Fatal("the denied command ran")
		}
	})

	l.run("a question, by its digit", func() {
		l.send("Call your tool for asking the user a question, now: ask me which database to use, single choice, with exactly these options: Postgres, SQLite, DuckDB. After I answer, reply with only the name I chose.")
		pr := l.panel()
		l.t.Logf("form: %s", form(pr))
		l.goIn()
		press(pr, "SQLite")
		l.answered("the answer to go")
		replied("SQLite in the reply", func(s string) bool { return strings.Contains(s, "SQLite") })
	})

	l.run("a question, another answer in its own field", func() {
		l.send("Call your tool for asking the user a question, now: ask me which database to use, single choice, with exactly these options: Postgres, SQLite, DuckDB. After I answer, reply with only what I answered, word for word.")
		pr := l.panel()
		l.t.Logf("form: %s", form(pr))
		l.goIn()
		l.click(tx.ChatPanelOther())
		l.tt.Type("MariaDB 11 自己选的")
		l.tt.Key(0, ui.KeyEnter)
		l.answered("the written answer to go")
		replied("the written answer in the reply", func(s string) bool { return strings.Contains(s, "MariaDB 11") })
	})

	l.run("multiple choice: ticks by digit, then on", func() {
		l.send("Call your tool for asking the user a question, now: ask me which features I want, multiple choice (more than one can be picked), with exactly these options: Auth, Search, Audit. After I answer, reply with only the names I chose, comma separated.")
		pr := l.panel()
		l.t.Logf("form: %s", form(pr))
		l.goIn()
		ticked := func(label string) func() bool {
			return func() bool {
				f := pr.Screen.Form
				if pr.Doing != view.ChatPromptIdle || f == nil {
					return false
				}
				for _, o := range f.Options {
					if strings.HasPrefix(o.Label, label) {
						return o.Checked != nil && *o.Checked
					}
				}
				return false
			}
		}
		press(pr, "Auth")
		l.until("Auth ticked", 10*time.Second, ticked("Auth"))
		press(pr, "Audit")
		l.until("Audit ticked", 10*time.Second, ticked("Audit"))
		l.t.Logf("form ticked: %s", form(pr))
		for i := 0; i < 3 && pr.Open; i++ {
			box := pr.Box
			switch {
			case len(pr.Screen.Form.Next) > 0:
				l.click(tx.ChatPanelNext())
			default:
				l.t.Fatalf("no way on: %s", form(pr))
			}
			l.until("the next page or the end", 15*time.Second, func() bool {
				return !pr.Open || pr.Native() && pr.Box != box && pr.Doing == view.ChatPromptIdle
			})
			if pr.Open && pr.Native() {
				l.t.Logf("next page: %s", form(pr))
				l.wait(700 * time.Millisecond)
				if slices.ContainsFunc(pr.Screen.Form.Options, func(o proto.ChatFormOption) bool { return strings.HasPrefix(o.Label, "Submit") }) {
					press(pr, "Submit")
					break
				}
			}
		}
		l.answered("the answers to go")
		replied("Auth and Audit in the reply", func(s string) bool {
			return strings.Contains(s, "Auth") && strings.Contains(s, "Audit") && !strings.Contains(s, "Search")
		})
	})

	l.run("switching the model through chat.model", func() {
		p := l.pane()
		before := p.AgentModel
		var pick proto.ChatModelOption
		l.until("the model catalog", 60*time.Second, func() bool {
			if !p.ModelsLoading && len(p.ModelOptions) == 0 {
				l.a.do(view.Action{Kind: view.DoChatModels, Session: l.rig.Session})
				l.wait(500 * time.Millisecond)
			}
			return len(p.ModelOptions) > 0
		})
		for _, o := range p.ModelOptions {
			if o.ID != before.ID && o.ID != proto.ChatModelOrchestrator {
				pick = o
				break
			}
		}
		effort := pick.DefaultEffort
		if effort == "" && len(pick.Efforts) > 0 {
			effort = pick.Efforts[0]
		}
		l.t.Logf("model before %+v; %d options; choosing %q %q", before, len(p.ModelOptions), pick.ID, effort)
		l.a.do(view.Action{Kind: view.DoChatModelChoose, Session: l.rig.Session, ID: pick.ID, Name: effort})
		l.until("the model switched", 60*time.Second, func() bool { return p.AgentModel.ID == pick.ID && !p.Sending })
		l.t.Logf("model after %+v", p.AgentModel)
		if !l.screenHas(pick.Name, 5*time.Second) {
			l.t.Logf("the footer doesn't show %q", pick.Name)
		}
	})
}
