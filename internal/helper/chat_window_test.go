package helper

import (
	"math/rand"
	"testing"

	"phroura/internal/proto"
)

// A window belongs to the model in effect when it was written (§6.13): another
// model's ID without a window leaves it unknown.
func TestChatModelWindowFollowsModel(t *testing.T) {
	codex := []*proto.ChatModel{
		{Window: 475000},                      // task_started
		{ID: "gpt-6-sol", Effort: "medium"},   // turn_context
		{ID: "gpt-6-sol", Effort: "medium"},   // thread_settings_applied
		{Window: 475000},                      // token_count
		{ID: "gpt-6-astra", Effort: "medium"}, // /model between turns
	}
	cases := []struct {
		name    string
		records []*proto.ChatModel
		window  int
	}{
		{"same model", codex[:4], 475000},
		{"switched between turns", codex, 0},
		{"next turn's window", append(codex[:5:5], &proto.ChatModel{Window: 200000}), 200000},
		{"switched at the turn's start", append(codex[:4:4], &proto.ChatModel{Window: 200000}, &proto.ChatModel{ID: "gpt-6-astra"}), 0},
		{"a window before any ID", []*proto.ChatModel{{Window: 1}, {ID: "a"}, {ID: "a"}}, 1},
		{"an ID and a window in one record", []*proto.ChatModel{{ID: "a", Window: 1}, {ID: "b", Window: 2}}, 2},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			forward := chatModelForward(c.records)
			if got := chatWindowOf(forward); got != c.window {
				t.Fatalf("forward window = %d, want %d", got, c.window)
			}
			if got := chatWindowOf(chatModelBackward(c.records)); got != c.window {
				t.Fatalf("backward window = %d, want %d", got, c.window)
			}
		})
	}
}

// A reset scanning backwards gives what reading the same records forwards gives.
func TestChatModelBackwardMatchesForward(t *testing.T) {
	r := rand.New(rand.NewSource(38))
	ids := []string{"", "", "a", "b"}
	for i := 0; i < 20000; i++ {
		records := make([]*proto.ChatModel, r.Intn(8))
		for j := range records {
			m := &proto.ChatModel{ID: ids[r.Intn(len(ids))], Window: r.Intn(3) * 1000}
			if r.Intn(3) == 0 {
				m.Effort = "high"
			}
			if !m.Valid() {
				m = nil
			}
			records[j] = m
		}
		forward, backward := chatModelForward(records), chatModelBackward(records)
		if !chatModelEqual(forward, backward) {
			t.Fatalf("records %s: forward %+v, backward %+v", chatModelsString(records), forward, backward)
		}
	}
}

func chatModelForward(records []*proto.ChatModel) *proto.ChatModel {
	var model *proto.ChatModel
	for _, m := range records {
		model = chatModelMerge(model, m)
	}
	return model
}

func chatModelBackward(records []*proto.ChatModel) *proto.ChatModel {
	var back chatModelBack
	for i := len(records) - 1; i >= 0; i-- {
		back.see(records[i])
	}
	return back.result()
}

func chatWindowOf(m *proto.ChatModel) int {
	if m == nil {
		return 0
	}
	return m.Window
}

func chatModelsString(records []*proto.ChatModel) string {
	s := ""
	for _, m := range records {
		if m == nil {
			s += " -"
			continue
		}
		s += " {" + m.ID + "," + m.Effort + "," + string(rune('0'+m.Window/1000)) + "}"
	}
	return s
}
