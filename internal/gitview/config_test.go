package gitview

import (
	"bytes"
	"errors"
	"os"
	"os/exec"
	"path"
	"strings"
	"testing"
)

func TestViewConfigRoundTrip(t *testing.T) {
	git, err := exec.LookPath("git")
	if err != nil {
		t.Skip("git is unavailable")
	}
	records := []string{
		"core.bare\nfalse",
		"core.ignorecase",
		"core.attributesfile\n a \"b\" \\ c\t\nnext\b\r",
		"remote.Te.Am \"quoted\" \\.url\nurl-to-replace",
		"remote.Te.Am \"quoted\" \\.fetch\n+refs/heads/*:refs/remotes/Team/*",
		"branch.Mixed.Case.remote\nTeam",
		"branch.Mixed.Case.merge\nrefs/heads/one",
		"branch.Mixed.Case.merge\nrefs/heads/two",
		"submodule.A.Component.ignore\ndirty",
		"submodule.active\n",
		"index.version\n4",
	}
	want := append([]string(nil), records...)
	want[3] = strings.Replace(want[3], "url-to-replace", "phroura-view-redacted", 1)
	records = append(records,
		"include.path\nignored", "core.fsmonitor\ntrue", "core.worktree\nignored",
		"color.ui\nalways", "filter.test.clean\nignored", "remote.Team.promisor\nno",
		"diff.test.textconv\nignored", "extensions.worktreeconfig", "branch.invalid\rname.merge\nignored",
	)
	input := []byte(strings.Join(records, "\x00") + "\x00")
	config, worktree, err := filterConfig(input)
	if err != nil || !worktree {
		t.Fatalf("filterConfig: worktree=%t err=%v", worktree, err)
	}
	file := path.Join(t.TempDir(), "config")
	if err := os.WriteFile(file, config, 0600); err != nil {
		t.Fatal(err)
	}
	cmd := exec.CommandContext(t.Context(), git, "config", "-f", file, "--list", "-z")
	out, err := cmd.CombinedOutput()
	if expected := []byte(strings.Join(want, "\x00") + "\x00"); err != nil || !bytes.Equal(out, expected) {
		t.Fatalf("round trip = %q, err %v; want %q", out, err, expected)
	}
}

func TestViewConfigRejectsUnsupportedSettings(t *testing.T) {
	for _, tc := range []struct {
		key  string
		want error
	}{
		{"extensions.partialclone\norigin", ErrPartialClone},
		{"remote.Team.With.Dots.promisor", ErrPartialClone},
		{"remote.Team\rName.promisor\ntrue", ErrPartialClone},
		{"remote.Team\rName.promisor\nfalse", nil},
		{"extensions.Team\rName.unknown\ntrue", errView},
		{"remote.origin.promisor\ntrue", ErrPartialClone},
		{"remote.origin.promisor\ninvalid", ErrPartialClone},
		{"extensions.unknown\ntrue", errView},
		{"remote.origin.promisor\n0k", nil},
		{"extensions.partialclone\n", nil},
	} {
		if _, _, err := filterConfig([]byte(tc.key + "\x00")); !errors.Is(err, tc.want) {
			t.Errorf("%q: %v; want %v", tc.key, err, tc.want)
		}
	}
}
