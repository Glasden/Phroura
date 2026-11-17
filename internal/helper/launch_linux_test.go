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

// launch.get reads at most 64 KiB: a set it could not read back is refused.
func TestLaunchSetTooLarge(t *testing.T) {
	s, name := launchTestState(t)
	p := launchTestConfig()
	for i := range proto.MaxSessionRoots {
		p.Agents[0].Roots = append(p.Agents[0].Roots, "~/"+strings.Repeat("r", 2048)+strconv.Itoa(i))
	}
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
	if f, err := d.open(); err == nil {
		f.Close()
		t.Fatal("wrong file UID read")
	}
	if err := d.write([]byte("replacement")); err == nil {
		t.Fatal("wrong file UID written")
	}
	after, err := os.ReadFile(name)
	if err != nil || string(after) != string(original) {
		t.Fatal("ownership rejection changed file")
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
		t.Fatal("64 KiB file not accepted")
	}
	writeLaunchFixture(t, name, body+" ")
	got = s.launchGet()
	for _, a := range got.Agents {
		if a.Source != "default" {
			t.Fatal("file over 64 KiB was accepted")
		}
	}
}
