---
name: glaterm
description: Show a web app running on this server in the user's glaterm preview pane. Use right after starting or restarting a dev server (vite, next dev, a static server…), or when the user asks to see a page, if the user works through the glaterm terminal.
---

# glaterm

The user's terminal, glaterm, can show pages served on this machine in a pane beside the terminal. The `glaterm` command asks it to.

1. Probe once per session: `glaterm ping`.
   - Exit code 0: glaterm is connected. Use the command below.
   - Exit code 3, and stderr says the socket is blocked or `operation not permitted`: your sandbox stopped the command, glaterm itself may be there. Run the same command again outside the sandbox (ask for that permission); do not conclude that glaterm is absent.
   - Any other exit code 3: the user is not in glaterm. Skip every glaterm command for the rest of the session, without mentioning it.
2. After starting a dev server: `glaterm preview <port|URL> --port-wait 30`. It opens the page, or reloads it if it is open, without taking the user's focus. Add `--title "<short name>"` to name the tab. Only this machine's own addresses work (a port, `localhost`, `127.0.0.1`).
3. If `glaterm` is not on PATH, run `"$HOME/.glaterm/bin/glaterm"` instead.

Output is one short English line; `--json` prints the raw result instead. Errors go to stderr as `glaterm: <reason>: <message>`. Exit codes: 0 done, 1 error, 2 bad arguments, 3 not connected, 6 not found (as a port that is not listening within `--port-wait`).

<!-- Add a line here for each glaterm command as it is implemented (screenshot, secret, open, diff, notify…); a test fails while these docs name a command that is still a stub. -->
