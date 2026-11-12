package helper

import (
	"context"
	"fmt"
	"math/rand/v2"
	"os"
	"os/exec"
	"path"
	"strings"
	"testing"
)

func TestChatTurnCounts(t *testing.T) {
	for _, tc := range []struct {
		old, now string
		add, del int
	}{
		{"same\n", "same\n", 0, 0}, {"", "a\nb", 2, 0}, {"a\nb\n", "", 0, 2}, {"a\n", "a", 1, 1}, {"a", "a\n", 1, 1},
		{"a\nb\na\n", "a\na\nb\n", 1, 1},
	} {
		add, del, ok := chatTurnCounts(context.Background(), &tc.old, &tc.now)
		if !ok || add != tc.add || del != tc.del {
			t.Fatalf("%q -> %q: %d/%d %v", tc.old, tc.now, add, del, ok)
		}
	}
	old := "before\n"
	now := strings.Repeat("new\n", 4097)
	if _, _, ok := chatTurnCounts(context.Background(), &old, &now); ok {
		t.Fatal("distance over 4096 accepted")
	}
	now = strings.Repeat("new\n", 4095)
	if a, d, ok := chatTurnCounts(context.Background(), &old, &now); !ok || a != 4095 || d != 1 {
		t.Fatal("distance 4096 rejected")
	}
	old = strings.Repeat("old\n", 2049)
	now = strings.Repeat("new\n", 2049)
	if _, _, ok := chatTurnCounts(context.Background(), &old, &now); ok {
		t.Fatal("equal length distance over 4096 accepted")
	}
}

func TestChatTurnCountsMinimal(t *testing.T) {
	rng := rand.New(rand.NewPCG(1, 2))
	for attempt := 0; attempt < 300; attempt++ {
		makeText := func() string {
			var b strings.Builder
			for n := rng.IntN(15); n > 0; n-- {
				fmt.Fprintf(&b, "%d\n", rng.IntN(4))
			}
			return b.String()
		}
		old, now := makeText(), makeText()
		a, b := chatTurnLines(old), chatTurnLines(now)
		dp := make([][]int, len(a)+1)
		for i := range dp {
			dp[i] = make([]int, len(b)+1)
		}
		for i := 1; i <= len(a); i++ {
			for j := 1; j <= len(b); j++ {
				if a[i-1] == b[j-1] {
					dp[i][j] = dp[i-1][j-1] + 1
				} else {
					dp[i][j] = max(dp[i-1][j], dp[i][j-1])
				}
			}
		}
		add, del, ok := chatTurnCounts(context.Background(), &old, &now)
		common := dp[len(a)][len(b)]
		if !ok || add != len(b)-common || del != len(a)-common {
			t.Fatalf("nonminimal counts %d/%d", add, del)
		}
	}
}

func TestChatTurnCountsGitNumstat(t *testing.T) {
	git, err := exec.LookPath("git")
	if err != nil {
		t.Skip("git unavailable")
	}
	for _, tc := range []struct{ old, now string }{
		{"a\nb\nc\n", "a\nx\nc\ny"}, {"a\n", "a"}, {"", "x\ny\n"}, {"one\ntwo", ""},
	} {
		dir := t.TempDir()
		a, b := path.Join(dir, "old"), path.Join(dir, "new")
		if err := os.WriteFile(a, []byte(tc.old), 0600); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(b, []byte(tc.now), 0600); err != nil {
			t.Fatal(err)
		}
		out, err := exec.Command(git, "diff", "--no-index", "--numstat", "--", a, b).Output()
		if exit, ok := err.(*exec.ExitError); err != nil && (!ok || exit.ExitCode() != 1) {
			t.Fatal(err)
		}
		var add, del int
		if _, err := fmt.Sscanf(string(out), "%d\t%d", &add, &del); err != nil {
			t.Fatal(err)
		}
		gotAdd, gotDel, ok := chatTurnCounts(context.Background(), &tc.old, &tc.now)
		if !ok || gotAdd != add || gotDel != del {
			t.Fatalf("git %d/%d, helper %d/%d", add, del, gotAdd, gotDel)
		}
	}
}
