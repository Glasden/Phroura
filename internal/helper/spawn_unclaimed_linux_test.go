package helper

import (
	"fmt"
	"os"
	"path"
	"strconv"
	"testing"
	"time"

	"phroura/internal/delegation"
	"phroura/internal/proto"
)

func TestSpawnSnapshotUnclaimed(t *testing.T) {
	e, runner, home := privateTmux(t, "/bin/sh")
	now := time.Now().UTC().Add(3 * time.Minute)
	e.Now = func() time.Time { return now }
	e.ProcRoot = "/proc"
	runner.env = e
	mustTmux(t, runner, "new-session", "-d", "-s", "ph-parent")
	mustTmux(t, runner, "new-session", "-d", "-s", "ph-child")
	snap := mustSnapshot(t, runner)
	parent, child := findSession(snap, "ph-parent"), findSession(snap, "ph-child")
	pid, err := strconv.Atoi(mustTmux(t, runner, "display-message", "-p", "#{pid}"))
	if err != nil {
		t.Fatal(err)
	}
	start := spawnServerStart(e, pid)
	if start == "" {
		t.Fatal("missing private tmux server start")
	}
	base, err := spawnBase(e, true)
	if err != nil {
		t.Fatal(err)
	}
	defer base.Close()
	serial := 0
	makeRound := func(name string, age time.Duration, edit func(*proto.SpawnMeta)) proto.SpawnMeta {
		t.Helper()
		serial++
		m := proto.SpawnMeta{
			ID: fmt.Sprintf("sp_%016x", serial), Name: name, Round: 1, Kind: proto.AgentCodex,
			Mode: proto.SpawnModeExec, Parent: parent.ID, ParentSocket: snap.Socket, Socket: snap.Socket,
			ServerPid: pid, ServerStart: start, TmuxID: "$99", Created: child.Created, CWD: home,
		}
		if edit != nil {
			edit(&m)
		}
		if err := base.Mkdir(m.ID, 0700); err != nil {
			t.Fatal(err)
		}
		dir, err := openCleanupRoot(base, m.ID)
		if err != nil {
			t.Fatal(err)
		}
		defer dir.Close()
		at := now.Add(-age).Format(time.RFC3339Nano)
		for name, value := range map[string]any{
			proto.SpawnMetaFile: m, proto.SpawnExitFile: proto.SpawnExit{At: at}, proto.SpawnEndFile: proto.FactsSnapshot{At: at},
		} {
			if err := spawnWriteJSON(dir, name, value); err != nil {
				t.Fatal(err)
			}
		}
		return m
	}
	older := 2 * time.Minute
	live := makeRound("live", older, func(m *proto.SpawnMeta) { m.TmuxID = child.ID })
	mustTmux(t, runner, "set-option", "-t", child.ID, "@phroura-spawn", live.ID)
	mustTmux(t, runner, "set-option", "-t", child.ID, "@phroura-parent", parent.ID)
	closed := makeRound("closed", older, nil)
	reported := makeRound("reported", older, nil)
	if ok, err := delegation.Claim(path.Join(home, proto.SpawnDir, reported.ID)); err != nil || !ok {
		t.Fatalf("claim = %v, %v", ok, err)
	}
	held := makeRound("held", older, nil)
	lease, ok := delegation.TryLease(path.Join(home, proto.SpawnDir, held.ID, proto.SpawnMetaFile))
	if !ok {
		t.Fatal("could not obtain lease")
	}
	defer lease.Release()
	makeRound("recent", 20*time.Second, nil)
	makeRound("superseded", older, nil)
	makeRound("superseded", 20*time.Second, func(m *proto.SpawnMeta) { m.Round = 2 })
	makeRound("other-pid", older, func(m *proto.SpawnMeta) { m.ServerPid++ })
	makeRound("other-start", older, func(m *proto.SpawnMeta) { m.ServerStart += "0" })
	makeRound("other-socket", older, func(m *proto.SpawnMeta) { m.ParentSocket += "-other" })
	s := spawnTestState(e, runner)
	poll := func(want int) proto.TmuxSnapshot {
		t.Helper()
		result, err := s.spawnSnapshot(t.Context())
		if err != nil {
			t.Fatal(err)
		}
		if p := findSession(result, parent.Name); p == nil || p.Unclaimed != want {
			t.Fatalf("parent unclaimed does not equal %d: %+v", want, p)
		}
		return result
	}
	if active := findSession(poll(1), child.Name); active == nil || active.Spawn == nil || !active.Spawn.Unread {
		t.Fatalf("open child lost its unread marker: %+v", active)
	}
	if _, known := s.spawnKnown[closed.ID]; known {
		t.Fatal("finished offline round still tracked by the live poll")
	}
	// A warm cache uses the saved settlement even if the outcome inputs change.
	// Announced and lease state still take effect on the very next snapshot.
	for _, name := range []string{proto.SpawnExitFile, proto.SpawnEndFile} {
		if err := os.Remove(path.Join(home, proto.SpawnDir, closed.ID, name)); err != nil {
			t.Fatal(err)
		}
	}
	mustTmux(t, runner, "kill-session", "-t", "=ph-child")
	poll(2)
	lease.Release()
	poll(3)
	if ok, err := delegation.Claim(path.Join(home, proto.SpawnDir, closed.ID)); err != nil || !ok {
		t.Fatalf("claim = %v, %v", ok, err)
	}
	poll(2)
	makeRound("live", 20*time.Second, func(m *proto.SpawnMeta) { m.Round = 2 })
	poll(1)
	now = now.Add(time.Minute)
	poll(4)
}

func TestSpawnSnapshotUnclaimedMetadataPublication(t *testing.T) {
	e, dir, meta, _ := spawnFixture(t)
	if err := dir.Remove(proto.SpawnMetaFile); err != nil {
		t.Fatal(err)
	}
	var index spawnSnapshotIndex
	known := map[string]proto.SpawnMeta{}
	index.refresh(t.Context(), e, known, true)
	if len(known) != 0 || len(index.pending) != 1 {
		t.Fatal("partially created result directory became a round")
	}
	stamp := index.base.ModTime()
	meta.Round = 1
	if err := spawnWriteJSON(dir, proto.SpawnMetaFile, meta); err != nil {
		t.Fatal(err)
	}
	index.refresh(t.Context(), e, known, false)
	if !index.base.ModTime().Equal(stamp) || known[meta.ID].Round != 1 || len(index.pending) != 0 {
		t.Fatal("the index missed metadata published after the parent directory scan")
	}
}

func TestSpawnSnapshotUnclaimedChecksLeaseBeforeClaim(t *testing.T) {
	e, _, meta, now := spawnFixture(t)
	dir, err := spawnPath(e, meta.ID)
	if err != nil {
		t.Fatal(err)
	}
	metaPath := path.Join(dir, proto.SpawnMetaFile)
	lease, ok := delegation.TryLease(metaPath)
	if !ok {
		t.Fatal("could not obtain lease")
	}
	defer lease.Release()
	checked := false
	leaseHeld := func(file string) bool {
		checked = true
		if file != metaPath || !delegation.LeaseHeld(file) {
			t.Fatal("reader did not reach the held lease")
		}
		// Finish the wait just before the reader observes the released lease.
		if ok, err := delegation.Claim(dir); !ok || err != nil {
			t.Fatalf("publish claim: %v, %v", ok, err)
		}
		lease.Release()
		return delegation.LeaseHeld(file)
	}
	if delegationUnreadWithLease(e, meta.ID, now.Add(-time.Minute), *now, leaseHeld) || !checked {
		t.Fatal("round counted as unread while the waiter published its claim and released the lease")
	}
}
