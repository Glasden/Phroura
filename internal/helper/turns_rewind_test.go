//go:build linux

package helper

import (
	"fmt"
	"reflect"
	"strings"
	"testing"

	"phroura/internal/proto"
)

func turnsAgyTestState(t *testing.T, content string) (*serveState, string) {
	t.Helper()
	name := agyTranscript(t.TempDir(), agyTestID)
	writeTestFile(t, name, content)
	s := &serveState{cli: &cli{env: testMethodEnv(t)}}
	s.turns.snapshot = turnsTestSnapshot(name, proto.StateRunning, "%3")
	s.turns.snapshot.Sessions[0].Windows[0].Panes[0].Agent.Kind = proto.AgentAgy
	return s, name
}

func turnsAgyAssert(t *testing.T, s *serveState, want ...proto.Turn) {
	t.Helper()
	panes := s.turnsSnapshot(t.Context(), true)
	if len(panes) != 1 || !reflect.DeepEqual(panes[0].Turns, want) {
		t.Fatalf("panes = %+v, want turns %+v", panes, want)
	}
}

func TestTurnsAgyRewind(t *testing.T) {
	writeTurn := func(step int, prompt, file, counts, reply string) string {
		call := fmt.Sprintf(`{"name":"write_file","args":{"Path":%q}}`, file)
		return agyRewindUser(step, prompt) +
			agyTurnTestPlanner(step+1, call).text +
			agyTurnTestResult(step+2, "DONE", counts).text +
			agyRewindReply(step+3, reply)
	}
	kept := writeTurn(0, "first", "/workspace/first.go", "Updated (+2/-1 lines)", "first reply")
	old := writeTurn(4, "discarded", "/workspace/old.go", "Updated (+9/-3 lines)", "discarded reply")
	newTurn := writeTurn(4, "replacement", "/workspace/new.go", "Updated (+4/-2 lines)", "replacement reply")
	wantKept := proto.Turn{Origin: "user", Prompt: "first", End: "done", Reply: "first reply", Steps: 1, Files: 1, Added: 2, Removed: 1}
	wantOld := proto.Turn{Origin: "user", Prompt: "discarded", End: "done", Reply: "discarded reply", Steps: 1, Files: 1, Added: 9, Removed: 3}
	wantNew := proto.Turn{Origin: "user", Prompt: "replacement", End: "done", Reply: "replacement reply", Steps: 1, Files: 1, Added: 4, Removed: 2}

	t.Run("initial", func(t *testing.T) {
		content := kept + old
		for step := 8; step < 8+turnsKeep; step++ {
			content += agyRewindUser(step, "discarded")
		}
		s, _ := turnsAgyTestState(t, content+newTurn)
		turnsAgyAssert(t, s, wantKept, wantNew)
	})

	t.Run("append", func(t *testing.T) {
		s, name := turnsAgyTestState(t, kept+old)
		turnsAgyAssert(t, s, wantKept, wantOld)
		key := proto.AgentAgy + "\x00" + name
		identity := s.turns.records[key].identity

		rewind, suffix, _ := strings.Cut(newTurn, "\n")
		chatAppend(t, name, rewind)
		turnsAgyAssert(t, s, wantKept, wantOld)
		chatAppend(t, name, "\n"+suffix+agyRewindUser(8, "following"))
		turnsAgyAssert(t, s, wantKept, wantNew, proto.Turn{Origin: "user", Prompt: "following"})
		if s.turns.records[key].identity != identity {
			t.Fatal("rewind changed the file identity")
		}

		// The turn appended in the previous batch must also be indexed.
		chatAppend(t, name, agyRewindUser(8, "next"))
		turnsAgyAssert(t, s, wantKept, wantNew, proto.Turn{Origin: "user", Prompt: "next"})
	})
}

func TestTurnsAgyRewindLatePlanner(t *testing.T) {
	s, name := turnsAgyTestState(t, agyRewindUser(0, "first")+agyRewindReply(5, "reply"))
	wantFirst := proto.Turn{Origin: "user", Prompt: "first", End: "done", Reply: "reply"}
	turnsAgyAssert(t, s, wantFirst)

	late := agyTurnTestPlanner(4, `{"name":"read_file","args":{"Path":"/workspace/first.go"}}`).text
	chatAppend(t, name, late+agyRewindUser(6, "next"))
	wantFirst.Steps = 1
	turnsAgyAssert(t, s, wantFirst, proto.Turn{Origin: "user", Prompt: "next"})
}

func TestTurnsAgyRewindScanLimit(t *testing.T) {
	kept := agyRewindUser(0, "before the limit")
	old := agyRewindUser(1, "discarded") + agyRewindReply(2, strings.Repeat("x", int(turnsScanBytes)))
	s, _ := turnsAgyTestState(t, kept+old+agyRewindUser(1, "replacement"))
	turnsAgyAssert(t, s, proto.Turn{Origin: "user", Prompt: "replacement"})
}

func TestTurnsAgyRewindCompletedFragment(t *testing.T) {
	first := agyRewindUser(0, "first")
	old := agyRewindReply(1, "discarded")
	rewind := agyRewindUser(1, strings.Repeat("x", int(turnsScanBytes)))
	s, name := turnsAgyTestState(t, first+old+strings.TrimSuffix(rewind, "\n"))
	turnsAgyAssert(t, s, proto.Turn{Partial: true})

	chatAppend(t, name, "\n"+`{"type":"PLANNER_RESPONSE","content":"new reply"}`+"\n")
	turnsAgyAssert(t, s, proto.Turn{Partial: true, End: "done", Reply: "new reply"})
	index := s.turns.records[proto.AgentAgy+"\x00"+name].rewind
	if index.invalid.valid(int64(len(first))) {
		t.Fatal("completing the fragment did not invalidate the old reply")
	}
}
