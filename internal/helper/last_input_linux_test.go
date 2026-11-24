package helper

import (
	"bufio"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"path"
	"strconv"
	"testing"
	"time"

	"phroura/internal/proto"
)

func TestLastInputOpenCode(t *testing.T) {
	const sessionID = "ses_test"
	for _, tc := range []struct {
		name, reason             string
		first, interrupt, reject bool
	}{
		{name: "first send", first: true},
		{name: "first rejected", first: true, reject: true, reason: proto.ChatReasonChanged},
		{name: "session send"},
		{name: "session rejected", reject: true, reason: proto.ChatReasonUnknown},
		{name: "interrupt", interrupt: true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			f := newChatActionFixture(t)
			pid, panePID := os.Getpid(), 100
			if pid == panePID {
				panePID++
			}
			writeTestFile(t, f.identity, fmt.Sprintf("%%1 %d 1\n", panePID))
			writeTestFile(t, f.interrupt, fmt.Sprintf("%d 0 0 %%1 1\n", panePID))
			f.s.cli.env.ProcRoot = t.TempDir()
			id := sessionID
			argv := []string{"opencode"}
			if tc.first {
				id = ""
			} else {
				server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
					switch r.Method + " " + r.URL.Path {
					case "GET /api/info":
						fmt.Fprint(w, `{"version":"2.3.0","pid":531}`)
					case "GET /api/session/active":
						if tc.interrupt {
							fmt.Fprint(w, `{"data":{"ses_test":{"type":"running"}}}`)
						} else {
							fmt.Fprint(w, `{"data":{}}`)
						}
					case "POST /api/session/ses_test/prompt":
						var request struct{ ID string }
						if tc.reject || json.NewDecoder(r.Body).Decode(&request) != nil || request.ID == "" {
							w.WriteHeader(http.StatusBadRequest)
						} else {
							fmt.Fprintf(w, `{"data":{"id":%q,"sessionID":%q}}`, request.ID, sessionID)
						}
					case "POST /api/session/ses_test/interrupt":
						fmt.Fprint(w, `{"interrupted":true}`)
					default:
						t.Errorf("unexpected OpenCode request: %s %s", r.Method, r.URL.Path)
						w.WriteHeader(http.StatusNotFound)
					}
				}))
				t.Cleanup(server.Close)
				argv = append(argv, "--server", server.URL)
			}
			writeChatReadyProcs(t, f.s.cli.env.ProcRoot, []chatReadyProc{
				{panePID, 1, panePID, pid, "bash", nil},
				{pid, panePID, pid, pid, "opencode", argv},
			})
			home, err := f.s.cli.env.homeDir()
			if err != nil {
				t.Fatal(err)
			}
			writeTestFile(t, path.Join(f.s.cli.env.ProcRoot, strconv.Itoa(pid), "environ"), "HOME="+home+"\x00")
			route := fmt.Sprintf(`{"version":1,"pid":%d,"pane":"%%1","tmux":%q,"sessionID":%q,"state":"idle","serverPID":531,"serverVersion":"2.3.0"}`, pid, f.s.tmux.socket, id)
			serveTestSocketWith(t, openCodeTestSocketName(home, pid), func(conn net.Conn) {
				reader := bufio.NewReader(conn)
				op, err := reader.ReadByte()
				if err != nil {
					return
				}
				reply := route
				if op == 2 {
					if _, err := reader.ReadBytes('\n'); err != nil {
						return
					}
					reply = `{"version":1,"sent":true,"sessionID":"ses_test"}`
					if tc.reject {
						reply = `{"version":1,"sent":false,"reason":"changed"}`
					}
				}
				_, _ = io.WriteString(conn, reply+"\n")
			})

			f.s.chatNow = func() time.Time {
				lock, busy, err := f.s.lockChatPane(panePID)
				if lock != nil {
					lock.Close()
				}
				if err != nil || !busy {
					t.Errorf("timestamp must be taken under the pane lock: busy=%v err=%v", busy, err)
				}
				return f.now
			}
			const session = "ph-app-1"
			if tc.interrupt {
				got, err := f.s.chatInterrupt(t.Context(), proto.ChatInterruptParams{Session: session, Agent: proto.AgentOpenCode, AgentSessionID: id})
				if err != nil || got != (proto.ChatActionResult{Sent: true}) {
					t.Fatalf("interrupt = %+v, %v", got, err)
				}
			} else {
				got, err := f.s.chatSend(t.Context(), proto.ChatSendParams{Session: session, Agent: proto.AgentOpenCode, AgentSessionID: id, AgentPID: pid, Text: "test input"})
				if want := (proto.ChatSendResult{Sent: !tc.reject, Reason: tc.reason}); err != nil || got != want {
					t.Fatalf("send = %+v, %v, want %+v", got, err, want)
				}
			}
			file := path.Join(home, proto.RunDir, "chat", strconv.Itoa(panePID)+".input")
			data, err := os.ReadFile(file)
			if tc.reject || tc.interrupt {
				if !os.IsNotExist(err) {
					t.Fatal("unexpected timestamp for rejected send or interrupt")
				}
			} else if want := strconv.FormatInt(f.now.UnixNano(), 10) + "\n"; err != nil || string(data) != want {
				t.Fatalf("input timestamp = %q, %v, want %q", data, err, want)
			}
		})
	}
}

func TestLastInputTmuxAndChatIdentity(t *testing.T) {
	f := newStandinFixture(t)
	created, _ := strconv.ParseInt(standinTestCreatedUnix, 10, 64)
	query := proto.TmuxLastInputParams{Session: standinTestParent, ID: "$1", Created: standinTestCreated}
	var last proto.TmuxLastInputResult
	if err := f.server.call(proto.MethodTmuxLastInput, query, &last); err != nil || last.At != "" {
		t.Fatalf("unknown input: %v, %v", last, err)
	}
	newer := time.Unix(created+60, 100)
	writeTestFile(t, f.clients, paneRecord(standinTestParent, standinTestCreatedUnix)+paneRecord(standinTestOther, "1993448000"))
	writeTestFile(t, path.Join(f.run, "chat", "100.input"), strconv.FormatInt(newer.UnixNano(), 10)+"\n")
	if err := f.server.call(proto.MethodTmuxLastInput, query, &last); err != nil || last.At != newer.UTC().Format(time.RFC3339Nano) {
		t.Fatalf("latest chat input: %v, %v", last, err)
	}
	writeTestFile(t, path.Join(f.run, "chat", "100.input"), "incomplete\n")
	last = proto.TmuxLastInputResult{}
	if err := f.server.call(proto.MethodTmuxLastInput, query, &last); err != nil || last.At != "" {
		t.Fatalf("unknown input with an unreadable timestamp: %v, %v", last, err)
	}
	query.Created = newer.UTC().Format(time.RFC3339)
	requireCode(t, f.server.call(proto.MethodTmuxLastInput, query, nil), proto.CodeNotFound)
	noTmux := newServePeer(t, testMethodEnv(t))
	noTmux.hello(t)
	requireCode(t, noTmux.call(proto.MethodTmuxLastInput, query, nil), proto.CodeUnsupported)
}

func TestLastInputIgnoresTmuxActivity(t *testing.T) {
	f := newStandinFixture(t)
	query := proto.TmuxLastInputParams{Session: standinTestParent, ID: "$1", Created: standinTestCreated}
	check := func(want string) {
		t.Helper()
		var result proto.TmuxLastInputResult
		if err := f.server.call(proto.MethodTmuxLastInput, query, &result); err != nil || result.At != want {
			t.Fatalf("last input = %q, %v, want %q", result.At, err, want)
		}
	}
	writeTestFile(t, f.sessions, paneRecord("$1", standinTestCreatedUnix, "1793448060"))
	writeTestFile(t, f.clients, paneRecord(standinTestParent, "1793448120"))
	check("")
	at := time.Unix(1793448010, 123)
	writeTestFile(t, path.Join(f.run, "chat", "100.input"), strconv.FormatInt(at.UnixNano(), 10)+"\n")
	check(at.UTC().Format(time.RFC3339Nano))
	writeTestFile(t, f.sessions, "malformed sessions output\n")
	writeTestFile(t, f.clients, "malformed clients output\n")
	check(at.UTC().Format(time.RFC3339Nano))
}

func TestNoteInputActivePane(t *testing.T) {
	f := newStandinFixture(t)
	pane := func(window, windowActive, id, pid, active string) string {
		return paneRecord(standinTestParent, "$1", f.home, standinTestCreatedUnix, "1", window, "sh", windowActive,
			id, pid, f.home, "sh", active, standinTestSocket)
	}
	writeTestFile(t, f.rows, pane("@2", "0", "%2", "102", "1")+
		pane("@0", "1", "%3", "103", "0")+pane("@0", "1", "%1", "100", "1")+
		f.pane(standinTestOther, "$2", "%4", "104"))
	at := time.Unix(1793448010, 123)
	s := &serveState{cli: &cli{env: f.env}, tmux: tmuxRunner{env: f.env}, chatNow: func() time.Time { return at }}
	lock, busy, err := s.lockChatPane(100)
	if err != nil || busy {
		t.Fatalf("lock pane for Chat: busy=%v err=%v", busy, err)
	}
	defer lock.Close()
	params := proto.TmuxNoteInputParams{Session: standinTestParent}
	if result, err := s.tmuxNoteInput(t.Context(), params); err != nil || result != (proto.TmuxNoteInputResult{}) {
		t.Fatalf("note input with .lock held: %v, %v", result, err)
	}
	file := path.Join(f.run, "chat", "100.input")
	data, err := os.ReadFile(file)
	if want := strconv.FormatInt(at.UnixNano(), 10) + "\n"; err != nil || string(data) != want {
		t.Fatalf("input timestamp = %q, %v, want %q", data, err, want)
	}
	for _, name := range []string{"102.input", "103.input", "104.input"} {
		if _, err := os.Stat(path.Join(f.run, "chat", name)); !os.IsNotExist(err) {
			t.Fatalf("unexpected write to %s: %v", name, err)
		}
	}
	query := proto.TmuxLastInputParams{Session: standinTestParent, ID: "$1", Created: standinTestCreated}
	var last proto.TmuxLastInputResult
	if err := f.server.call(proto.MethodTmuxLastInput, query, &last); err != nil || last.At != at.UTC().Format(time.RFC3339Nano) {
		t.Fatalf("last input after note: %v, %v", last, err)
	}
	if err := os.Chmod(file, 0644); err != nil {
		t.Fatal(err)
	}
	e := requireCode(t, f.server.call(proto.MethodTmuxNoteInput, params, nil), proto.CodeInternalError)
	if e.Message != "could not record terminal input" {
		t.Fatalf("write error exposed unexpected text: %v", e)
	}
	writeTestFile(t, f.rows, pane("@2", "0", "%2", "102", "1")+
		pane("@0", "1", "%3", "103", "0")+pane("@0", "1", "%1", "0", "1"))
	requireCode(t, f.server.call(proto.MethodTmuxNoteInput, params, nil), proto.CodeNotFound)
	params.Session = "ph-parent"
	requireCode(t, f.server.call(proto.MethodTmuxNoteInput, params, nil), proto.CodeNotFound)
	params.Session = "ph-parent:0"
	requireCode(t, f.server.call(proto.MethodTmuxNoteInput, params, nil), proto.CodeInvalidParams)
	noTmux := newServePeer(t, testMethodEnv(t))
	noTmux.hello(t)
	params.Session = standinTestParent
	requireCode(t, noTmux.call(proto.MethodTmuxNoteInput, params, nil), proto.CodeUnsupported)
}

func TestNoteInputBusyFile(t *testing.T) {
	f := newStandinFixture(t)
	s := &serveState{cli: &cli{env: f.env}}
	dir, err := s.chatLockDir(true)
	if err != nil {
		t.Fatal(err)
	}
	defer dir.Close()
	file, err := openChatPaneLock(dir, "100.input", true)
	if err != nil {
		t.Fatal(err)
	}
	defer file.Close()
	at := time.Unix(1793448010, 123)
	if err := file.recordClear(at); err != nil {
		t.Fatal(err)
	}
	var result json.RawMessage
	params := proto.TmuxNoteInputParams{Session: standinTestParent}
	if err := f.server.call(proto.MethodTmuxNoteInput, params, &result); err != nil || string(result) != "{}" {
		t.Fatalf("note input with .input held: %s, %v", result, err)
	}
	waits := 0
	s.chatDelay = func(_ context.Context, delay time.Duration) error {
		waits++
		if delay != 10*time.Millisecond {
			t.Errorf("retry delay = %v, want 10ms", delay)
		}
		return nil
	}
	if err := s.recordTerminalInput(t.Context(), 100); err != nil || waits != 5 {
		t.Fatalf("busy write = %v after %d waits, want nil after 5", err, waits)
	}
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	s.chatDelay = func(ctx context.Context, _ time.Duration) error {
		cancel()
		return ctx.Err()
	}
	if err := s.recordTerminalInput(ctx, 100); !errors.Is(err, context.Canceled) {
		t.Fatalf("canceled write error = %v", err)
	}
	if got := file.lastClear(); !got.Equal(at) {
		t.Fatalf("busy writes changed timestamp to %v, want %v", got, at)
	}
}

func TestLastInputCleanupMatchesChatLocks(t *testing.T) {
	env := testMethodEnv(t)
	env.ProcRoot = writeProcTree(t, fakeProc{pid: 100, ppid: 1, comm: "sh"})
	home, _ := env.homeDir()
	state := &serveState{cli: &cli{env: env}}
	files := []string{"100.input", "101.input", "102.input"}
	now := time.Now()
	for _, name := range files {
		writeTestFile(t, path.Join(home, proto.RunDir, "chat", name), "1234567890\n")
	}
	for _, name := range files[:2] {
		old := now.Add(-2 * time.Hour)
		if err := os.Chtimes(path.Join(home, proto.RunDir, "chat", name), old, old); err != nil {
			t.Fatal(err)
		}
	}
	state.cleanupChatInputs(context.Background(), now)
	for _, name := range []string{"100.input", "102.input"} {
		if _, err := os.Stat(path.Join(home, proto.RunDir, "chat", name)); err != nil {
			t.Fatal(err)
		}
	}
	if _, err := os.Lstat(path.Join(home, proto.RunDir, "chat", "101.input")); !os.IsNotExist(err) {
		t.Fatal("record for exited process was not removed")
	}
}
