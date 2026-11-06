package helper

import (
	"context"
	"encoding/json"
	"os"
	"os/exec"
	"path"
	"reflect"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"phroura/internal/proto"
)

func TestTmuxSearchMatches(t *testing.T) {
	for _, tc := range []struct {
		name, capture, text string
		want                []tmuxSearchMatch
	}{
		{"smart case", "Foo fOO foo\n", "foo", []tmuxSearchMatch{{0, 8, 11}, {0, 4, 7}, {0, 0, 3}}},
		{"uppercase", "Foo FOO foo\n", "FOO", []tmuxSearchMatch{{0, 4, 7}}},
		{"non ASCII exact", "É é E e\n", "é", []tmuxSearchMatch{{0, 2, 3}}},
		{"non overlapping", "aaaaa\n", "aa", []tmuxSearchMatch{{0, 2, 4}, {0, 0, 2}}},
		{"newest first", "needle\nfiller\n中文 needle needle\n\n\n", "needle", []tmuxSearchMatch{{2, 12, 18}, {2, 5, 11}, {4, 0, 6}}},
		{"combining", "e\u0301\u200d needle\n", "needle", []tmuxSearchMatch{{0, 2, 8}}},
		{"CJK", "旧错误\n中文 错误\n", "错误", []tmuxSearchMatch{{0, 5, 9}, {1, 2, 6}}},
		{"literal", "a.b aab\n", "a.b", []tmuxSearchMatch{{0, 0, 3}}},
		{"missing", "plain\n", "missing", nil},
	} {
		t.Run(tc.name, func(t *testing.T) {
			if got := tmuxSearchMatches(tc.capture, tc.text); !reflect.DeepEqual(got, tc.want) {
				t.Fatalf("matches = %+v, want %+v", got, tc.want)
			}
		})
	}
	if got := tmuxSearchMatches(strings.Repeat("x\n", maxTmuxSearchMatches+1), "x"); len(got) != maxTmuxSearchMatches || got[0].fromBottom != 0 {
		t.Fatalf("match limit: count=%d", len(got))
	}
	if got := tmuxSearchMatches(strings.Repeat("x", maxTmuxSearchMatches+1)+"\n", "x"); len(got) != maxTmuxSearchMatches {
		t.Fatalf("single line match limit: count=%d", len(got))
	}
}

func TestTmuxSearchWidth(t *testing.T) {
	for _, tc := range []struct {
		text string
		want int
	}{
		{"ASCII", 5}, {"中文", 4}, {"e\u0301\u20dd\u200d", 1},
		{"\u1100\u115f\u2e80\ua4cf\uac00\ud7a3\uf900\ufaff\ufe30\ufe6f\uff00\uff60\uffe0\uffe6\U0001f300\U0001f64f\U0001f900\U0001f9ff\U00020000\U0003fffd", 40},
		{"\u1160\ua4d0\ud7a4\ufb00\ufe70\uff61\uffe7\U0001f650\U0001fa00\U0003fffe", 10},
	} {
		if got := tmuxSearchWidth(tc.text); got != tc.want {
			t.Errorf("width = %d, want %d", got, tc.want)
		}
	}
}

func TestTmuxSearchSelected(t *testing.T) {
	matches := []tmuxSearchMatch{{2, 8, 14}, {2, 2, 8}, {4, 0, 6}}
	for _, tc := range []struct{ row, x, want int }{
		{2, 8, 1}, // a start wins over another match's end
		{2, 14, 1}, {2, 2, 2}, {2, 5, 2}, {4, 6, 3},
		{2, 0, 0}, {3, 2, 0},
	} {
		if got := tmuxSearchSelected(matches, tmuxSearchPosition{active: true, found: true, fromBottom: tc.row, x: tc.x}); got != tc.want {
			t.Errorf("row=%d x=%d: selected=%d, want %d", tc.row, tc.x, got, tc.want)
		}
	}
	for _, p := range []tmuxSearchPosition{{active: true}, {found: true}} {
		if tmuxSearchSelected(matches, p) != 0 {
			t.Error("inactive or missing match has a selection")
		}
	}
}

func TestTmuxSearchReal(t *testing.T) {
	env, runner, _ := privateTmux(t, "/bin/sh")
	const session = "ph-search-1"
	const target = "=" + session + ":"
	content := "old needle\n" + strings.Repeat("filler\n", 40) + "middle needle\n中文 needle needle\nsingle -dash --long semi; 中文搜索 Foo\nsearch-ready\n"
	// Printed outright: a shell's echo and prompt would add matches.
	mustTmux(t, runner, "-f", "/dev/null", "new-session", "-d", "-s", session, "-x", "80", "-y", "8",
		"printf '%s' "+shellQuote(content)+"; exec /bin/cat")
	deadline := time.Now().Add(5 * time.Second)
	for {
		out := mustTmux(t, runner, "capture-pane", "-p", "-S", "-", "-E", "-", "-t", target)
		if strings.Contains(out, "search-ready") {
			break
		}
		if time.Now().After(deadline) {
			t.Fatal("fixture output did not arrive")
		}
		time.Sleep(10 * time.Millisecond)
	}
	p := newServePeer(t, env, "--tmux-socket", runner.socket)
	p.hello(t)
	search := func(action, text string, want proto.TmuxSearchResult) {
		t.Helper()
		var got proto.TmuxSearchResult
		if err := p.call(proto.MethodTmuxSearch, proto.TmuxSearchParams{Session: session, Action: action, Text: text}, &got); err != nil {
			t.Fatal(err)
		}
		if got != want {
			t.Fatalf("action=%s: result=%+v, want %+v", action, got, want)
		}
	}
	hit := func(total, selected int) proto.TmuxSearchResult {
		return proto.TmuxSearchResult{Active: true, Found: true, Total: total, Selected: selected}
	}
	search(proto.TmuxSearchFind, "needle", hit(4, 1))
	// The first two are on one row: the ordinal must move all the same.
	for _, selected := range []int{2, 3, 4, 1, 2} {
		search(proto.TmuxSearchNext, "", hit(4, selected))
	}
	search(proto.TmuxSearchPrevious, "", hit(4, 1))
	search(proto.TmuxSearchNext, "", hit(4, 2))
	search(proto.TmuxSearchPrevious, "", hit(4, 1))
	search(proto.TmuxSearchPrevious, "", hit(4, 4))
	search(proto.TmuxSearchNext, "", hit(4, 1))
	for _, text := range []string{"single", "-dash", "--long", "--", "semi;", "中文搜索", "foo"} {
		search(proto.TmuxSearchFind, text, hit(1, 1))
		search(proto.TmuxSearchNext, "", hit(1, 1))
		search(proto.TmuxSearchPrevious, "", hit(1, 1))
		search(proto.TmuxSearchNext, "", hit(1, 1))
	}
	for _, text := range []string{"FOO", "absent-search-text", "-absent-search-text"} {
		search(proto.TmuxSearchFind, text, proto.TmuxSearchResult{Active: true})
	}
	search(proto.TmuxSearchEnd, "", proto.TmuxSearchResult{})
	if got := mustTmux(t, runner, "display-message", "-p", "-t", target, "#{pane_in_mode}"); got != "0" {
		t.Fatalf("end left pane_in_mode=%s", got)
	}
	search(proto.TmuxSearchEnd, "", proto.TmuxSearchResult{})
	search(proto.TmuxSearchFind, "needle", hit(4, 1))
	mustTmux(t, runner, "send-keys", "-t", target, "-X", "cancel")
	search(proto.TmuxSearchNext, "", proto.TmuxSearchResult{})
	search(proto.TmuxSearchPrevious, "", proto.TmuxSearchResult{})
	search(proto.TmuxSearchFind, "needle", hit(4, 1))
	// A serve restarted has no count: at least the match it stands on, and
	// no guess at the ordinal or the way it went.
	restarted := &serveState{tmux: runner}
	got, err := restarted.tmuxSearch(context.Background(), proto.TmuxSearchParams{Session: session, Action: proto.TmuxSearchPrevious})
	if err != nil || !got.Active || !got.Found || got.Total != 1 || got.Selected != 0 {
		t.Fatalf("without cache: result=%+v error=%v", got, err)
	}
	search(proto.TmuxSearchEnd, "", proto.TmuxSearchResult{})
	requireCode(t, p.call(proto.MethodTmuxSearch, proto.TmuxSearchParams{Session: "ph-missing-1", Action: proto.TmuxSearchFind, Text: "needle"}, nil), proto.CodeNotFound)
	if p.logs.String() != "" {
		t.Fatal("search produced serve diagnostics")
	}
}

// The search stays in the pane it began in, whichever the user goes to.
func TestTmuxSearchStaysInItsPane(t *testing.T) {
	_, runner, _ := privateTmux(t, "/bin/sh")
	const session = "ph-search-2"
	const target = "=" + session + ":"
	content := "needle one\nneedle two\nsearch-ready\n"
	program := "printf '%s' " + shellQuote(content) + "; exec /bin/cat"
	mustTmux(t, runner, "-f", "/dev/null", "new-session", "-d", "-s", session, "-x", "80", "-y", "24", program)
	first := strings.TrimSpace(mustTmux(t, runner, "display-message", "-p", "-t", target, "#{pane_id}"))
	second := strings.TrimSpace(mustTmux(t, runner, "split-window", "-d", "-P", "-F", "#{pane_id}", "-t", target, program))
	inMode := func(pane string) string {
		t.Helper()
		return strings.TrimSpace(mustTmux(t, runner, "display-message", "-p", "-t", pane, "#{pane_in_mode}"))
	}
	deadline := time.Now().Add(5 * time.Second)
	for !strings.Contains(mustTmux(t, runner, "capture-pane", "-p", "-t", first), "search-ready") ||
		!strings.Contains(mustTmux(t, runner, "capture-pane", "-p", "-t", second), "search-ready") {
		if time.Now().After(deadline) {
			t.Fatal("fixture output did not arrive")
		}
		time.Sleep(10 * time.Millisecond)
	}
	s := &serveState{tmux: runner}
	search := func(action, text string) proto.TmuxSearchResult {
		t.Helper()
		got, err := s.tmuxSearch(context.Background(), proto.TmuxSearchParams{Session: session, Action: action, Text: text})
		if err != nil {
			t.Fatalf("action=%s: %v", action, err)
		}
		return got
	}

	// end, after going to another pane, ends the search where it is.
	if got := search(proto.TmuxSearchFind, "needle"); !got.Found {
		t.Fatalf("find: %+v", got)
	}
	mustTmux(t, runner, "select-pane", "-t", second)
	search(proto.TmuxSearchEnd, "")
	if a, b := inMode(first), inMode(second); a != "0" || b != "0" {
		t.Fatalf("after end: first in mode %s, second %s", a, b)
	}

	// A hop from another pane ends it there, and says so.
	mustTmux(t, runner, "select-pane", "-t", first)
	search(proto.TmuxSearchFind, "needle")
	mustTmux(t, runner, "select-pane", "-t", second)
	if got := search(proto.TmuxSearchNext, ""); got.Active {
		t.Fatalf("next from another pane: %+v", got)
	}
	if a, b := inMode(first), inMode(second); a != "0" || b != "0" {
		t.Fatalf("after next: first in mode %s, second %s", a, b)
	}

	// A new text searches the pane the user is in now, the old one let go.
	mustTmux(t, runner, "select-pane", "-t", first)
	search(proto.TmuxSearchFind, "needle")
	mustTmux(t, runner, "select-pane", "-t", second)
	if got := search(proto.TmuxSearchFind, "two"); !got.Found {
		t.Fatalf("find in the other pane: %+v", got)
	}
	if a, b := inMode(first), inMode(second); a != "0" || b != "1" {
		t.Fatalf("after find: first in mode %s, second %s", a, b)
	}

	// Its pane closed under it: nothing is left to end, and no error.
	mustTmux(t, runner, "kill-pane", "-t", second)
	search(proto.TmuxSearchEnd, "")
}

func TestTmuxSearchServeInvalidParams(t *testing.T) {
	p := newServePeer(t, Env{})
	p.hello(t)
	for _, params := range []any{
		nil, map[string]any{"session": 1, "action": "find", "text": "x"},
		proto.TmuxSearchParams{Session: "ph-test-1", Action: "bad"},
		proto.TmuxSearchParams{Session: "bad:name", Action: proto.TmuxSearchEnd},
		proto.TmuxSearchParams{Session: "ph-test-1", Action: proto.TmuxSearchFind},
		proto.TmuxSearchParams{Session: "ph-test-1", Action: proto.TmuxSearchFind, Text: "x\nx"},
		proto.TmuxSearchParams{Session: "ph-test-1", Action: proto.TmuxSearchFind, Text: strings.Repeat("字", proto.MaxTmuxSearchText+1)},
	} {
		requireCode(t, p.call(proto.MethodTmuxSearch, params, nil), proto.CodeInvalidParams)
	}
}

func TestTmuxSearchNoTmux(t *testing.T) {
	t.Setenv("PATH", t.TempDir())
	env := testMethodEnv(t)
	env.LookPath = exec.LookPath
	p := newServePeer(t, env)
	p.hello(t)
	for _, action := range []string{proto.TmuxSearchFind, proto.TmuxSearchNext, proto.TmuxSearchPrevious, proto.TmuxSearchEnd} {
		requireCode(t, p.call(proto.MethodTmuxSearch, proto.TmuxSearchParams{Session: "ph-test-1", Action: action, Text: "sentinel-search-text"}, nil), proto.CodeUnsupported)
	}
}

// searchFakeRunner is a tmux of script's, on a private socket all the same:
// should the script ever run the real one, it stays off the default server.
func searchFakeRunner(t *testing.T, script string) tmuxRunner {
	t.Helper()
	dir := t.TempDir()
	executable := path.Join(dir, "tmux")
	if err := os.WriteFile(executable, []byte("#!/bin/sh\n"+script), 0o700); err != nil {
		t.Fatal(err)
	}
	return tmuxRunner{env: Env{LookPath: func(string) (string, error) { return executable, nil }}, socket: path.Join(dir, "tmux.sock")}
}

// TestTmuxSearchLeadingDash holds both ways tmux reads a text starting with "-",
// only one of which the tmux that runs TestTmuxSearchReal can show. Each ignores
// the form it does not read.
func TestTmuxSearchLeadingDash(t *testing.T) {
	for _, tc := range []struct {
		name, text, reads string // reads is the form that finds it
		want              []string
		found             bool
	}{
		{"before 3.6", "-dash", "plain", []string{"-dash"}, true},
		{"before 3.6, absent", "-gone", "", []string{"-gone", "-- -gone"}, false},
		{"3.6 and later", "-dash", "dashes", []string{"-dash", "-- -dash"}, true},
		{"3.6 and later, absent", "-gone", "", []string{"-gone", "-- -gone"}, false},
		{"no dash", "dash", "plain", []string{"dash"}, true},
		{"no dash, absent", "gone", "", []string{"gone"}, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			dir := t.TempDir()
			calls, found := path.Join(dir, "calls"), path.Join(dir, "found")
			hit := "[ -n \"\" ]"
			switch tc.reads {
			case "plain":
				hit = "[ \"$1\" != -- ]"
			case "dashes":
				hit = "[ \"$1\" = -- ]"
			}
			script := "case \"$4\" in\n-V) echo 'tmux 3.8';;\nhas-session|copy-mode) exit 0;;\ncapture-pane) echo '-dash dash';;\n" +
				"display-message) case \"$*\" in\n*pane_id*) echo '%1';;\n*) [ -e " + shellQuote(found) + " ] && echo '1|copy-mode|1|0|8|7|0' || echo '1|copy-mode|0|0|8|7|0';;\nesac;;\n" +
				"send-keys) if [ \"$8\" = search-backward-text ]; then shift 8; printf '%s\\n' \"$*\" >> " + shellQuote(calls) + "; if " + hit + "; then : > " + shellQuote(found) + "; fi; fi;;\nesac\n"
			s := &serveState{tmux: searchFakeRunner(t, script)}
			got, err := s.tmuxSearch(context.Background(), proto.TmuxSearchParams{Session: "ph-test-1", Action: proto.TmuxSearchFind, Text: tc.text})
			if err != nil || !got.Active || got.Found != tc.found {
				t.Fatalf("result=%+v error=%v, want found=%v", got, err, tc.found)
			}
			b, err := os.ReadFile(calls)
			if err != nil {
				t.Fatal(err)
			}
			if lines := strings.Split(strings.TrimSpace(string(b)), "\n"); !slices.Equal(lines, tc.want) {
				t.Fatalf("searched %q, want %q", lines, tc.want)
			}
		})
	}
}

func TestTmuxSearchVersions(t *testing.T) {
	for _, tc := range []struct {
		version string
		code    int
	}{
		{"1.9", proto.CodeUnsupported}, {"3.1c", proto.CodeUnsupported},
		{"3.2", proto.CodeNotFound}, {"3.3a", proto.CodeNotFound}, {"next-3.5", proto.CodeNotFound}, {"master", proto.CodeNotFound}, {"4.0", proto.CodeNotFound},
		{"unknown", proto.CodeInternalError},
	} {
		t.Run(tc.version, func(t *testing.T) {
			runner := searchFakeRunner(t, "case \"$4\" in\n-V) printf '%s\\n' "+shellQuote("tmux "+tc.version)+";;\nhas-session) echo \"can't find session: ph-missing-1\"; exit 1;;\n*) exit 2;;\nesac\n")
			s := &serveState{tmux: runner}
			_, err := s.tmuxSearch(context.Background(), proto.TmuxSearchParams{Session: "ph-missing-1", Action: proto.TmuxSearchFind, Text: "sentinel-search-text"})
			requireCode(t, err, tc.code)
		})
	}
}

func TestTmuxSearchErrorsPrivate(t *testing.T) {
	for _, failAt := range []string{"-V", "has-session", "copy-mode", "refresh-from-pane", "history-bottom", "end-of-line", "capture-pane", "search-backward-text", "display-message"} {
		t.Run(failAt, func(t *testing.T) {
			script := "for arg do\nif [ \"$arg\" = " + shellQuote(failAt) + " ]; then\necho 'sentinel-search-text sentinel-pane-content'; exit 1\nfi\ndone\n" +
				"case \"$4\" in\n-V) echo 'tmux 3.4';;\nhas-session|copy-mode|send-keys) exit 0;;\ncapture-pane) echo 'sentinel-pane-content';;\nesac\n"
			s := &serveState{tmux: searchFakeRunner(t, script)}
			_, err := s.tmuxSearch(context.Background(), proto.TmuxSearchParams{Session: "ph-test-1", Action: proto.TmuxSearchFind, Text: "sentinel-search-text"})
			e := requireCode(t, err, proto.CodeInternalError)
			b, _ := json.Marshal(e)
			if e.Message != "tmux search failed" || strings.Contains(string(b), "sentinel") {
				t.Fatal("search error disclosed command data")
			}
		})
	}
}

func TestTmuxSearchConcurrent(t *testing.T) {
	runner := searchFakeRunner(t, "case \"$4\" in\n-V) echo 'tmux 3.4';;\nhas-session) exit 0;;\ndisplay-message) echo '0|||8|||';;\n*) exit 2;;\nesac\n")
	s := &serveState{tmux: runner, searches: map[string]tmuxSearchCache{"ph-test-1": {direction: proto.TmuxSearchNext}}}
	var workers sync.WaitGroup
	for range 8 {
		workers.Go(func() {
			got, err := s.tmuxSearch(context.Background(), proto.TmuxSearchParams{Session: "ph-test-1", Action: proto.TmuxSearchNext})
			if err != nil || got != (proto.TmuxSearchResult{}) {
				t.Errorf("concurrent search: result=%+v error=%v", got, err)
			}
		})
	}
	workers.Wait()
	if len(s.searches) != 0 {
		t.Fatal("inactive pane retained its search cache")
	}
}
