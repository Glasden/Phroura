package delegation

import (
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path"
	"time"

	"phroura/internal/proto"
)

// WriteOnce publishes a complete 0600 file exclusively using a hard link.
func WriteOnce(dir, name string, data []byte) (bool, error) {
	f, err := os.CreateTemp(dir, ".delegation-*")
	if err != nil {
		return false, err
	}
	defer os.Remove(f.Name())
	if _, err = f.Write(data); err != nil {
		f.Close()
		return false, err
	}
	if err = f.Close(); err != nil {
		return false, err
	}
	err = os.Link(f.Name(), path.Join(dir, name))
	if os.IsExist(err) {
		return false, nil
	}
	return err == nil, err
}

// Replace atomically publishes a complete 0600 file, replacing an older result,
// in the round directory root holds: a path swapped for another directory since
// root was opened, the lock taken and the checks run, is not where it lands.
// Callers serialize read/run/replace operations with the round directory lock.
func Replace(root *os.Root, name string, data []byte) error {
	var random [8]byte
	if _, err := rand.Read(random[:]); err != nil {
		return err
	}
	tmp := ".delegation-" + hex.EncodeToString(random[:])
	f, err := root.OpenFile(tmp, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0600)
	if err != nil {
		return err
	}
	defer root.Remove(tmp)
	if _, err = f.Write(data); err != nil {
		f.Close()
		return err
	}
	if err = f.Close(); err != nil {
		return err
	}
	return root.Rename(tmp, name)
}

// Caller is an opaque harness conversation and task identity.
type Caller struct {
	Conversation string `json:"conversation,omitempty"`
	Task         string `json:"task,omitempty"`
	Review       string `json:"review,omitempty"`
	// At is when the command started, RFC 3339 in UTC: where a Chat places the
	// round when the record never names Task (ADR-0052).
	At string `json:"at,omitempty"`
}

// ReadCaller accepts legacy empty/non-JSON announced files as unknown callers.
func ReadCaller(data []byte) Caller {
	var caller Caller
	wire := struct {
		*Caller
		Review json.RawMessage `json:"review"`
	}{Caller: &caller}
	if json.Unmarshal(data, &wire) != nil {
		return Caller{}
	}
	var review string
	if json.Unmarshal(wire.Review, &review) == nil && proto.ValidDelegationName(review) {
		caller.Review = review
	}
	return caller
}

// Claim claims a round for reporting exactly once, preserving the first caller.
func Claim(dir string, callers ...Caller) (bool, error) {
	var caller Caller
	if len(callers) > 0 {
		caller = callers[0]
	}
	data, _ := json.Marshal(caller)
	return WriteOnce(dir, "announced", data)
}

// Claimed reports whether a round has been announced.
func Claimed(dir string) bool { _, err := os.Stat(path.Join(dir, "announced")); return err == nil }

// Lease holds an exclusive nonblocking flock on a round's read-only metadata.
type Lease struct{ file *os.File }

// TryLease obtains a lease without waiting.
func TryLease(metaPath string) (*Lease, bool) {
	f, err := os.Open(metaPath)
	if err != nil {
		return nil, false
	}
	if err = lockFile(f, true); err != nil {
		f.Close()
		return nil, false
	}
	return &Lease{file: f}, true
}

// Release closes the lease; repeated releases are harmless.
func (l *Lease) Release() {
	if l != nil && l.file != nil {
		l.file.Close()
		l.file = nil
	}
}

// LeaseHeld reports whether an exclusive lease blocks a shared lock.
func LeaseHeld(metaPath string) bool {
	f, err := os.Open(metaPath)
	if err != nil {
		return false
	}
	defer f.Close()
	return exclusiveLeaseHeld(f)
}

// NeedsUserMark returns the last reported block's timestamp.
func NeedsUserMark(dir string) string {
	return notificationMark(dir, proto.SpawnNeedsUserFile)
}

func notificationMark(dir, name string) string {
	const maxMark = 64 // RFC3339Nano timestamps and 32-byte event IDs
	root, err := os.OpenRoot(dir)
	if err != nil {
		return ""
	}
	defer root.Close()
	before, err := root.Lstat(name)
	if err != nil || !before.Mode().IsRegular() || before.Size() > maxMark {
		return ""
	}
	f, err := openFactsFile(root, name)
	if err != nil {
		return ""
	}
	defer f.Close()
	info, err := f.Stat()
	if err != nil || !info.Mode().IsRegular() || !os.SameFile(before, info) {
		return ""
	}
	data, err := io.ReadAll(io.LimitReader(f, maxMark+1))
	if err != nil || len(data) > maxMark {
		return ""
	}
	return string(data)
}

// ClaimNeedsUser reports a block once across concurrent observers. It returns
// true with an error if publication fails, allowing at-least-once reporting.
// Timestamps are monotonic: a delayed observer cannot replace a newer block.
func ClaimNeedsUser(dir, at string) (bool, error) {
	incoming, err := time.Parse(time.RFC3339Nano, at)
	if err != nil {
		return false, errors.New("invalid needs_user timestamp")
	}
	lock, err := lockNotification(dir)
	if err != nil {
		return false, err
	}
	defer lock.Close()
	stored, parseErr := time.Parse(time.RFC3339Nano, NeedsUserMark(dir))
	if parseErr == nil && !incoming.After(stored) {
		return false, nil
	}
	return true, writeNotification(dir, proto.SpawnNeedsUserFile, at)
}

// QuietMark returns the last event ID for which a quiet period was reported.
func QuietMark(dir string) string {
	return notificationMark(dir, proto.SpawnQuietFile)
}

// ClaimQuiet reports a quiet period once. current verifies, under the same
// directory lock as needs_user, that this is still the latest observed period.
func ClaimQuiet(dir, event string, current func() bool) (bool, error) {
	lock, err := lockNotification(dir)
	if err != nil {
		return false, err
	}
	defer lock.Close()
	if QuietMark(dir) == event || !current() {
		return false, nil
	}
	return true, writeNotification(dir, proto.SpawnQuietFile, event)
}

func lockNotification(dir string) (*os.File, error) {
	lock, err := os.Open(dir)
	if err != nil {
		return nil, err
	}
	deadline := time.Now().Add(2 * time.Second)
	for {
		err = lockFile(lock, true)
		if err == nil {
			return lock, nil
		}
		if !lockBusy(err) {
			lock.Close()
			return nil, err
		}
		remaining := time.Until(deadline)
		if remaining <= 0 {
			lock.Close()
			return nil, fmt.Errorf("notification lock: timed out: %w", err)
		}
		time.Sleep(min(20*time.Millisecond, remaining))
	}
}

func writeNotification(dir, name, mark string) error {
	f, err := os.CreateTemp(dir, ".delegation-notification-*")
	if err != nil {
		return err
	}
	defer os.Remove(f.Name())
	if _, err = f.WriteString(mark); err != nil {
		f.Close()
		return err
	}
	if err = f.Close(); err != nil {
		return err
	}
	return os.Rename(f.Name(), path.Join(dir, name))
}
