package view

import (
	"image/png"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/egoist/mygo/ui"

	"phroura/internal/proto"
	"phroura/internal/ui/locales"
	"phroura/internal/ui/theme"
	"phroura/internal/ui/uitest"
	"phroura/internal/ui/widget"
)

// chatRecapRows are the fixture's first turn, ended, and the recap Claude wrote after
// it as the user was away (ADR-0119).
func chatRecapRows(l lang, now time.Time) []proto.ChatRow {
	var rows []proto.ChatRow
	for _, r := range chatFixtureRows(l, now) {
		if r.Offset > 950 {
			break
		}
		rows = append(rows, r)
	}
	return append(rows, proto.ChatRow{Offset: 960, At: now.Add(-3 * time.Minute).UTC().Format(time.RFC3339Nano),
		Kind: proto.ChatKindNotice, Notice: proto.ChatNoticeRecap, Text: chatRecapText(l)})
}

func chatRecapText(l lang) string {
	return l.s("在修搜索页标签筛选不生效的问题：原因是 Set 被原地修改，已改成每次新建并补了测试，14 个测试都通过，改动还没提交。",
		"Fixing the search page's tag filter: the Set was changed in place, now a new one is made on every update, with a test; all 14 tests pass, nothing committed yet.")
}

// chatRecapModel is the Chat idle after that turn, Claude suggesting what to do next
// in its box, or Codex with its recap only on the screen.
func chatRecapModel(t testing.TB, l lang, now time.Time, agent string) *Model {
	m := chatModel(t, l, now)
	m.Groups = groups(l, widget.SessionIdle)
	p := m.Chats[m.Shown]
	p.Agent, p.Send, p.BarTurn = agent, ChatSendReady, nil
	switch agent {
	case proto.AgentClaude:
		p.Reset(chatRecapRows(l, now))
		p.SetSuggestion(l.s("把筛选条件同步到 URL", "keep the filter in the URL too"))
	default:
		p.Reset(chatRecapRows(l, now)[:len(chatRecapRows(l, now))-1])
		p.SetRecap(proto.ChatRecap{Text: chatRecapText(l), Next: l.s("看过改动后决定是否提交。", "Review the change and decide whether to commit.")}, now)
	}
	return m
}

// TestChatRecapLayout: Claude's recap shows after the turn it follows, its cards still
// under the reply, and starts no turn; Codex's ends the list, as long as the server
// says it is there.
func TestChatRecapLayout(t *testing.T) {
	now := time.Now()
	m := chatRecapModel(t, "en", now, proto.AgentClaude)
	p := m.Chats[m.Shown]
	p.SetCards(true)
	entries := p.laidOut()
	if len(p.turns) != 1 {
		t.Fatalf("%d turns, the recap started one", len(p.turns))
	}
	last := entries[len(entries)-1]
	if last.kind != chatEntryItem || !chatRecaps(&p.items[last.item]) {
		t.Fatalf("the list ends in %+v", last)
	}
	reply := entries[len(entries)-2]
	if reply.kind != chatEntryItem || p.items[reply.item].Kind != proto.ChatKindText || !reply.card {
		t.Fatalf("the turn's cards are not under its reply: %+v", reply)
	}
	if tr := p.turns[0]; tr.state != chatTurnDone || !tr.tookKnown || tr.took != 94*time.Second {
		t.Errorf("the recap changed how the turn went: %+v", tr)
	}

	m = chatRecapModel(t, "en", now, proto.AgentCodex)
	p = m.Chats[m.Shown]
	entries = p.laidOut()
	if last := entries[len(entries)-1]; last.kind != chatEntryRecap || p.entryKey(len(entries)-1) != (chatEntryKey{Recap: true}) {
		t.Fatalf("the list ends in %+v", last)
	}
	p.SetRecap(proto.ChatRecap{}, now)
	if entries = p.laidOut(); entries[len(entries)-1].kind == chatEntryRecap {
		t.Fatal("the recap stayed as the server said it went")
	}
}

// TestChatSuggestionTab: the empty box offers Claude's suggestion in its place and Tab
// puts it in, never sending; with the agent at work, or text in the box, it doesn't.
func TestChatSuggestionTab(t *testing.T) {
	tx := locales.In("en")
	suggestion := "keep the filter in the URL too"
	tt, m, actions := chatRun(t, func(m *Model) {
		chatIdle(m)
		m.Chats[m.Shown].SetSuggestion(suggestion)
	})
	p := m.Chats[m.Shown]
	if got := chatPlaceholder(tx, m, p, m.Shown); got != suggestion {
		t.Fatalf("placeholder %q", got)
	}
	if !tt.HasText(tx.ChatSuggestionFill()) {
		t.Fatalf("no fill-in hint in %q", tt.Texts())
	}
	if !tt.Focused(tx.ChatComposer()) {
		tt.Click(tx.ChatComposer())
		tt.Frame()
	}
	tt.Key(0, ui.KeyTab)
	tt.Frame()
	if p.Draft != suggestion {
		t.Fatalf("Tab left %q in the box", p.Draft)
	}
	if got := chatActed(actions, DoChatSend); len(got) != 0 {
		t.Fatalf("sent %+v", got)
	}
	if tt.HasText(tx.ChatSuggestionFill()) {
		t.Error("the hint stayed with text in the box")
	}
	p.Draft = ""
	m.Groups = groups("en", widget.SessionRunning)
	p.Send = ChatSendRunning
	tt.Frame()
	if got := chatPlaceholder(tx, m, p, m.Shown); got == suggestion || tt.HasText(tx.ChatSuggestionFill()) {
		t.Errorf("offered the suggestion as the agent works: %q", got)
	}
}

// TestChatSuggestionFillPutsTheCaretAtTheEnd: Tab, Right and the hint each put the
// suggestion in the box with the caret after it, what is typed next going on its end.
func TestChatSuggestionFillPutsTheCaretAtTheEnd(t *testing.T) {
	tx := locales.In("en")
	suggestion := "keep the filter in the URL too"
	for _, how := range []string{"tab", "right", "click"} {
		t.Run(how, func(t *testing.T) {
			tt, m, actions := chatRun(t, func(m *Model) {
				chatIdle(m)
				m.Chats[m.Shown].SetSuggestion(suggestion)
			})
			p := m.Chats[m.Shown]
			if !tt.Focused(tx.ChatComposer()) {
				tt.Click(tx.ChatComposer())
				tt.Frame()
			}
			switch how {
			case "tab":
				tt.Key(0, ui.KeyTab)
			case "right":
				tt.Key(0, ui.KeyRight)
			case "click":
				tt.Click(tx.ChatSuggestionFill())
			}
			tt.Frame()
			tt.Frame()
			if p.Draft != suggestion {
				t.Fatalf("the box holds %q", p.Draft)
			}
			if !tt.Focused(tx.ChatComposer()) {
				t.Fatal("the keyboard left the box")
			}
			tt.Type("!")
			tt.Frame()
			if want := suggestion + "!"; p.Draft != want {
				t.Fatalf("typed after the fill: %q, want %q", p.Draft, want)
			}
			if got := chatActed(actions, DoChatSend); len(got) != 0 {
				t.Fatalf("sent %+v", got)
			}
		})
	}
}

// TestChatRecapShots exports the recap cards and the suggestion, to look at (§12):
// PHROURA_RECAP_SHOTS names the directory.
func TestChatRecapShots(t *testing.T) {
	dir := os.Getenv("PHROURA_RECAP_SHOTS")
	if dir == "" {
		t.Skip("PHROURA_RECAP_SHOTS not set")
	}
	for _, agent := range []string{proto.AgentClaude, proto.AgentCodex} {
		for _, env := range []uitest.Env{{Locale: "zh-Hans"}, {Locale: "zh-Hans", Dark: true}, {Locale: "en"}} {
			var m *Model
			tt := uitest.New(t, env, 1440, 900, func(c *ui.Context, _ *theme.Tokens) {
				if m == nil {
					m = chatRecapModel(t, lang(env.Locale), c.Now(), agent)
				}
				Window(c, m)
			})
			tt.Frame()
			tt.Frame()
			tt.Frame()
			f, err := os.Create(filepath.Join(dir, agent+"-"+env.String()+".png"))
			if err != nil {
				t.Fatal(err)
			}
			if err := png.Encode(f, tt.Image()); err != nil {
				t.Fatal(err)
			}
			f.Close()
		}
	}
}
