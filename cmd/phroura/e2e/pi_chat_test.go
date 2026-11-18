package e2e

import (
	"encoding/json"
	"fmt"
	"net"
	"net/http"
	"os"
	"path"
	"strconv"
	"strings"
	"testing"

	"phroura/internal/drive"
)

const (
	piFirstPrompt = "Pi Chat Windows E2E"
	piFirstLine   = "第二行来自 Chat"
	piNativeTurn  = "Pi Terminal Windows E2E"
	piNewTurn     = "Pi New Session Windows E2E"
)

const piChatFixture = `
export default function(pi) {
  pi.registerCommand("e2e-tree", {
    description: "Select the first assistant entry",
    handler: async (_, ctx) => {
      const first = ctx.sessionManager.getBranch().find(
        entry => entry.type === "message" && entry.message.role === "assistant");
      await ctx.navigateTree(first.id);
    },
  });
  pi.registerCommand("e2e-confirm", {
    description: "Open a test confirmation",
    handler: async (_, ctx) => { await ctx.ui.confirm("Pi E2E confirmation", "Continue?"); },
  });
}
`

// Each request gets a deterministic answer over the dedicated SSH control
// connection's loopback listener. The Pi process uses an isolated model config.
func servePiChatModel(s *server) int {
	s.t.Helper()
	l, err := s.client.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		s.t.Fatalf("listening for the Pi model: %v", err)
	}
	model := &http.Server{Handler: http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var request struct {
			Model    string
			Effort   string `json:"reasoning_effort"`
			Messages []struct {
				Role    string
				Content json.RawMessage
			}
		}
		if r.Method != http.MethodPost || r.URL.Path != "/v1/chat/completions" ||
			json.NewDecoder(http.MaxBytesReader(w, r.Body, 1<<20)).Decode(&request) != nil {
			http.Error(w, "unexpected model request", http.StatusBadRequest)
			return
		}
		for i := len(request.Messages) - 1; i >= 0; i-- {
			last := request.Messages[i]
			if last.Role != "user" {
				continue
			}
			for _, marker := range []string{piFirstPrompt, piNativeTurn, piNewTurn} {
				if strings.Contains(string(last.Content), marker) {
					if marker == piFirstPrompt && (request.Model != "smart" || request.Effort != "high") ||
						marker == piNativeTurn && request.Model != "test" {
						http.Error(w, "unexpected model selection", http.StatusBadRequest)
						return
					}
					w.Header().Set("Content-Type", "text/event-stream")
					fmt.Fprintf(w, "data: "+`{"id":"e2e","object":"chat.completion.chunk","created":1,"model":"test","choices":[{"index":0,"delta":{"role":"assistant","content":%q},"finish_reason":"stop"}]}`+"\n\ndata: [DONE]\n\n", piReply(marker))
					return
				}
			}
			break
		}
		http.Error(w, "unexpected model prompt", http.StatusBadRequest)
	})}
	s.t.Cleanup(func() { model.Close(); l.Close() })
	go model.Serve(l)
	return l.Addr().(*net.TCPAddr).Port
}

func piReply(prompt string) string { return "Reply to " + prompt }

// TestPiChatLive runs the real Pi TUI behind the Windows Chat. Set
// PHROURA_E2E_PI to an absolute path to Pi on the dedicated test account.
func TestPiChatLive(t *testing.T) {
	pi := os.Getenv("PHROURA_E2E_PI")
	if pi == "" {
		t.Skip("set PHROURA_E2E_PI to the Pi binary on the dedicated test account")
	}
	if !path.IsAbs(pi) {
		t.Fatal("PHROURA_E2E_PI must be an absolute server path")
	}
	r := newRig(t)
	s := r.srv
	port := servePiChatModel(s)
	dir := strings.TrimSpace(s.must(`mktemp -d "$HOME/e2e/pi-chat.XXXXXX"`))
	t.Cleanup(func() {
		s.run("tmux kill-session -t " + shellQuote("="+session))
		s.run("rm -rf -- " + shellQuote(dir))
	})
	config, work := path.Join(dir, "config"), path.Join(dir, "work")
	extensions := path.Join(config, "extensions")
	s.must("mkdir -p " + shellQuote(extensions) + " " + shellQuote(work))
	write := func(file, contents string) {
		s.must("printf '%s' " + shellQuote(contents) + " > " + shellQuote(file))
	}
	write(path.Join(config, "models.json"), fmt.Sprintf(`{"providers":{"fixture":{"baseUrl":"http://127.0.0.1:%d/v1","api":"openai-completions","apiKey":"e2e-fixture","models":[{"id":"test"},{"id":"smart","name":"Smart","reasoning":true}]}}}`, port))
	write(path.Join(config, "settings.json"), `{"quietStartup":true,"checkForUpdates":false,"defaultThinkingLevel":"medium"}`)
	write(path.Join(extensions, "e2e.ts"), piChatFixture)
	cd := "cd " + shellQuote(work) + " && "
	start := `env -i HOME="$HOME" PATH="$PATH" LANG=C.UTF-8 TERM="$TERM" TMUX="$TMUX" TMUX_PANE="$TMUX_PANE"` +
		" PI_OFFLINE=1 PI_CODING_AGENT_DIR=" + shellQuote(config) + " " + shellQuote(pi)
	t.Log(strings.TrimSpace(s.must(cd + start + " --version")))
	r.writeSettings(map[string]any{
		"version": 1,
		"agents":  map[string]any{"pi": map[string]any{"roots": []string{config}}},
		"preview": map[string]any{"autoBrowse": false, "autoChanges": false},
	})
	w := r.connect(session)
	s.must(helper + " setup --agent pi --agent-dir " + shellQuote("pi="+config))
	target := paneTarget(session)
	typeInTerminal := func(line string) {
		s.must("tmux send-keys -t " + target + " -l -- " + shellQuote(line))
	}
	command := func(line string) {
		typeInTerminal(line)
		s.must("tmux send-keys -t " + target + " Enter")
	}
	command(cd + "exec " + start + " --model fixture/test --models fixture/test,fixture/smart")
	pane := func() string {
		return strings.TrimSpace(s.must("tmux display-message -p -t " + target + ` '#{pane_pid} #{pane_id}'`))
	}
	originalPane := pane()
	pid, _, _ := strings.Cut(originalPane, " ")
	if _, err := strconv.Atoi(pid); err != nil {
		t.Fatalf("unexpected tmux pane identity %q", originalPane)
	}
	s.until("the Pi bridge socket", func() bool {
		_, code, err := s.run(`test -S "$HOME/.phroura/run/pi/` + pid + `.sock"`)
		return err == nil && code == 0
	})
	records := "find " + shellQuote(path.Join(config, "sessions")) + " -name '*.jsonl' -type f"
	if got := s.must(records + " 2>/dev/null || true"); got != "" {
		t.Fatalf("Pi has already written a record: %s", got)
	}
	chat, terminal := drive.ByLabel(tx.ChatViewChat()), drive.ByLabel(tx.ChatViewTerminal())
	box, send := drive.ByLabel(tx.ChatComposer()), drive.ByLabel(tx.ChatSend()).Role("button")
	w.Shown("Pi's Chat before the first user message", chat)
	w.Click(chat)
	w.showsNone(session)
	w.FocusOn("the Pi Chat composer", func(n drive.Node) bool { return n.Label == tx.ChatComposer() })
	w.snap("pi-chat-1-empty")
	typeText := func(text string) {
		if err := w.C.Type(text); err != nil {
			t.Fatal(err)
		}
	}
	writable := func() {
		w.WaitFor("the Pi Chat send button enabled", func(tree *drive.Tree) bool {
			nodes := tree.Find(send)
			return len(nodes) == 1 && !nodes[0].Has("disabled")
		})
	}
	submit := func(prompt string) {
		writable()
		w.Click(send)
		w.chatShows(piReply(prompt))
		if got := w.One(box).Value; got != "" {
			t.Errorf("Chat draft remained after the confirmed send: %q", got)
		}
	}
	typeText(piFirstPrompt)
	w.Key("Shift+Enter")
	typeText(piFirstLine)
	picker := drive.ByLabel(tx.ChatModelPicker()).Role("button")
	selected := func(name, effort string) {
		want := name + " · " + effort
		w.WaitFor("Pi model selection "+want, func(tree *drive.Tree) bool {
			found := tree.Find(picker)
			return len(found) == 1 && found[0].Description == want
		})
	}
	choose := func(label string) {
		w.Click(picker)
		option := drive.ByLabel(label).Role("button")
		w.WaitFor("Pi model option "+label, func(tree *drive.Tree) bool {
			found := tree.Find(option)
			return len(found) == 1 && !found[0].Has("disabled")
		})
		if label == tx.ChatEffortHigh() {
			w.snap("pi-chat-model-picker")
		}
		w.Click(option)
	}
	selected("test", tx.ChatEffortOff())
	choose("Smart")
	selected("Smart", tx.ChatEffortMedium())
	choose(tx.ChatEffortHigh())
	selected("Smart", tx.ChatEffortHigh())
	if got := w.One(box).Value; got != piFirstPrompt+"\n"+piFirstLine {
		t.Fatal("switching Pi's model or effort lost the draft")
	}
	w.snap("pi-chat-model-before-first-send")
	submit(piFirstPrompt)
	record := strings.TrimSpace(s.must(records))
	s.must("grep -Fq -- " + shellQuote(strconv.Quote(piFirstPrompt+"\n"+piFirstLine)) + " " + shellQuote(record))
	w.snap("pi-chat-2-first-send")

	w.Click(terminal)
	w.showsAll(session)
	if pane() != originalPane || !strings.Contains(s.screen(session), piReply(piFirstPrompt)) {
		t.Fatal("switching to Terminal did not show the same Pi and its Chat reply")
	}
	w.snap("pi-chat-3-original-terminal")
	s.must("tmux send-keys -t " + target + " C-p")
	s.until("Pi's terminal switched to the test model", func() bool {
		return strings.Contains(s.screen(session), "test") && !strings.Contains(s.screen(session), "smart • high")
	})
	command(piNativeTurn)
	w.Click(chat)
	selected("test", tx.ChatEffortOff())
	w.chatShows(piReply(piNativeTurn))
	before := s.must("sha256sum " + shellQuote(record))
	command("/e2e-tree")
	w.Gone("the latest reply outside the selected Pi branch", drive.ByLabel(piReply(piNativeTurn)))
	w.chatShows(piReply(piFirstPrompt))
	if got := s.must("sha256sum " + shellQuote(record)); got != before {
		t.Fatal("Pi wrote a record while selecting the earlier branch")
	}
	w.snap("pi-chat-4-selected-branch")

	command("/new")
	w.Gone("the previous Pi conversation", drive.ByLabel(piReply(piFirstPrompt)))
	w.FocusOn("the new Pi Chat composer", func(n drive.Node) bool { return n.Label == tx.ChatComposer() })
	typeText(piNewTurn)
	submit(piNewTurn)
	if pane() != originalPane || len(strings.Fields(s.must(records))) != 2 {
		t.Fatal("the second conversation should use a new record in the same Pi pane")
	}
	w.snap("pi-chat-5-new-session")

	const terminalDraft, chatDraft = "Pi Terminal draft E2E", "Pi Chat draft E2E"
	typeInTerminal(terminalDraft)
	s.until("Pi's unsent TUI draft", func() bool { return strings.Contains(s.screen(session), terminalDraft) })
	if err := w.C.Focus(box); err != nil {
		t.Fatal(err)
	}
	typeText(chatDraft)
	writable()
	w.Click(send)
	w.Shown("refusal to send over Pi's TUI draft", drive.ByLabel(tx.ChatSendComposer()))
	if w.One(box).Value != chatDraft || !strings.Contains(s.screen(session), terminalDraft) {
		t.Fatal("Pi's Chat send did not preserve both drafts")
	}
	w.snap("pi-chat-6-draft-refused")

	s.must("tmux send-keys -t " + target + " C-u")
	command("/e2e-confirm")
	w.Shown("Pi waiting for confirmation", drive.ByLabel(tx.ChatWaiting()))
	if !w.One(send).Has("disabled") || w.One(box).Value != chatDraft ||
		!strings.Contains(s.screen(session), "Pi E2E confirmation") {
		t.Fatal("Pi's confirmation did not hold the Chat draft and disable sending")
	}
	w.snap("pi-chat-7-confirmation-pending")
	s.must("tmux send-keys -t " + target + " Escape")
	writable()
}
