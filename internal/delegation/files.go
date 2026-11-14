package delegation

import (
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path"
	"time"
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
	// At is when the command started, RFC 3339 in UTC: where a Chat places the
	// round when the record never names Task (ADR-0052).
	At string `json:"at,omitempty"`
}

// ReadCaller accepts legacy empty/non-JSON announced files as unknown callers.
func ReadCaller(data []byte) Caller {
	var caller Caller
	if json.Unmarshal(data, &caller) != nil {
		return Caller{}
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
	data, err := os.ReadFile(path.Join(dir, "needs_user"))
	if err != nil {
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
	lock, err := os.Open(dir)
	if err != nil {
		return false, err
	}
	defer lock.Close()
	deadline := time.Now().Add(2 * time.Second)
	for {
		err = lockFile(lock, true)
		if err == nil {
			break
		}
		if !lockBusy(err) {
			return false, err
		}
		remaining := time.Until(deadline)
		if remaining <= 0 {
			return false, fmt.Errorf("needs_user lock: timed out: %w", err)
		}
		time.Sleep(min(20*time.Millisecond, remaining))
	}
	data, err := os.ReadFile(path.Join(dir, "needs_user"))
	if err == nil {
		stored, parseErr := time.Parse(time.RFC3339Nano, string(data))
		if parseErr == nil && !incoming.After(stored) {
			return false, nil
		}
	}
	if err := markNeedsUser(dir, at); err != nil {
		return true, err
	}
	return true, nil
}

func markNeedsUser(dir, at string) error {
	f, err := os.CreateTemp(dir, ".needs-user-*")
	if err != nil {
		return err
	}
	defer os.Remove(f.Name())
	if _, err = f.WriteString(at); err != nil {
		f.Close()
		return err
	}
	if err = f.Close(); err != nil {
		return err
	}
	return os.Rename(f.Name(), path.Join(dir, "needs_user"))
}
