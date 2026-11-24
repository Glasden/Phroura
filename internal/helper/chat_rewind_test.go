//go:build linux

package helper

import (
	"fmt"
	"os"
	"slices"
	"strings"
	"testing"

	"phroura/internal/proto"
)

func agyRewindUser(step int, text string) string {
	return fmt.Sprintf(`{"step_index":%d,"source":"USER_EXPLICIT","type":"USER_INPUT","content":%q}`, step,
		"<USER_REQUEST>\n"+text+"\n</USER_REQUEST>") + "\n"
}

func agyRewindReply(step int, text string) string {
	return fmt.Sprintf(`{"step_index":%d,"source":"MODEL","type":"PLANNER_RESPONSE","content":%q}`, step, text) + "\n"
}

func TestAgyChatStep(t *testing.T) {
	for _, tc := range []struct {
		line     string
		step     int64
		user, ok bool
	}{
		{agyRewindUser(6, "user"), 6, true, true},
		{agyRewindReply(4, "late"), 4, false, true},
		{`{"type":"USER\u005fINPUT","nested":{"step_index":8},"step_index": 3 }`, 3, true, true},
		{`{"type":"USER_INPUT","nested":{"step_index":8}}`, 0, false, false},
		{`{"step_index":-1,"type":"USER_INPUT"}`, 0, false, false},
		{`{"step_index":0,"type":"USER_INPUT"}`, 0, true, true},
		{`{"step_index":1e1,"type":"USER_INPUT"}`, 0, false, false},
		{`{"step_index":1.0,"type":"USER_INPUT"}`, 0, false, false},
		{`{"step_index":"3","type":"USER_INPUT"}`, 0, false, false},
		{`{"step_index":null,"type":"USER_INPUT"}`, 0, false, false},
		{`{"step_index":6,"source":"USER_EXPLICIT","type":"USER_INPUT",`, 0, false, false},
	} {
		step, user, ok := (agyAgent{}).ChatStep([]byte(tc.line))
		if step != tc.step || user != tc.user || ok != tc.ok {
			t.Errorf("step of %q: got (%d, %v, %v), want (%d, %v, %v)", tc.line, step, user, ok, tc.step, tc.user, tc.ok)
		}
	}
	line := agyRewindUser(6, strings.Repeat("x", proto.MaxChatLineBytes))
	if _, _, ok := (agyAgent{}).ChatStep([]byte(line)); ok {
		t.Fatal("oversized line has a step")
	}
}

func TestChatRewindIndex(t *testing.T) {
	const unnumbered = `{"type":"PLANNER_RESPONSE","content":"unindexed"}` + "\n"
	for _, tc := range []struct {
		name     string
		lines    []string
		rewinds  []int
		inactive []int
	}{
		{"S33", []string{agyRewindUser(0, "0"), agyRewindReply(1, "1"), agyRewindReply(2, "2"), agyRewindReply(3, "3"),
			agyRewindUser(4, "4"), agyRewindReply(5, "5"), agyRewindUser(6, "6"), agyRewindReply(7, "7"),
			agyRewindUser(6, "new 6"), agyRewindReply(7, "new 7")}, []int{8}, []int{6, 7}},
		{"late planner response", []string{`{"step_index":5,"source":"SYSTEM","type":"GENERIC"}` + "\n",
			agyRewindReply(4, "late"), agyRewindUser(6, "next")}, nil, nil},
		{"consecutive with unnumbered and late lower step",
			[]string{agyRewindUser(0, "0"), agyRewindUser(6, "old 6"), agyRewindReply(7, "old 7"),
				unnumbered, agyRewindReply(4, "late"), agyRewindUser(6, "new 6"), agyRewindUser(5, "new 5")},
			[]int{5, 6}, []int{1, 2, 5}},
		{"lower than maximum rather than last", []string{agyRewindReply(7, "7"), agyRewindReply(4, "late"),
			agyRewindUser(6, "new 6")}, []int{2}, []int{0}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			var index chatRewind
			var offsets []int64
			for i, line := range tc.lines {
				start := index.end
				offsets = append(offsets, start)
				step, user, ok := (agyAgent{}).ChatStep([]byte(line))
				rewound := index.append(start, start+int64(len(line)), step, user, ok)
				if rewound != slices.Contains(tc.rewinds, i) {
					t.Fatalf("step %d: rewind = %v", i, rewound)
				}
			}
			for i, offset := range offsets {
				if index.invalid.valid(offset) == slices.Contains(tc.inactive, i) {
					t.Errorf("line %d: valid = %v", i, index.invalid.valid(offset))
				}
			}
		})
	}
}

func TestChatRewindValiditySnapshot(t *testing.T) {
	f, err := os.CreateTemp(t.TempDir(), "record")
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	if _, err := f.WriteString("\n\n\n"); err != nil {
		t.Fatal(err)
	}
	c := &chatSubscription{reader: agyAgent{}, rewind: &chatRewind{}}
	c.rewind.append(0, 1, 0, true, true)
	c.rewind.append(1, 2, 0, true, true)
	snapshot, err := c.recordValidity(t.Context(), f, 2)
	if err != nil {
		t.Fatal(err)
	}
	c.rewind.append(2, 3, 0, true, true)
	if snapshot.valid(0) || !snapshot.valid(1) || c.validRecord(0) || c.validRecord(1) || !c.validRecord(2) {
		t.Fatal("rewind changed the snapshot or did not update the subscription index")
	}
	if c := (&chatSubscription{}); !c.validRecord(0) {
		t.Fatal("a subscription without a rewind index rejected a record")
	}
}

func TestChatRewindLiveAndResume(t *testing.T) {
	for _, resume := range []bool{false, true} {
		t.Run(fmt.Sprintf("resume=%v", resume), func(t *testing.T) {
			record := agyTranscript(t.TempDir(), agyTestID)
			first := agyRewindUser(0, "first")
			old := agyRewindUser(1, "old user") + agyRewindReply(2, "old reply")
			writeTestFile(t, record, first+old)
			peer := newServePeer(t, testMethodEnv(t))
			peer.hello(t)
			sub := proto.ChatSubscribeParams{SubscriptionID: "cs_rewind", Agent: proto.AgentAgy, Path: record}
			if err := peer.call(proto.MethodChatSubscribe, sub, nil); err != nil {
				t.Fatal(err)
			}
			initial := chatEvent(t, peer)
			if !initial.Reset || initial.File == "" || initial.End != int64(len(first+old)) {
				t.Fatal(initial)
			}
			assertAgyRewindTexts(t, initial.Rows, "first", "old user", "old reply")
			if resume {
				if err := peer.call(proto.MethodChatUnsubscribe, proto.ChatUnsubscribeParams{SubscriptionID: sub.SubscriptionID}, nil); err != nil {
					t.Fatal(err)
				}
				sub.After, sub.File = &initial.End, initial.File
			}
			pending := agyRewindReply(3, "unemitted")
			replacement := agyRewindUser(1, "replacement")
			reply := agyRewindReply(2, "new reply")
			chatAppend(t, record, pending+replacement+reply)
			if resume {
				if err := peer.call(proto.MethodChatSubscribe, sub, nil); err != nil {
					t.Fatal(err)
				}
			}
			newEnd := int64(len(first + old + pending + replacement))
			reset := chatEvent(t, peer)
			if !reset.Reset || reset.File != initial.File || reset.Start != 0 || reset.End != newEnd {
				t.Fatal(reset)
			}
			assertAgyRewindTexts(t, reset.Rows, "first", "replacement")
			appendEvent := chatEvent(t, peer)
			if appendEvent.Reset || appendEvent.Start != newEnd || appendEvent.End != newEnd+int64(len(reply)) {
				t.Fatal(appendEvent)
			}
			assertAgyRewindTexts(t, appendEvent.Rows, "new reply")
		})
	}
}

func TestChatRewindHistoryBudgets(t *testing.T) {
	record := agyTranscript(t.TempDir(), agyTestID)
	first := agyRewindUser(0, "first")
	old := agyRewindReply(1, strings.Repeat("x", proto.MaxChatScanBytes))
	replacement := agyRewindUser(1, "replacement")
	writeTestFile(t, record, first+old+replacement)
	f, err := os.Open(record)
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	c := &chatSubscription{file: f, reader: agyAgent{}}
	s := &serveState{chats: map[string]*chatSubscription{"cs_budget": c}}
	after, before := int64(len(first)), int64(len(first+old+replacement))
	// Requests can arrive before the subscription has consumed all bytes.
	page, err := s.chatHistory(t.Context(), proto.ChatHistoryParams{SubscriptionID: "cs_budget", After: &after})
	if err != nil {
		t.Fatal(err)
	}
	forward := page.(proto.ChatHistoryResult)
	if forward.Start != after || forward.End == nil || *forward.End != int64(len(first+old)) || len(forward.Rows) != 0 {
		t.Fatal(forward)
	}
	page, err = s.chatHistory(t.Context(), proto.ChatHistoryParams{SubscriptionID: "cs_budget", Before: before})
	if err != nil {
		t.Fatal(err)
	}
	back := page.(proto.ChatHistoryResult)
	if back.Start != after || back.End != nil {
		t.Fatal(back)
	}
	assertAgyRewindTexts(t, back.Rows, "replacement")
}

func assertAgyRewindTexts(t *testing.T, rows []proto.ChatRow, want ...string) {
	t.Helper()
	var got []string
	for _, row := range rows {
		if row.Text != "" {
			got = append(got, row.Text)
		}
	}
	if !slices.Equal(got, want) {
		t.Fatalf("rows = %q, want %q", got, want)
	}
}
