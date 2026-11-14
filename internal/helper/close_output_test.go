package helper

import (
	"fmt"
	"os"
	"path"
	"strings"
	"testing"

	"phroura/internal/proto"
)

// closeTool writes a fake tmux listing $217, $218 and $219, all created now.
// if-shell closes $217 and $218 by recording them in dir, and succeeds while
// doing nothing for $219, as tmux does when the creation time differs.
func closeTool(t *testing.T, e Env) string {
	t.Helper()
	dir := t.TempDir()
	tool := path.Join(dir, "tmux")
	// Echo the caller's dynamic -F separator exactly, as a real tmux server does.
	script := `#!/bin/sh
state=STATE
while [ "$#" -gt 0 ]; do
 case "$1" in
 list-sessions)
  shift; shift; fmt="$1"; sep=${fmt#*\}}; sep=${sep%%\#*}
  for id in 217 218 219; do
   [ -e "$state/closed-$id" ] || printf '$%s%s1772575200%s/tmp/private%s\n' "$id" "$sep" "$sep" "$sep"
  done
  exit 0;;
 if-shell)
  case "$4" in '$217'|'$218') : > "$state/closed-${4#\$}";; esac
  exit 0;;
 esac
 shift
done
exit 1
`
	script = strings.ReplaceAll(script, "1772575200", fmt.Sprint(e.now().Unix()))
	script = strings.ReplaceAll(script, "STATE", "'"+dir+"'")
	if err := os.WriteFile(tool, []byte(script), 0700); err != nil {
		t.Fatal(err)
	}
	return tool
}

// close says what it closed, a line each, and having closed a delegation ends
// with next like the other delegation commands (§7.7, §7.8).
func TestCloseSaysWhatItClosed(t *testing.T) {
	delegateCLIFast(t)
	e := delegateCLIEnv(t)
	a := delegateCLIMeta(e, 212, "a")
	b := delegateCLIMeta(e, 213, "b")
	delegateCLIWriteMeta(t, e, a, "")
	delegateCLIWriteMeta(t, e, b, "")
	tool := closeTool(t, e)
	e.LookPath = func(string) (string, error) { return tool, nil }
	code, out, stderr := runCLI(t, e, "close", "a", b.ID)
	want := "closed a (session ph-a)\nclosed " + b.ID + " (session ph-b)\nnext: phroura show\n"
	if code != 0 || out != want || stderr != "" {
		t.Fatalf("close: %d %q %q, want %q", code, out, stderr, want)
	}
	// A name with no record has nothing left to close: said on stderr only, and
	// not a failure (§7.8).
	code, out, stderr = runCLI(t, e, "close", "absent")
	if code != 0 || out != "" || stderr != "phroura: absent: nothing to close (no delegation of that name here; closed ones are cleaned up)\n" {
		t.Fatalf("close of a name not there: %d %q %q", code, out, stderr)
	}
}

// The conditional kill succeeds without closing anything when the creation
// time differs, so closed is said only once the session is seen gone.
func TestCloseSaysClosedOnlyWhenTheSessionIsGone(t *testing.T) {
	delegateCLIFast(t)
	e := delegateCLIEnv(t)
	a := delegateCLIMeta(e, 212, "a")
	c := delegateCLIMeta(e, 214, "c")
	delegateCLIWriteMeta(t, e, a, "")
	delegateCLIWriteMeta(t, e, c, "")
	tool := closeTool(t, e)
	e.LookPath = func(string) (string, error) { return tool, nil }
	code, out, stderr := runCLI(t, e, "close", "c", "a")
	if code != 1 || out != "closed a (session ph-a)\nnext: phroura show\n" || !strings.Contains(stderr, "still running") {
		t.Fatalf("close of a session that stays: %d %q %q", code, out, stderr)
	}
}

// close prints a session name an agent may have chosen: the channel token in it
// is replaced like every other delegation command's output (invariant 3).
func TestCloseRedactsTheChannelToken(t *testing.T) {
	delegateCLIFast(t)
	e := delegateCLIEnv(t)
	home, _ := e.homeDir()
	run := path.Join(home, proto.RunDir)
	if err := os.MkdirAll(run, 0700); err != nil {
		t.Fatal(err)
	}
	token := "sentinel-channel-token"
	if err := os.WriteFile(path.Join(run, proto.TokenName), []byte(token), 0600); err != nil {
		t.Fatal(err)
	}
	a := delegateCLIMeta(e, 212, "a")
	a.Session = "ph-" + token + "-1"
	delegateCLIWriteMeta(t, e, a, "")
	tool := closeTool(t, e)
	e.LookPath = func(string) (string, error) { return tool, nil }
	code, out, stderr := runCLI(t, e, "close", "a")
	if code != 0 || strings.Contains(out+stderr, token) || out != "closed a (session ph-[redacted]-1)\nnext: phroura show\n" {
		t.Fatalf("close output: %d %q %q", code, out, stderr)
	}
}
