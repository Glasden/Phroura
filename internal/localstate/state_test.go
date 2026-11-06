package localstate

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"reflect"
	"runtime"
	"strings"
	"sync"
	"testing"
	"time"
)

var testTime = time.Date(2026, 11, 1, 12, 0, 0, 0, time.UTC)

func track(t *testing.T, s *State) *State {
	t.Helper()
	t.Cleanup(func() { closeState(t, s) })
	return s
}

func openState(t *testing.T, path string) *State {
	t.Helper()
	s, err := Open(path)
	track(t, s)
	if err != nil {
		t.Fatal(err)
	}
	return s
}

func closeState(t *testing.T, s *State) {
	t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	if err := s.Close(ctx); err != nil {
		t.Fatal(err)
	}
}

func writeFile(t *testing.T, path string, data []byte) {
	t.Helper()
	if err := os.WriteFile(path, data, 0o600); err != nil {
		t.Fatal(err)
	}
}

func readFile(t *testing.T, path string) []byte {
	t.Helper()
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	return data
}

func writeHosts(t *testing.T, path string, hosts []Host) {
	t.Helper()
	data, err := json.Marshal(struct {
		Version int    `json:"version"`
		Hosts   []Host `json:"recentHosts"`
	}{1, hosts})
	if err != nil {
		t.Fatal(err)
	}
	writeFile(t, path, data)
}

func diskHosts(t *testing.T, path string) []Host {
	t.Helper()
	var file struct {
		Version int    `json:"version"`
		Hosts   []Host `json:"recentHosts"`
	}
	if err := json.Unmarshal(readFile(t, path), &file); err != nil {
		t.Fatal(err)
	}
	if file.Version != 1 {
		t.Fatalf("version = %d, want 1", file.Version)
	}
	return file.Hosts
}

func wantHosts(t *testing.T, got, want []Host) {
	t.Helper()
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("hosts = %#v, want %#v", got, want)
	}
}

func wantFiles(t *testing.T, dir string, names ...string) {
	t.Helper()
	entries, err := os.ReadDir(dir)
	if err != nil {
		t.Fatal(err)
	}
	got := make([]string, 0, len(entries))
	for _, entry := range entries {
		got = append(got, entry.Name())
	}
	if !reflect.DeepEqual(got, names) {
		t.Fatalf("files = %v, want %v", got, names)
	}
}

func TestMissingFile(t *testing.T) {
	path := filepath.Join(t.TempDir(), "missing", "state.json")
	s := openState(t, path)
	if len(s.Recent()) != 0 {
		t.Fatal("missing file should have no hosts")
	}
	s.Forget("absent")
	closeState(t, s)
	if _, err := os.Stat(filepath.Dir(path)); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("Open or Close created a directory: %v", err)
	}
}

func TestRoundTrip(t *testing.T) {
	dir := filepath.Join(t.TempDir(), "new")
	path := filepath.Join(dir, "state.json")
	s := openState(t, path)
	s.Touch("ora1", testTime.In(time.FixedZone("local", 8*60*60)))
	s.Touch("user@example:2222", testTime.Add(time.Hour))
	s.Touch("ora1", testTime.Add(2*time.Hour))
	want := []Host{{"ora1", testTime.Add(2 * time.Hour)}, {"user@example:2222", testTime.Add(time.Hour)}}
	wantHosts(t, s.Recent(), want)
	copy := s.Recent()
	copy[0].Target = "changed"
	wantHosts(t, s.Recent(), want)
	closeState(t, s)
	wantHosts(t, diskHosts(t, path), want)
	wantHosts(t, openState(t, path).Recent(), want)
	wantFiles(t, dir, "state.json")
	if runtime.GOOS == "windows" {
		return // no permission bits there
	}
	for _, entry := range []struct {
		path string
		mode os.FileMode
	}{{dir, 0o700}, {path, 0o600}} {
		info, err := os.Stat(entry.path)
		if err != nil {
			t.Fatal(err)
		}
		if info.Mode().Perm() != entry.mode {
			t.Fatalf("permissions = %o, want %o", info.Mode().Perm(), entry.mode)
		}
	}
}

func TestSortDeduplicateAndTrim(t *testing.T) {
	path := filepath.Join(t.TempDir(), "state.json")
	hosts := []Host{{"host-00", testTime.Add(-time.Hour)}}
	for i := 0; i < MaxRecent+5; i++ {
		hosts = append(hosts, Host{fmt.Sprintf("host-%02d", i), testTime.Add(time.Duration(i) * time.Minute)})
	}
	hosts = append(hosts, Host{"host-00", testTime.Add(time.Hour)})
	writeHosts(t, path, hosts)
	s := openState(t, path)
	want := []Host{{"host-00", testTime.Add(time.Hour)}}
	for i := MaxRecent + 4; len(want) < MaxRecent; i-- {
		want = append(want, Host{fmt.Sprintf("host-%02d", i), testTime.Add(time.Duration(i) * time.Minute)})
	}
	wantHosts(t, s.Recent(), want)
	s.Touch("new", testTime.Add(2*time.Hour))
	want = append([]Host{{"new", testTime.Add(2 * time.Hour)}}, want[:MaxRecent-1]...)
	wantHosts(t, s.Recent(), want)
	closeState(t, s)
	wantHosts(t, diskHosts(t, path), want)
}

func TestTargets(t *testing.T) {
	path := filepath.Join(t.TempDir(), "state.json")
	invalid := []string{"", " \u2003 ", "bad\n", "\tbad", "bad\x00", "bad\x7f", "bad\u0085", strings.Repeat("a", 256), strings.Repeat("界", 86)}
	valid := []string{"Ora1", " spaced ", strings.Repeat("a", 255), strings.Repeat("界", 85)}
	var hosts []Host
	for _, target := range append(append([]string{}, invalid...), valid...) {
		hosts = append(hosts, Host{target, testTime})
	}
	writeHosts(t, path, hosts)
	s := openState(t, path)
	var want []Host
	for _, target := range valid {
		want = append(want, Host{target, testTime})
	}
	wantHosts(t, s.Recent(), want)
	for _, target := range invalid {
		s.Touch(target, testTime.Add(time.Hour))
	}
	wantHosts(t, s.Recent(), want)
	closeState(t, s)
}

// TestCaseFolds checks that targets differing only in case are one host:
// spellings in the file do not crowd others out, Touch keeps the spelling
// connected to, and Forget takes any.
func TestCaseFolds(t *testing.T) {
	path := filepath.Join(t.TempDir(), "state.json")
	hosts := []Host{{"other", testTime}}
	for i := range MaxRecent {
		b := []byte("abcde")
		for j := range b {
			if i&(1<<j) != 0 {
				b[j] -= 'a' - 'A'
			}
		}
		hosts = append(hosts, Host{string(b), testTime.Add(time.Duration(i+1) * time.Minute)})
	}
	writeHosts(t, path, hosts)
	s := openState(t, path)
	wantHosts(t, s.Recent(), []Host{hosts[MaxRecent], {"other", testTime}})
	s.Touch("ABCDE", testTime.Add(time.Hour))
	wantHosts(t, s.Recent(), []Host{{"ABCDE", testTime.Add(time.Hour)}, {"other", testTime}})
	s.Forget("abcde")
	want := []Host{{"other", testTime}}
	wantHosts(t, s.Recent(), want)
	closeState(t, s)
	wantHosts(t, diskHosts(t, path), want)
}

func TestMalformedEntriesAreSkipped(t *testing.T) {
	path := filepath.Join(t.TempDir(), "state.json")
	writeFile(t, path, []byte(`{"version":1,"recentHosts":[null,12,{"target":4},{"target":"bad-time","used":"later"},{"target":"ora1","used":"2026-11-01T20:00:00+08:00"}]}`))
	s := openState(t, path)
	wantHosts(t, s.Recent(), []Host{{"ora1", testTime}})
}

func TestForgetAll(t *testing.T) {
	path := filepath.Join(t.TempDir(), "state.json")
	s := openState(t, path)
	s.Touch("ora1", testTime)
	s.Forget("ora1")
	s.Forget("ora1")
	closeState(t, s)
	wantHosts(t, diskHosts(t, path), []Host{})
}

func TestUnknownFieldsSurvive(t *testing.T) {
	path := filepath.Join(t.TempDir(), "state.json")
	writeFile(t, path, []byte(`{"version":1,"recentHosts":[],"future":{"nested":[true,null,9007199254740993],"text":"<keep>"},"flag":false}`))
	before := make(map[string]json.RawMessage)
	if err := json.Unmarshal(readFile(t, path), &before); err != nil {
		t.Fatal(err)
	}
	s := openState(t, path)
	s.Touch("ora1", testTime)
	closeState(t, s)
	after := make(map[string]json.RawMessage)
	if err := json.Unmarshal(readFile(t, path), &after); err != nil {
		t.Fatal(err)
	}
	for _, key := range []string{"future", "flag"} {
		// Marshal RawMessage on both sides to normalize JSON escaping.
		want, err := json.Marshal(before[key])
		if err != nil {
			t.Fatal(err)
		}
		got, err := json.Marshal(after[key])
		if err != nil {
			t.Fatal(err)
		}
		if !bytes.Equal(got, want) {
			t.Fatalf("%s = %s, want %s", key, got, want)
		}
	}
}

func TestFutureVersionIsReadOnly(t *testing.T) {
	for _, recent := range []string{`[{"target":"ora1","used":"2026-11-01T12:00:00Z"}]`, `{"newFormat":true}`} {
		t.Run(recent, func(t *testing.T) {
			dir := t.TempDir()
			path := filepath.Join(dir, "state.json")
			original := []byte(`{"version":2,"recentHosts":` + recent + `,"future":true}`)
			writeFile(t, path, original)
			s := openState(t, path)
			if strings.HasPrefix(recent, "[") {
				wantHosts(t, s.Recent(), []Host{{"ora1", testTime}})
			}
			s.Touch("new", testTime)
			s.Forget("ora1")
			wantHosts(t, s.Recent(), []Host{{"new", testTime}})
			closeState(t, s)
			if !bytes.Equal(readFile(t, path), original) {
				t.Fatal("future version was overwritten")
			}
			wantFiles(t, dir, "state.json")
		})
	}
}

func TestCorruptBackup(t *testing.T) {
	for _, data := range []string{`{broken`, `[]`, `null`, `"text"`, `{"version":"one"}`, `{"version":1,"recentHosts":{}}`} {
		t.Run(data, func(t *testing.T) {
			dir := t.TempDir()
			path := filepath.Join(dir, "state.json")
			writeFile(t, path, []byte(data))
			writeFile(t, path+".corrupt", []byte("old backup"))
			s, err := Open(path)
			track(t, s)
			if err == nil || len(s.Recent()) != 0 {
				t.Fatalf("Open = %v, %v; want empty state and error", s.Recent(), err)
			}
			if string(readFile(t, path)) != data || string(readFile(t, path+".corrupt")) != "old backup" {
				t.Fatal("Open changed the corrupt file or backup")
			}
			s.Touch("ora1", testTime)
			closeState(t, s)
			wantHosts(t, diskHosts(t, path), []Host{{"ora1", testTime}})
			if string(readFile(t, path+".corrupt")) != data {
				t.Fatal("corrupt contents were not backed up")
			}
			wantFiles(t, dir, "state.json", "state.json.corrupt")
		})
	}
}

func TestCorruptFileUntouchedWithoutChanges(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "state.json")
	writeFile(t, path, []byte("broken"))
	s, err := Open(path)
	track(t, s)
	if err == nil {
		t.Fatal("expected a decode error")
	}
	closeState(t, s)
	if string(readFile(t, path)) != "broken" {
		t.Fatal("unchanged corrupt file was overwritten")
	}
	wantFiles(t, dir, "state.json")
}

func TestReadFailureDisablesWrites(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "state.json")
	// Reading a directory fails even when tests run as root.
	if err := os.Mkdir(path, 0o700); err != nil {
		t.Fatal(err)
	}
	s, err := Open(path)
	track(t, s)
	if err == nil || len(s.Recent()) != 0 {
		t.Fatalf("Open = %v, %v; want empty state and error", s.Recent(), err)
	}
	if err := os.Remove(path); err != nil {
		t.Fatal(err)
	}
	writeFile(t, path, []byte("repaired by user"))
	s.Touch("ora1", testTime)
	wantHosts(t, s.Recent(), []Host{{"ora1", testTime}})
	closeState(t, s)
	if string(readFile(t, path)) != "repaired by user" {
		t.Fatal("read failure allowed a later write")
	}
	wantFiles(t, dir, "state.json")
}

func TestCloseDrainsCoalescedSnapshot(t *testing.T) {
	path := filepath.Join(t.TempDir(), "state.json")
	started, release := make(chan struct{}), make(chan struct{})
	var once sync.Once
	unblock := func() { once.Do(func() { close(release) }) }
	defer unblock()
	var writes [][]Host
	s, err := open(path, func(path string, data []byte) error {
		var file struct {
			Hosts []Host `json:"recentHosts"`
		}
		if err := json.Unmarshal(data, &file); err != nil {
			return err
		}
		writes = append(writes, file.Hosts)
		if len(writes) == 1 {
			close(started)
			<-release
		}
		return atomicWrite(path, data)
	})
	track(t, s)
	if err != nil {
		t.Fatal(err)
	}
	s.Touch("first", testTime)
	select {
	case <-started:
	case <-time.After(5 * time.Second):
		t.Fatal("writer did not start")
	}
	for i := 0; i < 100; i++ {
		s.Touch(fmt.Sprintf("host-%03d", i), testTime.Add(time.Duration(i)*time.Minute))
	}
	want := s.Recent()
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	if err := s.Close(ctx); !errors.Is(err, context.Canceled) {
		t.Fatalf("Close = %v, want canceled", err)
	}
	s.Touch("memory-only", testTime)
	s.Forget(want[0].Target)
	select {
	case <-s.done:
		t.Fatal("writer stopped before pending I/O completed")
	default:
	}
	unblock()
	closeState(t, s)
	if len(writes) != 2 {
		t.Fatalf("writes = %d, want 2", len(writes))
	}
	wantHosts(t, writes[0], []Host{{"first", testTime}})
	wantHosts(t, writes[1], want)
	wantHosts(t, diskHosts(t, path), want)
	before := readFile(t, path)
	s.Touch("after-close", testTime)
	s.Forget("memory-only")
	closeState(t, s)
	if !bytes.Equal(readFile(t, path), before) {
		t.Fatal("changes after Close reached disk")
	}
	if s.Recent()[0].Target != "after-close" {
		t.Fatal("changes after Close did not reach memory")
	}
}

func TestConcurrentChanges(t *testing.T) {
	path := filepath.Join(t.TempDir(), "state.json")
	s := openState(t, path)
	var wg sync.WaitGroup
	for worker := 0; worker < 8; worker++ {
		wg.Go(func() {
			for i := 0; i < 100; i++ {
				target := fmt.Sprintf("host-%d-%d", worker, i%25)
				s.Touch(target, testTime)
				if i%3 == 0 {
					s.Forget(target)
				}
				_ = s.Recent()
			}
		})
	}
	wg.Wait()
	want := s.Recent()
	closeState(t, s)
	wantHosts(t, diskHosts(t, path), want)
	wantHosts(t, openState(t, path).Recent(), want)
}

func TestCloseReportsSaveFailure(t *testing.T) {
	path := filepath.Join(t.TempDir(), "state.json")
	want := errors.New("disk failure")
	s, err := open(path, func(string, []byte) error { return want })
	if err != nil {
		t.Fatal(err)
	}
	s.Touch("ora1", testTime)
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	if err := s.Close(ctx); !errors.Is(err, want) {
		t.Fatalf("Close = %v, want %v", err, want)
	}
}

func TestAtomicWriteFailureCleansTemporaryFile(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "state.json")
	if err := os.Mkdir(path, 0o700); err != nil {
		t.Fatal(err)
	}
	writeFile(t, filepath.Join(path, "keep"), []byte("original"))
	if err := atomicWrite(path, []byte("replacement")); err == nil {
		t.Fatal("expected rename over a directory to fail")
	}
	wantFiles(t, dir, "state.json")
	if string(readFile(t, filepath.Join(path, "keep"))) != "original" {
		t.Fatal("failed save changed the original")
	}
}

func TestBackupFailurePreservesOriginal(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "state.json")
	writeFile(t, path, []byte("broken"))
	if err := os.Mkdir(path+".corrupt", 0o700); err != nil {
		t.Fatal(err)
	}
	s, err := Open(path)
	if err == nil {
		t.Fatal("expected a decode error")
	}
	s.Touch("ora1", testTime)
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	if err := s.Close(ctx); err == nil {
		t.Fatal("expected a backup error")
	}
	if string(readFile(t, path)) != "broken" {
		t.Fatal("backup failure lost the original file")
	}
	wantFiles(t, dir, "state.json", "state.json.corrupt")
}

func TestSetupMemoryRoundtripAndUnknownFields(t *testing.T) {
	name := filepath.Join(t.TempDir(), "state.json")
	writeFile(t, name, []byte(`{"version":1,"recentHosts":[{"target":"Alpha","used":"2026-11-01T12:00:00Z"}],"future":{"kept":true},"hostSetup":{"Alpha":{"tmuxAck":true,"dismissed":false,"unknown":{"keep":1}},"beta":{"tmuxAck":false,"dismissed":true}}}`))
	state := openState(t, name)
	if got := state.Setup("ALPHA"); got.Dismissed {
		t.Fatal(got)
	}
	state.SetSetup("alpha", SetupMemory{Dismissed: true})
	state.Touch("beta", testTime)
	closeState(t, state)
	var fields map[string]json.RawMessage
	if err := json.Unmarshal(readFile(t, name), &fields); err != nil {
		t.Fatal(err)
	}
	if string(fields["version"]) != "1" || string(fields["future"]) != `{"kept":true}` {
		t.Fatal("lost top-level fields", fields)
	}
	var hosts map[string]map[string]json.RawMessage
	if err := json.Unmarshal(fields["hostSetup"], &hosts); err != nil {
		t.Fatal(err)
	}
	if string(hosts["alpha"]["unknown"]) != `{"keep":1}` || string(hosts["alpha"]["tmuxAck"]) != "true" || string(hosts["beta"]["tmuxAck"]) != "false" || len(hosts) != 2 {
		t.Fatal("lost per-host unknown fields", hosts)
	}
	reopened := openState(t, name)
	if got := reopened.Setup("Alpha"); !got.Dismissed {
		t.Fatal(got)
	}
	if got := reopened.Setup("BETA"); !got.Dismissed {
		t.Fatal(got)
	}
	if len(reopened.Recent()) != 2 {
		t.Fatal("setup write lost history")
	}
	// Forgetting a recent entry does not erase that host's setup choices.
	reopened.Forget("alpha")
	if !reopened.Setup("alpha").Dismissed {
		t.Fatal("forget erased dismissal")
	}
}

func TestSetupMemoryFutureVersionIsNotOverwritten(t *testing.T) {
	name := filepath.Join(t.TempDir(), "state.json")
	original := []byte(`{"version":2,"hostSetup":{"a":{"tmuxAck":true,"dismissed":true,"future":7}},"extra":42}`)
	writeFile(t, name, original)
	state := openState(t, name)
	if !state.Setup("A").Dismissed {
		t.Fatal("future readable field lost")
	}
	state.SetSetup("a", SetupMemory{Dismissed: true})
	closeState(t, state)
	if !bytes.Equal(readFile(t, name), original) {
		t.Fatal("overwrote future state")
	}
}

// TestSetupKeyKeepsUserCase checks that the setup memory of a host folds
// the host's case but not the user's: Alice and alice are two accounts.
func TestSetupKeyKeepsUserCase(t *testing.T) {
	s := openState(t, filepath.Join(t.TempDir(), "state.json"))
	defer closeState(t, s)
	s.SetSetup("Alice@Host:2222", SetupMemory{Dismissed: true})
	if got := s.Setup("Alice@host:2222"); !got.Dismissed {
		t.Errorf("the host's case split the memory: %+v", got)
	}
	if got := s.Setup("alice@host:2222"); got.Dismissed {
		t.Errorf("another user got the memory: %+v", got)
	}
	s.SetSetup("Dev-HK", SetupMemory{Dismissed: true})
	if got := s.Setup("dev-hk"); !got.Dismissed {
		t.Errorf("an alias's case split the memory: %+v", got)
	}
}
