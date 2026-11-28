//go:build unix

package delegation

import (
	"os"
	"path"
	"strings"
	"sync"
	"sync/atomic"
	"syscall"
	"testing"
	"time"

	"phroura/internal/proto"
)

func TestNotificationMarkRejectsSpecialAndOversizedFiles(t *testing.T) {
	for _, mark := range []struct {
		name, text string
		read       func(string) string
	}{
		{proto.SpawnNeedsUserFile, "2026-11-26T09:30:00.123456789Z", NeedsUserMark},
		{proto.SpawnQuietFile, strings.Repeat("a", 32), QuietMark},
	} {
		t.Run(mark.name, func(t *testing.T) {
			dir := t.TempDir()
			target := path.Join(dir, mark.name)
			if err := os.WriteFile(target, []byte(mark.text), 0600); err != nil {
				t.Fatal(err)
			}
			if got := mark.read(dir); got != mark.text {
				t.Fatal("regular marker was unreadable")
			}
			if err := os.Rename(target, path.Join(dir, "value")); err != nil {
				t.Fatal(err)
			}
			if err := os.Symlink("value", target); err != nil {
				t.Fatal(err)
			}
			if got := mark.read(dir); got != "" {
				t.Fatal("marker followed a symlink")
			}
			if err := os.Remove(target); err != nil {
				t.Fatal(err)
			}
			if err := os.WriteFile(target, []byte(strings.Repeat("a", 65)), 0600); err != nil {
				t.Fatal(err)
			}
			if got := mark.read(dir); got != "" {
				t.Fatal("accepted an oversized marker")
			}
			if err := os.Remove(target); err != nil {
				t.Fatal(err)
			}
			if err := syscall.Mkfifo(target, 0600); err != nil {
				t.Fatal(err)
			}
			result := make(chan string, 1)
			go func() { result <- mark.read(dir) }()
			select {
			case got := <-result:
				if got != "" {
					t.Fatal("accepted a FIFO as a marker")
				}
			case <-time.After(time.Second):
				t.Fatal("blocked on a FIFO")
			}
		})
	}
}

func TestWriteOnceAndClaim(t *testing.T) {
	dir := t.TempDir()
	var winners atomic.Int32
	var wg sync.WaitGroup
	for i := 0; i < 20; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			ok, err := WriteOnce(dir, "result", []byte("complete"))
			if err != nil {
				t.Error(err)
			}
			if ok {
				winners.Add(1)
			}
		}()
	}
	wg.Wait()
	if winners.Load() != 1 {
		t.Fatalf("winners=%d", winners.Load())
	}
	data, err := os.ReadFile(path.Join(dir, "result"))
	if err != nil || string(data) != "complete" {
		t.Fatalf("result=%q err=%v", data, err)
	}
	info, err := os.Stat(path.Join(dir, "result"))
	if err != nil || info.Mode().Perm() != 0600 {
		t.Fatalf("permissions: %v %v", info, err)
	}
	if Claimed(dir) {
		t.Fatal("already claimed")
	}
	ok, err := Claim(dir)
	if err != nil || !ok || !Claimed(dir) {
		t.Fatalf("claim=%v %v", ok, err)
	}
	ok, err = Claim(dir)
	if err != nil || ok {
		t.Fatalf("second claim=%v %v", ok, err)
	}
	files, err := os.ReadDir(dir)
	if err != nil || len(files) != 2 {
		t.Fatalf("temp files remain: %v %v", files, err)
	}
}
func TestLease(t *testing.T) {
	p := path.Join(t.TempDir(), "meta.json")
	if err := os.WriteFile(p, []byte("{}"), 0600); err != nil {
		t.Fatal(err)
	}
	if LeaseHeld(p) {
		t.Fatal("held without lease")
	}
	a, ok := TryLease(p)
	if !ok {
		t.Fatal("cannot lease")
	}
	defer a.Release()
	if !LeaseHeld(p) {
		t.Fatal("exclusive lock not observed")
	}
	b, ok := TryLease(p)
	if ok {
		b.Release()
		t.Fatal("two opens acquired lease")
	}
	a.Release()
	a.Release()
	if LeaseHeld(p) {
		t.Fatal("lease survived release")
	}
	b, ok = TryLease(p)
	if !ok {
		t.Fatal("cannot reacquire")
	}
	b.Release()
	if LeaseHeld(p + "missing") {
		t.Fatal("missing file held")
	}
	if _, ok = TryLease(p + "missing"); ok {
		t.Fatal("missing lease succeeded")
	}
}
func TestNeedsUserMark(t *testing.T) {
	dir := t.TempDir()
	if NeedsUserMark(dir) != "" {
		t.Fatal("unexpected mark")
	}
	for _, at := range []string{"2026-11-08T10:00:00Z", "2026-11-08T10:01:00Z"} {
		if ok, err := ClaimNeedsUser(dir, at); err != nil || !ok {
			t.Fatalf("claim: %v %v", ok, err)
		}
		if NeedsUserMark(dir) != at {
			t.Fatal("wrong mark")
		}
	}
	info, err := os.Stat(path.Join(dir, "needs_user"))
	if err != nil || info.Mode().Perm() != 0600 {
		t.Fatalf("mark permissions: %v", err)
	}
}

func TestClaimNeedsUserConcurrent(t *testing.T) {
	dir := t.TempDir()
	for _, at := range []string{"2026-11-08T10:00:00Z", "2026-11-08T10:01:00Z"} {
		var winners atomic.Int32
		var wg sync.WaitGroup
		start := make(chan struct{})
		for i := 0; i < 20; i++ {
			wg.Add(1)
			go func() {
				defer wg.Done()
				<-start
				ok, err := ClaimNeedsUser(dir, at)
				if err != nil {
					t.Error(err)
				}
				if ok {
					winners.Add(1)
				}
			}()
		}
		close(start)
		wg.Wait()
		if winners.Load() != 1 || NeedsUserMark(dir) != at {
			t.Fatalf("at=%s winners=%d mark=%q", at, winners.Load(), NeedsUserMark(dir))
		}
		if ok, err := ClaimNeedsUser(dir, at); err != nil || ok {
			t.Fatalf("repeated block=%v %v", ok, err)
		}
	}
}

func TestClaimNeedsUserWriteFailure(t *testing.T) {
	dir := t.TempDir()
	// A directory at the marker path makes marking fail even as root.
	if err := os.Mkdir(path.Join(dir, "needs_user"), 0700); err != nil {
		t.Fatal(err)
	}
	ok, err := ClaimNeedsUser(dir, "2026-11-08T10:00:00Z")
	if !ok || err == nil {
		t.Fatalf("write fallback=%v %v", ok, err)
	}
}

func TestClaimNeedsUserLockTimeout(t *testing.T) {
	dir := t.TempDir()
	lock, err := os.Open(dir)
	if err != nil {
		t.Fatal(err)
	}
	defer lock.Close()
	if err := lockFile(lock, true); err != nil {
		t.Fatal(err)
	}
	start := time.Now()
	ok, err := ClaimNeedsUser(dir, "2026-11-08T10:00:00Z")
	if ok || err == nil || time.Since(start) < 2*time.Second || time.Since(start) > 3*time.Second {
		t.Fatalf("lock timeout=%v %v after %v", ok, err, time.Since(start))
	}
	if NeedsUserMark(dir) != "" {
		t.Fatal("wrote while locked")
	}
}

func TestClaimNeedsUserMonotonic(t *testing.T) {
	dir := t.TempDir()
	first, second := "2026-11-08T10:00:00Z", "2026-11-08T10:01:00Z"
	for _, tt := range []struct {
		at   string
		want bool
	}{{first, true}, {second, true}, {first, false}, {second, false}, {"2026-11-08T11:01:00+01:00", false}, {"2026-11-08T10:00:59.999999999Z", false}} {
		got, err := ClaimNeedsUser(dir, tt.at)
		if err != nil || got != tt.want {
			t.Fatalf("ClaimNeedsUser(%s)=%v,%v want %v", tt.at, got, err, tt.want)
		}
	}
	if got := NeedsUserMark(dir); got != second {
		t.Fatalf("marker regressed: %s", got)
	}
	if ok, err := ClaimNeedsUser(dir, "invalid"); ok || err == nil {
		t.Fatalf("invalid time=%v %v", ok, err)
	}
	if got := NeedsUserMark(dir); got != second {
		t.Fatal("invalid input changed marker")
	}
}

func TestClaimNeedsUserInvalidStoredTimestamp(t *testing.T) {
	dir := t.TempDir()
	at := "2026-11-08T10:00:00Z"
	if err := os.WriteFile(path.Join(dir, "needs_user"), []byte("not a timestamp"), 0600); err != nil {
		t.Fatal(err)
	}
	if ok, err := ClaimNeedsUser(dir, at); !ok || err != nil {
		t.Fatalf("corrupt marker=%v %v", ok, err)
	}
	if NeedsUserMark(dir) != at {
		t.Fatal("corrupt marker not replaced")
	}
}

func TestRecheckReplacesFileAtomically(t *testing.T) {
	dir := t.TempDir()
	if ok, err := WriteOnce(dir, "checks.json", []byte("old complete results")); err != nil || !ok {
		t.Fatalf("initial: %v %v", ok, err)
	}
	old, err := os.Open(path.Join(dir, "checks.json"))
	if err != nil {
		t.Fatal(err)
	}
	defer old.Close()
	root, err := os.OpenRoot(dir)
	if err != nil {
		t.Fatal(err)
	}
	defer root.Close()
	if err := Replace(root, "checks.json", []byte("new results")); err != nil {
		t.Fatal(err)
	}
	if data, err := os.ReadFile(path.Join(dir, "checks.json")); err != nil || string(data) != "new results" {
		t.Fatalf("replacement=%q %v", data, err)
	}
	data := make([]byte, 32)
	n, err := old.Read(data)
	if err != nil || string(data[:n]) != "old complete results" {
		t.Fatalf("old inode changed: %q %v", data[:n], err)
	}
	info, err := os.Stat(path.Join(dir, "checks.json"))
	if err != nil || info.Mode().Perm() != 0600 {
		t.Fatalf("permissions: %v %v", info, err)
	}
	if err := os.Mkdir(path.Join(dir, "blocked"), 0700); err != nil {
		t.Fatal(err)
	}
	if err := Replace(root, "blocked", []byte("result")); err == nil {
		t.Fatal("expected rename failure")
	}
	entries, err := os.ReadDir(dir)
	if err != nil || len(entries) != 2 {
		t.Fatalf("temporary files left after success/failure: %v %v", entries, err)
	}
}

// The round directory held open is where the result lands, even after its path
// names another directory.
func TestReplaceLandsInTheDirectoryHeldOpen(t *testing.T) {
	parent := t.TempDir()
	dir := path.Join(parent, "round")
	if err := os.Mkdir(dir, 0700); err != nil {
		t.Fatal(err)
	}
	root, err := os.OpenRoot(dir)
	if err != nil {
		t.Fatal(err)
	}
	defer root.Close()
	moved := path.Join(parent, "moved")
	if err := os.Rename(dir, moved); err != nil {
		t.Fatal(err)
	}
	if err := os.Mkdir(dir, 0700); err != nil {
		t.Fatal(err)
	}
	if err := Replace(root, "checks.json", []byte("results")); err != nil {
		t.Fatal(err)
	}
	if data, err := os.ReadFile(path.Join(moved, "checks.json")); err != nil || string(data) != "results" {
		t.Fatalf("held directory: %q %v", data, err)
	}
	if _, err := os.Stat(path.Join(dir, "checks.json")); !os.IsNotExist(err) {
		t.Fatalf("landed in the replacement directory: %v", err)
	}
}

func TestClaimCallerAndLegacy(t *testing.T) {
	dir := t.TempDir()
	caller := Caller{Conversation: "conversation", Task: "task"}
	ok, err := Claim(dir, caller)
	if err != nil || !ok {
		t.Fatal(ok, err)
	}
	data, err := os.ReadFile(path.Join(dir, "announced"))
	if err != nil || ReadCaller(data) != caller {
		t.Fatal(err, ReadCaller(data))
	}
	if ok, err := Claim(dir, Caller{Conversation: "other"}); err != nil || ok {
		t.Fatal(ok, err)
	}
	for _, raw := range []string{"", "not JSON", "null", "{}"} {
		if ReadCaller([]byte(raw)) != (Caller{}) {
			t.Fatal(raw)
		}
	}
	dir = t.TempDir()
	if err := os.WriteFile(path.Join(dir, "announced"), nil, 0600); err != nil {
		t.Fatal(err)
	}
	if !Claimed(dir) {
		t.Fatal("legacy marker unclaimed")
	}
	if ok, err := Claim(dir, caller); err != nil || ok {
		t.Fatal(ok, err)
	}
}

func TestClaimReviewCaller(t *testing.T) {
	dir := t.TempDir()
	want := Caller{Review: "auth-review", At: "2026-11-28T12:01:02.3Z"}
	if ok, err := Claim(dir, want); err != nil || !ok {
		t.Fatalf("Claim = %v, %v", ok, err)
	}
	data, err := os.ReadFile(path.Join(dir, "announced"))
	if err != nil {
		t.Fatal(err)
	}
	if got := string(data); got != `{"review":"auth-review","at":"2026-11-28T12:01:02.3Z"}` {
		t.Fatalf("announced = %s", got)
	}
	if got := ReadCaller(data); got != want {
		t.Fatalf("caller = %+v, want %+v", got, want)
	}
	for _, invalid := range []string{`"sp_0123456789abcdef"`, `"invalid name"`, "42", "null"} {
		got := ReadCaller([]byte(`{"conversation":"caller","review":` + invalid + `}`))
		if got != (Caller{Conversation: "caller"}) {
			t.Errorf("invalid review %s decoded as %+v", invalid, got)
		}
	}
}
