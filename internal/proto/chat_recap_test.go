package proto

import (
	"strings"
	"testing"
)

func TestChatScreenNotesValid(t *testing.T) {
	for _, s := range []ChatSuggestion{{}, {Text: "run the tests"}, {Text: strings.Repeat("x", MaxChatSuggestionBytes)}} {
		if !s.Valid() {
			t.Errorf("rejected %+v", s)
		}
	}
	for _, s := range []ChatSuggestion{{Text: strings.Repeat("x", MaxChatSuggestionBytes+1)}, {Text: "a\nb"}, {Text: "\xff"}} {
		if s.Valid() {
			t.Errorf("accepted %q", s.Text)
		}
	}
	for _, r := range []ChatRecap{{}, {Text: "done"}, {Text: "done", Next: "commit"}, {Text: "done", Truncated: true}} {
		if !r.Valid() {
			t.Errorf("rejected %+v", r)
		}
	}
	for _, r := range []ChatRecap{{Next: "commit"}, {Truncated: true}, {Text: "a\tb"}, {Text: "x", Next: strings.Repeat("x", MaxChatRecapBytes+1)}} {
		if r.Valid() {
			t.Errorf("accepted %+v", r)
		}
	}
	ended := ChatRowsParams{SubscriptionID: "cs_1", Rows: []ChatRow{}, Ended: true}
	p := ended
	p.Suggestion = &ChatSuggestion{}
	if p.Validate() == nil {
		t.Error("accepted a suggestion on an ended event")
	}
	p = ended
	p.Recap = &ChatRecap{}
	if p.Validate() == nil {
		t.Error("accepted a recap on an ended event")
	}
	for _, kind := range []string{AgentClaude, AgentCodex} {
		spec, _ := LookupAgent(kind)
		if !spec.ChatSubscribeSession() || spec.ChatSuggestScreen != (kind == AgentClaude) || spec.ChatRecapScreen != (kind == AgentCodex) {
			t.Errorf("%s: screen notes %v %v", kind, spec.ChatSuggestScreen, spec.ChatRecapScreen)
		}
	}
}
