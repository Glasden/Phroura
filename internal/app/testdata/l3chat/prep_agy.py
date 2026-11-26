#!/usr/bin/env python3
"""Level 3 rig for the desktop prompt panel (ADR-0124) with real agy: a fake HOME (only the login linked to
the real ~/.gemini; brain and the rest stay in the fake one), Phroura's hooks pointed at the test's helper,
a private tmux server. Writes the rig's JSON for TestChatPanelLive.

  prep_agy.py up <out.json>   start agy, wait for its box
  prep_agy.py cap             print the screen
  prep_agy.py down            kill the private tmux server

L3_AGY_ROOT (required) is a short real directory, not a symbolic link: agy's sockets go under it, and
serve compares the record's path as agy names it. Delete it after: the test conversations stay there.
See README.md next to this file.
"""
import json
import os
import shutil
import subprocess
import sys
import time

REAL = os.path.expanduser("~")
REAL_AGY = os.path.join(REAL, ".gemini", "antigravity-cli")
ROOT = os.environ["L3_AGY_ROOT"]  # short: unix sockets under it
HOME = os.path.join(ROOT, "h")
WS = os.path.join(ROOT, "ws")
SOCK = "ph-l3-agy"
TMUX = "/usr/local/bin/tmux"
RUN_BASE = ".phroura-l3-chat"
HOOKS = json.loads('{"PreInvocation":[{"type":"command","command":"{ $HOME/.phroura/bin/phroura hook agy; printf \'{}\'; }","timeout":3}],"Stop":[{"type":"command","command":"{ $HOME/.phroura/bin/phroura hook agy; printf \'{}\'; }","timeout":3}]}')


def tmux(*args, check=False):
    env = {"PATH": "/usr/bin:/bin", "TERM": "xterm-256color", "LANG": "C.UTF-8", "HOME": HOME}
    r = subprocess.run([TMUX, "-u", "-L", SOCK, "-f", "/dev/null", *args], env=env, capture_output=True, text=True)
    if check and r.returncode != 0:
        raise RuntimeError(r.stderr)
    return r


def setup():
    if os.path.exists(HOME):
        shutil.rmtree(HOME)
    agy = os.path.join(HOME, ".gemini", "antigravity-cli")
    os.makedirs(os.path.join(agy, "cache"))
    os.makedirs(os.path.join(HOME, ".gemini", "config"))
    os.makedirs(WS, exist_ok=True)
    for name in ("antigravity-oauth-token", "installation_id"):
        os.symlink(os.path.join(REAL_AGY, name), os.path.join(agy, name))
    for name in ("cache/onboarding.json", "cache/nux_state.json", "jetski_state.pbtxt"):
        src = os.path.join(REAL_AGY, name)
        if os.path.exists(src):
            shutil.copy(src, os.path.join(agy, name))
    with open(os.path.join(agy, "settings.json"), "w") as f:
        json.dump({"colorScheme": "dark", "trustedWorkspaces": [WS]}, f)
    with open(os.path.join(HOME, ".gemini", "config", "hooks.json"), "w") as f:
        json.dump({"phroura": HOOKS}, f)
    ph = os.path.join(HOME, ".phroura")
    os.makedirs(os.path.join(ph, "bin"))
    os.chmod(ph, 0o700)
    os.symlink(os.path.join(REAL, RUN_BASE, "bin", "phroura"), os.path.join(ph, "bin", "phroura"))


def cap():
    return tmux("capture-pane", "-p", "-t", "=ph-l3-1:").stdout


def up(out):
    tmux("kill-server")
    setup()
    path = ":".join([os.path.join(REAL, ".local", "bin"), "/usr/local/bin", "/usr/bin", "/bin"])
    env = {"HOME": HOME, "PATH": path, "LANG": "C.UTF-8", "TERM": "xterm-256color",
           "PHROURA_SOCK": os.path.join(REAL, RUN_BASE, "run", "phroura.sock")}
    args = ["new-session", "-d", "-s", "ph-l3-1", "-x", "120", "-y", "40", "-c", WS]
    for k, v in env.items():
        args += ["-e", f"{k}={v}"]
    args += ["sh -c 'export PATH=" + path + "; agy; echo __AGY_EXIT_$?__; sleep 120'"]
    tmux(*args, check=True)
    end = time.time() + 60
    while time.time() < end:
        s = cap()
        if "trust" in s.lower() and "folder" in s.lower():
            raise RuntimeError("trust dialog:\n" + s)
        if "? for shortcuts" in s or "shortcuts" in s:
            break
        time.sleep(0.5)
    time.sleep(2)
    # the default mode, which asks before running commands: auto -> plan -> default
    import re
    for _ in range(4):
        foot = [l for l in cap().splitlines() if l.strip()][-1]
        if not re.search(r"(auto|plan|accept-edits) · ", foot):
            break
        tmux("send-keys", "-t", "=ph-l3-1:", "BTab")
        time.sleep(1)
    foot = [l for l in cap().splitlines() if l.strip()][-1]
    if re.search(r"(auto|plan|accept-edits) · ", foot):
        raise RuntimeError("no default mode: " + foot)
    # a first message, so that the conversation has its record
    tmux("send-keys", "-t", "=ph-l3-1:", "-l", "--", "Reply with just the word: ready")
    time.sleep(0.5)
    tmux("send-keys", "-t", "=ph-l3-1:", "Enter")
    end = time.time() + 90
    while time.time() < end:
        s = cap()
        if re.search(r"^s*readys*$", s, re.M | re.I) and "? for shortcuts" in s:
            break
        time.sleep(1)
    time.sleep(2)
    rig = {"agent": "agy", "sock": f"/tmp/tmux-{os.getuid()}/{SOCK}", "session": "ph-l3-1", "work": WS,
           "cfg": os.path.join(HOME, ".gemini"), "path": os.path.join(REAL, ".local", "bin") + ":/usr/local/bin",
           "run_base": RUN_BASE, "tmux": TMUX}
    with open(out, "w") as f:
        json.dump(rig, f, indent=1)
    print(cap())


if __name__ == "__main__":
    cmd = sys.argv[1]
    if cmd == "up":
        up(sys.argv[2])
    elif cmd == "cap":
        print(cap())
    else:
        tmux("kill-server")
