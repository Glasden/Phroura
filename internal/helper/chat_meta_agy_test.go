//go:build linux

package helper

import (
	"encoding/json"
	"os"
	"path"
	"strings"
	"testing"
	"time"

	"phroura/internal/proto"
)

func TestChatMetaAgyPaneAndWorkspace(t *testing.T) {
	config, workspace, paneCWD := t.TempDir(), t.TempDir(), t.TempDir()
	record := agyTranscript(config, agyTestID)
	writeTestFile(t, record, agyRewindUser(0, "first"))
	writeTestFile(t, path.Join(config, "antigravity-cli/cache/conversation_metadata.json"),
		agyTestMetadata(t, agyTestID, "file://"+workspace, "", ""))
	writeTestFile(t, path.Join(paneCWD, ".git/HEAD"), "ref: refs/heads/pane\n")
	// An empty inner .git directory must not hide the ancestor's repository.
	project := path.Join(workspace, "project")
	if err := os.MkdirAll(path.Join(project, ".git"), 0o700); err != nil {
		t.Fatal(err)
	}
	writeTestFile(t, path.Join(workspace, ".git/HEAD"), "ref: refs/heads/index\n")
	writeTestFile(t, path.Join(config, "antigravity-cli/cache/last_conversations.json"),
		sessionJSON(t, map[string]string{project: agyTestID}))
	f := newAgyActionFixture(t)
	writeTestFile(t, f.interrupt, "100 0 0\n")
	proc := f.s.cli.env.ProcRoot
	procCWD := path.Join(proc, "200/cwd")
	if err := os.Remove(procCWD); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(paneCWD, procCWD); err != nil {
		t.Fatal(err)
	}
	agyFakePresence(t, proc, path.Join(config, "antigravity-cli/presence", agyTestID+".lock"))
	file, err := os.Open(record)
	if err != nil {
		t.Fatal(err)
	}
	defer file.Close()
	read := (agyAgent{}).ChatServeMeta(record, file)
	check := func(session string, want proto.ChatMeta) {
		t.Helper()
		if got := read(t.Context(), f.s, session); got == nil || *got != want {
			t.Fatalf("meta = %+v, want %+v", got, want)
		}
	}
	check("ph-test-1", proto.ChatMeta{CWD: paneCWD, Branch: "pane"})
	check("", proto.ChatMeta{CWD: workspace, Branch: "index"})

	// The correct process must also own the foreground process group.
	writeChatReadyProcs(t, proc, []chatReadyProc{{100, 1, 100, 100, "bash", nil}})
	check("ph-test-1", proto.ChatMeta{CWD: workspace, Branch: "index"})
	writeChatReadyProcs(t, proc, []chatReadyProc{{100, 1, 100, 200, "bash", nil}})
	if err := os.Remove(path.Join(proc, "200/fd/7")); err != nil {
		t.Fatal(err)
	}
	agyFakePresence(t, proc, path.Join(t.TempDir(), "antigravity-cli/presence", agyTestID+".lock"))
	check("ph-test-1", proto.ChatMeta{CWD: workspace, Branch: "index"})
	if err := os.Remove(path.Join(config, "antigravity-cli/cache/conversation_metadata.json")); err != nil {
		t.Fatal(err)
	}
	check("ph-test-1", proto.ChatMeta{CWD: project, Branch: "index"})
}

func TestChatMetaAgyWorktreeAndChild(t *testing.T) {
	for _, tc := range []struct {
		name, head, want string
		child            bool
	}{
		{name: "worktree", head: "ref: refs/heads/feature/topic\n", want: "feature/topic"},
		{name: "detached SHA-1", head: strings.Repeat("a0", 20), want: "HEAD"},
		{name: "detached SHA-256", head: strings.Repeat("B0", 32) + "\n", want: "HEAD"},
		{name: "no repository"},
		{name: "unsupported ref", head: "ref: refs/remotes/origin/main\n"},
		{name: "oversized file", head: "ref: refs/heads/main\n" + strings.Repeat(" ", chatGitFileLimit)},
		{name: "invalid branch", head: "ref: refs/heads/bad\x00branch\n"},
		{name: "child", head: "ref: refs/heads/ignored\n", child: true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			config, project := t.TempDir(), t.TempDir()
			record := agyTranscript(config, agyTestID)
			line := agyRewindUser(0, "first")
			if tc.child {
				line = `{"step_index":0,"source":"SYSTEM","type":"SYSTEM_MESSAGE"}` + "\n" + line
			}
			writeTestFile(t, record, line)
			writeTestFile(t, path.Join(config, "antigravity-cli/history.jsonl"),
				sessionJSON(t, map[string]string{"conversationId": agyTestID, "workspace": project}))
			if tc.head != "" {
				writeTestFile(t, path.Join(project, ".git"), "gitdir: .common/worktrees/current\n")
				writeTestFile(t, path.Join(project, ".common/worktrees/current/HEAD"), tc.head)
			}
			peer := newServePeer(t, testMethodEnv(t))
			peer.hello(t)
			sub := proto.ChatSubscribeParams{SubscriptionID: "cs_meta", Agent: proto.AgentAgy, Path: record}
			if err := peer.call(proto.MethodChatSubscribe, sub, nil); err != nil {
				t.Fatal(err)
			}
			reset := chatEvent(t, peer)
			if !reset.Reset || reset.File == "" {
				t.Fatal(reset)
			}
			if tc.child || tc.name == "invalid branch" {
				if reset.Meta != nil {
					t.Fatal("unexpected metadata", reset.Meta)
				}
			} else if want := (proto.ChatMeta{CWD: project, Branch: tc.want}); reset.Meta == nil || *reset.Meta != want {
				t.Fatalf("meta = %+v, want %+v", reset.Meta, want)
			}
		})
	}
}

func TestChatMetaAgyUpdatesAndRewind(t *testing.T) {
	config, project := t.TempDir(), t.TempDir()
	record := agyTranscript(config, agyTestID)
	writeTestFile(t, record, agyRewindUser(0, "first")+agyRewindUser(1, "old"))
	writeTestFile(t, path.Join(config, "antigravity-cli/cache/last_conversations.json"),
		sessionJSON(t, map[string]string{project: agyTestID}))
	head := path.Join(project, ".git/HEAD")
	writeTestFile(t, head, "ref: refs/heads/main\n")
	info, err := os.Stat(head)
	if err != nil {
		t.Fatal(err)
	}
	f := newAgyActionFixture(t)
	peer := chatQueueTestPeer(t, f.s)
	peer.hello(t)
	sub := proto.ChatSubscribeParams{SubscriptionID: "cs_meta", Agent: proto.AgentAgy, Path: record, Session: "ph-test-1"}
	if err := peer.call(proto.MethodChatSubscribe, sub, nil); err != nil {
		t.Fatal(err)
	}
	reset := chatEvent(t, peer)
	assertChatQueue(t, reset, false)
	if reset.Meta == nil || reset.Meta.Branch != "main" {
		t.Fatal(reset)
	}
	writeTestFile(t, head+".new", "ref: refs/heads/next\n")
	if err := os.Chtimes(head+".new", info.ModTime(), info.ModTime()); err != nil {
		t.Fatal(err)
	}
	if err := os.Rename(head+".new", head); err != nil {
		t.Fatal(err)
	}
	var updated proto.ChatRowsParams
	// A poll racing the rename can see no branch first (§6.13): the next has it.
	for i := 0; i < 3 && (i == 0 || updated.Meta != nil && updated.Meta.Branch == ""); i++ {
		select {
		case notification := <-peer.notifications:
			if notification.method != proto.NotifyChatRows {
				t.Fatal("unexpected notification", notification.method)
			}
			updated = proto.ChatRowsParams{}
			if err := json.Unmarshal(notification.raw, &updated); err != nil {
				t.Fatal(err)
			}
		case <-time.After(chatMetaInterval + chatPoll):
			t.Fatal("HEAD change did not emit metadata within the polling interval")
		}
	}
	if updated.Reset || updated.Start != reset.End || updated.End != reset.End ||
		len(updated.Rows) != 0 || updated.Meta == nil || updated.Meta.Branch != "next" {
		t.Fatal(updated)
	}
	// Atomically, as git does: a poll between a truncate and a write would see
	// no branch.
	writeTestFile(t, head+".new", "ref: refs/heads/at-rewind\n")
	if err := os.Rename(head+".new", head); err != nil {
		t.Fatal(err)
	}
	chatAppend(t, record, agyRewindUser(1, "replacement"))
	rewound := chatEvent(t, peer)
	for i := 0; i < 3 && !rewound.Reset && len(rewound.Rows) == 0 && rewound.Meta != nil; i++ {
		// The poll can see HEAD as it changes before the rewind line comes: the
		// reset then carries it again, recomputed.
		rewound = chatEvent(t, peer)
	}
	assertChatQueue(t, rewound, false)
	if !rewound.Reset || rewound.File != reset.File || rewound.Meta == nil || rewound.Meta.Branch != "at-rewind" {
		t.Fatal(rewound)
	}
	assertAgyRewindTexts(t, rewound.Rows, "first", "replacement")
	chatAppend(t, record, agyRewindReply(2, "continues"))
	if continued := chatEvent(t, peer); continued.Meta != nil {
		t.Fatal("unchanged metadata sent again", continued)
	}
}
