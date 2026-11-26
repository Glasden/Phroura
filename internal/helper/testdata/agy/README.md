# agy fixtures

From Antigravity CLI 1.5.9 (linux-arm64), 2026-11-16; see `spikes/25-agy/README.md`.
Paths, ids, the account and prompts are replaced; nothing else is edited.

- `parent.jsonl`, `child.jsonl`, `afterclear.jsonl`, `printmode.jsonl`: real `transcript_full.jsonl` records.
  `parent` has parallel tool calls, background tasks (`/task-N` notices), an image upload and a sub-agent;
  `child` is that sub-agent's own record and starts with a `SYSTEM_MESSAGE`.
- `extra.jsonl`: written by hand after the shapes of real rows that the records above lack: an empty
  model reply followed by `ERROR_MESSAGE` and a retry, the 1.4 tool and argument names, `/compact` and
  `CHECKPOINT`, a `sender=system` notice, a declined command, a cut-off row, an unknown row type and a
  notice whose body forges a second `sender=`.
- `orchestrator.jsonl`: `SYSTEM_MESSAGE` rows of a real Orchestrator record (agy 1.5.x, 2026-11-21): a
  reminder, the plan handed to the execution model, a review that came due and the report handed to the
  planning model. The plan and the report are replaced, and the plan quotes its closing tag; the last row
  is the report's handoff with the report and its tags cut out (ADR-0112).
- `swarm-parked.jsonl`: the first 28 rows of a real `/swarm` coordinator's record (agy 1.5.18, 2026-11-26,
  ADR-0127): the turn that adds five workers and replies, then a turn the board woke that ends on
  `swarm_wait`. The prompt, the reply, the thinking, tool arguments other than `since` and tool output
  other than `swarm_wait`'s are replaced; agy's own `SYSTEM_MESSAGE` texts are kept.
- `hooks/`: hook payloads as agy wrote them to stdin, one per event.
- `statusline.json`: one input of the `statusLine` command.
- `screens/`: `tmux capture-pane -e -p` of the TUI, every row of the pane. `screens.json` gives each
  screen's size, cursor and what the adapter must make of it: `state` (empty: say nothing), `waiting`,
  and `emptyComposer` (whether `chat.ready` may send). Screens 49–57 (2026-11-17, ADR-0063) are of
  attachments: image paths pasted alone wait above the composer; they also give `images`, the
  attachments counted there, and `draft`, whether those keep a send back.
