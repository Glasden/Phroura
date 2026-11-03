package main

import (
	"context"
	"encoding/json"
	"errors"
	"io/fs"
	"maps"
	"os"
	"path/filepath"
	"sync"
	"time"

	"github.com/egoist/mygo"
)

// windowStates keeps where the user left the window (WindowOptions.StateKey,
// docs/DESIGN.md §2.2) in window-state.json, as mygo's own store does, but
// saves it off the main thread (AGENTS.md invariant 8): mygo saves as the
// window closes, and on Windows a file another process holds open fails the
// rename, which mygo's store retries for seconds. The states are read as
// it opens, before the event loop starts, like settings.json; mygo asks
// for them on the main thread as the window is created.
type windowStates struct {
	path    string
	loaded  map[string]mygo.WindowState
	loadErr error

	mu      sync.Mutex
	pending map[string]mygo.WindowState // nil when saved
	err     error                       // the last save's
	wake    chan struct{}
	done    chan struct{}
	closing bool
}

func openWindowStates(path string) *windowStates {
	s := &windowStates{path: path, wake: make(chan struct{}, 1), done: make(chan struct{})}
	s.loaded, s.loadErr = readWindowStates(path)
	go s.run()
	return s
}

// LoadWindowStates returns the states read as the store opened.
func (s *windowStates) LoadWindowStates() (map[string]mygo.WindowState, error) {
	return maps.Clone(s.loaded), s.loadErr
}

func readWindowStates(path string) (map[string]mygo.WindowState, error) {
	data, err := os.ReadFile(path)
	if errors.Is(err, fs.ErrNotExist) {
		return nil, nil
	} else if err != nil {
		return nil, err
	}
	var states map[string]mygo.WindowState
	// A damaged file is ignored, and replaced by the next save.
	if err := json.Unmarshal(data, &states); err != nil {
		return nil, err
	}
	return states, nil
}

// SaveWindowStates hands states to the writer and returns at once.
func (s *windowStates) SaveWindowStates(states map[string]mygo.WindowState) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.closing {
		return errors.New("window states closed")
	}
	s.pending = maps.Clone(states)
	select {
	case s.wake <- struct{}{}:
	default:
	}
	return nil
}

// Close waits, until ctx ends, for the states handed over to be saved,
// and returns the last save's error.
func (s *windowStates) Close(ctx context.Context) error {
	s.mu.Lock()
	if !s.closing {
		s.closing = true
		close(s.wake)
	}
	s.mu.Unlock()
	select {
	case <-s.done:
	case <-ctx.Done():
		return ctx.Err()
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.err
}

func (s *windowStates) run() {
	defer close(s.done)
	for range s.wake {
		s.flush()
	}
	s.flush()
}

func (s *windowStates) flush() {
	s.mu.Lock()
	states := s.pending
	s.pending = nil
	s.mu.Unlock()
	if states == nil {
		return
	}
	err := s.write(states)
	s.mu.Lock()
	s.err = err
	s.mu.Unlock()
}

// write replaces the file, retrying a rename the system reports failed for
// a while: an indexer or a scanner may hold the file.
func (s *windowStates) write(states map[string]mygo.WindowState) error {
	data, err := json.MarshalIndent(states, "", "  ")
	if err != nil {
		return err
	}
	if err := os.MkdirAll(filepath.Dir(s.path), 0o700); err != nil {
		return err
	}
	tmp := s.path + ".tmp"
	if err := os.WriteFile(tmp, data, 0o600); err != nil {
		return err
	}
	for attempt := 1; ; attempt++ {
		err = os.Rename(tmp, s.path)
		if err == nil || attempt == 10 {
			break
		}
		time.Sleep(time.Duration(attempt) * 100 * time.Millisecond)
	}
	if err != nil {
		os.Remove(tmp)
	}
	return err
}
