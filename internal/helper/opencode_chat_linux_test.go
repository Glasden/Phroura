package helper

import (
	"bufio"
	"encoding/json"
	"fmt"
	"io"
	"net"
	"os"
	"strings"
	"testing"

	"phroura/internal/proto"
)

func TestOpenCodeFirstSend(t *testing.T) {
	const message = "PRIVATE_TEXT_SENTINEL\n请检查测试 👋"
	const sent = `{"version":1,"sent":true,"sessionID":"ses_new"}`
	const changed = `{"version":1,"sent":false,"reason":"changed"}`
	for _, tc := range []struct {
		name, state, session, submit string
		want                         proto.ChatSendResult
		routeSilent, movePane        bool
		otherPID                     bool
		wantOps                      string
	}{
		{name: "idle", state: proto.StateIdle, submit: sent, want: proto.ChatSendResult{Sent: true}, wantOps: "02"},
		{name: "session", state: proto.StateIdle, session: "ses_old", want: proto.ChatSendResult{Reason: proto.ChatReasonChanged}, wantOps: "0"},
		{name: "no state", want: proto.ChatSendResult{Reason: proto.ChatReasonChanged}, wantOps: "0"},
		{name: "silent route", routeSilent: true, want: proto.ChatSendResult{Reason: proto.ChatReasonUnknown}, wantOps: "0"},
		{name: "pane moved", state: proto.StateIdle, movePane: true, want: proto.ChatSendResult{Reason: proto.ChatReasonChanged}, wantOps: "0"},
		{name: "another TUI", state: proto.StateIdle, submit: sent, otherPID: true, want: proto.ChatSendResult{Reason: proto.ChatReasonChanged}, wantOps: ""},
		{name: "TUI changed", state: proto.StateIdle, submit: changed, want: proto.ChatSendResult{Reason: proto.ChatReasonChanged}, wantOps: "02"},
		{name: "silent submit", state: proto.StateIdle, want: proto.ChatSendResult{Reason: proto.ChatReasonUnknown}, wantOps: "02"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			f := newChatActionFixture(t)
			pid, panePID := os.Getpid(), 100
			if pid == panePID {
				panePID++
			}
			writeTestFile(t, f.identity, fmt.Sprintf("%%1 %d 1\n", panePID))
			writeTestFile(t, f.interrupt, fmt.Sprintf("%d 0 0 %%1 1\n", panePID))
			f.s.cli.env.ProcRoot = t.TempDir()
			writeChatReadyProcs(t, f.s.cli.env.ProcRoot, []chatReadyProc{
				{panePID, 1, panePID, pid, "bash", nil},
				{pid, panePID, pid, pid, "opencode", nil},
			})
			// A stale snapshot must never authorize a first send.
			f.s.selfStates.rememberPane(agentPaneKey{pid, "%1"}, proto.StateIdle, "", f.s.cli.env.now())
			home, err := f.s.cli.env.homeDir()
			if err != nil {
				t.Fatal(err)
			}
			route := fmt.Sprintf(`{"version":1,"pid":%d,"pane":"%%1","tmux":%q,"sessionID":%q,"state":%q}`,
				pid, f.s.tmux.socket, tc.session, tc.state)
			var operations []byte
			stop := serveTestSocketWith(t, openCodeTestSocketName(home, pid), func(conn net.Conn) {
				r := bufio.NewReader(conn)
				op, err := r.ReadByte()
				if err != nil {
					return
				}
				operations = append(operations, '0'+op)
				switch op {
				case 0:
					if tc.movePane {
						if err := os.WriteFile(f.interrupt, fmt.Appendf(nil, "%d 0 0 %%2 1\n", panePID), 0600); err != nil {
							t.Error("failed to change pane metadata:", err)
						}
					}
					if !tc.routeSilent {
						_, _ = io.WriteString(conn, route+"\n")
					}
				case 2:
					line, err := r.ReadBytes('\n')
					var request struct{ Text string }
					if err != nil || json.Unmarshal(line, &request) != nil || request.Text != message {
						t.Error("submit request did not carry the original text")
					}
					if tc.submit != "" {
						_, _ = io.WriteString(conn, tc.submit+"\n")
					}
				}
			})
			want := pid
			if tc.otherPID {
				want = pid + 1
			}
			got, err := f.s.chatSend(t.Context(), proto.ChatSendParams{Session: "ph-app-1", Agent: proto.AgentOpenCode, AgentPID: want, Text: message})
			stop()
			if err != nil || got != tc.want {
				t.Fatalf("first send = %+v, %v; want %+v", got, err, tc.want)
			}
			if string(operations) != tc.wantOps {
				t.Fatalf("plugin operations = %q; want %q", operations, tc.wantOps)
			}
			if calls := f.invoked(t); strings.Contains(calls, "PRIVATE_TEXT_SENTINEL") || strings.Contains(calls, "\nload-buffer\n") || strings.Contains(calls, "\nsend-keys\n") {
				t.Fatal("first send sent text or keys through tmux")
			}
		})
	}
}
