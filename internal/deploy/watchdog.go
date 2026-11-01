package deploy

import (
	"sync"
	"time"
)

// idleWatchdog counts completed SFTP operations and forward upload progress.
// It is paused while exec has its own deadline. A callback racing with a
// reset checks the deadline again before declaring the connection stalled.
type idleWatchdog struct {
	mu       sync.Mutex
	timeout  time.Duration
	timer    *time.Timer
	deadline time.Time
	active   bool
	expire   func()
}

func newIdleWatchdog(timeout time.Duration, expire func()) *idleWatchdog {
	return &idleWatchdog{timeout: timeout, expire: expire}
}
func (w *idleWatchdog) touch() {
	w.mu.Lock()
	defer w.mu.Unlock()
	w.active = true
	w.deadline = time.Now().Add(w.timeout)
	if w.timer == nil {
		w.timer = time.AfterFunc(w.timeout, w.check)
	} else {
		w.timer.Reset(w.timeout)
	}
}
func (w *idleWatchdog) check() {
	w.mu.Lock()
	defer w.mu.Unlock()
	if !w.active {
		return
	}
	if left := time.Until(w.deadline); left > 0 {
		w.timer.Reset(left)
		return
	}
	w.active = false
	w.expire()
}
func (w *idleWatchdog) pause() {
	w.mu.Lock()
	defer w.mu.Unlock()
	w.active = false
	if w.timer != nil {
		w.timer.Stop()
	}
}
