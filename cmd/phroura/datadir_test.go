package main

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/egoist/mygo"
)

// The installed terminal keeps its data where earlier versions did,
// %AppData%\Phroura: a build without the e2e tag keeps the name.
func TestAppName(t *testing.T) {
	if appName != "Phroura" {
		t.Fatalf("appName = %q", appName)
	}
	if got := windowTitle("ora1"); got != "ora1 — Phroura" {
		t.Errorf("windowTitle = %q", got)
	}
}

// -data moves the user data directory and WebView2's profile into the
// given directory, made absolute and created; a WEBVIEW2_USER_DATA_FOLDER
// already set wins.
func TestUseDataDir(t *testing.T) {
	t.Cleanup(func() { mygo.App.SetPath(mygo.PathUserData, "") })

	t.Run("absolute", func(t *testing.T) {
		t.Setenv(webViewDataEnv, "")
		dir := filepath.Join(t.TempDir(), "run", "data")
		if err := useDataDir(dir); err != nil {
			t.Fatal(err)
		}
		if got, err := mygo.App.Path(mygo.PathUserData); err != nil || got != dir {
			t.Errorf("user data = %q, %v; want %q", got, err, dir)
		}
		if fi, err := os.Stat(dir); err != nil || !fi.IsDir() {
			t.Errorf("data dir not made: %v", err)
		}
		if got := os.Getenv(webViewDataEnv); got != filepath.Join(dir, "WebView2") {
			t.Errorf("%s = %q", webViewDataEnv, got)
		}
	})

	t.Run("relative", func(t *testing.T) {
		t.Setenv(webViewDataEnv, "")
		wd := t.TempDir()
		t.Chdir(wd)
		if err := useDataDir("data"); err != nil {
			t.Fatal(err)
		}
		want := filepath.Join(wd, "data")
		if got, _ := mygo.App.Path(mygo.PathUserData); got != want {
			t.Errorf("user data = %q, want %q", got, want)
		}
	})

	t.Run("webview env set", func(t *testing.T) {
		own := filepath.Join(t.TempDir(), "profile")
		t.Setenv(webViewDataEnv, own)
		if err := useDataDir(filepath.Join(t.TempDir(), "data")); err != nil {
			t.Fatal(err)
		}
		if got := os.Getenv(webViewDataEnv); got != own {
			t.Errorf("%s = %q, want %q", webViewDataEnv, got, own)
		}
	})
}
