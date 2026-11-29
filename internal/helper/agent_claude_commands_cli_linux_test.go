package helper

import (
	"encoding/json"
	"io"
	"os"
	"path"
	"strings"
	"testing"
	"time"
	"unicode/utf8"

	"phroura/internal/proto"
)

func commandsReportEnv(t *testing.T) Env {
	t.Helper()
	t.Setenv(proto.SocketEnv, "")
	env, _ := claudeSelfStateEnv(t)
	env.Getppid = func() int { return 300 }
	writeTestFile(t, path.Join(env.ProcRoot, "300/stat"), "300 (worker) S 200 200 100 34817 200\n")
	return env
}

func testCommandsReport(t *testing.T, env Env, input string, args ...string) {
	t.Helper()
	env.Stdin = strings.NewReader(input)
	code, out, stderr := runCLI(t, env, append([]string{"commands"}, args...)...)
	if code != proto.ExitOK || out != "" || stderr != "" {
		t.Fatalf("commands exit=%d, stdout bytes=%d, stderr bytes=%d", code, len(out), len(stderr))
	}
}

func commandsRecordPath(t *testing.T, env Env, id string) string {
	t.Helper()
	home, err := env.homeDir()
	if err != nil {
		t.Fatal(err)
	}
	return path.Join(home, proto.RunDir, "commands", id)
}

func TestCommandsReportValidationAndDeduplication(t *testing.T) {
	env := commandsReportEnv(t)
	now := time.Date(2026, 11, 29, 13, 1, 2, 99, time.FixedZone("fixture", 3600))
	env.Now = func() time.Time { return now }
	description := strings.Repeat("€", 343)
	hint := strings.Repeat("€", 68)
	input := `{"sessionId":"report","commands":[
		{"name":"bad name","source":"builtin"},{"name":"//bad","source":"user"},
		{"name":"bad-source","source":"system"},{"name":"bad-immediate","source":"builtin","immediate":"false"},
		{"name":"bad-hint","source":"user","hint":null},{"name":"bad-plugin","source":"plugin","plugin":"` + strings.Repeat("x", 129) + `"},
		{"name":"mcp:demo (MCP)","source":"mcp","description":"first"},{"name":"mcp__mcp__demo","source":"user","description":"duplicate"},
		{"name":"multi","source":"user","description":"  line one\n\tline two\u0007 ","hint":"<a>\r\n<b>"},
		{"name":"rename","source":"builtin","description":"` + description + `","hint":"` + hint + `","immediate":true}
	]}`
	testCommandsReport(t, env, input)
	file := commandsRecordPath(t, env, "report")
	data, err := os.ReadFile(file)
	if err != nil {
		t.Fatal(err)
	}
	var record commandsRecord
	if !utf8.Valid(data) || strings.Count(string(data), "\n") != 1 || json.Unmarshal(data, &record) != nil ||
		record.PID != 200 || record.ProcStart != "178475830" || record.At != "2026-11-29T12:01:02Z" || len(record.Commands) != 3 {
		t.Fatalf("unexpected report: %#v", record)
	}
	if record.Commands[0] != (reportedCommand{Name: "mcp__mcp__demo", Source: "mcp", Description: "first"}) ||
		record.Commands[1] != (reportedCommand{Name: "multi", Source: "user", Description: "line one line two", Hint: "<a> <b>"}) ||
		record.Commands[2] != (reportedCommand{Name: "rename", Source: "builtin", Description: description[:1023], Hint: hint[:198], Immediate: true}) {
		t.Fatal("deduplication, MCP name, folding or rune truncation failed")
	}
	for name, mode := range map[string]os.FileMode{file: 0600, path.Dir(file): 0700} {
		info, err := os.Stat(name)
		if err != nil || info.Mode().Perm() != mode {
			t.Fatal("incorrect cache permissions", err)
		}
	}
	old := now.Add(-time.Hour).Truncate(time.Second)
	if err := os.Chtimes(file, old, old); err != nil {
		t.Fatal(err)
	}
	now = now.Add(time.Minute)
	testCommandsReport(t, env, input)
	info, err := os.Stat(file)
	if err != nil || !info.ModTime().Equal(old) {
		t.Fatal("unchanged report was rewritten", err)
	}
	testCommandsReport(t, env, strings.Replace(input, "first", "changed", 1))
	changed, err := os.ReadFile(file)
	if err != nil || json.Unmarshal(changed, &record) != nil || record.Commands[0].Description != "changed" ||
		record.At != "2026-11-29T12:02:02Z" || record.PID != 200 {
		t.Fatal("changed report was not kept", err)
	}
}

func TestCommandsReportRejectsInvalidInput(t *testing.T) {
	env := commandsReportEnv(t)
	valid := `{"sessionId":"report","commands":[]}`
	for _, input := range []string{
		"null", "[]", `{"sessionId":"report","commands":null}`, `{"sessionId":"report","commands":{}}`,
		`{"sessionId":"report"}`, `{"sessionId":"../report","commands":[]}`,
		valid[:len(valid)-1], valid + "{}", valid + strings.Repeat(" ", maxClaudeCommandsFile),
		`{"sessionId":"report","commands":[` + strings.Repeat("null,", proto.MaxChatCommands) + `null]}`,
	} {
		testCommandsReport(t, env, input)
	}
	testCommandsReport(t, env, valid, "--help")
	noAgent := env
	noAgent.Getppid = func() int { return 1 }
	testCommandsReport(t, noAgent, valid)
	file := commandsRecordPath(t, env, "report")
	if _, err := os.Lstat(path.Dir(file)); !os.IsNotExist(err) {
		t.Fatal("bad report created command cache", err)
	}

	reader, writer := io.Pipe()
	defer reader.Close()
	defer writer.Close()
	env.Stdin = reader
	begin := time.Now()
	code, out, stderr := runCLI(t, env, "commands")
	if code != proto.ExitOK || out != "" || stderr != "" || time.Since(begin) > time.Second {
		t.Fatal("blocked stdin did not exit silently within its budget")
	}
}

func TestCommandsReportRejectsUnsafeCacheAndToken(t *testing.T) {
	env := commandsReportEnv(t)
	file := commandsRecordPath(t, env, "report")
	dir := path.Dir(file)
	sock, err := socketPath(env)
	if err != nil {
		t.Fatal(err)
	}
	writeTestFile(t, tokenPath(sock), "commands-secret-fixture\n")
	testCommandsReport(t, env, `{"sessionId":"prefix-COMMANDS-SECRET-FIXTURE-suffix","commands":[]}`)
	if _, err := os.Lstat(dir); !os.IsNotExist(err) {
		t.Fatal("token-bearing session created commands directory", err)
	}

	valid := `{"sessionId":"report","commands":[]}`
	if err := os.Mkdir(dir, 0755); err != nil {
		t.Fatal(err)
	}
	testCommandsReport(t, env, valid)
	if _, err := os.Lstat(file); !os.IsNotExist(err) {
		t.Fatal("reported to unsafe commands directory", err)
	}
	if err := os.Chmod(dir, 0700); err != nil {
		t.Fatal(err)
	}
	target := path.Join(t.TempDir(), "target")
	writeTestFile(t, target, "untouched")
	if err := os.Symlink(target, file); err != nil {
		t.Fatal(err)
	}
	testCommandsReport(t, env, valid)
	if info, err := os.Lstat(file); err != nil || info.Mode()&os.ModeSymlink == 0 {
		t.Fatal("replaced command report symlink", err)
	}
	data, err := os.ReadFile(target)
	if err != nil || string(data) != "untouched" {
		t.Fatal("modified command report link target", err)
	}
}
