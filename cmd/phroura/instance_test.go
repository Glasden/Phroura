package main

import (
	"errors"
	"testing"
	"time"
)

func TestWaitToHold(t *testing.T) {
	failed := errors.New("no such directory")
	tries := func(results ...bool) (func() (bool, error), *int) {
		calls := 0
		return func() (bool, error) {
			calls++
			return results[min(calls, len(results))-1], nil
		}, &calls
	}

	hold, calls := tries(true)
	if held, waited, err := waitToHold(hold, time.Minute, time.Millisecond); !held || waited || err != nil || *calls != 1 {
		t.Errorf("free at once: held %v, waited %v, err %v, %d calls", held, waited, err, *calls)
	}

	hold, calls = tries(false, false, true)
	if held, waited, err := waitToHold(hold, time.Minute, time.Millisecond); !held || !waited || err != nil || *calls != 3 {
		t.Errorf("free later: held %v, waited %v, err %v, %d calls", held, waited, err, *calls)
	}

	// An instance that never lets go does not keep this one from starting.
	hold, _ = tries(false)
	if held, _, err := waitToHold(hold, 5*time.Millisecond, time.Millisecond); held || err != nil {
		t.Errorf("never free: held %v, err %v", held, err)
	}

	// A file that cannot be opened is not worth waiting for.
	calls2 := 0
	_, _, err := waitToHold(func() (bool, error) { calls2++; return false, failed }, time.Minute, time.Millisecond)
	if !errors.Is(err, failed) || calls2 != 1 {
		t.Errorf("failing: err %v, %d calls", err, calls2)
	}
}

// The wait outlasts the cleanup it waits for, or it would start in the middle
// of what it is there to avoid.
func TestLastInstanceTimeoutOutlastsCleanup(t *testing.T) {
	if lastInstanceTimeout <= teardownTimeout+windowStateTimeout {
		t.Errorf("waits %v for a cleanup of up to %v", lastInstanceTimeout, teardownTimeout+windowStateTimeout)
	}
}
