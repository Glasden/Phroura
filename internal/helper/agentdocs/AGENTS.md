## glaterm

The user may work through the glaterm terminal, which can show pages served on this machine in a pane beside the terminal.

- Probe once per session with `glaterm ping`. Exit code 0: connected. Exit code 3 with stderr saying the socket is blocked or `operation not permitted`: the sandbox stopped it, so run glaterm commands with escalated permissions (outside the sandbox) rather than giving up. Any other exit code 3: not in glaterm; skip every glaterm command for the rest of the session, without mentioning it.
- After starting or restarting a dev server, run `glaterm preview <port|URL> --port-wait 30` (`--title "<short name>"` names the tab). Only this machine's own addresses work.
- If `glaterm` is not on PATH, use `"$HOME/.glaterm/bin/glaterm"`.
- `--json` prints the raw result. Errors go to stderr as `glaterm: <reason>: <message>`. Exit codes: 0 done, 1 error, 2 bad arguments, 3 not connected, 6 not found.

<!-- Add a line here for each glaterm command as it is implemented; a test fails while these docs name a command that is still a stub. -->
