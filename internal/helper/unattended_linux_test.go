package helper

import (
	"bytes"
	"context"
	"io"
	"net"
	"os"
	"path"
	"reflect"
	"slices"
	"strconv"
	"strings"
	"testing"
	"time"

	"phroura/internal/proto"
	"phroura/internal/version"
)

func (f *standinFixture) publishedAuto() proto.PresetsSetParams {
	return proto.PresetsSetParams{
		Presets: []proto.PublishedPreset{standinTestPreset("auto")},
		Places:  []proto.SpawnsPlace{{Dir: &f.home}},
	}
}

func waitForUnattended(t *testing.T, ready func() bool) {
	t.Helper()
	deadline := time.Now().Add(5 * time.Second)
	for !ready() {
		if time.Now().After(deadline) {
			t.Fatal("unattended stand-in did not reach the expected state")
		}
		time.Sleep(5 * time.Millisecond)
	}
}

func waitForUnattendedSocket(t *testing.T, run string) {
	t.Helper()
	waitForUnattended(t, func() bool {
		info, err := os.Lstat(path.Join(run, unattendedSocketName))
		return err == nil && info.Mode() == os.ModeSocket|0600
	})
}

func (f *standinFixture) runUnattended(t *testing.T) {
	t.Helper()
	s := &serveState{cli: &cli{env: f.env}, tmux: tmuxRunner{env: f.env}}
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan int, 1)
	go func() { done <- s.runUnattended(ctx) }()
	t.Cleanup(func() {
		cancel()
		select {
		case code := <-done:
			if code != proto.ExitOK {
				t.Errorf("unattended exit = %d", code)
			}
		case <-time.After(5 * time.Second):
			t.Error("unattended did not exit after cancellation")
		}
		for _, name := range []string{unattendedSocketName, unattendedTokenName} {
			if _, err := os.Lstat(path.Join(f.run, name)); !os.IsNotExist(err) {
				t.Errorf("unattended did not clean up its %s", name)
			}
		}
	})
	waitForUnattendedSocket(t, f.run)
}

func (f *standinFixture) unattendedHello(conn *proto.Conn) (proto.HelloResult, error) {
	var hello proto.HelloResult
	err := conn.Call(f.server.ctx, proto.MethodHello, proto.HelloParams{
		Protocol: proto.Version,
		Token:    (&cli{env: f.env}).publishedChannelToken(unattendedTokenName),
		Origin:   proto.Origin{Via: proto.ViaCLI, Tmux: &proto.TmuxOrigin{Socket: standinTestSocket, Pane: "%1"}},
	}, &hello)
	return hello, err
}

func requireNoStandinNotification(t *testing.T, channels ...<-chan methodNotification) {
	t.Helper()
	for _, ch := range channels {
		select {
		case n := <-ch:
			t.Fatalf("unexpected notification %s", n.method)
		default:
		}
	}
}

func TestUnattendedSpawn(t *testing.T) {
	f := newStandinFixture(t)
	settings := f.publishedAuto()
	confirm := standinTestPreset("confirm")
	confirm.Name = "review"
	settings.Presets = append(settings.Presets, confirm)
	f.publish(t, settings)
	f.runUnattended(t)
	conn, notifications := f.standinConnection(t, unattendedSocketName)
	hello, err := f.unattendedHello(conn)
	methods := []string{proto.MethodHello, proto.MethodAgentPresets, proto.MethodAgentSpawn}
	if err != nil || hello.Terminal != version.Version || hello.Session == nil || hello.Session.Name != standinTestParent || !slices.Equal(hello.Methods, methods) {
		t.Fatalf("hello = %+v, %v", hello, err)
	}
	for _, method := range []string{proto.MethodRequestWait, proto.MethodRequestCancel, proto.MethodAgentSpawnOffer} {
		requireCode(t, conn.Call(f.server.ctx, method, nil, nil), proto.CodeMethodNotFound)
	}
	var list proto.AgentPresetsResult
	if err := conn.Call(f.server.ctx, proto.MethodAgentPresets, nil, &list); err != nil || len(list.Presets) != 2 || list.Presets[0].Level != "auto" || list.Presets[1].Level != "confirm" {
		t.Fatalf("published levels = %+v, %v", list, err)
	}

	t.Run("confirmation is atomic", func(t *testing.T) {
		for _, floor := range []string{"preset", "directory", "recent input"} {
			t.Run(floor, func(t *testing.T) {
				params := f.spawnParams("auto-batch")
				child := f.spawnParams("requires-confirmation").Children[0]
				switch floor {
				case "preset":
					child.Preset = confirm.Name
				case "directory":
					child.CWD = path.Join(f.home, "outside")
					if err := os.Mkdir(child.CWD, 0700); err != nil {
						t.Fatal(err)
					}
				case "recent input":
					previous := f.pane("ph-previous-1", "$3", "%3", "102", testSpawnID, "$1", child.Name, child.Preset)
					writeTestFile(t, f.rows, f.pane(standinTestParent, "$1", "%1", "100")+previous)
					writeTestFile(t, path.Join(f.run, "chat", "102.input"), strconv.FormatInt(f.env.now().Add(-time.Minute).UnixNano(), 10)+"\n")
					child.Round, child.Resume, child.Prev = 2, "conversation-1", testSpawnID
				}
				params.Children = append(params.Children, child)
				err := requireCode(t, conn.Call(f.server.ctx, proto.MethodAgentSpawn, params, nil), proto.CodePolicyDenied)
				if err.Data["cause"] != proto.SpawnCauseUnattended || err.Message != unattendedConfirmationMessage || f.launchCount(t) != 0 {
					t.Fatalf("denial = %v, launches = %d", err, f.launchCount(t))
				}
				requireNoStandinNotification(t, notifications, f.server.notifications)
			})
		}
	})

	var auto proto.AgentSpawnResult
	if err := conn.Call(f.server.ctx, proto.MethodAgentSpawn, f.spawnParams("auto"), &auto); err != nil || len(auto.Children) != 1 || auto.Children[0].ID == "" || f.launchCount(t) != 1 {
		t.Fatalf("automatic spawn = %+v, %v, launches = %d", auto, err, f.launchCount(t))
	}
	requireNoStandinNotification(t, notifications, f.server.notifications)
	logFile := path.Join(f.home, ".phroura", "logs", "serve.log")
	waitForUnattended(t, func() bool {
		log, _ := os.ReadFile(logFile)
		return strings.Contains(string(log), "via=unattended decision=auto outcome=allowed")
	})
	log, err := os.ReadFile(logFile)
	if err != nil || strings.Count(string(log), "via=unattended decision=confirmation_required outcome=denied") != 3 || strings.Contains(string(log), "private-prompt-sentinel") {
		t.Fatal("unattended launch and denial summaries were not logged with prompt redaction")
	}
}

func TestUnattendedHelloPolicy(t *testing.T) {
	// The master switch and the method level turn it off too (ADR-0097 §2).
	for _, state := range []string{"absent", "invalid", "unattended off", "master off", "method disabled"} {
		t.Run(state, func(t *testing.T) {
			f := newStandinFixture(t)
			f.publish(t, f.publishedAuto())
			f.runUnattended(t)
			file := path.Join(f.home, ".phroura", publishedPresetsName)
			switch state {
			case "absent":
				if err := os.Remove(file); err != nil {
					t.Fatal(err)
				}
			case "invalid":
				writeTestFile(t, file, `{"version":0}`)
			case "unattended off":
				f.publish(t, proto.PresetsSetParams{UnattendedOff: true})
			case "master off":
				f.publish(t, proto.PresetsSetParams{Off: true})
			case "method disabled":
				f.publish(t, proto.PresetsSetParams{Disabled: true})
			}
			// Hello reads the file each time; the stand-in's own sweep may
			// have gone first. Either way the CLI finds it not connected.
			nc, err := net.DialTimeout("unix", path.Join(f.run, unattendedSocketName), time.Second)
			if err != nil {
				return
			}
			conn := proto.NewConn(nc, proto.ConnOptions{})
			t.Cleanup(func() { conn.Close() })
			go func() { _ = conn.Run() }()
			_, err = f.unattendedHello(conn)
			if e := requireCode(t, err, proto.CodeNotReady); e.Message != "the unattended stand-in is off" {
				t.Fatal(e)
			}
			requireStandinDisconnected(t, conn)
			requireNoStandinNotification(t, f.server.notifications)
		})
	}
}

func TestUnattendedReplacement(t *testing.T) {
	f := newStandinFixture(t)
	f.publish(t, f.publishedAuto())
	var output, diagnostic bytes.Buffer
	env := f.env
	env.Stdin = unattendedStdin{t}
	done := make(chan int, 1)
	go func() {
		done <- Run(env, []string{"serve", "--unattended", "--tmux-socket", standinTestSocket}, &output, &diagnostic)
	}()
	defer os.Remove(path.Join(f.run, unattendedSocketName))
	waitForUnattendedSocket(t, f.run)
	old, err := os.Lstat(path.Join(f.run, unattendedSocketName))
	if err != nil {
		t.Fatal(err)
	}
	next, err := (&cli{env: f.env}).openStandinSocket(unattendedSocketName, unattendedTokenName)
	if err != nil {
		t.Fatal(err)
	}
	defer next.close()
	if !next.current() || os.SameFile(old, next.info) {
		t.Fatal("the successor did not replace the socket")
	}
	select {
	case code := <-done:
		if code != proto.ExitOK || output.Len() != 0 || diagnostic.Len() != 0 {
			t.Fatalf("old serve = %d, stdout has %d bytes, stderr has %d bytes", code, output.Len(), diagnostic.Len())
		}
	case <-time.After(5 * time.Second):
		t.Fatal("old serve kept running after socket replacement")
	}
	if token := (&cli{env: f.env}).publishedChannelToken(unattendedTokenName); !next.current() || token != next.token {
		t.Fatal("old serve removed or modified the successor's socket or token")
	}
}

func TestUnattendedServeChecks(t *testing.T) {
	f := newStandinFixture(t)
	env := f.env
	starts := make(chan string, 8)
	release := make(chan struct{})
	defer func() { close(release) }()
	env.startUnattended = func(_ Env, socket string) error {
		starts <- socket
		<-release
		return nil
	}
	f.server = newServePeer(t, env, "--tmux-socket", standinTestSocket)
	f.server.hello(t)
	waitStart := func() {
		t.Helper()
		select {
		case socket := <-starts:
			if socket != standinTestSocket {
				t.Fatalf("start tmux socket = %q", socket)
			}
		case <-time.After(5 * time.Second):
			t.Fatal("start was not called")
		}
	}
	settings := f.publishedAuto()
	if !f.publish(t, settings) {
		t.Fatal("presets were not published")
	}
	waitStart()
	if f.publish(t, settings) || f.publish(t, settings) {
		t.Fatal("identical presets were rewritten")
	}
	select {
	case <-starts:
		t.Fatal("checks ran in parallel")
	default:
	}
	// Let the coalesced check run while keeping the first invocation blocked
	// until all the updates have returned.
	release <- struct{}{}
	waitStart()
	f.runUnattended(t)
	settings.UnattendedOff = true
	f.publish(t, settings)
	release <- struct{}{}
	waitForUnattended(t, func() bool {
		_, socketErr := os.Lstat(path.Join(f.run, unattendedSocketName))
		_, tokenErr := os.Lstat(path.Join(f.run, unattendedTokenName))
		return os.IsNotExist(socketErr) && os.IsNotExist(tokenErr)
	})
	select {
	case <-starts:
		t.Fatal("a disabled stand-in was started")
	default:
	}
}

func TestUnattendedServeVersionProbe(t *testing.T) {
	for _, terminal := range []string{version.Version, "old-helper"} {
		t.Run(terminal, func(t *testing.T) {
			origins := make(chan proto.Origin, 1)
			peer := newFakeEndpoint(t, fakeOpts{hello: func(_ context.Context, _ *proto.Request, p proto.HelloParams) (any, error) {
				origins <- p.Origin
				return proto.HelloResult{Protocol: proto.Version, Terminal: terminal}, nil
			}}, unattendedSocketName, unattendedTokenName)
			env := osEnv()
			env.Getenv = func(key string) string {
				if key == "HOME" {
					return peer.home
				}
				return ""
			}
			starts := 0
			env.startUnattended = func(Env, string) error { starts++; return nil }
			s := &serveState{cli: &cli{env: env}}
			ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
			defer cancel()
			if _, err := s.presetsSet(ctx, nil, proto.PresetsSetParams{}); err != nil {
				t.Fatal(err)
			}
			s.checkUnattended(ctx)
			select {
			case origin := <-origins:
				if !reflect.DeepEqual(origin, proto.Origin{PID: os.Getpid(), Via: proto.ViaCLI}) {
					t.Fatalf("probe origin = %+v", origin)
				}
			default:
				t.Fatal("no hello probe")
			}
			want := 0
			if terminal != version.Version {
				want = 1
			}
			if starts != want {
				t.Fatalf("starts = %d, want %d", starts, want)
			}
		})
	}
}

func TestUnattendedServeChecksAfterPhoneAccept(t *testing.T) {
	f := newStandinFixture(t)
	f.publish(t, f.publishedAuto())
	env := f.env
	started := make(chan struct{}, 1)
	env.startUnattended = func(Env, string) error { started <- struct{}{}; return nil }
	phone := newServePeer(t, env)
	phone.hello(t)
	acceptStandin(t, phone, proto.SpawnsAcceptParams{})
	select {
	case <-started:
	case <-time.After(5 * time.Second):
		t.Fatal("phone accept did not start unattended serve")
	}
}

func TestUnattendedCLI(t *testing.T) {
	f := newStandinFixture(t)
	settings := f.publishedAuto()
	confirm := standinTestPreset("confirm")
	confirm.Name = "review"
	settings.Presets = append(settings.Presets, confirm)
	f.publish(t, settings)
	f.runUnattended(t)
	env := f.cliEnv("%1")
	const notice = "phroura: no Phroura device is online; only presets that start without a card can run\n"
	const denial = "phroura: policy_denied: no Phroura device is online to approve this spawn; only presets that start without a card can run until the desktop or phone connects\n"
	run := func(args ...string) cliOutcome {
		t.Helper()
		code, out, stderr := runCLI(t, env, args...)
		token := (&cli{env: env}).publishedChannelToken(unattendedTokenName)
		if token == "" || strings.Contains(out, token) || strings.Contains(stderr, token) {
			t.Fatal("CLI output exposes protected channel data or the fixture has no token")
		}
		return cliOutcome{code, out, stderr}
	}
	if r := run("presets", "--json"); r.code != proto.ExitOK || !strings.Contains(r.out, `"name":"impl"`) || r.stderr != notice {
		t.Fatalf("unattended presets = %+v", r)
	}
	spawn := func(preset, name string) cliOutcome {
		return run("spawn", "codex", "--preset", preset, "--cwd", f.home, "--name", name, "--prompt", "look")
	}
	if r := spawn("impl", "auto"); r.code != proto.ExitOK || !strings.Contains(r.out, "auto") || r.stderr != notice || f.launchCount(t) != 1 {
		t.Fatalf("unattended auto spawn = %+v", r)
	}
	if r := spawn("review", "confirm"); r.code != proto.ExitDenied || r.out != "" || r.stderr != notice+denial || f.launchCount(t) != 1 {
		t.Fatalf("unattended confirm spawn = %+v", r)
	}
	for _, command := range []string{"wait", "cancel"} {
		if r := run(command, phoneRequestID); r.code != proto.ExitNotConnected || r.stderr != "phroura: not connected\n" {
			t.Fatalf("%s = %+v", command, r)
		}
	}
	settings.UnattendedOff = true
	f.publish(t, settings)
	if r := run("presets"); r.code != proto.ExitNotConnected || r.stderr != "phroura: not connected\n" {
		t.Fatalf("disabled unattended presets = %+v", r)
	}
	settings.UnattendedOff = false
	f.publish(t, settings)
	acceptStandin(t, f.server, proto.SpawnsAcceptParams{})
	if r := run("presets", "--json"); r.code != proto.ExitOK || r.stderr != "" {
		t.Fatalf("phone presets = %+v", r)
	}
	if r := spawn("impl", "on-phone"); r.code != proto.ExitOK || !strings.Contains(r.out, "on-phone") || r.stderr != "" || f.launchCount(t) != 2 {
		t.Fatalf("phone auto spawn with published places = %+v", r)
	}
	requireNoStandinNotification(t, f.server.notifications)
}

func TestUnattendedCLIDelegationOverride(t *testing.T) {
	env := delegateCLIEnv(t)
	var diagnostic lockedBuffer
	endpoint := newFakeEndpoint(t, fakeOpts{handle: func(_ context.Context, req *proto.Request, _ *proto.Conn) (any, error) {
		if diagnostic.String() != unattendedNotice {
			t.Errorf("unattended notice was not written once before %s", req.Method)
		}
		switch req.Method {
		case proto.MethodAgentPresets:
			return delegateCLIPresets(), nil
		case proto.MethodAgentSpawn:
			return nil, unattendedConfirmationRequired()
		}
		return nil, proto.Errorf(proto.CodeMethodNotFound, "unknown method")
	}}, unattendedSocketName, unattendedTokenName)
	getenv := env.Getenv
	env.Getenv = func(key string) string {
		if key == unattendedClientSocketEnv {
			return endpoint.sock
		}
		return getenv(key)
	}
	previous := delegateCLIMeta(env, 105, "previous")
	delegateCLIWriteMeta(t, env, previous, "STATUS: done\nPrevious.")
	brief := delegateCLIBrief(t, env, "unattended.md", "preset: impl\n---\n# Unattended")
	for _, cmd := range [][]string{{"delegate", brief}, {"send", previous.Name, brief}} {
		var stdout bytes.Buffer
		code := Run(env, cmd, &stdout, &diagnostic)
		stderr := diagnostic.String()
		endpoint.checkNoToken(t, stdout.String(), stderr)
		if code != proto.ExitDenied || stdout.Len() != 0 || stderr != unattendedNotice+"phroura: policy_denied: "+unattendedConfirmationMessage+"\n" {
			t.Fatalf("%s: exit %d, stdout %q, stderr %q", cmd[0], code, stdout.String(), stderr)
		}
		diagnostic.mu.Lock()
		diagnostic.b.Reset()
		diagnostic.mu.Unlock()
	}
}

func TestUnattendedTokenIsProtected(t *testing.T) {
	f := newStandinFixture(t)
	f.publish(t, f.publishedAuto())
	f.runUnattended(t)
	cli := &cli{env: f.env}
	token := cli.publishedChannelToken(unattendedTokenName)
	if token == "" {
		t.Fatal("no unattended token")
	}
	settings := f.publishedAuto()
	settings.Presets[0].SystemPayload = "use " + token
	requireCode(t, f.server.call(proto.MethodPresetsSet, settings, nil), proto.CodeInvalidParams)
	conn, _ := f.standinConnection(t, unattendedSocketName)
	if _, err := f.unattendedHello(conn); err != nil {
		t.Fatal(err)
	}
	params := f.spawnParams("protected")
	params.Children[0].Prompt += token
	requireCode(t, conn.Call(f.server.ctx, proto.MethodAgentSpawn, params, nil), proto.CodeInvalidParams)
	s := &serveState{cli: cli}
	_, err := s.launchSpawn(f.server.ctx, proto.AgentLaunchParams{Prompt: token})
	requireCode(t, err, proto.CodeInvalidParams)
	if f.launchCount(t) != 0 {
		t.Fatal("spawn containing the token was launched")
	}
}

// An unattended serve leaves the channel B streams alone, even when stdin
// would never return data.
type unattendedStdin struct{ t *testing.T }

func (in unattendedStdin) Read([]byte) (int, error) {
	in.t.Error("unattended serve read stdin")
	return 0, io.EOF
}

// A serve that turned it off may have removed the socket before this one
// listened: it notices on its own and goes, taking its files (§5.9).
func TestUnattendedExitsWhenTurnedOff(t *testing.T) {
	f := newStandinFixture(t)
	settings := f.publishedAuto()
	f.publish(t, settings)
	s := &serveState{cli: &cli{env: f.env}, tmux: tmuxRunner{env: f.env}}
	done := make(chan int, 1)
	go func() { done <- s.runUnattended(context.Background()) }()
	waitForUnattendedSocket(t, f.run)
	settings.UnattendedOff = true
	f.publish(t, settings)
	select {
	case code := <-done:
		if code != proto.ExitOK {
			t.Fatalf("exit = %d", code)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("the unattended stand-in kept running after it was turned off")
	}
	for _, name := range []string{unattendedSocketName, unattendedTokenName} {
		if _, err := os.Lstat(path.Join(f.run, name)); !os.IsNotExist(err) {
			t.Errorf("%s was left behind", name)
		}
	}
	// Started while off, it does not listen at all.
	if code := s.runUnattended(context.Background()); code != proto.ExitOK {
		t.Fatalf("exit while off = %d", code)
	}
	if _, err := os.Lstat(path.Join(f.run, unattendedSocketName)); !os.IsNotExist(err) {
		t.Fatal("listened while turned off")
	}
}

// The last check before a launch holds the presets lock (ADR-0066): a level
// changed by a publication it waited for is the one that counts.
func TestUnattendedLastCheckSharesThePresetsLock(t *testing.T) {
	f := newStandinFixture(t)
	settings := f.publishedAuto()
	f.publish(t, settings)
	f.runUnattended(t)
	conn, _ := f.standinConnection(t, unattendedSocketName)
	if _, err := f.unattendedHello(conn); err != nil {
		t.Fatal(err)
	}
	dir, err := (&cli{env: f.env}).launchDir(false)
	if err != nil {
		t.Fatal(err)
	}
	defer dir.Close()
	if err := dir.lock(); err != nil {
		t.Fatal(err)
	}
	done := make(chan error, 1)
	go func() { done <- conn.Call(f.server.ctx, proto.MethodAgentSpawn, f.spawnParams("raced"), nil) }()
	time.Sleep(300 * time.Millisecond)
	if n := f.launchCount(t); n != 0 {
		t.Fatalf("launched %d while the presets were locked", n)
	}
	settings.Presets[0].Level = "confirm"
	record, perr := proto.EncodePresetsFile(settings, f.env.now())
	if perr != nil {
		t.Fatal(perr)
	}
	if err := writePresetBytes(dir, record); err != nil {
		t.Fatal(err)
	}
	dir.Close()
	select {
	case err := <-done:
		e := requireCode(t, err, proto.CodePolicyDenied)
		if e.Data["cause"] != proto.SpawnCauseUnattended || f.launchCount(t) != 0 {
			t.Fatalf("denial = %v, launches = %d", e, f.launchCount(t))
		}
	case <-time.After(5 * time.Second):
		t.Fatal("the spawn did not finish after the lock was released")
	}
}

// Turned back on just after it decided to go, a check's hello must not find
// it well: the check then starts another (§5.9).
func TestUnattendedTurningOffRefusesHellosFirst(t *testing.T) {
	f := newStandinFixture(t)
	settings := f.publishedAuto()
	f.publish(t, settings)
	s := &serveState{cli: &cli{env: f.env}, tmux: tmuxRunner{env: f.env}}
	s.standinMu.Lock()
	st, err := s.openStandinLocked(context.Background(), nil, true)
	s.standinMu.Unlock()
	if err != nil {
		t.Fatal(err)
	}
	defer s.stopStandin(st, "")
	if st.turnedOff() {
		t.Fatal("on was read as off")
	}
	settings.UnattendedOff = true
	f.publish(t, settings)
	if !st.turnedOff() {
		t.Fatal("off was read as on")
	}
	settings.UnattendedOff = false
	f.publish(t, settings)
	if _, err := st.readPresets(); err == nil {
		t.Fatal("a stand-in on its way out accepted a hello")
	}
}
