package chana

import (
	"slices"
	"testing"
	"time"

	"phroura/internal/proto"
)

const (
	prevSpawn   = "sp_00112233445566aa"
	prevSession = "ph-work-2"
	prevCreated = "2026-11-04T09:30:00Z"
)

// delegationSnapshot is spawnSnapshot with the previous round of the caller's
// delegation "auth" still alive and running.
func delegationSnapshot(name, parent string, claude bool) proto.TmuxSnapshot {
	snap := spawnSnapshot()
	if claude {
		snap.Sessions[0].Windows[0].Panes[0].Agent = &proto.PaneAgent{Kind: proto.AgentClaude}
	}
	snap.Sessions = append(snap.Sessions, proto.TmuxSession{Name: prevSession, ID: "$5", Created: prevCreated, Path: "/srv/work",
		Spawn: &proto.TmuxSpawn{ID: prevSpawn, Parent: parent, Name: name, State: proto.SpawnStateRunning, Round: 1}})
	return snap
}

func sendParams() proto.AgentSpawnParams {
	p := spawnParams(1)
	c := &p.Children[0]
	c.Name, c.Round, c.Prev, c.Resume = "auth", 2, prevSpawn, "01234567-abcd"
	c.MsgKey = "0123456789abcdef0123456789abcdef"
	c.Writes = []string{"internal/auth/**"}
	c.Checks = []string{"go test ./internal/auth/"}
	return p
}

// TestSendLevelsAndFloors: the next round of a delegation reaches the server
// with what the server needs to close the previous one and record the round;
// prev must be the caller's own delegation of that name; a user who typed into
// the previous session lately sees a card even under auto (§5.3).
func TestSendLevelsAndFloors(t *testing.T) {
	harness := func(t *testing.T, snap proto.TmuxSnapshot, tweak func(*fakeSpawner)) (*harness, <-chan PendingRequest, *fakeSpawner) {
		return spawnHarness(t, func(a *Channel, f *fakeSpawner) {
			a.opts.Policy.SetLevel(proto.MethodAgentSpawn, Auto)
			f.presets[0].Fp, f.presets[0].Model, f.presets[0].Effort = "0123456789abcdef", "gpt-6.1", "high"
			f.presets[0].DelegateCommand, f.presets[0].DelegateResume = "local-command --no-ask", "local-resume --no-ask {id}"
			f.settings.MaxRunning = 1
			a.opts.SpawnState.Update(snap)
			if tweak != nil {
				tweak(f)
			}
		})
	}

	t.Run("auto continues", func(t *testing.T) {
		h, cards, f := harness(t, delegationSnapshot("auth", "$3", false), nil)
		c := h.helloed(t)
		var result proto.AgentSpawnResult
		if err := call(t, c, proto.MethodAgentSpawn, sendParams(), &result); err != nil {
			t.Fatal(err)
		}
		if len(cards) != 0 {
			t.Fatal("auto continuation opened a card")
		}
		launches := f.launches()
		if len(launches) != 1 {
			t.Fatalf("launches = %d", len(launches))
		}
		l := launches[0]
		if l.Name != "auth" || l.Round != 2 || l.Prev != prevSpawn || l.MsgKey != "0123456789abcdef0123456789abcdef" ||
			!slices.Equal(l.Writes, []string{"internal/auth/**"}) || !slices.Equal(l.Checks, []string{"go test ./internal/auth/"}) ||
			l.PresetFp != "0123456789abcdef" || l.Model != "gpt-6.1" || l.Effort != "high" {
			t.Fatalf("launch %+v", l)
		}
		if l.Replace == nil || l.Replace.TmuxID != "$5" || l.Replace.Created != prevCreated {
			t.Fatalf("replace = %+v", l.Replace)
		}
		if l.Input != "local-resume --no-ask 01234567-abcd" {
			t.Fatalf("round 2 input = %q, want the delegation's resume line", l.Input)
		}
		if len(result.Children) != 1 || result.Children[0].PresetFp != "0123456789abcdef" || result.Children[0].Model != "gpt-6.1" || result.Children[0].Effort != "high" {
			t.Fatalf("result %+v", result)
		}
		if result.Wait != proto.WaitPoll {
			t.Fatalf("wait = %q for a caller of unknown kind", result.Wait)
		}
	})

	t.Run("round 1 and spawn", func(t *testing.T) {
		h, _, f := harness(t, spawnSnapshot(), func(f *fakeSpawner) { f.settings.MaxRunning = 0 })
		c := h.helloed(t)
		p := spawnParams(1)
		p.Children[0].Name, p.Children[0].Round = "auth", 1
		if err := call(t, c, proto.MethodAgentSpawn, p, nil); err != nil {
			t.Fatal(err)
		}
		p.Children[0].Name, p.Children[0].Round = "plain", 0
		if err := call(t, c, proto.MethodAgentSpawn, p, nil); err != nil {
			t.Fatal(err)
		}
		if l := f.launches(); len(l) != 2 || l[0].Input != "local-command --no-ask" || l[0].Round != 1 || l[1].Input != "local-command" || l[1].Round != 0 {
			t.Fatalf("launches %+v", l)
		}
	})

	t.Run("claude waits in the background", func(t *testing.T) {
		h, _, _ := harness(t, delegationSnapshot("auth", "$3", true), nil)
		var result proto.AgentSpawnResult
		if err := call(t, h.helloed(t), proto.MethodAgentSpawn, sendParams(), &result); err != nil {
			t.Fatal(err)
		}
		if result.Wait != proto.WaitBackground {
			t.Fatalf("wait = %q", result.Wait)
		}
	})

	t.Run("recent input asks", func(t *testing.T) {
		h, cards, f := harness(t, delegationSnapshot("auth", "$3", false), func(f *fakeSpawner) {
			f.inputs = map[string]time.Time{prevSession: time.Now().Add(-30 * time.Second)}
		})
		c := h.helloed(t)
		var pending proto.PendingResult
		if err := call(t, c, proto.MethodAgentSpawn, sendParams(), &pending); err != nil {
			t.Fatal(err)
		}
		if !pending.Pending {
			t.Fatal("recent input did not raise auto to confirm")
		}
		r := receiveCard(t, cards)
		if len(r.Spawn) != 1 || !r.Spawn[0].RecentInput || r.Spawn[0].PrevSession != prevSession || r.Spawn[0].Round != 2 {
			t.Fatalf("card rows %+v", r.Spawn)
		}
		if len(f.launches()) != 0 {
			t.Fatal("launched before approval")
		}
		if !r.Decide(Allow) {
			t.Fatal("decision rejected")
		}
		waitSpawn(t, c, r.ID)
		if l := f.launches(); len(l) != 1 || l[0].Replace == nil {
			t.Fatal("approved continuation did not replace the previous session")
		}
	})

	t.Run("old input does not ask", func(t *testing.T) {
		h, cards, f := harness(t, delegationSnapshot("auth", "$3", false), func(f *fakeSpawner) {
			f.inputs = map[string]time.Time{prevSession: time.Now().Add(-3 * time.Minute), "ph-test-1": time.Now()}
		})
		if err := call(t, h.helloed(t), proto.MethodAgentSpawn, sendParams(), nil); err != nil {
			t.Fatal(err)
		}
		if len(cards) != 0 || len(f.launches()) != 1 {
			t.Fatal("input elsewhere or long ago raised the level")
		}
	})

	for _, tc := range []struct{ name, child, parent string }{
		{"other name", "billing", "$3"},
		{"other parent", "auth", "$9"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			h, cards, f := harness(t, delegationSnapshot(tc.child, tc.parent, false), nil)
			wantCode(t, call(t, h.helloed(t), proto.MethodAgentSpawn, sendParams(), nil), proto.CodeInvalidParams)
			if len(cards) != 0 || len(f.launches()) != 0 {
				t.Fatal("a prev that is not the caller's delegation went further")
			}
		})
	}

	t.Run("prev gone", func(t *testing.T) {
		h, _, f := harness(t, spawnSnapshot(), nil)
		if err := call(t, h.helloed(t), proto.MethodAgentSpawn, sendParams(), nil); err != nil {
			t.Fatal(err)
		}
		if l := f.launches(); len(l) != 1 || l[0].Replace != nil || l[0].Prev != prevSpawn {
			t.Fatalf("launch %+v", l)
		}
	})

	t.Run("prev counts for others", func(t *testing.T) {
		// Without the replacement the previous round holds both its name and the
		// one running slot.
		h, _, _ := harness(t, delegationSnapshot("auth", "$3", false), nil)
		c := h.helloed(t)
		p := spawnParams(1)
		p.Children[0].Name = "auth"
		wantCode(t, call(t, c, proto.MethodAgentSpawn, p, nil), proto.CodeInvalidParams)
		p.Children[0].Name = "other"
		wantCode(t, call(t, c, proto.MethodAgentSpawn, p, nil), proto.CodeLimitReached)
	})
}
