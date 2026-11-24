package helper

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"path"
	"strings"
	"testing"
	"time"
	"unicode/utf8"

	"phroura/internal/proto"
)

func swarmBoardPostLine(seq int, text string) string {
	data, _ := json.Marshal(map[string]any{"seq": seq, "agent": "worker", "text": text, "time": "2026-11-24 13:07:36"})
	return string(data) + "\n"
}

func TestSwarmBoardSubscription(t *testing.T) {
	env, _, brain := agyS38Fixture(t)
	dir := path.Join(agySys(brain, agyS38Swarm), "swarm")
	board, config := path.Join(dir, "board.jsonl"), path.Join(dir, "swarm.json")
	meta := agyReadFixture(t, config)
	if err := os.Remove(config); err != nil {
		t.Fatal(err)
	}
	peer := newServePeer(t, env)
	peer.hello(t)
	sub := proto.SwarmSubscribeParams{SubscriptionID: "sw_test", Agent: proto.AgentAgy, Path: agyRecordPath(brain, agyS38Swarm)}
	if err := peer.call(proto.MethodSwarmSubscribe, sub, nil); err != nil {
		t.Fatal(err)
	}
	event := func(reset bool, more, posts int) proto.SwarmPostsParams {
		t.Helper()
		var got proto.SwarmPostsParams
		waitMethodNotification(t, peer, proto.NotifySwarmPosts, &got)
		if err := got.Validate(); err != nil {
			t.Fatal(err)
		}
		if got.Reset != reset || got.SubscriptionID != sub.SubscriptionID || len(got.Posts) != posts ||
			(reset && (got.More == nil || *got.More != more)) {
			t.Fatalf("event reset=%t more=%d posts=%d: %+v", reset, more, posts, got)
		}
		return got
	}
	event(true, 0, 0)
	writeTestFile(t, config, meta)
	event(true, 0, 6)
	agyAppendFixture(t, board, swarmBoardPostLine(8, "incremental"))
	if got := event(false, 0, 1); got.Posts[0].Seq != 8 || got.Posts[0].Text != "incremental" {
		t.Fatal(got)
	}
	var history proto.SwarmHistoryResult
	h := proto.SwarmHistoryParams{SubscriptionID: sub.SubscriptionID, Before: 8, Limit: 2}
	if err := peer.call(proto.MethodSwarmHistory, h, &history); err != nil {
		t.Fatal(err)
	}
	if err := history.Validate(); err != nil || history.More != 4 || len(history.Posts) != 2 || history.Posts[0].Seq != 5 || history.Posts[1].Seq != 6 {
		t.Fatalf("history: %+v, error: %v", history, err)
	}
	writeTestFile(t, board, swarmBoardPostLine(1, "replacement"))
	event(true, 0, 1)
	requireCode(t, peer.call(proto.MethodSwarmSubscribe, sub, nil), proto.CodeInvalidParams)

	if err := peer.call(proto.MethodSwarmUnsubscribe, proto.SwarmUnsubscribeParams{SubscriptionID: sub.SubscriptionID}, nil); err != nil {
		t.Fatal(err)
	}
	requireCode(t, peer.call(proto.MethodSwarmHistory, h, nil), proto.CodeNotFound)
	requireCode(t, peer.call(proto.MethodSwarmUnsubscribe, proto.SwarmUnsubscribeParams{SubscriptionID: sub.SubscriptionID}, nil), proto.CodeNotFound)
}

func TestSwarmBoardRequestValidation(t *testing.T) {
	env, _, brain := agyS38Fixture(t)
	peer := newServePeer(t, env)
	peer.hello(t)
	p := proto.SwarmSubscribeParams{SubscriptionID: "sw_test", Agent: proto.AgentAgy, Path: agyRecordPath(brain, agyS38Add)}
	requireCode(t, peer.call(proto.MethodSwarmSubscribe, p, nil), proto.CodeNotFound)
	p.Path = path.Join(brain, "transcript.jsonl")
	requireCode(t, peer.call(proto.MethodSwarmSubscribe, p, nil), proto.CodeNotFound)
	p.Path = path.Join(brain, "transcript.jsonl") + "/../transcript.jsonl"
	requireCode(t, peer.call(proto.MethodSwarmSubscribe, p, nil), proto.CodeInvalidParams)
	p.Path = "relative.jsonl"
	requireCode(t, peer.call(proto.MethodSwarmSubscribe, p, nil), proto.CodeInvalidParams)
	p.Path = agyRecordPath(brain, agyS38Swarm)
	p.Agent = proto.AgentClaude
	requireCode(t, peer.call(proto.MethodSwarmSubscribe, p, nil), proto.CodeUnsupported)
	for _, limit := range []any{0, -1, 201, nil, "5"} {
		requireCode(t, peer.call(proto.MethodSwarmHistory, map[string]any{"subscriptionId": "sw_test", "before": 2, "limit": limit}, nil), proto.CodeInvalidParams)
	}
	p.Agent = proto.AgentAgy
	for i := range proto.MaxSwarmSubscriptions {
		p.SubscriptionID = fmt.Sprintf("sw_%d", i)
		if err := peer.call(proto.MethodSwarmSubscribe, p, nil); err != nil {
			t.Fatal(err)
		}
	}
	p.SubscriptionID = "sw_extra"
	requireCode(t, peer.call(proto.MethodSwarmSubscribe, p, nil), proto.CodeTooLarge)
}

func TestSwarmBoardAnchorAndLimits(t *testing.T) {
	env, _, brain := agyS38Fixture(t)
	dir := path.Join(agySys(brain, agyS38Swarm), "swarm")
	file := path.Join(dir, "board.jsonl")
	var view swarmBoardPoll
	now := agyS38Time(t, "2026-11-24T13:07:36Z")
	poll := func(wantReset bool, wantPosts, wantMore int) {
		t.Helper()
		reset, from := view.poll(context.Background(), env, dir, true)
		got := swarmBoardEvent("sw_test", view.posts, reset, from)
		if got.Reset != wantReset || len(got.Posts) != wantPosts ||
			(wantReset && (got.More == nil || *got.More != wantMore)) || got.Validate() != nil {
			t.Fatalf("reset=%v posts=%d more=%v", got.Reset, len(got.Posts), got.More)
		}
	}
	one := swarmBoardPostLine(1, "initial")
	two := swarmBoardPostLine(2, "next")
	agyRewriteAt(t, file, one+strings.TrimSuffix(two, "\n"), now)
	poll(true, 1, 0)
	agyAppendFixture(t, file, "\n")
	poll(false, 1, 0)
	// This rewrite is longer and keeps the inode, but changes the last line.
	agyRewriteAt(t, file, one+swarmBoardPostLine(2, "rewritten")+swarmBoardPostLine(3, "added"), now.Add(time.Second))
	poll(true, 3, 0)
	replacement := file + ".tmp"
	agyRewriteAt(t, replacement, one, now)
	if err := os.Rename(replacement, file); err != nil {
		t.Fatal(err)
	}
	poll(true, 1, 0)
	oversized := swarmBoardPostLine(2, strings.Repeat("a", proto.MaxSwarmLineBytes))
	agyAppendFixture(t, file, oversized[:len(oversized)/2])
	view.poll(context.Background(), env, dir, true)
	agyAppendFixture(t, file, oversized[len(oversized)/2:]+two)
	poll(false, 1, 0)
	if view.count != 2 || view.last.Seq != 2 {
		t.Fatalf("oversized line was counted: %d %+v", view.count, view.last)
	}

	var many strings.Builder
	for i := 3; i <= 303; i++ {
		many.WriteString(swarmBoardPostLine(i, "post"))
	}
	agyAppendFixture(t, file, many.String())
	poll(true, 300, 3)

	var wide strings.Builder
	for i := 304; i <= 363; i++ {
		wide.WriteString(swarmBoardPostLine(i, strings.Repeat("x", proto.MaxSwarmPostTextBytes)))
	}
	agyAppendFixture(t, file, wide.String())
	reset, from := view.poll(context.Background(), env, dir, true)
	event := swarmBoardEvent("sw_test", view.posts, reset, from)
	page := swarmBoardPage(view.posts, 364, 200)
	for _, posts := range [][]proto.SwarmPost{event.Posts, page.Posts} {
		data, err := json.Marshal(posts)
		if err != nil || len(data) > proto.MaxSwarmPostsBytes || len(posts) == 60 || posts[len(posts)-1].Seq != 363 {
			t.Fatalf("encoded page length %d, posts %d, error %v", len(data), len(posts), err)
		}
	}
	if !event.Reset || *event.More+len(event.Posts) != 363 || page.More+len(page.Posts) != 363 {
		t.Fatalf("more or reset incorrect: reset=%v, total=%d, history=%d", event.Reset, *event.More+len(event.Posts), page.More+len(page.Posts))
	}
}

func TestSwarmBoardPostTimeAndNormalization(t *testing.T) {
	local := time.FixedZone("test half-hour", -3*60*60-30*60)
	text := strings.Repeat("x", proto.MaxSwarmPostTextBytes-3) + "🔹\n\t"
	post, ok := agyParseBoardPost([]byte(swarmBoardPostLine(1, text)), local)
	if !ok || !post.Truncated || !utf8.ValidString(post.Text) || len(post.Text) != proto.MaxSwarmPostTextBytes-3 ||
		post.Time != "2026-11-24T16:37:36Z" {
		t.Fatalf("normalized post valid=%v time=%q bytes=%d", ok, post.Time, len(post.Text))
	}
	post, ok = agyParseBoardPost([]byte(`{"seq":2,"agent":"x","time":"invalid","kind":"Brief!","text":"a\u0000\n\tb"}`), local)
	if !ok || post.Time != "" || post.Kind != "" || post.Text != "a\n\tb" {
		t.Fatalf("invalid optional fields: %+v valid=%v", post, ok)
	}
	for _, raw := range []string{`[]`, `{"seq":0,"agent":"worker"}`, `{"seq":2,"agent":"w\torker"}`, `{"seq":"3","agent":"worker"}`} {
		if _, ok := agyParseBoardPost([]byte(raw), local); ok {
			t.Errorf("accepted invalid post: %s", raw)
		}
	}
}

func TestSwarmBoardRetentionAndInitialWindow(t *testing.T) {
	env, _, brain := agyS38Fixture(t)
	dir := path.Join(agySys(brain, agyS38Swarm), "swarm")
	file := path.Join(dir, "board.jsonl")
	const prefixLines = 21
	const totalPosts = 310
	var board strings.Builder
	board.WriteString(swarmBoardPostLine(1, "older than the read window"))
	for range prefixLines - 2 {
		board.WriteString("skipped\n")
	}
	board.WriteString(strings.Repeat("x", 20<<20) + "\n")
	for i := 2; i <= totalPosts; i++ {
		board.WriteString(swarmBoardPostLine(i, strings.Repeat("x", proto.MaxSwarmPostTextBytes)))
	}
	writeTestFile(t, file, board.String())
	var view swarmBoardPoll
	reset, from := view.poll(context.Background(), env, dir, true)
	if !reset || from != 0 || view.count != totalPosts-1 {
		t.Fatalf("subscription parse count=%d, want %d", view.count, totalPosts-1)
	}
	var summary agyBoard
	summary.poll(context.Background(), env, file, true, true, func() {}, func(proto.SwarmPost) {})
	if summary.count != prefixLines+totalPosts-1 || summary.last.Seq != totalPosts {
		t.Fatalf("snapshot physical prefix count=%d, last=%d", summary.count, summary.last.Seq)
	}
	var retained []proto.SwarmPost
	for _, post := range view.posts {
		retained = append(retained, post.SwarmPost)
	}
	encoded, _ := json.Marshal(retained)
	if len(encoded) > swarmRetainedBytes || len(encoded)+view.posts[0].bytes+1 <= swarmRetainedBytes ||
		view.posts[len(view.posts)-1].Seq != totalPosts {
		t.Fatalf("retention bytes=%d, posts=%d", len(encoded), len(view.posts))
	}
	head := view.posts[0].Seq
	event := swarmBoardEvent("sw_test", view.posts, reset, from)
	if !event.Reset || *event.More+len(event.Posts) != len(view.posts) {
		t.Fatalf("reset advertises evicted posts: reset=%v more=%v", event.Reset, event.More)
	}
	if page := swarmBoardPage(view.posts, head, 200); len(page.Posts) != 0 || page.More != 0 {
		t.Fatalf("history advertised evicted posts: %+v", page)
	}
	agyAppendFixture(t, file, swarmBoardPostLine(totalPosts+1, strings.Repeat("x", proto.MaxSwarmPostTextBytes)))
	reset, from = view.poll(context.Background(), env, dir, true)
	delta := swarmBoardEvent("sw_test", view.posts, reset, from)
	if delta.Reset || len(delta.Posts) != 1 || delta.Posts[0].Seq != totalPosts+1 || view.posts[0].Seq <= head {
		t.Fatalf("retention after append failed: reset=%v posts=%d", delta.Reset, len(delta.Posts))
	}
}

func TestSwarmBoardMainPrefixWithoutCompleteLine(t *testing.T) {
	env, _, brain := agyS38Fixture(t)
	record := agyRecordPath(brain, agyS38Swarm)
	writeTestFile(t, record, `{"step_index":0,"source":"USER_EXPLICIT","type":"USER_INPUT","content":"`)
	var head swarmBoardRecord
	if err := head.refresh(env, record); err != nil || !head.main {
		t.Fatalf("main record prefix was rejected: %v", err)
	}
	writeTestFile(t, record, `{"step_index":0,"source":"SYSTEM","type":"SYSTEM_MESSAGE","content":"`)
	if err := head.refresh(env, record); err == nil || head.main {
		t.Fatal("subagent record prefix was accepted as main")
	}
}
