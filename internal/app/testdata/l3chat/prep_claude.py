#!/usr/bin/env python3
"""Level 3 rig for the desktop prompt panel (ADR-0124): real Claude Code with the S7 mock model in a private
tmux server, isolated HOME and CLAUDE_CONFIG_DIR. Writes the rig's JSON for TestChatPanelLive.

  prep_claude.py up <out.json> [nohook]   start it, wait till Claude is idle after a first turn
  prep_claude.py down                     kill the private tmux server and the mock

S7_ROOT (required) is an empty directory for the run; S7_LIBS defaults to this tree's spikes/07-spawn.
See README.md next to this file.
"""
import json
import os
import sys
import time

HERE = os.path.dirname(os.path.abspath(__file__))
S7_LIBS = os.environ.get("S7_LIBS", os.path.join(HERE, "..", "..", "..", "..", "spikes", "07-spawn"))
sys.path.insert(0, os.path.join(S7_LIBS, "claude"))
import s7lib as L  # noqa: E402

L.TMUX = "/usr/local/bin/tmux"

Q1 = {"question": "Which database should I use?", "header": "Database", "multiSelect": False,
      "options": [{"label": "Postgres", "description": "relational"}, {"label": "SQLite", "description": "embedded"},
                  {"label": "DuckDB", "description": "analytics"}]}
Q2 = {"question": "Which features do you want?", "header": "Features", "multiSelect": True,
      "options": [{"label": "Auth", "description": "logins"}, {"label": "Search", "description": "full text"},
                  {"label": "Audit", "description": "who did what"}]}
DONE = {"text": "Done with this step."}
SCRIPTS = {
    "hello": [{"text": "Hello from the mock model."}],
    "bashyes": [{"tools": [{"name": "Bash", "input": {"command": "echo l3 > yes.txt", "description": "Write the yes marker"}}]}, DONE],
    "bashno": [{"tools": [{"name": "Bash", "input": {"command": "echo l3 > no.txt", "description": "Write the no marker"}}]}, DONE],
    "askq": [{"tools": [{"name": "AskUserQuestion", "input": {"questions": [Q1]}}]}, DONE],
    "askqw": [{"tools": [{"name": "AskUserQuestion", "input": {"questions": [Q1]}}]}, DONE],
    "askm": [{"tools": [{"name": "AskUserQuestion", "input": {"questions": [Q2]}}]}, DONE],
    "plan": [{"tools": [{"name": "ExitPlanMode", "input": {"plan": "# The plan\n\n1. First step\n2. Second step\n"}}]}, DONE],
}


def self_state(run):
    import glob
    for f in glob.glob(os.path.join(run.cfg, "sessions", "*.json")):
        try:
            return json.load(open(f)).get("status")
        except ValueError:
            pass
    return None


RUN_BASE = ".phroura-l3-chat"
HOOK_EVENTS = ["SessionStart", "UserPromptSubmit", "PermissionRequest", "PostToolUse", "Notification", "Stop",
               "StopFailure", "SessionEnd"]


def up(out, hooked=True):
    home = os.path.expanduser("~")
    extra = {}
    env_extra = {}
    if hooked:
        cmd = os.path.join(home, RUN_BASE, "bin", "phroura") + " hook claude"
        extra["hooks"] = {ev: [{"hooks": [{"type": "command", "command": cmd, "timeout": 10}]}] for ev in HOOK_EVENTS}
        env_extra["PHROURA_SOCK"] = os.path.join(home, RUN_BASE, "run", "phroura.sock")
    run = L.Run("l3", allow_bash=False, hooks=False, settings_extra=extra)
    for k, v in SCRIPTS.items():
        run.write_script(k, v)
    run.start_mock()
    pane = run.new_session("ph-l3-1", env_extra=env_extra, cols=100, rows=30)
    if not pane.wait_prompt():
        raise RuntimeError("no shell prompt")
    pane.type(run.claude_cmd(mode="manual"))
    end = time.time() + 40
    while time.time() < end and self_state(run) != "idle":
        time.sleep(0.2)
    if self_state(run) != "idle":
        print(pane.cap())
        raise RuntimeError("claude did not reach idle")
    # a first message, so that the conversation has its record
    pane.type("SCRIPT hello go")
    if not pane.wait("Hello from the mock model", 30):
        print(pane.cap())
        raise RuntimeError("no reply from the mock")
    end = time.time() + 20
    while time.time() < end and self_state(run) != "idle":
        time.sleep(0.2)
    time.sleep(1)
    rig = {"agent": "claude", "sock": f"/tmp/tmux-{os.getuid()}/{L.SOCK}", "session": "ph-l3-1",
           "work": run.work, "mock": run.mock_logs, "cfg": run.cfg, "scripts": run.scripts, "path": "/usr/local/bin", "tmux": L.TMUX,
           "run_base": RUN_BASE if hooked else ""}
    with open(out, "w") as f:
        json.dump(rig, f, indent=1)
    print(json.dumps(rig))


if __name__ == "__main__":
    if sys.argv[1] == "up":
        up(sys.argv[2], hooked=len(sys.argv) < 4 or sys.argv[3] != "nohook")
    else:
        L.stop_all()
