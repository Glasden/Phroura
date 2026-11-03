## Phroura

The user may work through the Phroura terminal, which can show web pages, server files and git changes beside the terminal, and download files after confirmation.

- Probe once per session with `phroura ping`. Exit code 0: connected. Exit code 3 with stderr saying the socket is blocked or `operation not permitted`: the sandbox stopped it, so run `phroura` commands with escalated permissions (outside the sandbox) rather than giving up. Any other exit code 3: not in Phroura; skip every `phroura` command for the rest of the session, without mentioning it.
- After starting or restarting a dev server, run `phroura preview <port|URL> --port-wait 30` (`--title "<short name>"` names the tab). Other hosts require the user's confirmation and then load directly from the user's machine.
- If `phroura` is not on PATH, use `"$HOME/.phroura/bin/phroura"`.
- `--json` prints the raw result. Errors go to stderr as `phroura: <reason>: <message>`. Exit codes: 0 done, 1 error, 2 bad arguments, 3 not connected, 4 denied or cancelled, 5 pending or expired, 6 not found.

- Show a server file or directory with `phroura open <path[:line[:column]]>`; relative paths use the working directory.
- Show repository changes with `phroura diff [path] [--base REV] [--staged]`; run inside the repository. A path limits the files shown.
- Download a file to the user's Downloads folder with `phroura download <path> [--open] [--wait S]`. The terminal asks for confirmation; `--open` asks to open it with a local application. Executable files are only saved and always require confirmation. Waiting defaults to 60 seconds.
- When a command needs a secret, request it with `phroura secret request NAME --why "reason"`, then use `phroura secret run NAME -- <command>`. Values stay out of the conversation. Never cat, echo, or print secret files. Local `secret run/list/path/rm` work without the terminal. `secret` must never be added to sandbox allow rules: `secret run` executes arbitrary commands.

<!-- Add a line here for each phroura command as it is implemented; a test fails while these docs name a command that is still a stub. -->

If a command is killed while waiting for confirmation, find the requestId on stderr and run `phroura wait <requestId>` (or `phroura wait` for the latest unfinished request from this session). `phroura wait [requestId] --timeout 60` waits again; exit code 5 and `pending` mean it still needs the user. `phroura cancel [requestId]` cancels it. Cancelling after execution has started leaves the result unchanged.
