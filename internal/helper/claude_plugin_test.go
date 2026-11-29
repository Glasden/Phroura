package helper

import (
	"io/fs"
	"regexp"
	"strings"
	"testing"
)

// Claude Code refuses a hooks module that binds, passes or reads a noun of $
// as a value, and then loads none of it: "$ is always spelled
// $.noun.event(...) at the call site" (2.1.332). A feature check such as
// typeof $.command?.list took the context report down with it.
func TestClaudePluginSpellsNounsAtCallSites(t *testing.T) {
	use := regexp.MustCompile(`\$\.`)
	call := regexp.MustCompile(`^\$\.[a-z]+\.[A-Za-z]+\(`)
	forEachClaudePluginModule(t, func(name, src string) {
		for _, at := range use.FindAllStringIndex(src, -1) {
			if !call.MatchString(src[at[0]:]) {
				line := strings.Count(src[:at[0]], "\n") + 1
				t.Errorf("%s:%d: $ noun not called as $.noun.event(...): %q", name, line, strings.SplitN(src[at[0]:], "\n", 2)[0])
			}
		}
	})
}

// A hook on command.run makes Claude record a slash command queued mid-turn
// without its text, so neither chat.send's queued nor the Chat queue can
// tell it (2.1.332, ADR-0133).
func TestClaudePluginLeavesCommandRunAlone(t *testing.T) {
	hook := regexp.MustCompile("\\bon\\(\\s*['\"`]command\\.run['\"`]")
	forEachClaudePluginModule(t, func(name, src string) {
		if loc := hook.FindStringIndex(src); loc != nil {
			t.Errorf("%s:%d hooks command.run", name, strings.Count(src[:loc[0]], "\n")+1)
		}
	})
}

func forEachClaudePluginModule(t *testing.T, visit func(name, src string)) {
	t.Helper()
	modules := 0
	err := fs.WalkDir(claudePlugin, "claude-plugin", func(name string, d fs.DirEntry, err error) error {
		if err != nil || d.IsDir() || !strings.HasSuffix(name, ".ts") {
			return err
		}
		modules++
		data, err := claudePlugin.ReadFile(name)
		if err != nil {
			return err
		}
		visit(name, string(data))
		return nil
	})
	if err != nil || modules == 0 {
		t.Fatalf("walk: %v, %d modules", err, modules)
	}
}
