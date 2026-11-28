package helper

import (
	"context"
	"encoding/json"
	"os"
	"os/exec"
	"path"
	"slices"
	"strconv"
	"strings"
	"syscall"
	"testing"
	"time"

	"phroura/internal/proto"
)

func launchTestState(t *testing.T) (*serveState, string) {
	t.Helper()
	home := t.TempDir()
	env := Env{Getenv: mapEnv(map[string]string{"HOME": home}), Getuid: os.Getuid, Now: func() time.Time { return time.Date(2026, 11, 17, 9, 0, 0, 123, time.UTC) }}
	return &serveState{cli: &cli{env: env}, tmux: tmuxRunner{env: env}}, path.Join(home, ".phroura", "launch.json")
}

func launchTestConfig() proto.LaunchSetParams {
	return proto.LaunchSetParams{Agents: []proto.LaunchConfig{{Kind: proto.AgentCodex, Command: "command codex --yolo", Resume: "command codex resume {id}"}}, Order: []string{proto.AgentCodex}}
}

func writeLaunchFixture(t *testing.T, name, body string) {
	t.Helper()
	if err := os.MkdirAll(path.Dir(name), 0700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(name, []byte(body), 0600); err != nil {
		t.Fatal(err)
	}
}

func TestLaunchSetWriteAndUnchanged(t *testing.T) {
	s, name := launchTestState(t)
	p := launchTestConfig()
	p.Agents[0].Roots = []string{}
	got, err := s.launchSet(p)
	if err != nil || !got.Changed {
		t.Fatalf("set: %+v %v", got, err)
	}
	info, err := os.Lstat(name)
	if err != nil {
		t.Fatal(err)
	}
	if info.Mode().Perm() != 0600 {
		t.Fatalf("file mode = %v", info.Mode())
	}
	dirInfo, err := os.Lstat(path.Dir(name))
	if err != nil {
		t.Fatal(err)
	}
	if dirInfo.Mode().Perm() != 0700 {
		t.Fatalf("directory mode = %v", dirInfo.Mode())
	}
	data, err := os.ReadFile(name)
	if err != nil {
		t.Fatal(err)
	}
	var record struct {
		Version int
		At      string
		Agents  []proto.LaunchConfig
		Order   []string
	}
	if json.Unmarshal(data, &record) != nil || record.Version != 1 || record.At != "2026-11-17T09:00:00Z" || record.Agents[0].Command != p.Agents[0].Command || !slices.Equal(record.Order, p.Order) || strings.Count(string(data), "\n") != 1 {
		t.Fatalf("wrong launch record")
	}
	// A different clock proves that at is untouched; inode and mtime prove no rewrite.
	s.cli.env.Now = func() time.Time { return time.Date(2026, 11, 18, 0, 0, 0, 0, time.UTC) }
	got, err = s.launchSet(p)
	after, statErr := os.Lstat(name)
	if err != nil || got.Changed || statErr != nil || !os.SameFile(info, after) || !info.ModTime().Equal(after.ModTime()) {
		t.Fatalf("unchanged set: %+v %v", got, err)
	}
	p.Agents[0].Command = "codex --changed"
	got, err = s.launchSet(p)
	if err != nil || !got.Changed {
		t.Fatalf("changed set: %+v %v", got, err)
	}
	entries, err := os.ReadDir(path.Dir(name))
	if err != nil || len(entries) != 1 {
		t.Fatalf("temporary files leaked: %v", err)
	}
}

func TestLaunchSetInvalidDoesNotWrite(t *testing.T) {
	for _, existing := range []bool{false, true} {
		t.Run(map[bool]string{false: "missing", true: "existing"}[existing], func(t *testing.T) {
			s, name := launchTestState(t)
			before := "original"
			if existing {
				writeLaunchFixture(t, name, before)
			}
			p := launchTestConfig()
			p.Agents = append(p.Agents, proto.LaunchConfig{Kind: proto.AgentClaude, Command: "bad\ncommand"})
			_, err := s.launchSet(p)
			requireCode(t, err, proto.CodeInvalidParams)
			data, err := os.ReadFile(name)
			if existing {
				if err != nil || string(data) != before {
					t.Fatal("invalid set changed file")
				}
			} else if !os.IsNotExist(err) {
				t.Fatal("invalid set created file")
			}
		})
	}
}

// launch.get reads at most 256 KiB: a set it could not read back is refused.
func TestLaunchSetTooLarge(t *testing.T) {
	s, name := launchTestState(t)
	p := launchTestConfig()
	for i := range proto.MaxSessionRoots {
		p.Agents[0].Roots = append(p.Agents[0].Roots, "~/"+strings.Repeat("r", 4000)+strconv.Itoa(i))
	}
	p.Coordinator = &proto.LaunchCoordinator{System: strings.Repeat("<", proto.MaxSpawnSystemBytes)}
	_, err := s.launchSet(p)
	requireCode(t, err, proto.CodeInvalidParams)
	if _, err := os.Lstat(name); !os.IsNotExist(err) {
		t.Fatal("oversized set wrote a file", err)
	}
}

func TestLaunchUnsafeFiles(t *testing.T) {
	for _, kind := range []string{"directory link", "file link", "directory owner", "file owner", "fifo", "directory file"} {
		t.Run(kind, func(t *testing.T) {
			s, name := launchTestState(t)
			outside := t.TempDir()
			target := path.Join(outside, "launch.json")
			valid := `{"version":1,"at":"2026-11-17T09:00:00Z","agents":[{"kind":"codex","command":"custom"}],"order":["codex"]}`
			writeLaunchFixture(t, target, valid)
			switch kind {
			case "directory link":
				if err := os.Symlink(outside, path.Dir(name)); err != nil {
					t.Fatal(err)
				}
			case "file link":
				if err := os.Mkdir(path.Dir(name), 0700); err != nil {
					t.Fatal(err)
				}
				if err := os.Symlink(target, name); err != nil {
					t.Fatal(err)
				}
			case "directory owner", "file owner":
				if os.Getuid() != 0 {
					t.Skip("ownership fixture requires root")
				}
				writeLaunchFixture(t, name, valid)
				changed := name
				if kind == "directory owner" {
					changed = path.Dir(name)
				}
				if err := os.Chown(changed, 12345, -1); err != nil {
					t.Fatal(err)
				}
			case "fifo":
				if err := os.Mkdir(path.Dir(name), 0700); err != nil {
					t.Fatal(err)
				}
				if err := syscall.Mkfifo(name, 0600); err != nil {
					t.Fatal(err)
				}
			case "directory file":
				if err := os.MkdirAll(name, 0700); err != nil {
					t.Fatal(err)
				}
			}
			result := s.launchGet()
			for _, a := range result.Agents {
				if a.Source != "default" {
					t.Fatal("unsafe file was read")
				}
			}
			_, err := s.launchSet(launchTestConfig())
			requireCode(t, err, proto.CodeInternalError)
			b, err := os.ReadFile(target)
			if err != nil || string(b) != valid {
				t.Fatal("symlink target was changed")
			}
		})
	}
}

func TestLaunchGetDefaultsAndPartial(t *testing.T) {
	s, name := launchTestState(t)
	got := s.launchGet()
	if got.At != "" || !slices.Equal(got.Order, []string{"claude", "codex", "pi", "agy"}) {
		t.Fatalf("default result: %+v", got)
	}
	if _, err := os.Lstat(path.Dir(name)); !os.IsNotExist(err) {
		t.Fatal("get created settings directory")
	}
	for _, a := range got.Agents {
		d, _ := proto.DefaultLaunch(a.Kind)
		if a.Source != "default" || a.Command != d.Command || !slices.Equal(a.Roots, d.Roots) {
			t.Fatal("wrong defaults")
		}
	}
	writeLaunchFixture(t, name, `{"version":1,"at":"2026-11-17T09:00:00Z","agents":[{"kind":"codex","command":"custom","roots":[]},{"kind":"claude","command":"bad\ncommand"},{"kind":"pi","command":42},{"kind":"future","command":"future"}],"order":["unknown","pi","codex","codex","gemini"]}`)
	got = s.launchGet()
	if !slices.Equal(got.Order, []string{"pi", "codex", "claude", "agy"}) || got.At != "2026-11-17T09:00:00Z" {
		t.Fatalf("merged order/at: %+v", got)
	}
	for i, a := range got.Agents {
		if a.Kind != got.Order[i] {
			t.Fatal("agents and order differ")
		}
		if a.Kind == proto.AgentCodex {
			if a.Command != "custom" || a.Resume != "" || a.Source != "terminal" || !slices.Equal(a.Roots, []string{"~/.codex"}) {
				t.Fatalf("published settings: %+v", a)
			}
		} else if a.Source != "default" {
			t.Fatal("bad entry did not fall back")
		}
	}
}

func TestLaunchGetBadFiles(t *testing.T) {
	for _, body := range []string{
		"{", "null", `{"version":2,"agents":[{"kind":"codex","command":"custom"}]}`,
		`{"version":1,"agents":[{"kind":"codex","command":"bad\ncommand"}],"at":"2026-11-17T09:00:00Z"}`,
		`{"version":1,"agents":42}`, strings.Repeat(" ", maxLaunchFile+1),
		`{"version":1,"agents":[{"kind":"codex","command":"custom"}],"order":42}`,
	} {
		s, name := launchTestState(t)
		writeLaunchFixture(t, name, body)
		got := s.launchGet()
		if got.At != "" {
			t.Fatal("all-default result retains at")
		}
		for _, a := range got.Agents {
			if a.Source != "default" {
				t.Fatal("bad file used")
			}
		}
	}
	s, name := launchTestState(t)
	writeLaunchFixture(t, name, `{"version":1,"agents":[{"kind":"codex","command":"one"},{"kind":"codex","command":"two"},{"kind":"pi","command":"custom pi"}],"order":[]}`)
	got := s.launchGet()
	if got.Agents[1].Source != "default" || got.Agents[2].Command != "custom pi" {
		t.Fatal("duplicate kind did not fall back independently")
	}
}

func TestLaunchServeDispatch(t *testing.T) {
	s, _ := launchTestState(t)
	s.cli.env.LookPath = func(string) (string, error) { return "", exec.ErrNotFound }
	p := newServePeer(t, s.cli.env)
	p.hello(t)
	var got proto.LaunchGetResult
	if err := p.call(proto.MethodLaunchGet, proto.LaunchGetParams{}, &got); err != nil || len(got.Agents) != 4 {
		t.Fatalf("get: %v", err)
	}
	var set proto.LaunchSetResult
	if err := p.call(proto.MethodLaunchSet, launchTestConfig(), &set); err != nil || !set.Changed {
		t.Fatalf("set: %v", err)
	}
	if err := p.call(proto.MethodLaunchGet, proto.LaunchGetParams{}, &got); err != nil || got.Agents[0].Command != "command codex --yolo" {
		t.Fatalf("get published: %v", err)
	}
	requireCode(t, p.call(proto.MethodLaunchSet, proto.LaunchSetParams{Agents: []proto.LaunchConfig{{Kind: "gemini", Command: "gemini"}}}, nil), proto.CodeInvalidParams)
	requireCode(t, p.call(proto.MethodLaunchStart, proto.LaunchStartParams{Agent: "claude", CWD: "/"}, nil), proto.CodeUnsupported)
	requireCode(t, p.call(proto.MethodLaunchStart, proto.LaunchStartParams{Agent: "claude", CWD: "/", Resume: "bad;id"}, nil), proto.CodeInvalidParams)
}

func TestLaunchStartRealTmux(t *testing.T) {
	env, runner, home := privateTmux(t, "/bin/sh")
	s := &serveState{cli: &cli{env: env}, tmux: runner}
	dir := path.Join(home, "my app.v2")
	if err := os.Mkdir(dir, 0700); err != nil {
		t.Fatal(err)
	}
	marker := path.Join(home, "started")
	config := proto.LaunchSetParams{Agents: []proto.LaunchConfig{{Kind: "claude", Command: "printf '%s' started > " + shellQuote(marker), Resume: "printf '%s' '{id}|{id}' > " + shellQuote(marker)}}}
	if _, err := s.launchSet(config); err != nil {
		t.Fatal(err)
	}
	start := proto.LaunchStartParams{Agent: "claude", CWD: "~/my app.v2", Cols: 120, Rows: 36}
	got, err := s.launchStart(context.Background(), start)
	if err != nil || got.(proto.LaunchStartResult).Name != "ph-my_app_v2-1" {
		t.Fatalf("start: %+v %v", got, err)
	}
	if waitFile(t, marker) != "started" {
		t.Fatal("wrong start input")
	}
	if mustTmux(t, runner, "show-options", "-v", "-t", "=ph-my_app_v2-1:", "status") != "off" {
		t.Fatal("status not off")
	}
	if role := mustTmux(t, runner, "display-message", "-p", "-t", "=ph-my_app_v2-1:", "#{"+roleOption+"}"); role != "" {
		t.Fatalf("ordinary launch role = %q", role)
	}
	if _, err := os.Stat(path.Join(home, ".phroura", coordinatorFile)); !os.IsNotExist(err) {
		t.Fatal("ordinary launch created coordinator.md")
	}
	size := mustTmux(t, runner, "display-message", "-p", "-t", "=ph-my_app_v2-1:", "#{window_width}x#{window_height}")
	if size != "120x36" {
		t.Fatalf("size = %s", size)
	}
	if err := os.Remove(marker); err != nil {
		t.Fatal(err)
	}
	start.Resume = "0199a1b2-3c4d-7e5f-8a6b-7c8d9e0f1a2b"
	got, err = s.launchStart(context.Background(), start)
	if err != nil || got.(proto.LaunchStartResult).Name != "ph-my_app_v2-2" {
		t.Fatalf("resume: %+v %v", got, err)
	}
	if waitFile(t, marker) != start.Resume+"|"+start.Resume {
		t.Fatal("resume did not replace every placeholder")
	}
	start.Resume = "bad;id"
	_, err = s.launchStart(context.Background(), start)
	requireCode(t, err, proto.CodeInvalidParams)
	start.Resume = ""
	start.CWD = path.Join(home, "missing")
	_, err = s.launchStart(context.Background(), start)
	requireCode(t, err, proto.CodeNotFound)
	start.CWD = "~"
	start.Resume = "valid-id"
	config.Agents[0].Resume = ""
	if _, err = s.launchSet(config); err != nil {
		t.Fatal(err)
	}
	_, err = s.launchStart(context.Background(), start)
	requireCode(t, err, proto.CodeInvalidParams)
	// A resume setting with no placeholder executes unchanged.
	config.Agents[0].Resume = "printf '%s' unchanged > " + shellQuote(marker)
	if _, err = s.launchSet(config); err != nil {
		t.Fatal(err)
	}
	if err := os.Remove(marker); err != nil {
		t.Fatal(err)
	}
	got, err = s.launchStart(context.Background(), start)
	if err != nil || got.(proto.LaunchStartResult).Name != "ph-home-1" {
		t.Fatalf("home: %+v %v", got, err)
	}
	if waitFile(t, marker) != "unchanged" {
		t.Fatal("placeholder-free resume changed")
	}
}

// No tmux installation is required for capability degradation.
func TestLaunchStartNoTmux(t *testing.T) {
	s, _ := launchTestState(t)
	_, err := s.launchStart(context.Background(), proto.LaunchStartParams{Agent: "claude", CWD: "/does/not/exist"})
	requireCode(t, err, proto.CodeUnsupported)
	if strings.Contains(err.Error(), "/does/not/exist") {
		t.Fatal("error exposed cwd")
	}
}

// Exercise UID rejection even when this test user cannot chown fixtures.
func TestLaunchOwnerChecksWithoutChown(t *testing.T) {
	s, name := launchTestState(t)
	writeLaunchFixture(t, name, `{"version":1,"agents":[{"kind":"codex","command":"custom"}],"order":[]}`)
	original, err := os.ReadFile(name)
	if err != nil {
		t.Fatal(err)
	}
	s.cli.env.Getuid = func() int { return os.Getuid() + 1 }
	_, err = s.launchSet(launchTestConfig())
	requireCode(t, err, proto.CodeInternalError)
	for _, a := range s.launchGet().Agents {
		if a.Source != "default" {
			t.Fatal("wrong directory UID read")
		}
	}
	s.cli.env.Getuid = os.Getuid
	d, err := s.cli.launchDir(false)
	if err != nil {
		t.Fatal(err)
	}
	defer d.Close()
	d.uid++
	for _, filename := range []string{launchFile, coordinatorFile, rolesFile} {
		fullPath := path.Join(path.Dir(name), filename)
		if filename != launchFile {
			writeLaunchFixture(t, fullPath, string(original))
		}
		if f, err := d.open(filename); err == nil {
			f.Close()
			t.Fatalf("wrong file UID read for %s", filename)
		}
		if err := d.write(filename, []byte("replacement")); err == nil {
			t.Fatalf("wrong file UID written for %s", filename)
		}
		after, err := os.ReadFile(fullPath)
		if err != nil || string(after) != string(original) {
			t.Fatalf("ownership rejection changed %s", filename)
		}
	}
}

func TestLaunchDecodeDoesNotExposeSettings(t *testing.T) {
	s, _ := launchTestState(t)
	sentinel := "private-command-and-path"
	for _, method := range []string{proto.MethodLaunchSet, proto.MethodLaunchGet, proto.MethodLaunchStart} {
		raw := json.RawMessage(`{"` + sentinel + `":0,"agents":42,"cwd":42}`)
		_, err := s.handle(context.Background(), &proto.Request{Method: method, Params: raw})
		// get has no typed fields and safely ignores unknown ones.
		if method == proto.MethodLaunchGet {
			if err != nil {
				t.Fatal(err)
			}
			continue
		}
		requireCode(t, err, proto.CodeInvalidParams)
		if strings.Contains(err.Error(), sentinel) {
			t.Fatal("decode error exposed request field")
		}
	}
}

func TestLaunchGetReadLimit(t *testing.T) {
	s, name := launchTestState(t)
	body := `{"version":1,"agents":[{"kind":"codex","command":"custom"}]}`
	body += strings.Repeat(" ", maxLaunchFile-len(body))
	writeLaunchFixture(t, name, body)
	got := s.launchGet()
	if got.Agents[1].Source != "terminal" || got.Agents[1].Command != "custom" {
		t.Fatal("256 KiB file not accepted")
	}
	writeLaunchFixture(t, name, body+" ")
	got = s.launchGet()
	for _, a := range got.Agents {
		if a.Source != "default" {
			t.Fatal("file over 256 KiB was accepted")
		}
	}
}

func TestLaunchCoordinatorSetAndGetRoles(t *testing.T) {
	s, name := launchTestState(t)
	checkRoles := func(source string) {
		t.Helper()
		for _, a := range s.launchGet().Agents {
			if !slices.Equal(a.Roles, proto.LaunchRoles(a.Kind)) {
				t.Errorf("%s roles = %v", a.Kind, a.Roles)
			}
			if a.Kind == proto.AgentClaude && a.Source != source {
				t.Errorf("Claude source = %s, want %s", a.Source, source)
			}
		}
	}
	checkRoles("default")
	p := proto.LaunchSetParams{
		Agents:      []proto.LaunchConfig{{Kind: proto.AgentClaude, Command: "claude --custom"}},
		Coordinator: &proto.LaunchCoordinator{System: strings.Repeat("温", 21845) + "\n"},
	}
	set := func(wantChanged bool) {
		t.Helper()
		got, err := s.launchSet(p)
		if err != nil || got.Changed != wantChanged {
			t.Fatalf("set = %+v %v, want changed=%t", got, err, wantChanged)
		}
	}
	set(true)
	checkRoles("terminal")
	before, err := os.Stat(name)
	if err != nil {
		t.Fatal(err)
	}
	if record := s.readLaunchSettings(); record.coordinatorSystem() != p.Coordinator.System || before.Size() <= 64<<10 {
		t.Fatal("large coordinator text did not round-trip")
	}
	set(false)
	after, err := os.Stat(name)
	if err != nil || !os.SameFile(before, after) || !before.ModTime().Equal(after.ModTime()) {
		t.Fatal("identical settings rewrote launch.json")
	}
	p.Coordinator.System = "Changed coordinator text"
	set(true)
	p.Coordinator = nil
	set(true)
	if record := s.readLaunchSettings(); record == nil || len(record.Coordinator) != 0 {
		t.Fatal("omitted coordinator settings remained in launch.json")
	}
	set(false)
}

func TestLaunchCoordinatorRejectsPublishedTokens(t *testing.T) {
	for _, tokenName := range []string{proto.TokenName, phoneTokenName} {
		t.Run(tokenName, func(t *testing.T) {
			s, name := launchTestState(t)
			s.tmux.env.LookPath = func(string) (string, error) { return "/bin/false", nil }
			const syntheticToken = "test-coordinator-protected-channel-value"
			p := launchTestConfig()
			p.Coordinator = &proto.LaunchCoordinator{System: "Prefix " + strings.ToUpper(syntheticToken) + " suffix"}
			// A token can be published after settings were accepted.
			if _, err := s.launchSet(p); err != nil {
				t.Fatal(err)
			}
			before, err := os.Stat(name)
			if err != nil {
				t.Fatal(err)
			}
			writeLaunchFixture(t, path.Join(path.Dir(name), "run", tokenName), syntheticToken)
			_, err = s.launchSet(p)
			requireCode(t, err, proto.CodeInvalidParams)
			start := proto.LaunchStartParams{Agent: proto.AgentClaude, CWD: "~", Role: proto.RoleCoordinator}
			_, err = s.launchStart(t.Context(), start)
			requireCode(t, err, proto.CodeInvalidParams)
			if strings.Contains(strings.ToLower(err.Error()), syntheticToken) {
				t.Fatal("launch error exposed coordinator text")
			}
			after, err := os.Stat(name)
			if err != nil || !os.SameFile(before, after) || !before.ModTime().Equal(after.ModTime()) {
				t.Fatal("rejected publication rewrote settings")
			}
			if _, err := os.Lstat(path.Join(path.Dir(name), coordinatorFile)); !os.IsNotExist(err) {
				t.Fatal("rejected launch wrote coordinator.md")
			}
			if err := os.Remove(name); err != nil {
				t.Fatal(err)
			}
			_, err = s.launchSet(p)
			requireCode(t, err, proto.CodeInvalidParams)
			if _, err := os.Lstat(name); !os.IsNotExist(err) {
				t.Fatal("rejected publication created launch.json")
			}
		})
	}
}

func TestLaunchCoordinatorRejectsInvalidUTF8(t *testing.T) {
	s, name := launchTestState(t)
	params := json.RawMessage("{\"coordinator\":{\"system\":\"\xff\"}}")
	_, err := s.handle(t.Context(), &proto.Request{Method: proto.MethodLaunchSet, Params: params})
	requireCode(t, err, proto.CodeInvalidParams)
	if _, err := os.Lstat(path.Dir(name)); !os.IsNotExist(err) {
		t.Fatal("invalid coordinator text created the settings directory")
	}
}

func TestLaunchCoordinatorResumeMustBeRecorded(t *testing.T) {
	s, _ := launchTestState(t)
	resume := proto.LaunchStartParams{Agent: proto.AgentClaude, CWD: "~", Resume: "test-id", Role: proto.RoleCoordinator}
	_, err := s.launchStart(t.Context(), resume)
	requireCode(t, err, proto.CodeInvalidParams)
	s.roles.remember(s.cli.env, []roleKey{{proto.AgentCodex, resume.Resume}})
	_, err = s.launchStart(t.Context(), resume)
	requireCode(t, err, proto.CodeInvalidParams)
	s.roles.remember(s.cli.env, []roleKey{{resume.Agent, "different-id"}})
	_, err = s.launchStart(t.Context(), resume)
	requireCode(t, err, proto.CodeInvalidParams)
	s.roles.remember(s.cli.env, []roleKey{{resume.Agent, resume.Resume}})
	_, err = s.launchStart(t.Context(), resume)
	requireCode(t, err, proto.CodeUnsupported) // The role check passed and reached tmux capability detection.
}

func TestLaunchCoordinatorDefaultsAndUnchangedFile(t *testing.T) {
	s, name := launchTestState(t)
	s.tmux = searchFakeRunner(t, "printf '/bin/sh\\n\\n'")
	filename := path.Join(path.Dir(name), coordinatorFile)
	var first os.FileInfo
	for _, raw := range []string{"", "null", "42", `{"system":""}`, `{"system":42}`, `{"system":"bad\u0000text"}`, "{\"system\":\"\xff\"}"} {
		if raw != "" {
			writeLaunchFixture(t, name, `{"version":1,"agents":[{"kind":"claude","command":"custom"}],"coordinator":`+raw+"}")
			if got := s.launchGet().Agents[0]; got.Command != "custom" || got.Source != "terminal" {
				t.Fatal("bad coordinator entry discarded launch commands")
			}
		}
		line, err := s.coordinatorLine(t.Context(), s.readLaunchSettings(), proto.AgentClaude, "custom")
		want := "custom --append-system-prompt \"$(cat '" + filename + "')\""
		if err != nil || line != want {
			t.Fatalf("coordinator line = %q, err=%v", line, err)
		}
		body, err := os.ReadFile(filename)
		if err != nil || string(body) != proto.DefaultCoordinatorSystem {
			t.Fatal("default text was not written")
		}
		info, err := os.Stat(filename)
		if err != nil || info.Mode().Perm() != 0600 {
			t.Fatalf("coordinator.md permissions: %v %v", info, err)
		}
		if first == nil {
			first = info
		} else if !os.SameFile(info, first) || !info.ModTime().Equal(first.ModTime()) {
			t.Fatal("identical coordinator.md was rewritten")
		}
	}
}

func TestLaunchCoordinatorRepairsPermissionsWithUnchangedText(t *testing.T) {
	s, launch := launchTestState(t)
	name := path.Join(path.Dir(launch), coordinatorFile)
	const system = "Same coordinator text"
	writeLaunchFixture(t, name, system)
	if err := os.Chmod(name, 0644); err != nil {
		t.Fatal(err)
	}
	if err := writeCoordinator(s.cli.env, system); err != nil {
		t.Fatal(err)
	}
	info, err := os.Stat(name)
	if err != nil {
		t.Fatal(err)
	}
	if mode := info.Mode(); mode != 0600 {
		t.Errorf("coordinator.md mode = %v, want 0600", mode)
	}
	if data, err := os.ReadFile(name); err != nil || string(data) != system {
		t.Fatal("repair changed the coordinator text", err)
	}
}

func TestLaunchCoordinatorRejectsUnsafeFilesAndPaths(t *testing.T) {
	for _, kind := range []string{"directory link", "file link", "directory owner", "file owner", "quote", "backslash", "control", "relative"} {
		t.Run(kind, func(t *testing.T) {
			s, name := launchTestState(t)
			dir := path.Dir(name)
			coordinator := path.Join(dir, coordinatorFile)
			outside := path.Join(t.TempDir(), coordinatorFile)
			writeLaunchFixture(t, outside, "untouched")
			switch kind {
			case "directory link":
				if err := os.Symlink(path.Dir(outside), dir); err != nil {
					t.Fatal(err)
				}
			case "file link":
				if err := os.Mkdir(dir, 0700); err != nil {
					t.Fatal(err)
				}
				if err := os.Symlink(outside, coordinator); err != nil {
					t.Fatal(err)
				}
			case "directory owner", "file owner":
				writeLaunchFixture(t, coordinator, "old")
				if kind == "directory owner" {
					s.cli.env.Getuid = func() int { return os.Getuid() + 1 }
				} else {
					if os.Getuid() != 0 {
						t.Skip("file ownership fixture requires root")
					}
					if err := os.Chown(coordinator, 12345, -1); err != nil {
						t.Fatal(err)
					}
				}
			default:
				home := map[string]string{"quote": "/tmp/has'quote", "backslash": "/tmp/has\\slash", "control": "/tmp/has\ncontrol", "relative": "relative"}[kind]
				s.cli.env.Getenv = mapEnv(map[string]string{"HOME": home})
			}
			_, err := s.coordinatorLine(t.Context(), nil, proto.AgentClaude, "claude")
			got := requireCode(t, err, proto.CodeInternalError)
			want := "coordinator file write failed"
			if kind == "quote" || kind == "backslash" || kind == "control" || kind == "relative" {
				want = "coordinator file path is invalid"
			}
			if got.Message != want {
				t.Fatalf("error = %s", got.Message)
			}
			if data, err := os.ReadFile(outside); err != nil || string(data) != "untouched" {
				t.Fatal("coordinator write changed a symlink target")
			}
		})
	}
}

func TestLaunchCoordinatorShellChecks(t *testing.T) {
	dir := t.TempDir()
	fish := path.Join(dir, "fish")
	for _, tc := range []struct {
		name, shell, defaultCommand, line, fishVersion string
		code                                           int
	}{
		{name: "unknown", shell: "/bin/csh", line: "true", code: proto.CodeUnsupported},
		{name: "default command override", shell: "/bin/sh", defaultCommand: "/bin/csh -l", line: "true", code: proto.CodeUnsupported},
		{name: "old fish", shell: fish, line: "true", fishVersion: "3.3.1", code: proto.CodeUnsupported},
		{name: "modern fish", shell: fish, line: "true", fishVersion: "3.4.0"},
		{name: "syntax error", shell: "/bin/sh", line: "unclosed 'private-text", code: proto.CodeInvalidParams},
		{name: "missing", shell: path.Join(dir, "bash"), line: "unclosed '"},
		{name: "limit", shell: "/bin/sh", line: strings.Repeat("a", proto.MaxSpawnLineBytes)},
		{name: "over limit", shell: "/bin/sh", line: strings.Repeat("é", 2048), code: proto.CodeInvalidParams},
	} {
		t.Run(tc.name, func(t *testing.T) {
			if tc.fishVersion != "" {
				script := "#!/bin/sh\nif [ \"$1\" = --version ]; then echo 'fish, version " + tc.fishVersion + "'; exit; fi\n" +
					"[ \"$1|$2|$3|$4\" = '--no-config|-n|-c|true' ]\n"
				if err := os.WriteFile(fish, []byte(script), 0700); err != nil {
					t.Fatal(err)
				}
			}
			runner := searchFakeRunner(t, "printf '%s\\n%s\\n' "+shellQuote(tc.shell)+" "+shellQuote(tc.defaultCommand))
			err := runner.checkCoordinatorLine(t.Context(), tc.line)
			if tc.code == 0 {
				if err != nil {
					t.Fatal(err)
				}
			} else {
				requireCode(t, err, tc.code)
				if strings.Contains(err.Error(), "private-text") || strings.Contains(err.Error(), tc.shell) {
					t.Fatal("shell error included private text or shell path")
				}
			}
		})
	}
	shell := path.Join(dir, "bash")
	if err := os.WriteFile(shell, []byte("#!/bin/sh\nexec /bin/sleep 10\n"), 0700); err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithTimeout(t.Context(), 100*time.Millisecond)
	defer cancel()
	if err := validateLaunchLine(ctx, shell, "true", "syntax failure"); err != nil || ctx.Err() == nil {
		t.Fatalf("timeout was not skipped: %v", err)
	}
}

func TestLaunchStartCoordinatorRealTmux(t *testing.T) {
	env, runner, home := privateTmux(t, "/bin/sh")
	tmux, err := exec.LookPath("tmux")
	if err != nil {
		t.Fatal(err)
	}
	calls := path.Join(home, "tmux-calls")
	audit := searchFakeRunner(t, "[ \"$1\" = -u ] && [ \"$2\" = -S ] && [ \"$3\" = "+shellQuote(runner.socket)+" ] || exit 2\n"+
		"printf '%s\\n' 'CALL' \"$@\" >> "+shellQuote(calls)+"\nexec "+shellQuote(tmux)+" \"$@\"\n")
	env.LookPath = func(name string) (string, error) {
		if name == "tmux" {
			return audit.env.LookPath(name)
		}
		return "", exec.ErrNotFound
	}
	runner.env = env
	peer := newServePeer(t, env, "--tmux-socket", runner.socket)
	peer.hello(t)

	s := &serveState{cli: &cli{env: env}, tmux: runner}
	const id = "known-conversation"
	resume := proto.LaunchStartParams{Agent: proto.AgentClaude, CWD: "~", Resume: id, Role: proto.RoleCoordinator}
	requireCode(t, peer.call(proto.MethodLaunchStart, resume, nil), proto.CodeInvalidParams)
	s.roles.remember(env, []roleKey{{proto.AgentCodex, id}})
	requireCode(t, peer.call(proto.MethodLaunchStart, resume, nil), proto.CodeInvalidParams)
	if snap := mustSnapshot(t, runner); len(snap.Sessions) != 0 {
		t.Fatal("unrecorded Claude conversation created a tmux session")
	}

	marker := path.Join(home, "agent-args")
	executable := path.Join(home, "mock agent")
	script := "#!/bin/sh\nmarker=$1\nshift\nprintf '%s\\0' \"$@\" > \"$marker.tmp\"\nmv \"$marker.tmp\" \"$marker\"\n"
	if err := os.WriteFile(executable, []byte(script), 0700); err != nil {
		t.Fatal(err)
	}
	system := "A private coordinator note with 'quotes', \"$HOME\", \\backslash\nand another line."
	base := shellQuote(executable) + " " + shellQuote(marker)
	config := proto.LaunchSetParams{
		Agents:      []proto.LaunchConfig{{Kind: proto.AgentClaude, Command: base + " start", Resume: base + " resume {id} {id}"}},
		Coordinator: &proto.LaunchCoordinator{System: system},
	}
	badConfig := config
	start := proto.LaunchStartParams{Agent: proto.AgentClaude, CWD: "~", Role: proto.RoleCoordinator}
	for _, command := range []string{"claude 'private-launch-command", strings.Repeat("a", proto.MaxSpawnLineBytes)} {
		badConfig.Agents = []proto.LaunchConfig{{Kind: proto.AgentClaude, Command: command}}
		if err := peer.call(proto.MethodLaunchSet, badConfig, nil); err != nil {
			t.Fatal(err)
		}
		startErr := peer.call(proto.MethodLaunchStart, start, nil)
		requireCode(t, startErr, proto.CodeInvalidParams)
		if strings.Contains(startErr.Error(), command) {
			t.Fatal("shell failure exposed the launch command")
		}
		if snap := mustSnapshot(t, runner); len(snap.Sessions) != 0 {
			t.Fatal("invalid launch line created a tmux session")
		}
	}

	if err := peer.call(proto.MethodLaunchSet, config, nil); err != nil {
		t.Fatal(err)
	}
	filename := path.Join(home, ".phroura", coordinatorFile)
	suffix := " --append-system-prompt \"$(cat '" + filename + "')\""
	checkStart := func(p proto.LaunchStartParams, wantName, command string, argv ...string) {
		t.Helper()
		var got proto.LaunchStartResult
		if err := peer.call(proto.MethodLaunchStart, p, &got); err != nil || got.Name != wantName {
			t.Fatalf("launch result = %+v %v", got, err)
		}
		argv = append(argv, "--append-system-prompt", system)
		if args := waitFile(t, marker); args != strings.Join(argv, "\x00")+"\x00" {
			t.Fatalf("agent argv = %q", args)
		}
		if err := os.Remove(marker); err != nil {
			t.Fatal(err)
		}
		info, err := os.Lstat(filename)
		if err != nil || info.Mode().Perm() != 0600 {
			t.Fatalf("coordinator.md permissions: %v %v", info, err)
		}
		if data, err := os.ReadFile(filename); err != nil || string(data) != system {
			t.Fatal("incorrect coordinator.md")
		}
		target := "=" + got.Name + ":"
		if mustTmux(t, runner, "show-options", "-v", "-t", target, "status") != "off" ||
			mustTmux(t, runner, "show-options", "-v", "-t", target, roleOption) != proto.RoleCoordinator {
			t.Fatal("coordinator tmux options are missing")
		}
		b, err := os.ReadFile(calls)
		if err != nil {
			t.Fatal(err)
		}
		wantLine := "\nsend-keys\n-t\n" + target + "\n-l\n--\n" + command + suffix + "\n"
		wantAtomic := "\nnew-session\n-d\n-s\n" + got.Name + "\n;\nset-option\n-t\n" + target + "\n" + roleOption + "\ncoordinator\n;\nset-option\n-t\n" + target + "\nstatus\noff\n"
		if !strings.Contains(string(b), wantLine) || !strings.Contains(string(b), wantAtomic) {
			t.Fatal("full launch line or atomic tmux options were not sent")
		}
	}
	checkStart(start, "ph-home-1", base+" start", "start")
	s.roles.remember(env, []roleKey{{proto.AgentClaude, id}})
	checkStart(resume, "ph-home-2", base+" resume "+id+" "+id, "resume", id, id)

	log, err := os.ReadFile(path.Join(home, ".phroura", "logs", "serve.log"))
	if err != nil ||
		!strings.Contains(string(log), "launch.start agent=claude resume=false role=coordinator result=failed") ||
		!strings.Contains(string(log), "launch.start agent=claude resume=true role=coordinator result=ok") ||
		strings.Contains(string(log), home) || strings.Contains(string(log), id) ||
		strings.Contains(string(log), "private coordinator") || strings.Contains(string(log), "private-launch-command") {
		t.Fatal("launch log was missing the outcome or exposed private data")
	}
}
