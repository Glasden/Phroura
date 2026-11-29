package helper

import (
	"context"
	"strings"

	"phroura/internal/proto"
)

// chatPaneAgentPID finds the agent of kind in the session's current pane, the
// way chat.ready tells noAgent, without its foreground and mode checks
// (§6.39, §6.40, ADR-0131). reason is ChatReadyNoAgent when there is none.
func (s *serveState) chatPaneAgentPID(ctx context.Context, session, kind string) (int, string, error) {
	exists, err := s.tmux.exists(ctx, session)
	if err != nil {
		return 0, "", chatActionError(err)
	}
	if !exists {
		return 0, "", proto.Errorf(proto.CodeNotFound, "session does not exist")
	}
	out, err := s.tmux.runEscapedInLimit(ctx, "", 1024, "display-message", "-p", "-t", tmuxArg("="+session+":"), "#{pane_pid} #{pane_dead}")
	if err != nil {
		return 0, "", chatActionError(err)
	}
	fields := strings.Split(strings.TrimSuffix(string(out), "\n"), " ")
	if len(fields) != 2 {
		return 0, "", chatActionError(nil)
	}
	pid, ok := chatReadyDecimal(fields[0])
	if !ok || pid <= 0 || fields[1] != "0" && fields[1] != "1" {
		return 0, "", chatActionError(nil)
	}
	if fields[1] == "1" {
		return 0, proto.ChatReadyNoAgent, nil
	}
	tree, _, err := chatReadyProcesses(s.cli.env.ProcRoot, pid)
	if err != nil {
		return 0, "", chatActionError(err)
	}
	agent, err := chatReadyAgent(tree, pid)
	if err != nil {
		return 0, "", chatActionError(err)
	}
	if agent == nil || agent.Kind != kind {
		return 0, proto.ChatReadyNoAgent, nil
	}
	return agent.PID, "", nil
}
