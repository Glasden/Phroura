package main

import (
	"context"
	"os"
	"path/filepath"
	"reflect"
	"testing"
	"time"

	"github.com/egoist/mygo"
)

// TestWindowStates checks the window state store: a save returns at once
// and reaches the file by Close, which the next run reads back; a missing
// or damaged file gives no states.
func TestWindowStates(t *testing.T) {
	path := filepath.Join(t.TempDir(), "dir", "window-state.json")
	s := openWindowStates(path)
	if states, err := s.LoadWindowStates(); states != nil || err != nil {
		t.Fatalf("missing file: %v %v", states, err)
	}
	first := map[string]mygo.WindowState{"main": {X: 10, Y: 20, Width: 1440, Height: 900}}
	last := map[string]mygo.WindowState{"main": {X: 30, Y: 40, Width: 1280, Height: 800, Maximized: true}}
	if err := s.SaveWindowStates(first); err != nil {
		t.Fatal(err)
	}
	if err := s.SaveWindowStates(last); err != nil {
		t.Fatal(err)
	}
	delete(last, "main") // the store keeps its own copy
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	if err := s.Close(ctx); err != nil {
		t.Fatal(err)
	}
	if err := s.SaveWindowStates(first); err == nil {
		t.Fatal("saved after Close")
	}
	got, err := openWindowStates(path).LoadWindowStates()
	if want := map[string]mygo.WindowState{"main": {X: 30, Y: 40, Width: 1280, Height: 800, Maximized: true}}; err != nil || !reflect.DeepEqual(got, want) {
		t.Fatalf("read back %v (%v)", got, err)
	}
	if _, err := os.Stat(path + ".tmp"); err == nil {
		t.Fatal("temporary file left")
	}
	if err := os.WriteFile(path, []byte("{"), 0o600); err != nil {
		t.Fatal(err)
	}
	if states, err := openWindowStates(path).LoadWindowStates(); states != nil || err == nil {
		t.Fatalf("damaged file: %v %v", states, err)
	}
}
