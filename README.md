# Phroura

[![License](https://img.shields.io/badge/License-Apache_2.0-blue.svg)](LICENSE)
[![CI](https://github.com/Glasden/Phroura/actions/workflows/ci.yml/badge.svg)](https://github.com/Glasden/Phroura/actions/workflows/ci.yml)

**A native Windows SSH workstation, zero-dependency Linux helper, and Android companion built for running remote CLI coding agents over SSH.**

Phroura manages persistent remote `tmux` sessions over a single multiplexed SSH connection per server and automatically deploys a static Linux Go helper (`~/.phroura/bin/phroura`). Remote coding agents—such as Claude Code, Codex, Antigravity CLI, OpenCode, and Pi—can invoke terminal capabilities (tunneled live web previews, browser screenshots, privacy-preserving secret inputs, file diffs, notifications, and bounded sub-agent delegation) through a permission-gated reverse channel, while you work in either raw terminal panes or a native Chat UI.

![Phroura native Chat UI paired with a live tunneled web preview](docs/assets/chat-preview.png)

---

## Why Phroura

Running terminal coding agents on remote Linux hosts over a standard SSH client breaks down quickly once work scales past a single shell:

- **Visual feedback loops are manual**: checking a remote dev server means juggling `-L` port forwards, browser tabs, and copying screenshots back to the server.
- **Secrets leak into model context**: pasting API keys or `.env` credentials into a TUI sends them straight to the LLM provider.
- **Multi-agent work becomes tab sprawl**: tracking which remote agent is running, waiting for approval, or finished across projects and servers requires constant context switching.
- **Agent actions need guardrails**: an agent exposed to untrusted repositories or web pages should not silently download files, open non-loopback tunnels, or hijack keyboard focus.

Phroura solves these at the terminal/transport boundary without wrapping agents in a proprietary SDK or requiring a cloud relay.

---

## Key Features

### Native Chat UI Over Live Remote TUI Sessions
Switch any supported agent session in-place between its raw `tmux` terminal and a native Chat view driven by server-side transcript parsing:
- Rendered Markdown, collapsible thinking/tool traces, syntax-highlighted file-change cards, interactive tables (copy as HTML/Markdown/image or export CSV), and inline image thumbnails.
- Mid-turn steering and send-queue management (`send now`, `withdraw`, after-turn queueing where supported), `/` command and `@` file completion, model/effort/speed pickers, and an inline `!` quick-shell that forwards command output into the composer on demand.
- Native prompt approval panels rendered directly from terminal screen state—answering permissions, multiple-choice prompts, and free-text write-ins without raw PTY injection.

### Permission-Gated Agent Capabilities & Live Web Preview
Remote agents call the `phroura` CLI over a reverse-forwarded Unix socket (`Channel A`) to collaborate with the desktop workstation:
- **Live web preview & screenshots**: `phroura preview 5173` automatically opens a loopback SSH tunnel and loads the page in an embedded WebView2 pane; `phroura screenshot` captures the rendered page back onto the server for visual verification.
- **Controlled browser automation**: `phroura browser` connects `agent-browser` to a filtered Chrome DevTools Protocol (CDP) gateway scoped strictly to agent-owned tabs, with `phroura handoff` for manual login steps.
- **Privacy-preserving secret inputs**: `phroura secret request` opens a native masked input card on your desktop and writes directly to `/dev/shm` (`0700`/`0600`) or a target `.env` file (`0600`, with a warning if the file is tracked or unignored by Git). Secrets never pass through the conversation transcript.
- **Non-focus-stealing confirmation cards**: Actions that touch the local machine or non-loopback targets surface in a kiln-red confirmation card showing the exact origin (server, session, agent, working directory) and parameters, without stealing keyboard focus or switching tabs.

![Remote terminal running phroura CLI commands with a privacy-preserving secret input card](docs/assets/secret-input.png)

### Multi-Server Workspace, Split Panes, Git & File Panels
- **Multiple servers in one window**: Connect to several Linux hosts simultaneously, mix sessions across split pane groups (Tabs, Overview cards, Side-by-Side grid), and organize sessions into local project islands with automatic Git worktree grouping.
- **Built-in Git panel & SFTP file browser**: Inspect working-tree diffs, stage/unstage/discard by hunk, browse commit history, manage isolated worktrees (`phroura worktree`), and edit or upload remote files over SFTP.
- **Per-agent quota monitoring**: Track rolling usage windows in the status bar and Settings usage page.

![Terminal alongside the built-in Git diff panel and status bar quota indicators](docs/assets/git-diff-usage.png)

### Sub-Agent Delegation, Review & Session Telemetry
- **Outcome-oriented delegation (`phroura delegate`)**: Coordinator agents can dispatch bounded tasks to worker agents (including cross-agent delegation, e.g. Claude Code delegating to Codex) inside isolated `.phroura/worktrees/` directories with declared `writes` globs and verification `check` commands. Result envelopes strictly separate untrusted worker claims from Phroura-measured git diffs, out-of-scope edits, and check exit codes—with optional automated review in an integration tree.
- **Session telemetry & spend ledger**: Monitor native sub-agents, workflows, request-level cost estimates, cache hit rate, TTFT, throughput (`tok/s`), and context-window budgets (with optional local-only OTLP/HTTP ingestion).

![Sub-agent and workflow tracking alongside the per-session telemetry and context-window panel](docs/assets/subagents-telemetry.png)

### Standalone Android Companion (`mobile/`)
An Android Flutter app (`mobile/app/`) backed by a pure-Dart SSH/JSON-RPC core (`mobile/core/` using `dartssh2`) that connects directly to your Linux servers over SSH (`phroura serve --stdio`)—no desktop relay or cloud service required. Read live Chat streams, answer agent prompts, approve delegated sub-agent launches, send text or photos, and get local turn-end notifications while away from your desk.

---

## Architecture

Each server connection is a single `golang.org/x/crypto/ssh` session multiplexing five logical channels:

```text
Windows: phroura.exe (native mygo UI + ghostty-vt terminal + WebView2 preview)
 └─ Single SSH connection (golang.org/x/crypto/ssh)
     ├─ PTY sessions     tmux attach -u -t =ph-<project>-<n>   1 sidebar row = 1 tmux session
     ├─ SFTP             File browsing/editing, drag-paste uploads, atomic helper deployment
     ├─ Channel B (exec) ~/.phroura/bin/phroura serve --stdio  NDJSON JSON-RPC 2.0 daemon (ports, tmux, git, chat, stats)
     ├─ Channel A        streamlocal ~/.phroura/run/phroura.sock  Reverse socket: agent CLI/hooks -> terminal
     └─ direct-tcpip     Loopback-only port tunnels (127.0.0.1 / ::1) for previews & dev services

Linux Server (amd64 / arm64):
 └─ ~/.phroura/bin/phroura   Single CGO_ENABLED=0 static Go binary (CLI + hooks + serve daemon)

Android (optional):
 └─ mobile/app (Flutter + phroura_core over dartssh2) -> SSH exec phroura serve --stdio
```

1. **Auto-deployed helper**: The Windows binary embeds static `linux/amd64` and `linux/arm64` helper builds and verifies SHA-256 + protocol version on connect, updating atomically via SFTP + `posix-rename@openssh.com` when needed.
2. **One protocol specification**: [docs/protocol.md](docs/protocol.md) defines Channel A and Channel B (NDJSON JSON-RPC 2.0, 1 MiB frame limit) with JSON examples directly validated as test vectors by both `internal/proto` (Go) and `mobile/core` (Dart).
3. **Resilient reconnects**: Exponential backoff retries network-layer failures before/after auth while never retrying authentication or host-key failures; `sshd` `MaxSessions` pressure is avoided by routing all polling and subscriptions through the single long-lived `serve` process.

---

## Security & Design Invariants

Phroura treats remote repositories, web pages, and agent outputs as untrusted (prompt-injection-resilient by construction). Key invariants are enforced by automated tests in `internal/archtest`, `internal/chana`, `internal/tunnel`, and `internal/helper`:

| Invariant | Enforcement & Scope |
|---|---|
| **Permission tiers with non-bypassable floors** | Every Channel A method has a tier (`auto`, `confirm`, `input`, `disabled`). Downloads, non-loopback previews/tunnels, external screenshots, and browser attach have a hard floor of `confirm`; secrets, file picking, and clipboard writes have a floor of `input`. Agents cannot steal keyboard focus or switch tabs. |
| **Secrets stay out of model context** | `secret.request` writes user-entered values directly into `/dev/shm/phroura-<uid>/secrets/` (`0700`/`0600`, checked with `lstat` + `O_NOFOLLOW`) or a user-confirmed `.env` file (`0600`). Secret values, SSH keys/passphrases, and Channel A tokens are excluded from logs, errors, and agent stdout. *(Threat-model note: prevents leakage into LLM conversation history; processes running under the same Linux UID can still read files they are allowed to execute with.)* |
| **Loopback-only local listeners** | Port tunnels and the optional OTLP stats receiver bind exclusively to `127.0.0.1` / `::1`, never exposing remote dev services to the LAN (`TestLocalListenersOnlyInTunnel`, `TestListenLocalLoopbackOnly`). |
| **Zero-dependency static helper & safe hooks** | `cmd/phroura-helper` links statically (`CGO_ENABLED=0`) using only the Go standard library and `/proc` (`TestHelperDependencies`). `phroura hook` always exits `0`, prints nothing to stdout, and completes within 1 second so hooks never pollute or stall agent sessions. |
| **Safe Git reads & strict POSIX paths** | Automated Git polling uses a shadow `GIT_DIR` config view (`internal/gitview`) so repository-configured hooks and filters cannot execute passively. All remote path handling uses Go's `path` package instead of `path/filepath` (`TestServerPathImports`). |

---

## Supported Coding Agents

Agent capabilities are declared centrally in `internal/proto/agents.go` and implemented via isolated adapters:

| Agent | Hooks & Status | Native Chat & Send | Prompt Panel | Model / Effort Picker | Sub-Agent Delegation | Quota & Telemetry |
|---|---|---|---|---|---|---|
| **Claude Code** (`claude`) | Hooks, statusline, plugin | Full (steering, queue, attachments, `/` & `@`) | Native panel + write-in | Model, effort, fast mode | Coordinator & worker | Quota bar + ledger + OTel |
| **Codex** (`codex`) | Hooks, notify fallback, sandbox rules | Full (steering, turn queue, attachments, `/` & `$` & `@`) | TUI | Model, effort, speed tiers | Worker | Quota bar + ledger + OTel |
| **Antigravity CLI** (`agy`) | Hooks, statusline | Full (steering, queue, attachments, `/` & `@`, swarms/artifacts) | Native panel + write-in | Model, effort, orchestrator roles | Coordinator & worker | Quota probe + ledger |
| **OpenCode** (`opencode`) | TUI plugin | Live API/SSE Chat, home send, interrupt | TUI | Live model & variant | — | — |
| **Pi** (`pi`) | TypeScript extension | Active-branch Chat, direct send, resume | TUI | Live model & effort | — | — |
| **Gemini CLI** (`gemini`) | Process detection | Terminal only | TUI | — | — | — |

---

## Roadmap

- **xAI `grok-build` CLI integration**: Add a first-class adapter in `internal/proto/agents.go` and `internal/helper/` for xAI's `grok-build` CLI—bringing hook/status reporting, transcript-backed Native Chat UI, live model/effort selection, and cross-agent delegation support alongside Claude Code, Codex, Antigravity, OpenCode, and Pi.
- **Expanded agent coverage**: Complete OpenCode history/attachment support and Pi streaming/interrupt handling; evaluate adapters for `omp` and `dsh`.
- **Desktop reliability & polish**: Re-attach port tunnels across SSH reconnects while preserving preview tab IDs, add side-by-side conflict resolution in the SFTP file editor, surface live `serve` restart state in the status bar, and expand long-term usage analytics.
- **Mobile companion parity**: Skip snapshot deserialization in the UI isolate while screen-locked, add a mobile-scoped `serve` method allowlist, bring responsive Chat tables and Codex prompt handling to Android, and harden multi-server foreground-service keepalive.
- **Signed releases & auto-updates**: Add Windows Authenticode code signing and a public in-app update channel built on `mygo`'s verified updater.

See [docs/PROGRESS.md](docs/PROGRESS.md) for the live engineering backlog and verification status of every feature.

---

## Building & Testing

### Prerequisites
- **Go `1.27.3+`** (`go.mod` specifies the required toolchain; leave `GOTOOLCHAIN=auto` so Go fetches it if needed)
- **Python 3** (used by `scripts/ghostty-dll.sh` to fetch the pinned `ghostty-vt.dll` and by release/icon generation scripts)
- **NSIS (`makensis`)** (optional; required only when building the Windows installer via `scripts/build-release.sh`)
- **Flutter `3.50` / Dart `3.14`** (optional; required only for `mobile/`)

### Desktop & Helper (Go)

Clone the repository:

```bash
git clone https://github.com/Glasden/Phroura.git
cd Phroura
```

Unit, protocol, architecture, and headless UI tests all run directly on Linux:

```bash
# Run unit, protocol, archtest, and headless UI tests
go test ./...

# Static checks (Linux + Windows cross-vet)
go vet ./...
GOOS=windows go vet ./...
GOOS=windows go vet -tags e2e ./cmd/phroura/...
```

To also run SSH integration tests against a local `sshd` and `tmux` (requires `~/.ssh/phroura_test_ed25519` authorized for `127.0.0.1`):

```bash
PHROURA_IT_SSH=1 go test ./...
```

To cross-compile the Windows desktop binary (`dist/phroura/phroura.exe`), both static Linux helpers (`amd64` and `arm64`), and fetch the verified `ghostty-vt.dll`:

```bash
bash scripts/build-windows.sh
```

To build the NSIS installer and portable ZIP release bundle in `dist/release/`:

```bash
bash scripts/build-release.sh
```

### Android Companion (`mobile/`)

```bash
# Pure Dart SSH/protocol client tests
(cd mobile/core && dart test)

# Flutter widget tests
(cd mobile/app && flutter test)
```

See [mobile/README.md](mobile/README.md) for integration tests, Impeller glass shader rendering, and APK build instructions.

---

## Repository Structure & Documentation

| Path | Description |
|---|---|
| `cmd/phroura/` | Windows desktop application entry point |
| `cmd/phroura-helper/` | Static Linux helper entry point (`phroura` CLI + `serve`) |
| `internal/proto/` | Channel A / B JSON-RPC 2.0 schema, agent capability table, and test vectors |
| `internal/chana/`, `internal/chanb/` | Desktop-side Channel A (permission-gated) and Channel B clients |
| `internal/helper/` | Server-side CLI commands, hooks, transcript parsers, git/shell/stats daemons |
| `internal/app/`, `internal/ui/` | Application controller, native mygo views, theme tokens, i18n (`en` / `zh-Hans`), headless test harness |
| `internal/archtest/` | Repository-wide invariant tests (path imports, helper deps, loopback-only listeners, delegation isolation) |
| `mobile/` | Standalone Android companion (`core/` pure Dart client + `app/` Flutter UI) |

### Engineering Docs

Detailed internal specifications and architecture records live in `docs/` *(currently written in Chinese)*:

- [docs/protocol.md](docs/protocol.md) — Full Channel A / Channel B protocol specification, CLI reference, threat model, and JSON test vectors.
- [docs/adr/README.md](docs/adr/README.md) — Index of 137 Architecture Decision Records covering transport, UI, security, and agent adapters.
- [docs/DESIGN.md](docs/DESIGN.md) & [docs/DESIGN-mobile.md](docs/DESIGN-mobile.md) — Desktop and mobile visual/interaction specifications.
- [docs/PROGRESS.md](docs/PROGRESS.md) — Open engineering items and verification levels.
- [docs/skills/delegate/SKILL.md](docs/skills/delegate/SKILL.md) — Reference agent skill for structured sub-agent delegation (`phroura delegate`).

---

## Built With

- Desktop UI & terminal emulation: [mygo](https://github.com/egoist/mygo) and [Ghostty](https://ghostty.org/) (`ghostty-vt`)
- Embedded typography: [Inter](https://rsms.me/inter/) and [JetBrains Mono](https://www.jetbrains.com/lp/mono/) (SIL Open Font License 1.1)
- Embedded icons: [Lucide](https://lucide.dev/) and [lobe-icons](https://github.com/lobehub/lobe-icons)

## License

Copyright 2026 Glasden.

Phroura is licensed under the [Apache License, Version 2.0](LICENSE).
