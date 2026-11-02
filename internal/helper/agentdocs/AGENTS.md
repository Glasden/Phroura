## glaterm

The user may work through the glaterm terminal, which can show pages served on this machine in a pane beside the terminal.

- Probe once per session with `glaterm ping`. Exit code 0: connected. Exit code 3 with stderr saying the socket is blocked or `operation not permitted`: the sandbox stopped it, so run glaterm commands with escalated permissions (outside the sandbox) rather than giving up. Any other exit code 3: not in glaterm; skip every glaterm command for the rest of the session, without mentioning it.
- After starting or restarting a dev server, run `glaterm preview <port|URL> --port-wait 30` (`--title "<short name>"` names the tab). Other hosts require the user's confirmation and then load directly from the user's machine.
- If `glaterm` is not on PATH, use `"$HOME/.glaterm/bin/glaterm"`.
- `--json` prints the raw result. Errors go to stderr as `glaterm: <reason>: <message>`. Exit codes: 0 done, 1 error, 2 bad arguments, 3 not connected, 4 denied or cancelled, 5 pending or expired, 6 not found.

<!-- Add a line here for each glaterm command as it is implemented; a test fails while these docs name a command that is still a stub. -->

If a command is killed while waiting for confirmation, find the requestId on stderr and run `glaterm wait <requestId>` (or `glaterm wait` for the latest unfinished request from this session). `glaterm wait [requestId] --timeout 60` waits again; exit code 5 and `pending` mean it still needs the user. `glaterm cancel [requestId]` cancels it. Cancelling after execution has started leaves the result unchanged.
