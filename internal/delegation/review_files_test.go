//go:build unix

package delegation

import (
	"encoding/json"
	"os"
	"path"
	"reflect"
	"slices"
	"strings"
	"sync"
	"testing"
)

func reviewRegistrationExample(t *testing.T) (string, ReviewRegistration) {
	t.Helper()
	id, err := NewReviewID()
	if err != nil {
		t.Fatal(err)
	}
	reg := ReviewRegistration{
		ID: id, Name: "auth-review", Round: 1, Preset: "audit", Kind: "codex",
		ParentSocket: "/tmp/tmux/default", Parent: "$3", ServerPid: 123, ServerStart: "12345", Created: reviewTime,
		Blocks: []ReviewRegistrationBlock{{Name: "auth", ID: "sp_9d1e0123456789ab"}, {Name: "store"}},
		Body:   "# Review\n\nFind a counterexample for R1.",
		Caller: &Caller{Conversation: "whole-dialogue", At: reviewTime},
	}
	return path.Join(t.TempDir(), ReviewRegistrationsDir, id), reg
}

func TestReviewIDValidation(t *testing.T) {
	for _, input := range []string{"rv_0123456789abcdef", "rv_" + strings.Repeat("f", 64)} {
		if !ValidReviewID(input) {
			t.Errorf("valid ID %q was rejected", input)
		}
	}
	for _, input := range []string{"", "rv_0123456789abcde", "rv_A123456789abcdef", "rv_0123456789abcdef/", "rv_" + strings.Repeat("f", 65), "sp_0123456789abcdef"} {
		if ValidReviewID(input) {
			t.Errorf("invalid ID %q was accepted", input)
		}
	}
	a, err := NewReviewID()
	if err != nil || !ValidReviewID(a) {
		t.Fatalf("generated %q: %v", a, err)
	}
	b, err := NewReviewID()
	if err != nil || !ValidReviewID(b) || a == b {
		t.Fatalf("second generated %q: %v", b, err)
	}
}

func TestReviewFilesRoundTripAndModes(t *testing.T) {
	dir, reg := reviewRegistrationExample(t)
	if ok, err := WriteReviewRegistration(dir, reg); !ok || err != nil {
		t.Fatalf("registration = %v %v", ok, err)
	}
	if got, ok := PendingReview(dir); !ok || !reflect.DeepEqual(got, reg) {
		t.Fatalf("pending = %#v %v", got, ok)
	}
	registrationData, err := os.ReadFile(path.Join(dir, ReviewRegistrationFile))
	if err != nil || !strings.Contains(string(registrationData), `"checks":null`) {
		t.Fatalf("nil checks = %s, %v", registrationData, err)
	}
	claimed := ReviewLaunched{PID: 321, At: reviewTime}
	if ok, err := WriteReviewLaunched(dir, claimed); !ok || err != nil {
		t.Fatalf("launched = %v %v", ok, err)
	}
	if _, ok := PendingReview(dir); ok {
		t.Error("claimed registration is pending")
	}
	if got, ok := ReadReviewLaunched(dir); !ok || got != claimed {
		t.Fatalf("launcher = %#v %v", got, ok)
	}

	launch, end := reviewExample()
	if err := WriteReviewLaunch(dir, launch); err != nil {
		t.Fatal(err)
	}
	if err := WriteReviewFacts(dir, "fact 1"); err != nil {
		t.Fatal(err)
	}
	if err := WriteReviewFacts(dir, "fact 2"); err != nil {
		t.Fatal(err)
	}
	if got, ok := ReadReviewFacts(dir); !ok || got != "fact 2" {
		t.Fatalf("facts = %q %v", got, ok)
	}
	launch.Blocks[0].Shared = true
	if err := WriteReviewLaunch(dir, launch); err != nil {
		t.Fatal(err)
	}
	if got, ok := ReadReviewLaunch(dir); !ok || !reflect.DeepEqual(got, launch) {
		t.Fatalf("launch = %#v %v", got, ok)
	}

	void := ReviewVoid{Reason: "approval expired", At: reviewTime}
	if ok, err := WriteReviewVoid(dir, void); !ok || err != nil {
		t.Fatalf("void = %v %v", ok, err)
	}
	if got, ok := ReadReviewVoid(dir); !ok || got != void {
		t.Fatalf("read void = %#v %v", got, ok)
	}
	roundDir := t.TempDir()
	round := ReviewRound{Registration: reg.ID, ReviewLaunch: launch}
	if ok, err := WriteReviewRound(roundDir, round); !ok || err != nil {
		t.Fatalf("review.json = %v %v", ok, err)
	}
	if got, ok := ReadReviewRound(roundDir); !ok || !reflect.DeepEqual(got, round) {
		t.Fatalf("read review.json = %#v %v", got, ok)
	}
	if ok, err := WriteReviewEnd(roundDir, end); !ok || err != nil {
		t.Fatalf("review-end.json = %v %v", ok, err)
	}
	if got, ok := ReadReviewEnd(roundDir); !ok || !reflect.DeepEqual(got, end) {
		t.Fatalf("read review-end.json = %#v %v", got, ok)
	}
	if got := launch.TreePaths(); !slices.Equal(got, []string{"/auth", "/store", "/review"}) {
		t.Errorf("paths = %v", got)
	}

	for _, file := range []string{dir, path.Dir(dir)} {
		assertReviewMode(t, file, 0700)
	}
	for _, file := range []string{ReviewRegistrationFile, ReviewLaunchedFile, ReviewLaunchFile, ReviewFactsFile, ReviewVoidFile} {
		assertReviewMode(t, path.Join(dir, file), 0600)
	}
	for _, file := range []string{ReviewRoundFile, ReviewEndFile} {
		assertReviewMode(t, path.Join(roundDir, file), 0600)
	}
}

func assertReviewMode(t *testing.T, filename string, want os.FileMode) {
	t.Helper()
	stat, err := os.Stat(filename)
	if err != nil {
		t.Fatal(err)
	}
	if got := stat.Mode().Perm(); got != want {
		t.Errorf("%s mode = %o, want %o", filename, got, want)
	}
}

func TestReviewFilesPendingAndExclusivePublication(t *testing.T) {
	dir, reg := reviewRegistrationExample(t)
	if ok, err := WriteReviewRegistration(dir, reg); !ok || err != nil {
		t.Fatal(ok, err)
	}
	if ok, err := WriteReviewRegistration(dir, reg); ok || err != nil {
		t.Fatalf("second registration = %v %v", ok, err)
	}

	var tasks sync.WaitGroup
	winners := make(chan int, 12)
	for i := 1; i <= cap(winners); i++ {
		tasks.Go(func() {
			ok, err := WriteReviewLaunched(dir, ReviewLaunched{PID: i, At: reviewTime})
			if err != nil {
				t.Errorf("claim %d: %v", i, err)
			}
			if ok {
				winners <- i
			}
			if got, present := ReadReviewLaunched(dir); !present || got.PID <= 0 || got.At != reviewTime {
				t.Errorf("partial marker after publication: %#v %v", got, present)
			}
		})
	}
	tasks.Wait()
	close(winners)
	if len(winners) != 1 {
		t.Fatalf("%d simultaneous winners", len(winners))
	}
	if marker, ok := ReadReviewLaunched(dir); !ok || marker.PID != <-winners {
		t.Errorf("winner = %#v %v", marker, ok)
	}

	launch, end := reviewExample()
	round := ReviewRound{Registration: reg.ID, ReviewLaunch: launch}
	for _, record := range []struct {
		name  string
		write func() (bool, error)
	}{
		{ReviewVoidFile, func() (bool, error) { return WriteReviewVoid(dir, ReviewVoid{Reason: "expired", At: reviewTime}) }},
		{ReviewRoundFile, func() (bool, error) { return WriteReviewRound(dir, round) }},
		{ReviewEndFile, func() (bool, error) { return WriteReviewEnd(dir, end) }},
	} {
		t.Run(record.name, func(t *testing.T) {
			if ok, err := record.write(); !ok || err != nil {
				t.Fatalf("first publication = %v %v", ok, err)
			}
			if ok, err := record.write(); ok || err != nil {
				t.Fatalf("second publication = %v %v", ok, err)
			}
		})
	}
	if err := os.Remove(path.Join(dir, ReviewLaunchedFile)); err != nil {
		t.Fatal(err)
	}
	if _, ok := PendingReview(dir); ok {
		t.Error("void-only registration is pending")
	}
	overwriteReviewFile(t, dir, ReviewVoidFile, "invalid JSON")
	if _, ok := PendingReview(dir); ok {
		t.Error("corrupt marker reopened the registration")
	}
	if _, ok := ReadReviewVoid(dir); ok {
		t.Error("corrupt void marker read as valid")
	}
}

func TestReviewFilesRejectOversizeAndBadShapes(t *testing.T) {
	dir, reg := reviewRegistrationExample(t)
	if ok, err := WriteReviewRegistration(dir, reg); !ok || err != nil {
		t.Fatal(ok, err)
	}
	launch, end := reviewExample()
	round := ReviewRound{Registration: reg.ID, ReviewLaunch: launch}
	tests := []struct {
		filename string
		max      int
		valid    any
		bad      string
		read     func() bool
	}{
		{ReviewRegistrationFile, MaxReviewRegistrationBytes, reg, `{"id":"rv_a","name":"auth-review"}`, func() bool { _, ok := ReadReviewRegistration(dir); return ok }},
		{ReviewLaunchedFile, maxReviewMarkerBytes, ReviewLaunched{PID: 2, At: reviewTime}, `{"pid":0,"at":"2026-11-28T11:01:02Z"}`, func() bool { _, ok := ReadReviewLaunched(dir); return ok }},
		{ReviewLaunchFile, MaxReviewLaunchBytes, launch, `{"blocks":[],"integration":{"path":"/a","start":"abc","applied":[]}}`, func() bool { _, ok := ReadReviewLaunch(dir); return ok }},
		{ReviewVoidFile, maxReviewMarkerBytes, ReviewVoid{Reason: "expired", At: reviewTime}, `{"reason":"expired","at":"tomorrow"}`, func() bool { _, ok := ReadReviewVoid(dir); return ok }},
		{ReviewRoundFile, MaxReviewLaunchBytes, round, `{"registration":"rv_B","blocks":[]}`, func() bool { _, ok := ReadReviewRound(dir); return ok }},
		{ReviewEndFile, MaxReviewLaunchBytes, end, `{"at":"2026-11-28T11:01:02Z","fingerprints":{"relative":"a"}}`, func() bool { _, ok := ReadReviewEnd(dir); return ok }},
	}
	for _, tc := range tests {
		t.Run(tc.filename, func(t *testing.T) {
			data, err := json.Marshal(tc.valid)
			if err != nil {
				t.Fatal(err)
			}
			exact := string(data) + strings.Repeat(" ", tc.max-len(data))
			overwriteReviewFile(t, dir, tc.filename, exact)
			if !tc.read() {
				t.Error("exact-limit record rejected")
			}
			overwriteReviewFile(t, dir, tc.filename, exact+" ")
			if tc.read() {
				t.Error("oversize record accepted")
			}
			overwriteReviewFile(t, dir, tc.filename, tc.bad)
			if tc.read() {
				t.Error("malformed record accepted")
			}
			if err := os.Remove(path.Join(dir, tc.filename)); err != nil {
				t.Fatal(err)
			}
			untrusted := path.Join(t.TempDir(), "linked")
			if err := os.WriteFile(untrusted, data, 0600); err != nil {
				t.Fatal(err)
			}
			if err := os.Symlink(untrusted, path.Join(dir, tc.filename)); err != nil {
				t.Fatal(err)
			}
			if tc.read() {
				t.Error("linked record accepted")
			}
		})
	}
	if _, ok := PendingReview(dir); ok {
		t.Error("invalid registration treated as pending")
	}

	facts := strings.Repeat("a", MaxReviewFactsFileBytes)
	if err := WriteReviewFacts(dir, facts); err != nil {
		t.Fatal(err)
	}
	if got, ok := ReadReviewFacts(dir); !ok || len(got) != len(facts) {
		t.Error("exact-limit facts rejected")
	}
	if err := WriteReviewFacts(dir, facts+"a"); err == nil {
		t.Error("oversize facts written")
	}
	overwriteReviewFile(t, dir, ReviewFactsFile, facts+"a")
	if _, ok := ReadReviewFacts(dir); ok {
		t.Error("oversize facts read")
	}
	overwriteReviewFile(t, dir, ReviewFactsFile, "\x80")
	if _, ok := ReadReviewFacts(dir); ok {
		t.Error("invalid UTF-8 facts read")
	}
}

func overwriteReviewFile(t *testing.T, dir, name, value string) {
	t.Helper()
	if err := os.WriteFile(path.Join(dir, name), []byte(value), 0600); err != nil {
		t.Fatal(err)
	}
}

func TestReviewFilesValidateRelations(t *testing.T) {
	dir, reg := reviewRegistrationExample(t)
	reg.Round = 2
	if _, err := WriteReviewRegistration(dir, reg); err == nil {
		t.Error("missing prev written")
	}
	reg.Prev = "sp_abcd0123456789ab"
	reg.Carried = []string{"missing"}
	if _, err := WriteReviewRegistration(dir, reg); err == nil {
		t.Error("unknown carried block written")
	}
	reg.Carried = []string{"auth"}
	reg.Checks = []string{}
	tooMany := reg
	for _, name := range []string{"a", "b", "c", "d", "e", "f", "g"} {
		tooMany.Blocks = append(tooMany.Blocks, ReviewRegistrationBlock{Name: name})
	}
	if _, err := WriteReviewRegistration(dir, tooMany); err == nil {
		t.Error("re-review registered more than eight blocks")
	}
	if ok, err := WriteReviewRegistration(dir, reg); !ok || err != nil {
		t.Fatal(ok, err)
	}
	if got, ok := ReadReviewRegistration(dir); !ok || got.Checks == nil || !slices.Equal(got.Carried, reg.Carried) {
		t.Fatalf("re-review registration = %#v, %v", got, ok)
	}
	launch, _ := reviewExample()
	for _, mutate := range []func(*ReviewLaunch){
		func(l *ReviewLaunch) { l.Blocks[0].Root = "relative" },
		func(l *ReviewLaunch) { l.Blocks[0].Name = l.Blocks[1].Name },
		func(l *ReviewLaunch) { l.Blocks[0].Root = l.Blocks[1].Root },
		func(l *ReviewLaunch) { l.Blocks[0].Carried = true },
		func(l *ReviewLaunch) { l.Reviewed = []string{"store", "auth"} },
		func(l *ReviewLaunch) { l.Order = []string{"store", "store", "auth"} },
		func(l *ReviewLaunch) { l.Integration.Applied = []string{"api", "auth", "store"} },
	} {
		bad, _ := reviewExample()
		mutate(&bad)
		if err := WriteReviewLaunch(dir, bad); err == nil {
			t.Errorf("invalid launch accepted: %#v", bad)
		}
	}
	if err := WriteReviewLaunch(dir, launch); err != nil {
		t.Fatal(err)
	}
}
