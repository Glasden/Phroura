//go:build unix

package helper

import (
	"os"
	"path"
	"syscall"
	"testing"
	"time"
)

func TestSpawnTranscriptFIFO(t *testing.T) {
	name := path.Join(t.TempDir(), "fifo")
	if err := syscall.Mkfifo(name, 0600); err != nil {
		t.Fatal(err)
	}
	done := make(chan struct{})
	go func() {
		defer close(done)
		for _, r := range []turnReporter{claudeAgent{}, codexAgent{}} {
			if _, ok := r.OutcomeFromTranscript(name, "t1"); ok {
				t.Error("FIFO produced an outcome")
			}
			if _, ok := r.ReplyFromTranscript(name, "t1"); ok {
				t.Error("FIFO produced a reply")
			}
		}
	}()
	select {
	case <-done:
	case <-time.After(time.Second):
		t.Fatal("transcript FIFO blocked")
	}
}

func TestSpawnJoinConcludedTurnDoesNotInspectProcess(t *testing.T) {
	registerFakeTurnAgent(t, fakeTurnAgent{})
	e, d, m, now := tuiFixture(t)
	appendTurnEvents(t, d, turnEvent("start", "t1"), turnReply("t1"))
	*now = now.Add(time.Second)
	// Unlike a transcript, procfs reads expect kernel files. A FIFO here is a
	// tripwire: delivering a concluded turn must never even open this path.
	stat := path.Join(e.ProcRoot, "42/stat")
	if err := os.Remove(stat); err != nil {
		t.Fatal(err)
	}
	if err := syscall.Mkfifo(stat, 0600); err != nil {
		t.Fatal(err)
	}
	done := make(chan spawnOutcome, 1)
	go func() { done <- spawnEvaluateTurn(e, d, m, spawnProbe{}, 1) }()
	select {
	case r := <-done:
		if r.State != "idle" || r.Reply != "answer" {
			t.Fatal(r)
		}
	case <-time.After(time.Second):
		t.Fatal("concluded join inspected /proc")
	}
}
