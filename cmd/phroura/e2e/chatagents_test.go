package e2e

import (
	"fmt"
	"io/fs"
	"path"
	"slices"
	"strings"
	"testing"

	"phroura/internal/drive"
	claudeagents "phroura/internal/helper/testdata/chat/claude-agents"
)

const (
	// The conversations of the two fixtures, and what they hold (spike S21).
	agentsFlowSession = "3cbd9c71-7871-407f-869f-1699578cdbee"
	agentsFlowRun     = "wf_6f1cbf5f-b83"
	agentsSubSession  = "e7c4bd96-25d8-4ec3-be32-79e7ac98989d"
)

// agentsScript stands in for Claude Code with work of its own running behind its
// turns. Run by a copy of bash named claude, the helper takes it for the agent; it
// keeps the file Claude Code keeps of itself, which says that the conversation's
// process lives, and sends the hooks of two conversations, one after the other, each
// step as the scenario asks for it by a file in dir: a turn starts; it ends, with what
// still runs behind it; and so again for the next conversation. Then it goes.
const agentsScript = `set -u
dir=$1 cfg=$2
start=$(awk '{print $22}' "/proc/$$/stat")
self() {
	printf '{"pid":%s,"procStart":"%s","sessionId":"%s","cwd":"/home/u/proj","kind":"interactive","status":"%s"}' "$$" "$start" "$1" "$2" > "$cfg/sessions/$$.json.new"
	mv -f "$cfg/sessions/$$.json.new" "$cfg/sessions/$$.json"
}
hook() {
	printf '{"hook_event_name":"%s","session_id":"%s","transcript_path":"%s","cwd":"/home/u/proj","prompt_id":"p1","prompt":"x"%s}' "$1" "$2" "$cfg/projects/-home-u-proj/$2.jsonl" "$3" | "$HOME/.phroura/bin/phroura" hook claude
}
step() { while [ ! -e "$dir/$1" ]; do sleep 0.1; done; }
mkdir -p "$cfg/sessions"
trap 'rm -f "$cfg/sessions/$$.json"' EXIT
self ` + agentsFlowSession + ` busy
hook UserPromptSubmit ` + agentsFlowSession + ` ''
step stop1
self ` + agentsFlowSession + ` idle
hook Stop ` + agentsFlowSession + ` ',"last_assistant_message":"done","background_tasks":[{"id":"w1","type":"workflow","status":"running","description":"S21 probe workflow","name":"s21-probe"}]'
step next
self ` + agentsSubSession + ` busy
hook UserPromptSubmit ` + agentsSubSession + ` ''
step stop2
self ` + agentsSubSession + ` idle
hook Stop ` + agentsSubSession + ` ',"last_assistant_message":"done","background_tasks":[{"id":"a88e9e908d2e49469","type":"subagent","status":"running","description":"probe sub","agent_type":"general-purpose"},{"id":"a2","type":"subagent","status":"running"}]'
step end
`

// agentsFixture puts a fixture's files under the account's configuration directory
// of Claude Code's, as that left them.
func (s *server) agentsFixture(cfg, name string) {
	s.t.Helper()
	err := fs.WalkDir(claudeagents.FS, name, func(file string, d fs.DirEntry, err error) error {
		if err != nil || d.IsDir() {
			return err
		}
		data, err := fs.ReadFile(claudeagents.FS, file)
		if err != nil {
			return err
		}
		s.chatAppend(path.Join(cfg, strings.TrimPrefix(file, name+"/")), string(data))
		return nil
	})
	if err != nil {
		s.t.Fatal(err)
	}
}

// TestChatAgents runs ADR-0044 against the real helper, tmux and SSH, on the files
// Claude Code left of its own subagents and workflows: serve reads them beside the
// conversation's record and a Chat shows them, a workflow's card and a subagent's row,
// following the files as they change; a row shows that agent's own record in place of
// the conversation, and leads back; the session's row says what runs behind an idle
// agent, as its hook told; and with the agent's process gone, what ran is interrupted.
func TestChatAgents(t *testing.T) {
	r := newRig(t)
	r.quietRight()
	w := r.connect(session)
	srv := r.srv
	home := strings.TrimSpace(srv.must(`printf %s "$HOME"`))
	cfg, dir := home+"/.claude", home+"/e2e/chat-agents"
	project := cfg + "/projects/-home-u-proj"
	clean := "rm -rf " + shellQuote(project) + " " + shellQuote(dir)
	srv.must(clean + " && mkdir -p " + shellQuote(dir))
	t.Cleanup(func() { srv.run(clean) })
	srv.agentsFixture(cfg, "wf-running")
	srv.agentsFixture(cfg, "running")
	step := func(name string) { srv.must("touch " + shellQuote(dir+"/"+name)) }
	// A session's row reads as its title alone, the count beside it being part of
	// the button: the element tree has what runs behind it in the row's description,
	// which is its tooltip. The count itself is in the pictures.
	behind := func(what string) func(*drive.Tree) bool {
		tip := tx.SessionBackgroundTip(what)
		return func(tree *drive.Tree) bool {
			return slices.ContainsFunc(tree.Nodes, func(n drive.Node) bool {
				return n.Role == "button" && strings.Contains(n.Description, tip)
			})
		}
	}
	noneBehind := func(tree *drive.Tree) bool { return !behind("")(tree) }
	agent := func(label, state string) drive.Selector {
		return drive.ByLabel(tx.ChatAgentLabel(label, state)).Role("button")
	}

	srv.must(`cp "$(command -v bash)" ` + shellQuote(dir+"/claude") +
		" && printf %s " + shellQuote(agentsScript) + " > " + shellQuote(dir+"/agent.sh"))
	line := strings.Join([]string{shellQuote(dir + "/claude"), shellQuote(dir + "/agent.sh"), shellQuote(dir), shellQuote(cfg)}, " ")
	srv.must("tmux send-keys -t " + paneTarget(session) + " -l " + shellQuote(line))
	srv.must("tmux send-keys -t " + paneTarget(session) + " Enter")

	// The workflow's card, by phase, from the journal beside the record.
	w.Shown("the choice of a Chat", drive.ByLabel(tx.ChatViewChat()))
	w.Click(drive.ByLabel(tx.ChatViewChat()))
	w.Shown("the workflow's card", drive.ByLabel(tx.ChatWorkflowLabel("s21-probe", tx.ChatAgentRunning())))
	w.Shown("the agent that ended", agent("one:a", tx.ChatAgentDone()))
	w.Shown("the agent that runs", agent("one:b", tx.ChatAgentRunning()))
	w.chatShows(tx.ChatWorkflowPhaseProgress(1, 2))
	w.WaitFor("nothing behind a turn that runs", noneBehind)
	w.snap("agents-1-workflow")

	// The journal goes on: the card follows it.
	srv.chatAppend(project+"/"+agentsFlowSession+"/subagents/workflows/"+agentsFlowRun+"/journal.jsonl",
		`{"type":"result","key":"v2:e2e","agentId":"a872548fcc620c11f","result":"b answer"}`+"\n")
	w.Shown("the second agent ended", agent("one:b", tx.ChatAgentDone()))
	w.chatShows(tx.ChatWorkflowPhaseProgress(2, 2))

	// An agent's own record in the subagents tab, beside the conversation (ADR-0067):
	// what the script asked of it, without the harness's framing, and what it
	// answered. Nothing to write in under it; the conversation's box and card stay.
	w.Shown("the box of the conversation", drive.ByLabel(tx.ChatComposer()))
	w.Click(agent("one:a", tx.ChatAgentDone()))
	w.Shown("the way back", drive.ByLabel(tx.AgentsBack()))
	w.chatShows("SCRIPT wf_a please")
	w.chatShows("a answer")
	w.chatShows("s21-probe · One · sonnet")
	w.Shown("the conversation's box beside it", drive.ByLabel(tx.ChatComposer()))
	w.Shown("the conversation's card beside it", drive.ByLabel(tx.ChatWorkflowLabel("s21-probe", tx.ChatAgentRunning())))
	w.snap("agents-2-record")

	// The turn ends with the workflow behind it: the session's row says so, here too.
	step("stop1")
	w.WaitFor("what runs behind the idle agent", behind(tx.SessionBackgroundWorkflows(1)))
	w.Shown("the record still", drive.ByLabel(tx.AgentsBack()))
	w.snap("agents-3-behind")

	// Back: the tab's list, which the chip on the stack's bar sums up, from a
	// subscription of its own; the conversation as it was all along.
	running := drive.ByLabelPrefix(strings.TrimSuffix(tx.AgentsRunning(0), "0"))
	chip := drive.ByLabelPrefix(tx.AgentsChipLabel("")).Role("button")
	w.Click(drive.ByLabel(tx.AgentsBack()))
	w.Gone("the way back", drive.ByLabel(tx.AgentsBack()))
	w.Shown("the tab's list", running)
	w.Shown("the chip", chip)
	w.Shown("the card still", drive.ByLabel(tx.ChatWorkflowLabel("s21-probe", tx.ChatAgentRunning())))
	w.snap("agents-4-tab")
	// Closed, so that a click on an agent's row finds one: the Chat's.
	w.closeTab(tabOf(tx.TabAgents()))
	w.Gone("the subagents tab", running)

	// Another conversation in the same process, a subagent behind it: its row, and
	// no count while its turn runs. What kind of agent it is lies in the row's
	// button, which reads as its name and state: the picture has it.
	step("next")
	w.Shown("the subagent's row", agent("probe sub", tx.ChatAgentRunning()))
	w.WaitFor("the last turn's count gone", noneBehind)
	w.Click(agent("probe sub", tx.ChatAgentRunning()))
	w.Shown("the way back from it", drive.ByLabel(tx.AgentsBack()))
	w.chatShows("SCRIPT sub_work please")
	w.snap("agents-5-subagent")
	step("stop2")
	w.WaitFor("two behind the idle agent", behind(tx.SessionBackgroundSubagents(2)))
	w.Click(drive.ByLabel(tx.AgentsBack()))
	w.Shown("the row again", agent("probe sub", tx.ChatAgentRunning()))
	w.closeTab(tabOf(tx.TabAgents()))

	// The agent's process goes, with no hook to say so: what ran is not running,
	// and the row of a session with no agent says nothing of it.
	step("end")
	w.Shown("the subagent interrupted", agent("probe sub", tx.ChatAgentInterrupted()))
	w.WaitFor("nothing behind an agent that is gone", noneBehind)
	w.snap("agents-6-gone")

	// The chip, by the user's click alone, opens the tab on what ended.
	w.Gone("the subagents tab before the click", running)
	w.Click(chip)
	w.Shown("the subagents tab on what ended", drive.ByLabelPrefix(strings.TrimSuffix(tx.AgentsEnded(0), "0")))
	w.snap("agents-7-chip")
}

// TestChatResults runs ADR-0046 against the real helper, tmux and SSH, on what Claude
// Code left of a workflow and a subagent that ended: the notices that bring their
// results back show as cards. The workflow's outlines its JSON, and serve found its
// summary beside the record, which opens in the right pane at the user's click; the
// subagent's opens its record.
func TestChatResults(t *testing.T) {
	r := newRig(t)
	r.quietRight()
	w := r.connect(session)
	srv := r.srv
	home := strings.TrimSpace(srv.must(`printf %s "$HOME"`))
	cfg := home + "/.claude"
	project := cfg + "/projects/-home-u-proj"
	clean := "rm -rf " + shellQuote(project)
	srv.must(clean)
	t.Cleanup(func() { srv.run(clean) })
	srv.agentsFixture(cfg, "wf-done")
	srv.agentsFixture(cfg, "done")
	turn := func(id string) {
		input := fmt.Sprintf(`{"hook_event_name":"UserPromptSubmit","session_id":%q,"transcript_path":%q,"cwd":"/home/u/proj","prompt_id":"p1","prompt":"x"}`,
			id, project+"/"+id+".jsonl")
		srv.inPane(session, "printf %s "+shellQuote(input)+" | "+helper+" hook claude").expect(0)
	}

	// The workflow's: its JSON as an outline, and the summary at a click.
	turn(agentsFlowSession)
	w.Shown("the choice of a Chat", drive.ByLabel(tx.ChatViewChat()))
	w.Click(drive.ByLabel(tx.ChatViewChat()))
	w.Shown("the workflow's result", drive.ByLabel(tx.ChatResultLabel("s21-probe", tx.ChatAgentDone())))
	// A row is its lead and its value, two texts; the space after the dash or the
	// colon is the value's, as the lead's trailing one would take no room.
	w.chatShows("two:")
	w.chatShows(" a answer")
	w.snap("results-1-workflow")
	summary := agentsFlowRun + ".json"
	w.Gone("a tab of the summary before the click", tabOf(summary))
	w.Click(drive.ByLabel(tx.ChatResultFull()))
	w.Shown("the summary in the right pane", tabOf(summary))
	w.snap("results-2-summary")

	// The subagent's: its reply, and its record at a click on the card's head.
	turn(agentsSubSession)
	result := drive.ByLabel(tx.ChatResultLabel("probe sub", tx.ChatAgentDone()))
	w.Shown("the subagent's result", result)
	w.Gone("the workflow's result after the turn", drive.ByLabel(tx.ChatResultLabel("s21-probe", tx.ChatAgentDone())))
	w.chatShows("sub final answer")
	w.Click(drive.ByLabelPrefix("probe sub ").Role("button"))
	w.Shown("the subagent's record in the subagents tab", drive.ByLabel(tx.AgentsBack()))
	w.Shown("the card beside the record", result)
	w.chatShows("SCRIPT sub_work please")
	w.Click(drive.ByLabel(tx.AgentsBack()))
	w.Gone("the record after going back", drive.ByLabel(tx.AgentsBack()))
	w.Shown("the card still", result)
}
