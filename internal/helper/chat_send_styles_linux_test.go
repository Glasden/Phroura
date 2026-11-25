package helper

import (
	"fmt"
	"os"
	"strings"
	"testing"

	"phroura/internal/proto"
)

// Run the same captures against HEAD and the working tree. The expected
// refusals are shared by ordinary sends and sends with the chord configured.
func TestChatSendRefusesStyledDrafts(t *testing.T) {
	const marker = "\x1b[1m›\x1b[0m "
	const placeholder = "Ask Codex to do anything"
	rule := strings.Repeat("─", 100)
	type capture struct {
		name, agent, reason string
		rows                []string
		cursorY             int
	}
	var cases []capture
	for _, sgr := range []string{
		"2", "1;2", "2;7", "4;2",
		"38;5;246", "38;5;2", "38;5;0", "38:5:246",
		"38:2::5:6:7", "38:2:0:5:6:7", "38:2:5:6:7", "38;2;5;6;7",
		"31", "32", "33", "34", "35", "36", "37", "90", "91", "97",
	} {
		cases = append(cases, capture{
			"Claude continuation after " + sgr, proto.AgentClaude, proto.ChatReadyDraft,
			[]string{rule, "❯ \x1b[" + sgr + "m", "  existing draft\x1b[0m", rule, ""}, 2,
		})
	}
	cases = append(cases,
		capture{"Codex struck marker", proto.AgentCodex, proto.ChatReadyComposer,
			[]string{"", "\x1b[1;9m›\x1b[0m \x1b[2m" + placeholder + "\x1b[0m", ""}, 1},
		capture{"Codex inherited bold marker", proto.AgentCodex, proto.ChatReadyComposer,
			[]string{"\x1b[1m", "›\x1b[0m \x1b[2m" + placeholder + "\x1b[0m", ""}, 1},
	)
	for _, sgr := range []string{
		"3;2", "2;4:3", "2;8;28", "2;7;27", "2;22;2", "2;39", "4:2",
		"2;8", "2;9", "2;3", "2;23", "2;24", "2;29", "2;49",
	} {
		cases = append(cases, capture{
			"Codex placeholder " + sgr, proto.AgentCodex, proto.ChatReadyComposer,
			[]string{"", marker + "\x1b[" + sgr + "m" + placeholder + "\x1b[0m", ""}, 1,
		})
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			for _, mode := range []struct{ name, steer string }{
				{"ordinary", proto.SteerSetup}, {"chord", proto.SteerReady},
			} {
				t.Run(mode.name, func(t *testing.T) {
					f := newChatActionFixture(t)
					f.steer(t, tc.agent, mode.steer, false)
					p := defaultChatSend()
					p.Agent = tc.agent
					data := fmt.Sprintf("100 0 0 100 %d 2 %d 1 %%1 1\n%s\n", len(tc.rows), tc.cursorY, strings.Join(tc.rows, "\n"))
					writeTestFile(t, f.capture, data)
					got, err := f.s.chatSend(t.Context(), p)
					if err != nil || got != (proto.ChatSendResult{Reason: tc.reason}) {
						t.Fatalf("send = %+v, error = %v, want refusal %s", got, err, tc.reason)
					}
					calls := f.invoked(t)
					for _, command := range []string{"load-buffer", "paste-buffer", "Enter", "C-x", "C-y", "C-t"} {
						if strings.Contains(calls, "\n"+command+"\n") {
							t.Fatalf("refused action still sent %s", command)
						}
					}
					if _, err := os.Stat(f.pasted); !os.IsNotExist(err) {
						t.Fatalf("unexpected paste file: %v", err)
					}
				})
			}
		})
	}
}
