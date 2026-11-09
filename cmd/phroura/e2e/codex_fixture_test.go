package e2e

import (
	"flag"
	"fmt"
	"path"
	"strconv"
	"strings"

	"phroura/internal/proto"
)

var codexFixtureBinary = flag.String("codex-bin", "", "optional absolute path to Codex on the dedicated test host")

// This loopback Responses provider accepts the fixture's prompts and a separate
// title request. The TUI and its durable rollout are the real Codex CLI's.
const codexChatMock = `from http.server import BaseHTTPRequestHandler, ThreadingHTTPServer
from itertools import count
from pathlib import Path
import base64
import binascii
import json
import re
import sys

requests = count(1)
question_call = "call_fixture_question"
quoted_file_prefix = "'" + str(Path.home() / ".phroura" / "uploads") + "/"
quoted_file_suffix = re.compile(r"/notes with spaces [0-9]+\.txt'$")

def prompt(body):
    for item in reversed(body.get("input", [])):
        if item.get("type") != "message" or item.get("role") != "user":
            continue
        content = item.get("content", [])
        images = []
        if isinstance(content, str):
            text = content
        else:
            images = [part.get("image_url", "") for part in content if part.get("type") == "input_image"]
            text = "".join(part.get("text", "") for part in content
                           if not part.get("text", "").startswith(("<image ", "</image>")))
        text = text.strip()
        if images or text.startswith("S7:") or quoted_file_suffix.search(text):
            return re.sub(r"^(?:\[Image #\d+\]\s*)+", "", text), images
    return "", []

def one_png(images):
    prefix = "data:image/png;base64,"
    if len(images) != 1 or not images[0].startswith(prefix):
        return False
    try:
        return base64.b64decode(images[0][len(prefix):], validate=True).startswith(b"\x89PNG\r\n\x1a\n")
    except binascii.Error:
        return False

class Handler(BaseHTTPRequestHandler):
    def log_message(self, *args):
        pass

    def do_POST(self):
        if self.path != "/v1/responses":
            self.send_error(404)
            return
        body = json.loads(self.rfile.read(int(self.headers["Content-Length"])))
        text, images = prompt(body) if body.get("tools") else ("", [])
        # Ultra's initial request can omit tools. A title request also omits
        # tools, so match only this scenario's newest user message and settings.
        if not body.get("tools") and body.get("model") == "gpt-6-astra" and (body.get("reasoning") or {}).get("effort") == "xhigh":
            latest = next((item for item in reversed(body.get("input", []))
                           if item.get("type") == "message" and item.get("role") == "user"), {})
            candidate, candidate_images = prompt({"input": [latest]})
            if candidate == "S7:echo codex-e2e-ultra" and not candidate_images:
                text = candidate
        answer = "Fixture conversation"
        if text.startswith("S7:echo "):
            answer = "reply " + text[len("S7:echo "):]
        if text.startswith("S7:image ") and one_png(images):
            answer = "reply " + text[len("S7:image "):]
        if not text and one_png(images):
            answer = "reply codex-attachment-only"
        if text.startswith(quoted_file_prefix) and quoted_file_suffix.search(text) and text.count("'") == 2 and not images:
            answer = "reply codex-attachment-text-file"
        answered = any(item.get("type") == "function_call_output" and
                       item.get("call_id") == question_call for item in body.get("input", []))
        n = next(requests)
        response_id, item_id = f"resp_fixture_{n}", f"msg_fixture_{n}"
        message = {"type": "message", "role": "assistant", "phase": "final_answer",
                   "id": item_id}
        self.send_response(200)
        self.send_header("Content-Type", "text/event-stream")
        self.end_headers()

        def event(kind, **fields):
            data = json.dumps(dict(type=kind, **fields))
            self.wfile.write(f"event: {kind}\ndata: {data}\n\n".encode())
            self.wfile.flush()

        event("response.created", response={"id": response_id})
        if text == "S7:askq" and not answered:
            question = {"id": "db", "header": "Database", "question": "Which database should I use?",
                        "options": [{"label": "Postgres (Recommended)", "description": "relational"},
                                    {"label": "SQLite", "description": "embedded"}]}
            event("response.output_item.done", output_index=0, item={
                "type": "function_call", "id": f"fc_fixture_{n}", "call_id": question_call,
                "name": "request_user_input", "arguments": json.dumps({"questions": [question]}),
            })
        else:
            if text == "S7:askq" and answered:
                answer = "reply question-answered"
            event("response.output_item.added", output_index=0, item=dict(message, content=[]))
            event("response.output_text.delta", output_index=0, content_index=0,
                  item_id=item_id, delta=answer)
            event("response.output_item.done", output_index=0,
                  item=dict(message, content=[{"type": "output_text", "text": answer}]))
        event("response.completed", response={
            "id": response_id,
            "usage": {"input_tokens": 10, "input_tokens_details": {"cached_tokens": 0},
                      "output_tokens": 5, "output_tokens_details": {"reasoning_tokens": 0},
                      "total_tokens": 15},
        })

server = ThreadingHTTPServer(("127.0.0.1", 0), Handler)
Path(sys.argv[1]).write_text(str(server.server_port))
server.serve_forever()
`

func (s *server) startCodexChatFixture(session string) string {
	s.t.Helper()
	binary := *codexFixtureBinary
	if binary == "" {
		found, code, err := s.run(`if [ -x "$HOME/.local/bin/codex" ]; then
		printf '%s\n' "$HOME/.local/bin/codex"
	else
		command -v codex
	fi`)
		if err != nil {
			s.t.Fatal(err)
		}
		if code != 0 {
			s.t.Skip("Codex chat requires Codex on the dedicated test account")
		}
		binary = strings.TrimSpace(found)
	}
	if !path.IsAbs(binary) {
		s.t.Fatalf("the Codex executable path must be absolute, got %q", binary)
	}
	s.t.Log(strings.TrimSpace(s.must(shellQuote(binary) + " --no-daemon --version")))
	s.must("command -v python3")

	dir := strings.TrimSpace(s.must(`mktemp -d "$HOME/e2e/codex-chat.XXXXXX"`))
	codexHome, cwd := dir+"/home", dir+"/work"
	configPath, scriptPath, portPath := codexHome+"/config.toml", dir+"/responses.py", dir+"/port"
	s.t.Cleanup(func() {
		s.run("tmux kill-session -t " + shellQuote("="+session) + " 2>/dev/null")
		s.run("rm -rf -- " + shellQuote(dir))
	})
	s.must("mkdir -p " + shellQuote(codexHome) + " " + shellQuote(cwd) +
		" && printf '%s' " + shellQuote(codexChatMock) + " > " + shellQuote(scriptPath))
	pid := strings.TrimSpace(s.must("nohup python3 -I " + shellQuote(scriptPath) + " " + shellQuote(portPath) +
		" </dev/null >" + shellQuote(dir+"/mock.log") + " 2>&1 & echo $!"))
	if _, err := strconv.Atoi(pid); err != nil {
		s.t.Fatalf("invalid mock process ID %q", pid)
	}
	s.t.Cleanup(func() {
		s.run("case \"$(ps -p " + pid + " -o args=)\" in *" + shellQuote(scriptPath) + "*) kill " + pid + ";; esac")
	})
	var port int
	s.until("the Codex loopback mock", func() bool {
		text, code, _ := s.run("cat " + shellQuote(portPath) + " 2>/dev/null")
		port, _ = strconv.Atoi(strings.TrimSpace(text))
		return code == 0 && port > 0 && port <= 65535
	})
	config := fmt.Sprintf(`model = "mock-model"
model_provider = "fixture"
approval_policy = "never"
sandbox_mode = "workspace-write"
check_for_update_on_startup = false

[model_providers.fixture]
name = "Phroura test fixture"
base_url = "http://127.0.0.1:%d/v1"
wire_api = "responses"
env_key = "PHSPIKE_FAKE_KEY"
request_max_retries = 0
stream_max_retries = 0

[projects.%q]
trust_level = "trusted"

[analytics]
enabled = false

[feedback]
enabled = false

[features]
default_mode_request_user_input = true
`, port, cwd)
	s.must("printf '%s' " + shellQuote(config) + " > " + shellQuote(configPath))
	s.must(helper + " setup --agent " + proto.AgentCodex + " --agent-dir " + shellQuote("codex="+codexHome) + " --no-docs")

	target := paneTarget(session)
	start := "cd " + shellQuote(cwd) + ` && env -i HOME="$HOME" PATH=/usr/local/bin:/usr/bin:/bin LANG=C.UTF-8 TERM=xterm-256color TMUX="$TMUX" TMUX_PANE="$TMUX_PANE"` +
		" CODEX_HOME=" + shellQuote(codexHome) + " PHSPIKE_FAKE_KEY=fake-not-a-real-key " +
		shellQuote(binary) + " --no-daemon"
	s.must("tmux send-keys -t " + target + " -l " + shellQuote(start))
	s.must("tmux send-keys -t " + target + " Enter")

	// Approve only the fresh, isolated hooks created by the deployed helper.
	s.until("the Codex hook trust prompt", func() bool {
		screen := s.must("tmux capture-pane -p -J -t " + target)
		return strings.Contains(screen, "Hooks need review") && strings.Contains(screen, "Trust all and continue")
	})
	s.must("tmux send-keys -t " + target + " Down")
	s.until("the Codex trust-all selection", func() bool {
		return strings.Contains(s.must("tmux capture-pane -p -J -t "+target), "› 2. Trust all and continue")
	})
	s.must("tmux send-keys -t " + target + " Enter")
	s.until("the trusted Codex input prompt", func() bool {
		if _, code, _ := s.run("grep -Fq '[hooks.state' " + shellQuote(configPath)); code != 0 {
			return false
		}
		screen := s.must("tmux capture-pane -p -J -t " + target)
		return strings.Contains(screen, "›") && !strings.Contains(screen, "Hooks need review")
	})
	return codexHome
}
