package view

import (
	"slices"
	"testing"
	"time"

	"phroura/internal/ui/locales"
)

// chatCardsAt has m's Chat draw native subagents' and workflows' cards at agents and
// delegations' at dels (ADR-0060).
func chatCardsAt(m *Model, agents, dels ChatCards) *Model {
	m.Settings.ChatAgentCards = slices.Index(ChatAgentCardChoices[:], agents)
	m.Settings.ChatDelegationCards = slices.Index(ChatDelegationCardChoices[:], dels)
	return m
}

var chatCardLevelScreens = []screen{
	// ADR-0060, native ones as a line: under the folded turn, one line for the two
	// subagents and the workflow it started, how they stand counted apart; where each
	// notice is, a line of its name and how it ended.
	{name: "main-chat-agent-results-line", w: 1440, h: 900,
		model: func(t testing.TB, l lang, now time.Time) *Model {
			return chatCardsAt(chatAgentResultsModel(t, l, now), ChatCardsLine, ChatCardsFull)
		},
		want: func(tx locales.Messages) []string {
			return []string{tx.ChatCardsStarted(), tx.ChatCardsCount(tx.ChatAgentFailed(), 1), tx.ChatCardsCount(tx.ChatAgentDone(), 2),
				tx.ChatResultFailedAgents(1), "review-changes"}
		}},
	// Compact: the subagents' rows as ever; the workflow's cards, the one at work
	// and its result, folded to their heads and phases, the subagent's result to
	// its head.
	{name: "main-chat-agent-results-compact", w: 1440, h: 900,
		model: func(t testing.TB, l lang, now time.Time) *Model {
			return chatCardsAt(chatAgentResultsModel(t, l, now), ChatCardsCompact, ChatCardsFull)
		},
		want: func(tx locales.Messages) []string {
			return []string{"Explore · haiku · ", tx.ChatResultFailedAgents(1), "Review 2", "Verify 6", tx.ChatCardOpen()}
		}},
	// Hidden: nothing under the turn, and each notice the line it always was.
	{name: "main-chat-agent-results-hidden", w: 1440, h: 900,
		model: func(t testing.TB, l lang, now time.Time) *Model {
			return chatCardsAt(chatAgentResultsModel(t, l, now), ChatCardsHidden, ChatCardsFull)
		},
		want: func(tx locales.Messages) []string {
			return []string{`Agent "Find the callers of the search page" completed`, `Dynamic workflow "review-changes" completed`}
		}},
	// Delegations as a line while they work: who started, and at its end how they
	// stand, the one waiting on the user first, in kiln red.
	{name: "main-chat-delegations-line", w: 1440, h: 900,
		model: func(t testing.TB, l lang, now time.Time) *Model {
			return chatCardsAt(chatDelegationsModel(t, l, now), ChatCardsFull, ChatCardsLine)
		},
		want: func(tx locales.Messages) []string {
			return []string{tx.ChatCardsNames2("search-tags", "seed-tags"), tx.ChatCardsStarted(), tx.ChatCardsCount(tx.SessionWordNeedsYou(), 1),
				tx.ChatCardsCount(tx.ChatTurnWorking(), 1)}
		}},
	// Once both came back: the line they started on, with their verdicts counted,
	// and where the notice is a line of each one's verdict.
	{name: "main-chat-delegations-done-line", w: 1440, h: 900,
		model: func(t testing.TB, l lang, now time.Time) *Model {
			return chatCardsAt(chatDelegationsDoneModel(t, l, now), ChatCardsFull, ChatCardsLine)
		},
		want: func(tx locales.Messages) []string {
			return []string{tx.ChatCardsCount(tx.SessionVerdictUnmet(), 1), tx.ChatCardsCount(tx.SessionVerdictDone(), 1),
				tx.SessionVerdictUnmet(), tx.SessionVerdictDone()}
		}},
	// Compact, the default: what was asked folded to its head, what came back to its
	// head and what Phroura measured.
	{name: "main-chat-delegations-done-compact", w: 1440, h: 900,
		model: func(t testing.TB, l lang, now time.Time) *Model {
			return chatCardsAt(chatDelegationsDoneModel(t, l, now), ChatCardsFull, ChatCardsCompact)
		},
		want: func(tx locales.Messages) []string {
			return []string{tx.ChatDelegationChanged(4), tx.ChatDelegationOutside(1), tx.ChatDelegationChanged(1), tx.SessionVerdictUnmet(), tx.ChatCardOpen()}
		}},
}
