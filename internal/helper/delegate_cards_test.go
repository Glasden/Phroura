package helper

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"path"
	"reflect"
	"strings"
	"testing"
	"time"
	"unicode/utf8"

	"phroura/internal/delegation"
	"phroura/internal/proto"
)

func delegateCardsRead(t *testing.T, env Env, id, name string) []byte {
	t.Helper()
	root, err := spawnDirectory(env, id)
	if err != nil {
		t.Fatal(err)
	}
	defer root.Close()
	data, err := spawnRead(root, name, 16<<20)
	if err != nil {
		t.Fatal(err)
	}
	info, err := root.Lstat(name)
	if err != nil || info.Mode().Perm() != 0600 {
		t.Fatalf("mode: %v %v", info, err)
	}
	return data
}
func delegateCardsStoredResult(t *testing.T, env Env, printed proto.DelegationEnvelope) {
	t.Helper()
	raw := delegateCardsRead(t, env, printed.ID, "result.json")
	var stored map[string]json.RawMessage
	if json.Unmarshal(raw, &stored) != nil {
		t.Fatal("bad stored JSON")
	}
	if _, ok := stored["next"]; ok {
		t.Fatal("stored next")
	}
	printed.Claim.Reply = ""
	data, _ := json.Marshal(printed)
	var want map[string]json.RawMessage
	_ = json.Unmarshal(data, &want)
	delete(want, "next")
	if !reflect.DeepEqual(stored, want) {
		t.Fatal("stored envelope differs from printed envelope")
	}
}
func TestDelegateCardsLaunchSendAwaitFiles(t *testing.T) {
	delegateCLIFast(t)
	e := delegationCallerEnv(t, delegateCLIEnv(t), "conversation", "launch-task")
	metas := []proto.SpawnMeta{}
	term := newFakeTerminal(t, fakeOpts{handle: func(_ context.Context, req *proto.Request, _ *proto.Conn) (any, error) {
		if req.Method == proto.MethodAgentPresets {
			return delegateCLIPresets(), nil
		}
		var p proto.AgentSpawnParams
		if req.Decode(&p) != nil {
			t.Error("bad spawn")
		}
		child := p.Children[0]
		m := delegateCLIMeta(e, 800+child.Round, child.Name)
		m.Round, m.Prev, m.Checks, m.MsgKey = child.Round, child.Prev, child.Checks, child.MsgKey
		if child.Round == 2 && !strings.Contains(child.Prompt, "A new.txt") {
			t.Error("send --changes missing measured changes")
		}
		if strings.Contains(child.Prompt, "preset:") {
			t.Error("header in child prompt")
		}
		delegateCLIWriteMeta(t, e, m, "STATUS: done\nRound delivered.\n\nFull reply.")
		metas = append(metas, m)
		return proto.AgentSpawnResult{Wait: proto.WaitBackground, Children: []proto.SpawnedChild{{ID: m.ID, Name: m.Name, Session: m.Session, Mode: m.Mode}}}, nil
	}})
	e = delegateCLITerminalEnv(e, term)
	body := "# task\nKeep this body verbatim.\n"
	file := delegateCLIBrief(t, e, "first.md", "preset: impl\nname: task\ncheck: printf verified\n---\n\n"+body)
	code, out, stderr := runCLI(t, e, "delegate", file, "--json", "--timeout", "0")
	if code != 0 {
		t.Fatalf("code %d: %s", code, stderr)
	}
	results := delegateCLIResult(t, out)
	if len(metas) != 1 || len(results.Results) != 1 {
		t.Fatal("missing launched round")
	}
	first := metas[0]
	var receipt delegateReceipt
	if json.Unmarshal(delegateCardsRead(t, e, first.ID, delegateReceiptFile), &receipt) != nil || receipt.Caller == nil ||
		(delegation.Caller{Conversation: receipt.Caller.Conversation, Task: receipt.Caller.Task}) != (delegation.Caller{Conversation: "conversation", Task: "launch-task"}) {
		t.Fatal(receipt)
	}
	// When the command started, which places the round where the record never names
	// its task (ADR-0052).
	if at, err := time.Parse(time.RFC3339Nano, receipt.Caller.At); err != nil || at.Location() != time.UTC {
		t.Fatalf("caller's time %q", receipt.Caller.At)
	}
	if got := string(delegateCardsRead(t, e, first.ID, "brief.md")); got != body {
		t.Fatal("brief differs from body")
	}
	if got := delegation.ReadCaller(delegateCardsRead(t, e, first.ID, proto.SpawnAnnouncedFile)); got != *receipt.Caller {
		t.Fatal(got)
	}
	delegateCardsStoredResult(t, e, results.Results[0])
	fd := path.Join(e.ProcRoot, "self/fd/1")
	if err := os.Remove(fd); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink("/tmp/tasks/send-task.output", fd); err != nil {
		t.Fatal(err)
	}
	// A read-only fake git supplies an unborn worktree with one new file;
	// this tests --changes without running any git write operation.
	gitTool := path.Join(t.TempDir(), "git")
	script := `#!/bin/sh
while [ "$#" -gt 0 ]; do
 case "$1" in
 -C) shift; work=$1 ;;
 config) exit 1 ;;
 rev-parse)
  shift
  case "$1" in
  --show-toplevel) printf '%s\n' "$work"; exit 0 ;;
  --show-object-format) printf 'sha1\n'; exit 0 ;;
  --verify) exit 1 ;;
  esac ;;
 symbolic-ref) printf 'main\n'; exit 0 ;;
 status) printf '? new.txt\000'; exit 0 ;;
 esac
 shift
done
exit 0
`
	if err := os.WriteFile(gitTool, []byte(script), 0700); err != nil {
		t.Fatal(err)
	}
	e.LookPath = func(name string) (string, error) {
		if name == "git" {
			return gitTool, nil
		}
		return "", os.ErrNotExist
	}
	if err := os.WriteFile(path.Join(e.getwd(), "new.txt"), []byte("new\n"), 0600); err != nil {
		t.Fatal(err)
	}
	firstRoot, err := spawnDirectory(e, first.ID)
	if err != nil {
		t.Fatal(err)
	}
	if err := spawnWriteJSON(firstRoot, proto.SpawnEndFile, proto.FactsSnapshot{At: e.now().Format(time.RFC3339Nano), Root: e.getwd(), Format: "sha1", Dirty: map[string]string{}}); err != nil {
		t.Fatal(err)
	}
	firstRoot.Close()
	sendBody := "Follow up.\n"
	sendFile := delegateCLIBrief(t, e, "followup.md", sendBody)
	code, out, stderr = runCLI(t, e, "send", "task", sendFile, "--changes", "--json", "--timeout", "0")
	if code != 0 {
		t.Fatalf("send code %d: %s", code, stderr)
	}
	results = delegateCLIResult(t, out)
	if len(metas) != 2 || len(results.Results) != 1 {
		t.Fatal("missing send round")
	}
	second := metas[1]
	if got := string(delegateCardsRead(t, e, second.ID, "brief.md")); got != sendBody || strings.Contains(got, "[phroura]") {
		t.Fatal("send brief differs")
	}
	if json.Unmarshal(delegateCardsRead(t, e, second.ID, delegateReceiptFile), &receipt) != nil || receipt.Caller == nil || receipt.Caller.Task != "send-task" {
		t.Fatal(receipt)
	}
	delegateCardsStoredResult(t, e, results.Results[0])
	// Explicit await rechecks and replaces the saved envelope, but never rewrites
	// the first reporter's caller (including a legacy empty announced marker).
	root, err := spawnDirectory(e, second.ID)
	if err != nil {
		t.Fatal(err)
	}
	if err := spawnAtomic(root, proto.SpawnAnnouncedFile, nil); err != nil {
		t.Fatal(err)
	}
	if err := spawnAtomic(root, "result.json", []byte(`{"stale":true}`)); err != nil {
		t.Fatal(err)
	}
	root.Close()
	code, out, stderr = runCLI(t, e, "await", "task", "--recheck", "--json", "--timeout", "0")
	if code != 0 {
		t.Fatalf("await code %d: %s", code, stderr)
	}
	results = delegateCLIResult(t, out)
	if len(results.Results) != 1 || len(results.Results[0].Facts.Checks) != 1 || !strings.Contains(results.Results[0].Facts.Checks[0].Tail, "verified") {
		t.Fatal("missing fresh checks")
	}
	delegateCardsStoredResult(t, e, results.Results[0])
	if data := delegateCardsRead(t, e, second.ID, proto.SpawnAnnouncedFile); len(data) != 0 || delegation.ReadCaller(data) != (delegation.Caller{}) {
		t.Fatal("legacy announced changed")
	}
}
func TestDelegateCardsOptionalWrites(t *testing.T) {
	e := delegateCLIEnv(t)
	m := delegateCLIMeta(e, 850, "task")
	delegateCLIWriteMeta(t, e, m, "")
	c := &cli{env: e}
	c.saveDelegateReceipt(m, proto.WaitPoll, c.delegationCaller())
	var fields map[string]json.RawMessage
	_ = json.Unmarshal(delegateCardsRead(t, e, m.ID, delegateReceiptFile), &fields)
	if _, exists := fields["caller"]; exists {
		t.Fatal("unknown caller present")
	}
	body := strings.Repeat("界", 30000)
	c.saveDelegateBrief(m, body)
	got := string(delegateCardsRead(t, e, m.ID, "brief.md"))
	if !utf8.ValidString(got) || len(got) > 64<<10 || !strings.HasPrefix(body, got) {
		t.Fatal("invalid brief truncation")
	}
	c.saveDelegateBrief(m, "replaced")
	if string(delegateCardsRead(t, e, m.ID, "brief.md")) != got {
		t.Fatal("brief was overwritten")
	}
	// The rendered prompt can contain measured changes and harness instructions;
	// only the separately retained parent body is published.

	env := delegateBasicEnvelope(m)
	env.Claim.Reply = "full reply"
	env.Next = []string{"next"}
	env.Verdict = proto.VerdictClaimed
	c.saveDelegateResult(env)
	delegateCardsStoredResult(t, e, env)
	root, err := spawnDirectory(e, m.ID)
	if err != nil {
		t.Fatal(err)
	}
	defer root.Close()
	if err := root.Remove("result.json"); err != nil {
		t.Fatal(err)
	}
	if err := root.Mkdir("result.json", 0700); err != nil {
		t.Fatal(err)
	}
	c.saveDelegateResult(env) // optional display-file failure is silent
	missing := m
	missing.ID = "sp_ffffffffffffffff"
	c.saveDelegateBrief(missing, "body")
	c.saveDelegateResult(delegateBasicEnvelope(missing))
}

func TestDelegateCardsTokenRedaction(t *testing.T) {
	delegateCLIFast(t)
	e := delegateCLIEnv(t)
	term := newFakeTerminal(t, fakeOpts{})
	e = delegateCLITerminalEnv(e, term)
	m := delegateCLIMeta(e, 1500, "task")
	m.Checks = []string{"printf '" + term.token + "'"}
	chatDelegationWrite(t, e, m, delegation.Caller{Conversation: "parent"}, delegation.Caller{}, "STATUS: done\nSummary "+term.token+".")
	code, out, stderr := runCLI(t, e, "await", "task", "--json", "--timeout", "0")
	if code != 0 || strings.Contains(out+stderr, term.token) {
		t.Fatal("token leaked from CLI")
	}
	stored := delegateCardsRead(t, e, m.ID, "result.json")
	if strings.Contains(string(stored), term.token) || !strings.Contains(string(stored), "[redacted]") {
		t.Fatal("saved envelope was not redacted as printed")
	}
	snapshot := readChatDelegations(e, "parent", &chatDelegationsCache{})
	data, _ := json.Marshal(snapshot)
	if !snapshot.Valid() || strings.Contains(string(data), term.token) || !strings.Contains(string(data), "[redacted]") {
		t.Fatal("token leaked from snapshot")
	}
}

func TestDelegateCardsBriefRedactsBeforeTruncation(t *testing.T) {
	for _, captured := range []bool{false, true} {
		t.Run(fmt.Sprintf("capture=%t", captured), func(t *testing.T) {
			e := delegateCLIEnv(t)
			term := newFakeTerminal(t, fakeOpts{})
			e = delegateCLITerminalEnv(e, term)
			m := delegateCLIMeta(e, 1800, "brief")
			delegateCLIWriteMeta(t, e, m, "")
			c := &cli{env: e}
			prefix := ""
			token := term.token
			if captured {
				// The token captured at command start may differ from the current one.
				token = "captured-channel-token"
				prefix = term.token + "\n"
				c.stdout = &delegateOutputCapture{env: e, tokens: []string{token}}
			}
			// The final token crosses the byte limit before redaction. Redact first
			// so none of its prefix survives the rune-boundary cut.
			body := prefix + strings.Repeat("界", ((64<<10)-len(prefix))/3-4) + token + strings.Repeat("界", 100)
			want := chatCut(redactCommandOutput(body, token, term.token), 64<<10)
			c.saveDelegateBrief(m, body)
			got := string(delegateCardsRead(t, e, m.ID, "brief.md"))
			if strings.Contains(got, token) || strings.Contains(got, term.token) || got != want || !utf8.ValidString(got) || len(got) > 64<<10 {
				t.Fatal("brief was not redacted before truncation")
			}
		})
	}
}
