//go:build linux

package helper

import (
	"testing"

	"phroura/internal/proto"
)

func TestChatSearchAgyRewind(t *testing.T) {
	record := agyTranscript(t.TempDir(), agyTestID)
	first := agyRewindUser(0, "first")
	stale := agyRewindUser(1, "stale needle") + agyRewindReply(2, "stale answer")
	current := agyRewindUser(1, "current needle")
	writeTestFile(t, record, first+stale+current)
	peer := newServePeer(t, testMethodEnv(t))
	peer.hello(t)
	sub := proto.ChatSubscribeParams{SubscriptionID: "cs_search", Agent: proto.AgentAgy, Path: record}
	if err := peer.call(proto.MethodChatSubscribe, sub, nil); err != nil {
		t.Fatal(err)
	}
	reset := chatEvent(t, peer)
	assertAgyRewindTexts(t, reset.Rows, "first", "current needle")
	staleStart := int64(len(first))
	currentStart := int64(len(first + stale))
	if reset.Start != 0 || reset.End != int64(len(first+stale+current)) {
		t.Fatal(reset)
	}
	for _, before := range []*int64{nil, &currentStart} {
		p := proto.ChatSearchParams{SubscriptionID: sub.SubscriptionID, Text: "needle", Before: before}
		var got proto.ChatSearchResult
		if err := peer.call(proto.MethodChatSearch, p, &got); err != nil {
			t.Fatal(err)
		}
		if got.Start != 0 || before == nil && (got.End != reset.End || len(got.Hits) != 1 || got.Hits[0].Offset != currentStart) ||
			before != nil && (got.End != *before || len(got.Hits) != 0) {
			t.Fatal(got)
		}
	}
	for _, p := range []proto.ChatHistoryParams{
		{SubscriptionID: sub.SubscriptionID, Before: currentStart},
		{SubscriptionID: sub.SubscriptionID, After: &staleStart},
	} {
		var got proto.ChatHistoryResult
		if err := peer.call(proto.MethodChatHistory, p, &got); err != nil {
			t.Fatal(err)
		}
		if p.After == nil {
			if got.Start != 0 || got.End != nil {
				t.Fatal(got)
			}
			assertAgyRewindTexts(t, got.Rows, "first")
		} else {
			if got.Start != *p.After || got.End == nil || *got.End != reset.End {
				t.Fatal(got)
			}
			assertAgyRewindTexts(t, got.Rows, "current needle")
		}
	}
}
