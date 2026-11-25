package app

import (
	"context"
	"fmt"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"os/user"
	"path"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"time"

	"github.com/egoist/mygo/ui"
	"github.com/pkg/sftp"
	"golang.org/x/crypto/ssh"

	"phroura/internal/deploy"
	"phroura/internal/proto"
	"phroura/internal/sshx"
	"phroura/internal/ui/theme"
	"phroura/internal/ui/uitest"
	"phroura/internal/ui/view"
	"phroura/internal/version"
)

// TestIntegration uses a private tmux server, run directory and helper
// directory, and gives channel B's serve a private home: what serve keeps
// under ~/.phroura (launch.json, run/) never reaches the account's own, which
// a desktop and a phone of the developer's may be using.
// It never reads the token or key material; helper/sshx handle credentials.
func TestIntegration(t *testing.T) {
	if os.Getenv("PHROURA_IT_SSH") != "1" {
		t.Skip("set PHROURA_IT_SSH=1")
	}
	home, err := os.UserHomeDir()
	if err != nil {
		t.Fatal(err)
	}
	u, err := user.Current()
	if err != nil {
		t.Fatal(err)
	}
	keyPath := os.Getenv("PHROURA_IT_KEY")
	if keyPath == "" {
		keyPath = path.Join(home, ".ssh", "phroura_test_ed25519")
	}
	cfg, err := sshx.ParseConfig(strings.NewReader(fmt.Sprintf("Host it\n HostName 127.0.0.1\n User %s\n IdentityFile %s\n", u.Username, keyPath)), home)
	if err != nil {
		t.Fatal(err)
	}
	dial := func(ctx context.Context) (*ssh.Client, error) {
		return sshx.Dial(ctx, cfg, cfg.Lookup("it"), sshx.DialOptions{})
	}
	ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
	defer cancel()
	cleanupClient, err := dial(ctx)
	if err != nil {
		t.Fatal(err)
	}
	defer cleanupClient.Close()
	dir := t.TempDir()
	tmuxSock := filepath.Join(dir, "tmux.sock")
	runBase := fmt.Sprintf(".phroura-it-app-%d", time.Now().UnixNano())
	runRel := path.Join(runBase, "run")
	runAbs := path.Join(home, runRel)
	// Serve runs through a wrapper that gives it this home, over the same SSH
	// exec as ever (chanb.serveCommand); the deployment checks below see the
	// helper itself.
	serveHome := path.Join(home, runBase, "home")
	serveWrapper := path.Join(home, runBase, "serve-home.sh")
	defer func() {
		// Only this test's socket/server and unique directory are ours.
		_, _ = remote(cleanupClient, "tmux -S "+shellQuote(tmuxSock)+" kill-server")
		if _, err := remote(cleanupClient, "rm -rf -- "+shellQuote(path.Join(home, runBase))); err != nil {
			t.Errorf("remove isolated run directory: %v", err)
		}
	}()
	bin := filepath.Join(dir, "phroura-helper")
	build := exec.Command("go", "build", "-o", bin, "./cmd/phroura-helper")
	build.Dir = "../.."
	build.Env = append(os.Environ(), "CGO_ENABLED=0", "GOOS=linux", "GOARCH="+runtime.GOARCH)
	if out, err := build.CombinedOutput(); err != nil {
		t.Fatalf("build helper: %v\n%s", err, out)
	}
	helperBuild, err := os.ReadFile(bin)
	if err != nil {
		t.Fatal(err)
	}
	deployResults := make(chan deploy.Result, 1)
	p := &fakePlatform{}
	a := New(Options{Host: "it", Session: "ph-app-it-1", Platform: p, Dial: dial, RunDir: runRel, TmuxSocket: tmuxSock, Logf: t.Logf,
		BinDir: path.Join(runBase, "bin"),
		Deploy: func(ctx context.Context, client *ssh.Client, progress func(deploy.Progress)) (deploy.Result, error) {
			r, err := deploy.Ensure(ctx, client, deploy.Options{Builds: map[string][]byte{runtime.GOARCH: helperBuild}, BinDir: path.Join(runBase, "bin"), Progress: progress})
			if err != nil {
				return r, err
			}
			deployResults <- r
			var script []string
			for _, line := range []string{"#!/bin/sh", "HOME=" + shellQuote(serveHome) + "; export HOME", "exec " + shellQuote(r.Path) + ` "$@"`} {
				script = append(script, shellQuote(line))
			}
			if _, err := remote(client, "mkdir -p -m 700 "+shellQuote(serveHome)+" && printf '%s\\n' "+strings.Join(script, " ")+" > "+shellQuote(serveWrapper)+" && chmod 700 "+shellQuote(serveWrapper)); err != nil {
				return deploy.Result{}, fmt.Errorf("serve wrapper: %w", err)
			}
			r.Path = serveWrapper
			return r, nil
		},
	})
	defer func() { a.Shutdown(); a.Teardown(8 * time.Second) }()
	quietRight(a)
	tt := uitest.New(t, uitest.Env{Dark: true, Locale: "en"}, 1440, 880, func(c *ui.Context, _ *theme.Tokens) { view.Window(c, a.Model()); a.AfterFrame() })
	step := func() { p.drain(); tt.Frame() }
	a.Start()
	until(t, step, func() bool {
		if a.m.Host.State == view.ConnDisconnected {
			t.Fatalf("connection failed, problem %d", a.m.Host.Problem)
		}
		tab := a.terminals[a.o.Session]
		return tab != nil && tab.term != nil && a.m.ChannelA == view.ChanAReady && a.m.Helper.State == view.HelperReady
	})
	if a.m.Helper.Version != version.Version {
		t.Fatalf("helper version %q, want %q", a.m.Helper.Version, version.Version)
	}
	checkDeployment := func(want bool) deploy.Result {
		t.Helper()
		until(t, step, func() bool { return a.m.Helper.State == view.HelperReady })
		select {
		case r := <-deployResults:
			if r.Deployed != want || r.Version != version.Version {
				t.Fatalf("deployment %+v, want uploaded=%v", r, want)
			}
			return r
		default:
			t.Fatal("ready without deployment result")
			return deploy.Result{}
		}
	}
	// A deployment is refused while the setup check the last one started is
	// under way (deployHelper), leaving the helper Ready as it was: ask until
	// it starts, which it shows at once.
	redeploy := func() {
		t.Helper()
		until(t, step, func() bool {
			a.do(view.Action{Kind: view.DoRedeployHelper})
			return a.m.Helper.State != view.HelperReady
		})
	}
	first := checkDeployment(true)
	redeploy()
	checkDeployment(false)
	sc, err := sftp.NewClient(cleanupClient)
	if err != nil {
		t.Fatal(err)
	}
	// Channel B's serve runs the helper, and a running executable cannot
	// be written to: put a broken file in its place instead.
	err = sc.Remove(first.Path)
	if err == nil {
		var f *sftp.File
		if f, err = sc.Create(first.Path); err == nil {
			_, err = f.Write(make([]byte, 16))
			f.Close()
		}
	}
	sc.Close()
	if err != nil {
		t.Fatal(err)
	}
	redeploy()
	checkDeployment(true)
	term := a.terminals[a.o.Session].term
	until(t, step, func() bool { return strings.Contains(term.Text(), "$") || strings.Contains(term.Text(), "#") })
	tt.Type("echo phroura-$((6*7))")
	tt.Key(0, ui.KeyEnter)
	until(t, step, func() bool { return strings.Contains(term.Text(), "\nphroura-42") })
	if a.m.TermSize.Cols <= 0 || a.m.TermSize.Rows <= 0 {
		t.Fatal("terminal size was not published")
	}
	until(t, step, func() bool { return a.m.Host.Latency > 0 })

	// Execute the built helper just as an agent does; the only credential
	// passed here is the socket path, never its token.
	helper := func(args ...string) <-chan error {
		done := make(chan error, 1)
		helperCtx, helperCancel := context.WithTimeout(context.Background(), 20*time.Second)
		t.Cleanup(helperCancel)
		cmd := exec.CommandContext(helperCtx, bin, args...)
		// Not from a pane: the developer's own tmux pane IDs could name
		// a pane of the private server's.
		cmd.Env = append(os.Environ(), "PHROURA_SOCK="+path.Join(runAbs, proto.SocketName), "TMUX=", "TMUX_PANE=")
		go func() { done <- cmd.Run() }()
		return done
	}
	waitHelper := func(done <-chan error) {
		t.Helper()
		var err error
		until(t, step, func() bool {
			select {
			case err = <-done:
				return true
			default:
				return false
			}
		})
		if err != nil {
			t.Fatalf("helper failed: %v", err)
		}
	}
	waitHelper(helper("ping"))
	if len(a.m.Activity) != 0 {
		t.Fatal("ping created activity")
	}
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { fmt.Fprint(w, "phroura preview integration") }))
	defer srv.Close()
	port := srv.Listener.Addr().(*net.TCPAddr).Port
	previewDone := helper("preview", fmt.Sprint(port), "--title", "integration")
	until(t, step, func() bool { return len(p.pages) == 1 && len(p.pages[0].urls) == 1 })
	// The helper runs in no pane, so its tab waits under Unassigned (§9.11.7).
	shownPreview := a.rightPane(unownedOwner).Tabs[0].Preview
	localURL := shownPreview.URL
	if want := fmt.Sprintf("http://localhost:%d/", shownPreview.Local); p.pages[0].urls[0] != want {
		t.Fatalf("LoadURL %q, want %q", p.pages[0].urls[0], want)
	}
	if status, ok := httpStatus(context.Background(), localURL); !ok || status != 200 {
		t.Fatalf("tunnel GET: %d, %v", status, ok)
	}
	p.pages[0].load("", nil)
	waitHelper(previewDone)
	until(t, step, func() bool { return len(a.m.Activity) == 1 })
	act := a.m.Activity[0]
	if act.Kind != view.ActPreview || act.Error != "" || act.TabID != "p_1" || act.Title != "integration" || a.m.Right.Chosen != -1 {
		t.Fatalf("preview activity %+v; chosen %d", act, a.m.Right.Chosen)
	}
	// A normal tmux exit leaves SSH alive and gets an Ended overlay after
	// the two-second grace period. Reopening must create a fresh terminal.
	tt.Type("exit")
	tt.Key(0, ui.KeyEnter)
	until(t, step, func() bool { return a.m.Ended[a.o.Session] })
	if a.m.Host.State != view.ConnConnected {
		t.Fatal("tmux exit was treated as disconnect")
	}
	a.m.Do(view.Action{Kind: view.DoOpenSession, Session: a.o.Session})
	until(t, step, func() bool { return a.terminals[a.o.Session].term != nil && a.terminals[a.o.Session].term != term })
	if a.m.Ended[a.o.Session] || len(a.m.Mounted) != 1 {
		t.Fatal("reopening session did not replace terminal")
	}

	// Channel B, run by the deployed helper over SSH exec: its snapshot of
	// the private tmux server lists the session, and a project's one-click
	// button makes a session in the project's directory, typing the
	// agent's launch command, and shows it (DESIGN §9.13, ADR-0006).
	// The reopened session has a row at once, in a group with no directory until
	// the snapshot lists it.
	var project, projectDir string
	until(t, step, func() bool {
		project, projectDir = a.projectDirOf(a.o.Session)
		return a.tmux != nil && projectDir != ""
	})
	mark := filepath.Join(dir, "launched")
	a.m.Settings.Agents[0].Command = "echo launched > " + shellQuote(mark)
	a.do(view.Action{Kind: view.DoNewSession, Project: project, Dir: projectDir, Agent: a.m.Settings.Agents[0].Kind})
	until(t, step, func() bool {
		tab := a.terminals[a.m.Shown]
		return a.m.Shown != a.o.Session && strings.HasPrefix(a.m.Shown, proto.SessionPrefix) && tab != nil && tab.term != nil
	})
	created := a.m.Shown
	defer func() {
		if t.Failed() {
			t.Logf("made %s in %q; last snapshot %+v", created, projectDir, a.tmux)
		}
	}()
	until(t, step, func() bool { _, err := os.Stat(mark); return err == nil })
	// The launch settings went to serve's private home, and only there: the
	// account's own launch.json, if any, never names this test's directory.
	privateLaunch := path.Join(serveHome, ".phroura", "launch.json")
	until(t, step, func() bool {
		_, err := remote(cleanupClient, "grep -qF -- "+shellQuote(mark)+" "+shellQuote(privateLaunch))
		return err == nil
	})
	if _, err := remote(cleanupClient, "grep -qF -- "+shellQuote(dir)+" "+shellQuote(path.Join(home, ".phroura", "launch.json"))); err == nil {
		t.Fatal("serve published the test's launch settings into the account's home")
	}
	until(t, step, func() bool {
		for _, s := range a.tmux.Sessions {
			if s.Name == created {
				return s.Path == projectDir
			}
		}
		return false
	})
	if d := a.sessionDir(created); d != projectDir {
		t.Fatalf("%s shows in %q, want %q", created, d, projectDir)
	}

	// The analytics page (ADR-0111), read by the deployed helper over SSH
	// exec: a Claude record in serve's private home is scanned into its
	// ledger and comes back as the page's numbers and its one session.
	const spendSession = "0b6f1c3e-1d2a-4c5b-9e8f-7a6b5c4d3e2f"
	const stamp = "2006-01-02T15:04:05.000Z"
	spendAt := time.Now().UTC().Add(-time.Hour)
	spendRecord := []string{
		fmt.Sprintf(`{"type":"assistant","requestId":"req_it","timestamp":%q,"cwd":%q,"message":{"model":"claude-haiku-4-5","usage":{"input_tokens":1000,"output_tokens":200}}}`, spendAt.Format(stamp), projectDir),
		fmt.Sprintf(`{"type":"user","timestamp":%q,"message":{"role":"user","content":"next"}}`, spendAt.Add(time.Second).Format(stamp)),
	}
	spendDir := path.Join(serveHome, ".claude", "projects", "-it")
	if _, err := remote(cleanupClient, "mkdir -p -m 700 "+shellQuote(spendDir)+" && printf '%s\\n' "+shellQuote(spendRecord[0])+" "+shellQuote(spendRecord[1])+" > "+shellQuote(path.Join(spendDir, spendSession+".jsonl"))); err != nil {
		t.Fatalf("write the Claude record: %v", err)
	}
	a.m.Page = view.PageSettings
	for g := 0; g < 64 && !a.m.SpendPageOpen(); g++ {
		a.m.Settings.Group = g
	}
	if !a.m.SpendPageOpen() {
		t.Fatal("no analytics group")
	}
	until(t, step, func() bool { return a.m.SpendPage.Loaded && !a.m.SpendPage.Busy })
	if sp := a.m.SpendPage; sp.Err != "" || sp.Agent != proto.AgentClaude || sp.Totals.Requests != 1 || sp.Totals.Cost == nil || *sp.Totals.Cost <= 0 ||
		len(sp.Ranking) != 1 || sp.Ranking[0].Key != spendSession || len(sp.Buckets) == 0 {
		t.Fatalf("analytics page %+v", sp)
	}
	a.Shutdown()
	a.Teardown(8 * time.Second)
	if p.pages[0].destroyed != 1 {
		t.Fatal("page was not destroyed")
	}
	for _, name := range []string{proto.SocketName, proto.TokenName} {
		if _, err := remote(cleanupClient, "test ! -e "+shellQuote(path.Join(runAbs, name))); err != nil {
			t.Errorf("channel A left %s after teardown", name)
		}
	}
}

func remote(client *ssh.Client, command string) ([]byte, error) {
	s, err := client.NewSession()
	if err != nil {
		return nil, err
	}
	defer s.Close()
	return s.CombinedOutput(command)
}
