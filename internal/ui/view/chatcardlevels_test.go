package view

import (
	"slices"
	"testing"
	"time"

	"github.com/egoist/mygo/ui"

	"phroura/internal/ui/locales"
	"phroura/internal/ui/theme"
	"phroura/internal/ui/uitest"
)

// TestChatNames: a line names up to three agents as the language joins them, past
// that the first two and how many more.
func TestChatNames(t *testing.T) {
	tx := locales.In("en")
	for _, c := range []struct {
		names []string
		want  string
	}{
		{nil, ""}, {[]string{"a"}, "a"}, {[]string{"a", "b"}, "a and b"}, {[]string{"a", "b", "c"}, "a, b and c"},
		{[]string{"a", "b", "c", "d", "e"}, "a, b and 3 more"},
	} {
		if got := chatNames(tx, c.names); got != c.want {
			t.Errorf("%q: %q, want %q", c.names, got, c.want)
		}
	}
}

// TestChatStateTally: a line says one group of states as its agents do, its only
// agent with all it says; several, those that wait on the user first and each
// counted; a line that names nobody counts even one.
func TestChatStateTally(t *testing.T) {
	tx := locales.In("en")
	words := func(parts []chatRoundState) []string {
		var out []string
		for _, p := range parts {
			out = append(out, p.word)
		}
		return out
	}
	one, many := chatRoundState{word: "Working · 4m 12s"}, chatRoundState{word: "Working"}
	var g chatStateTally
	g.add("working", 1, one, many)
	if got := words(g.parts(tx, false)); !slices.Equal(got, []string{"Working · 4m 12s"}) {
		t.Fatalf("one round at work: %q", got)
	}
	if got := words(g.parts(tx, true)); !slices.Equal(got, []string{tx.ChatCardsCount("Working", 1)}) {
		t.Fatalf("counted: %q", got)
	}
	g.add("working", 1, one, many)
	if got := words(g.parts(tx, false)); !slices.Equal(got, []string{"Working"}) {
		t.Fatalf("two at work say it without a time: %q", got)
	}
	needs := chatRoundState{word: tx.SessionWordNeedsYou(), needs: true}
	g.add("v:done", 3, chatRoundState{word: "Checks passed"}, chatRoundState{word: "Checks passed"})
	g.add("needs", 0, needs, needs)
	got := g.parts(tx, false)
	if want := []string{tx.ChatCardsCount(tx.SessionWordNeedsYou(), 1), tx.ChatCardsCount("Working", 2), tx.ChatCardsCount("Checks passed", 1)}; !slices.Equal(words(got), want) {
		t.Fatalf("several groups: %q, want %q", words(got), want)
	}
	if !got[0].needs {
		t.Fatal("the group waiting on the user lost its mark")
	}
}

// TestChatCardLevelsSettings: delegations' cards are never hidden, and a level out
// of range is the default.
func TestChatCardLevelsSettings(t *testing.T) {
	if slices.Contains(ChatDelegationCardChoices[:], ChatCardsHidden) {
		t.Fatal("delegations' cards can be hidden")
	}
	s := Settings{ChatAgentCards: -1, ChatDelegationCards: len(ChatDelegationCardChoices)}
	if s.AgentCards() != ChatAgentCardChoices[DefaultAgentCards] || s.DelegationCards() != ChatDelegationCardChoices[DefaultDelegationCards] {
		t.Fatal("a level out of range is not the default")
	}
	if ChatAgentCardChoices[DefaultAgentCards] != ChatCardsLine || ChatDelegationCardChoices[DefaultDelegationCards] != ChatCardsCompact {
		t.Fatal("the defaults are not ADR-0060's")
	}
}

// TestChatCardsLineOpens: delegations as a line say who started and how they stand,
// the one waiting on the user first; the line opens into their cards and folds them
// away again; the cards did nothing by themselves (ADR-0060).
func TestChatCardsLineOpens(t *testing.T) {
	tx := locales.In("en")
	now := time.Now()
	tt, _, did := chatDelegationsRun(t, chatDelegationRows("en", now), chatDelegationsRunning("en", now), func(m *Model) {
		chatCardsAt(m, ChatCardsFull, ChatCardsLine)
	})
	label := tx.ChatCardsStartedLabel(tx.ChatCardsNames2("search-tags", "seed-tags"),
		tx.ChatCardsCount(tx.SessionWordNeedsYou(), 1)+" · "+tx.ChatCardsCount(tx.ChatTurnWorking(), 1))
	if _, ok := tt.Find(label); !ok {
		t.Fatalf("no line %q in %q", label, tt.Texts())
	}
	if tt.HasText(tx.ChatDelegationWrites()) {
		t.Fatal("the cards show under a folded line")
	}
	if err := tt.Click(label); err != nil {
		t.Fatal(err)
	}
	chatSettle(tt)
	if !tt.HasText(tx.ChatDelegationWrites()) || !tt.HasText("go vet ./internal/...") {
		t.Fatalf("the line didn't open into the cards: %q", tt.Texts())
	}
	if err := tt.Click(label); err != nil {
		t.Fatal(err)
	}
	chatSettle(tt)
	if tt.HasText(tx.ChatDelegationWrites()) {
		t.Fatal("the line didn't fold the cards away")
	}
	if len(*did) != 0 {
		t.Fatalf("the line did something: %+v", *did)
	}
}

// TestChatCardChevron: compact, a round's result shows its head and what Phroura
// measured, not what the child claims; its chevron opens it whole and folds it again,
// one card alone; another level forgets what the user opened (ADR-0060).
func TestChatCardChevron(t *testing.T) {
	tx := locales.In("en")
	now := time.Now()
	rows := append(chatDelegationRows("en", now), chatDelegationReported("en", now)...)
	tt, m, did := chatDelegationsRun(t, rows, chatDelegationsSettled("en", now), func(m *Model) {
		chatCardsAt(m, ChatCardsFull, ChatCardsCompact)
	})
	p := m.Chats[m.Shown]
	for _, s := range []string{tx.ChatDelegationChanged(4), tx.ChatDelegationOutside(1), tx.ChatDelegationChanged(1)} {
		if !tt.HasText(s) {
			t.Fatalf("no %q in %q", s, tt.Texts())
		}
	}
	if _, ok := tt.Find(tx.ChatCardsChecks(1, 1)); !ok {
		t.Fatal("the folded result doesn't count its checks")
	}
	if tt.HasText(tx.ChatDelegationClaimTitle()) || tt.HasText(tx.ChatDelegationWrites()) {
		t.Fatalf("a compact card shows its body: %q", tt.Texts())
	}
	// The first chevron is that of what search-tags was asked, under the turn.
	if err := tt.Click(tx.ChatCardOpen()); err != nil {
		t.Fatal(err)
	}
	chatSettle(tt)
	if !tt.HasText(tx.ChatDelegationWrites()) || tt.HasText(tx.ChatDelegationClaimTitle()) {
		t.Fatalf("the chevron didn't open its card alone: %q", tt.Texts())
	}
	if err := tt.Click(tx.ChatCardFold()); err != nil {
		t.Fatal(err)
	}
	chatSettle(tt)
	if tt.HasText(tx.ChatDelegationWrites()) {
		t.Fatal("the chevron didn't fold its card")
	}
	if err := tt.Click(tx.ChatCardOpen()); err != nil {
		t.Fatal(err)
	}
	chatSettle(tt)
	if len(p.cardFolds) == 0 {
		t.Fatal("the pane didn't keep what the user opened")
	}
	chatCardsAt(m, ChatCardsFull, ChatCardsFull)
	chatSettle(tt)
	if p.cardFolds != nil || !tt.HasText(tx.ChatDelegationClaimTitle()) {
		t.Fatal("another level kept what the user opened, or didn't open the cards")
	}
	if len(*did) != 0 {
		t.Fatalf("the chevrons did something: %+v", *did)
	}
}

// TestChatCardsHidden: native subagents' and workflows' cards hidden, nothing shows
// under the turn and each notice is the line it always was; delegations' cards are
// not touched.
func TestChatCardsHidden(t *testing.T) {
	tx := locales.In("en")
	tt, _, _ := chatRunWith(t, func(m *Model) {
		*m = *chatCardsAt(chatAgentResultsModel(t, "en", time.Now()), ChatCardsHidden, ChatCardsFull)
		m.Do = func(Action) {}
	})
	chatSettle(tt)
	for _, s := range []string{`Agent "Find the callers of the search page" completed`, `Dynamic workflow "review-changes" completed`} {
		if !tt.HasText(s) {
			t.Fatalf("no %q in %q", s, tt.Texts())
		}
	}
	for _, s := range []string{tx.ChatCardsStarted(), "review:bugs", "Explore · haiku", tx.ChatResultMore()} {
		if tt.HasText(s) {
			t.Fatalf("%q shows with the cards hidden: %q", s, tt.Texts())
		}
	}
}

// TestChatCardsSettingsSample: the Chat settings' controls set the levels, and the
// sample shows them at once.
func TestChatCardsSettingsSample(t *testing.T) {
	tx := locales.In("en")
	var m *Model
	tt := uitest.New(t, en, 1440, 1300, func(c *ui.Context, tk *theme.Tokens) {
		if m == nil {
			m = chatCardsAt(settingsModel(t, "en", c.Now()), ChatCardsLine, ChatCardsCompact)
			m.Settings.Group = setChat
		}
		Window(c, m)
	})
	tt.Frame()
	if !tt.HasText(tx.ChatCardsStarted()) && !tt.HasText(tx.SettingsChatCardsSampleAgent()) {
		t.Fatalf("no sample: %q", tt.Texts())
	}
	if !tt.HasText(tx.ChatDelegationChanged(2)) || tt.HasText(tx.ChatDelegationClaimTitle()) {
		t.Fatalf("the delegation's sample isn't compact: %q", tt.Texts())
	}
	if err := tt.Click(tx.SettingsChatCardsHidden()); err != nil {
		t.Fatal(err)
	}
	chatSettle(tt)
	if m.Settings.AgentCards() != ChatCardsHidden {
		t.Fatalf("the control didn't set the level: %d", m.Settings.ChatAgentCards)
	}
	if !tt.HasText("completed") {
		t.Fatalf("the sample's notice isn't its line: %q", tt.Texts())
	}
}
