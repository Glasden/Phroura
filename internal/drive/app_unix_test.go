//go:build unix

package drive

import (
	"encoding/json"
	"fmt"
	"net"
	"os"
	"os/signal"
	"path/filepath"
	"strings"
	"syscall"
	"testing"
	"time"
)

const fakeAppEnv = "PHROURA_DRIVE_TEST_APP"

func TestMain(m *testing.M) {
	if mode := os.Getenv(fakeAppEnv); mode != "" {
		runFakeApp(mode)
		os.Exit(0)
	}
	os.Exit(m.Run())
}

func runFakeApp(mode string) {
	if mode == "exit-before-socket" {
		fmt.Fprintln(os.Stderr, "failed before socket")
		os.Exit(3)
	}
	if mode == "ignore" {
		signal.Ignore(syscall.SIGTERM)
	} else {
		term := make(chan os.Signal, 1)
		signal.Notify(term, syscall.SIGTERM)
		go func() {
			<-term
			fmt.Fprintln(os.Stderr, "received SIGTERM")
			os.Exit(7)
		}()
	}
	sock := os.Getenv("MYGO_AUTOMATION")
	l, err := net.Listen("unix", sock)
	if err != nil {
		fmt.Fprintln(os.Stderr, "listen:", err)
		os.Exit(2)
	}
	defer l.Close()
	fmt.Fprintln(os.Stdout, "stdout ready")
	fmt.Fprintln(os.Stderr, "stderr ready")
	for {
		conn, err := l.Accept()
		if err != nil {
			return
		}
		go func() {
			defer conn.Close()
			dec, enc := json.NewDecoder(conn), json.NewEncoder(conn)
			for {
				var req testRequest
				if dec.Decode(&req) != nil {
					return
				}
				var result any = struct{}{}
				switch req.Method {
				case "windows":
					if mode == "blocked-windows" {
						select {}
					}
					if mode == "exit-before-window" {
						fmt.Fprintln(os.Stderr, "failed before window")
						os.Exit(4)
					}
					windows := []WindowInfo{{ID: 1, Title: "Fake", Visible: true}}
					if mode == "no-window" {
						windows = nil
					}
					result = map[string]any{"windows": windows}
				case "environment":
					var automation []string
					for _, entry := range os.Environ() {
						name, _, _ := strings.Cut(entry, "=")
						if strings.EqualFold(name, "MYGO_AUTOMATION") {
							automation = append(automation, entry)
						}
					}
					cwd, _ := os.Getwd()
					result = map[string]any{"automation": automation, "args": os.Args[1:], "dir": cwd, "extra": os.Getenv("DRIVE_EXTRA")}
				case "emit":
					var line string
					json.Unmarshal(req.Params["line"], &line)
					fmt.Fprintln(os.Stderr, line)
				case "exit":
					enc.Encode(map[string]any{"id": req.ID, "result": result})
					fmt.Fprint(os.Stderr, "final partial line")
					os.Exit(5)
				}
				if enc.Encode(map[string]any{"id": req.ID, "result": result}) != nil {
					return
				}
			}
		}()
	}
}

func startFakeApp(t *testing.T, mode string, opt Options) *App {
	t.Helper()
	exe, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	opt.Env = append(opt.Env, fakeAppEnv+"="+mode)
	if opt.Ready == 0 {
		opt.Ready = 3 * time.Second
	}
	a, err := Start(exe, opt)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { a.Close(time.Second) })
	return a
}

func TestAppEnvironmentLogsAndGracefulClose(t *testing.T) {
	// A runner may itself be launched under automation. Never reuse its socket,
	// nor a socket accidentally passed through Options.Env.
	t.Setenv("MYGO_AUTOMATION", "/does/not/exist/inherited.sock")
	dir := t.TempDir()
	logPath := filepath.Join(dir, "app.log")
	a := startFakeApp(t, "normal", Options{
		Args: []string{"first", "second"}, Env: []string{"MYGO_AUTOMATION=/wrong.sock", "mygo_automation=/also-wrong.sock", "DRIVE_EXTRA=ok"}, Dir: dir, LogPath: logPath,
	})
	var env struct {
		Automation, Args []string
		Dir, Extra       string
	}
	if err := a.Client().Call("environment", nil, &env); err != nil {
		t.Fatal(err)
	}
	if len(env.Automation) != 1 || env.Automation[0] != "MYGO_AUTOMATION="+filepath.Join(a.dir, "a.sock") || env.Extra != "ok" || env.Dir != dir || strings.Join(env.Args, ",") != "first,second" {
		t.Fatalf("child environment: %+v", env)
	}
	if _, err := a.WaitLog(0, "stdout ready", time.Second); err != nil {
		t.Fatal(err)
	}
	if _, err := a.WaitLog(0, "stderr ready", time.Second); err != nil {
		t.Fatal(err)
	}
	lines := a.Lines()
	lines[0] = "changed copy"
	if a.Lines()[0] == "changed copy" {
		t.Fatal("Lines returned mutable internal storage")
	}
	mark := a.Mark()
	if _, err := a.WaitLog(mark, "ready", 10*time.Millisecond); err == nil || !strings.Contains(err.Error(), "timeout") {
		t.Fatalf("since must skip old lines: %v", err)
	}
	// WaitLog must wake even when it starts before the matching write.
	result := make(chan error, 1)
	go func() {
		line, err := a.WaitLog(mark, "fresh", time.Second)
		if err == nil && line != "fresh event" {
			err = fmt.Errorf("unexpected line %q", line)
		}
		result <- err
	}()
	if err := a.Client().Call("emit", map[string]any{"line": "fresh event"}, nil); err != nil {
		t.Fatal(err)
	}
	if err := <-result; err != nil {
		t.Fatal(err)
	}
	if err := a.Close(time.Second); err != nil {
		t.Fatalf("graceful close (nonzero exit code): %v", err)
	}
	if err := a.Close(time.Second); err != nil {
		t.Fatalf("repeated close: %v", err)
	}
	select {
	case <-a.Exited():
	default:
		t.Fatal("Exited not closed")
	}
	if _, err := a.WaitLog(mark, "received SIGTERM", 0); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(a.dir); !os.IsNotExist(err) {
		t.Fatalf("private directory survived Close: %v", err)
	}
	if err := a.Client().Call("windows", nil, nil); err == nil {
		t.Fatal("client survived Close")
	}
	data, err := os.ReadFile(logPath)
	if err != nil || string(data) != strings.Join(a.Lines(), "\n")+"\n" {
		t.Fatalf("combined log: %q, %v", data, err)
	}
}

func TestAppWaitLogEarlyExit(t *testing.T) {
	a := startFakeApp(t, "normal", Options{})
	mark := a.Mark()
	if err := a.Client().Call("exit", nil, nil); err != nil {
		t.Fatal(err)
	}
	start := time.Now()
	if _, err := a.WaitLog(mark, "never printed", 5*time.Second); err == nil || !strings.Contains(err.Error(), "app exited") || !strings.Contains(err.Error(), "final partial line") {
		t.Fatalf("early exit error: %v", err)
	}
	if time.Since(start) > time.Second {
		t.Fatal("WaitLog did not fail early")
	}
	if line, err := a.WaitLog(mark, "final partial", time.Second); err != nil || line != "final partial line" {
		t.Fatalf("final unterminated output: %q, %v", line, err)
	}
	if err := a.Close(time.Second); err != nil {
		t.Fatalf("already exited: %v", err)
	}
}

func TestAppCloseKillsUnresponsiveProcess(t *testing.T) {
	a := startFakeApp(t, "ignore", Options{})
	start := time.Now()
	err := a.Close(30 * time.Millisecond)
	if err == nil || !strings.Contains(err.Error(), "did not exit within 30ms; killed") {
		t.Fatalf("forced close: %v", err)
	}
	if elapsed := time.Since(start); elapsed < 30*time.Millisecond || elapsed > time.Second {
		t.Fatalf("forced close duration: %v", elapsed)
	}
	if again := a.Close(time.Second); again == nil || again.Error() != err.Error() {
		t.Fatalf("repeated forced close: %v", again)
	}
	if _, err := os.Stat(a.dir); !os.IsNotExist(err) {
		t.Fatalf("forced close left directory: %v", err)
	}
}

func TestAppStartFailure(t *testing.T) {
	exe, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	for _, mode := range []string{"exit-before-socket", "exit-before-window", "no-window", "blocked-windows"} {
		t.Run(mode, func(t *testing.T) {
			logPath := filepath.Join(t.TempDir(), "start.log")
			start := time.Now()
			a, err := Start(exe, Options{Env: []string{fakeAppEnv + "=" + mode}, LogPath: logPath, Ready: 400 * time.Millisecond})
			if err == nil || a != nil {
				t.Fatalf("start unexpectedly succeeded: %v, %v", a, err)
			}
			want := "stderr ready"
			if mode == "exit-before-socket" {
				want = "failed before socket"
			} else if mode == "exit-before-window" {
				want = "failed before window"
			}
			if !strings.Contains(err.Error(), want) {
				t.Fatalf("start failure lacks output: %v", err)
			}
			if elapsed := time.Since(start); elapsed > 2*time.Second {
				t.Fatalf("start not bounded: %v", elapsed)
			}
			data, readErr := os.ReadFile(logPath)
			if readErr != nil || !strings.Contains(string(data), want) {
				t.Fatalf("failed app log: %q, %v", data, readErr)
			}
			if mode == "no-window" || mode == "blocked-windows" {
				if !strings.Contains(string(data), "received SIGTERM") {
					t.Fatal("failed Start did not clean up process")
				}
			}
		})
	}
}
