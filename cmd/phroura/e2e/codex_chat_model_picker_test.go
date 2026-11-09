package e2e

import (
	"path"
	"testing"

	"phroura/internal/drive"
)

// TestCodexChatModelPicker changes the model and reasoning level in a real
// Codex TUI, then submits the draft that was open during both changes.
func TestCodexChatModelPicker(t *testing.T) {
	const (
		seed      = "codex-e2e-model-seed"
		modelName = "GPT-6-Astra"
		marker    = "codex-e2e-ultra"
		// Keep the scenario independent of the dedicated account's Codex
		// executable location. Write the catalog after the TUI has started.
		catalog = `{"models":[{"slug":"gpt-6-astra","display_name":"GPT-6-Astra","visibility":"list","priority":1,"default_reasoning_level":"medium","supported_reasoning_levels":[{"effort":"medium"},{"effort":"ultra"}]}]}`
	)
	r := newRig(t)
	w, home := r.connectCodexChat(seed)
	r.srv.must("printf '%s' " + shellQuote(catalog) + " > " + shellQuote(path.Join(home, "models_cache.json")))

	box := drive.ByLabel(tx.ChatComposer())
	picker := drive.ByLabel(tx.ChatModelPicker()).Role("button")
	model := drive.ByLabel(modelName).Role("button")
	ultra := drive.ByLabel(tx.ChatEffortUltra()).Role("button")
	send := drive.ByLabel(tx.ChatSend()).Role("button")
	enabled := func(desc string, selector drive.Selector) {
		t.Helper()
		w.WaitFor(desc, func(tree *drive.Tree) bool {
			nodes := tree.Find(selector)
			return len(nodes) == 1 && !nodes[0].Has("disabled")
		})
	}
	selected := func(effort string) {
		t.Helper()
		want := modelName + " · " + effort
		w.WaitFor(want+" on the model picker", func(tree *drive.Tree) bool {
			nodes := tree.Find(picker)
			return len(nodes) == 1 && nodes[0].Description == want
		})
	}

	w.chatShows(codexEchoReply(seed))
	w.FocusOn("the Chat composer", func(n drive.Node) bool { return n.Label == tx.ChatComposer() })
	draft := codexEchoPrompt(marker)
	if err := w.C.Type(draft); err != nil {
		t.Fatal(err)
	}
	w.Click(picker)
	enabled("the Codex model option", model)
	w.Click(model)
	selected(tx.ChatEffortMedium())

	w.Click(picker)
	enabled("the Ultra effort option", ultra)
	w.Gone("the Claude-only Ultracode switch", drive.ByLabel(tx.ChatUltracode()))
	w.snap("codex-model-picker")
	w.Click(ultra)
	selected(tx.ChatEffortUltra())
	if got := w.One(box).Value; got != draft {
		t.Fatalf("the composer holds %q after switching, want %q", got, draft)
	}

	enabled("the send button after the model switch", send)
	w.Click(send)
	r.srv.codexReplyWritten(home, marker)
	w.chatShows(codexEchoReply(marker))
	r.srv.must("grep -rhF --include='rollout-*.jsonl' '\"type\":\"turn_context\"' " + shellQuote(path.Join(home, "sessions")) +
		" | grep -F '\"model\":\"gpt-6-astra\"' | grep -qF '\"effort\":\"ultra\"'")
	w.snap("codex-model-ultra")
}
