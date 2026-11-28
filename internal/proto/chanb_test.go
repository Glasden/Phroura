package proto

import (
	"context"
	"encoding/json"
	"net"
	"reflect"
	"slices"
	"strings"
	"testing"
)

func TestTmuxSessionUnclaimed(t *testing.T) {
	var session TmuxSession
	if err := json.Unmarshal([]byte(`{"id":"$1","unclaimed":2}`), &session); err != nil || session.Unclaimed != 2 {
		t.Fatalf("could not decode unclaimed count: %d, %v", session.Unclaimed, err)
	}
	if data, err := json.Marshal(session); err != nil || !strings.Contains(string(data), `"unclaimed":2`) {
		t.Fatalf("could not encode unclaimed count: %s, %v", data, err)
	}
	session.Unclaimed = 0
	if data, err := json.Marshal(session); err != nil || strings.Contains(string(data), `"unclaimed"`) {
		t.Fatalf("packed zero unclaimed count: %s, %v", data, err)
	}
}

// Vectors from docs/protocol.md §6.2 and §6.5, without their comments.
const (
	serveHelloLine  = `{"jsonrpc":"2.0","id":0,"method":"hello","params":{"protocol":1,"terminal":"0.1.0"}}`
	serveResultLine = `{"jsonrpc":"2.0","id":0,"result":{"protocol":1,"helper":"0.1.0","user":"u","uid":1000,"home":"/home/u","hostname":"dev-box","arch":"amd64","shmDir":"/dev/shm/phroura-1000","tmux":{"available":true,"version":"3.4"},"git":{"available":true,"version":"2.43.0"}}}`
	tmuxChangedLine = `{"jsonrpc":"2.0","method":"tmux.changed","params":{"socket":"/tmp/tmux-1000/default","sessions":[{"name":"ph-web-1","id":"$3","path":"/home/u/proj","created":"2026-10-31T10:00:00Z","attached":1,"windows":[{"id":"@2","name":"claude","active":true,"panes":[{"id":"%3","pid":4700,"cwd":"/home/u/proj","command":"claude","agent":{"kind":"claude","pid":4712},"active":true}]}]}]}}`
	newSessionLine  = `{"jsonrpc":"2.0","id":2,"method":"tmux.newSession","params":{"name":"ph-web-2","cwd":"/home/u/proj","input":"command claude --resume 8f3c2a","env":{"PHROURA_TAB":"t_5"},"options":{"status":"off"},"cols":120,"rows":40}}`
)

func read(t *testing.T, line string) *Message {
	t.Helper()
	m, err := NewReader(strings.NewReader(line)).Read()
	if err != nil {
		t.Fatalf("%s: %v", line, err)
	}
	return m
}

func TestChannelBVectors(t *testing.T) {
	m := read(t, serveHelloLine)
	var hp ServeHelloParams
	if err := (&Request{Method: m.Method, Params: m.Params}).Decode(&hp); err != nil || !m.IsRequest() || m.Method != MethodHello {
		t.Fatalf("hello %+v: %v", m, err)
	}
	if hp != (ServeHelloParams{Protocol: 1, Terminal: "0.1.0"}) {
		t.Errorf("hello params %+v", hp)
	}

	var hr ServeHelloResult
	if err := json.Unmarshal(read(t, serveResultLine).Result, &hr); err != nil {
		t.Fatal(err)
	}
	if hr.UID != 1000 || hr.ShmDir != "/dev/shm/phroura-1000" || hr.Tmux != (Tool{true, "3.4"}) || hr.Git.Version != "2.43.0" {
		t.Errorf("hello result %+v", hr)
	}

	m = read(t, tmuxChangedLine)
	if !m.IsNotification() || m.Method != NotifyTmuxChanged {
		t.Fatalf("tmux.changed %+v", m)
	}
	var snap TmuxSnapshot
	if err := json.Unmarshal(m.Params, &snap); err != nil {
		t.Fatal(err)
	}
	if snap.Socket != "/tmp/tmux-1000/default" || len(snap.Sessions) != 1 || len(snap.Sessions[0].Windows) != 1 || len(snap.Sessions[0].Windows[0].Panes) != 1 {
		t.Fatalf("snapshot %+v", snap)
	}
	s, p := snap.Sessions[0], snap.Sessions[0].Windows[0].Panes[0]
	if s.Path != "/home/u/proj" || s.Attached != 1 || !s.Windows[0].Active || p.Agent == nil ||
		!reflect.DeepEqual(*p.Agent, PaneAgent{Kind: AgentClaude, PID: 4712}) || !p.Active || p.PID != 4700 {
		t.Errorf("session %+v, pane %+v", s, p)
	}
	// Encoded again, it is the vector: no field lost or renamed.
	out, _ := json.Marshal(snap)
	if want := tmuxChangedLine[strings.Index(tmuxChangedLine, `{"socket"`) : len(tmuxChangedLine)-1]; string(out) != want {
		t.Errorf("snapshot encodes as\n%s\nwant\n%s", out, want)
	}

	m = read(t, newSessionLine)
	var np TmuxNewSessionParams
	if err := (&Request{Method: m.Method, Params: m.Params}).Decode(&np); err != nil {
		t.Fatal(err)
	}
	if e := np.Validate(); e != nil {
		t.Errorf("the vector's params are invalid: %v", e)
	}
}

// Null and empty fields keep their wire form: no agent is null, no
// sessions an empty list.
func TestChannelBWireForms(t *testing.T) {
	out, _ := json.Marshal(TmuxPane{ID: "%1"})
	if !strings.Contains(string(out), `"agent":null`) {
		t.Errorf("pane %s", out)
	}
	out, _ = json.Marshal(ServeHelloResult{Tmux: Tool{}})
	if !strings.Contains(string(out), `"tmux":{"available":false}`) {
		t.Errorf("hello result %s", out)
	}
	out, _ = json.Marshal(TmuxNewSessionParams{Name: "a", CWD: "/"})
	if string(out) != `{"name":"a","cwd":"/"}` {
		t.Errorf("new session params %s", out)
	}
}

func TestTmuxSubscribeValidate(t *testing.T) {
	for _, tc := range []struct {
		ms   int
		ok   bool
		want int
	}{{0, true, 2000}, {500, true, 500}, {10000, true, 10000}, {499, false, 0}, {10001, false, 0}, {-1, false, 0}} {
		p := TmuxSubscribeParams{IntervalMs: tc.ms}
		if e := p.Validate(); (e == nil) != tc.ok || e != nil && e.Code != CodeInvalidParams {
			t.Errorf("%d: %v", tc.ms, e)
		}
		if tc.ok && p.Interval() != tc.want {
			t.Errorf("%d: interval %d, want %d", tc.ms, p.Interval(), tc.want)
		}
	}
}

func TestTmuxNewSessionValidate(t *testing.T) {
	ok := TmuxNewSessionParams{Name: "ph-web-1", CWD: "/home/u/proj"}
	for _, tc := range []struct {
		name string
		edit func(p *TmuxNewSessionParams)
		ok   bool
	}{
		{"plain", func(p *TmuxNewSessionParams) {}, true},
		{"home", func(p *TmuxNewSessionParams) { p.CWD = "~/proj" }, true},
		{"unicode name", func(p *TmuxNewSessionParams) { p.Name = "ph-项目-1" }, true},
		{"command", func(p *TmuxNewSessionParams) { p.Command = []string{"htop", "-d", "10"} }, true},
		{"input", func(p *TmuxNewSessionParams) { p.Input = "command codex --yolo 'a b'" }, true},
		{"empty name", func(p *TmuxNewSessionParams) { p.Name = "" }, false},
		{"dot", func(p *TmuxNewSessionParams) { p.Name = "ph-a.b-1" }, false},
		{"colon", func(p *TmuxNewSessionParams) { p.Name = "ph-a:1" }, false},
		{"dollar", func(p *TmuxNewSessionParams) { p.Name = "a$b" }, false},
		{"backslash", func(p *TmuxNewSessionParams) { p.Name = `a\b` }, false},
		{"space", func(p *TmuxNewSessionParams) { p.Name = "ph a" }, false},
		{"bidi", func(p *TmuxNewSessionParams) { p.Name = "ph-\u202ea" }, false},
		{"long", func(p *TmuxNewSessionParams) { p.Name = strings.Repeat("a", 65) }, false},
		{"relative cwd", func(p *TmuxNewSessionParams) { p.CWD = "proj" }, false},
		{"empty cwd", func(p *TmuxNewSessionParams) { p.CWD = "" }, false},
		{"both", func(p *TmuxNewSessionParams) { p.Command, p.Input = []string{"htop"}, "htop" }, false},
		{"newline input", func(p *TmuxNewSessionParams) { p.Input = "claude\nrm -rf ~" }, false},
		{"escape input", func(p *TmuxNewSessionParams) { p.Input = "claude\x1b[A" }, false},
		{"invalid utf-8 input", func(p *TmuxNewSessionParams) { p.Input = "claude \xff" }, false},
		{"env key", func(p *TmuxNewSessionParams) { p.Env = map[string]string{"A=B": "c"} }, false},
		{"option flag", func(p *TmuxNewSessionParams) { p.Options = map[string]string{"-g": "x"} }, false},
		{"option newline", func(p *TmuxNewSessionParams) { p.Options = map[string]string{"status": "off\n"} }, false},
		// tmux ends a command at an argument ending in ";" (cmd-parse).
		{"option separator", func(p *TmuxNewSessionParams) { p.Options = map[string]string{"status;": "kill-server"} }, false},
		{"user option", func(p *TmuxNewSessionParams) { p.Options = map[string]string{"@phroura": "1"} }, true},
		// encoding/json puts U+FFFD in place of bytes that were not UTF-8.
		{"replaced name", func(p *TmuxNewSessionParams) { p.Name = "ph-�-1" }, false},
		{"replaced input", func(p *TmuxNewSessionParams) { p.Input = "claude �" }, false},
	} {
		p := ok
		tc.edit(&p)
		if e := p.Validate(); (e == nil) != tc.ok || e != nil && e.Code != CodeInvalidParams {
			t.Errorf("%s: %v, want ok %v", tc.name, e, tc.ok)
		}
	}
}

func TestValidNewSessionName(t *testing.T) {
	for _, name := range []string{"a$b", `a\b`, "ph-web-1"} {
		if !ValidSessionName(name) {
			t.Errorf("existing name %q rejected", name)
		}
		if got, want := ValidNewSessionName(name), name == "ph-web-1"; got != want {
			t.Errorf("ValidNewSessionName(%q) = %v, want %v", name, got, want)
		}
	}
}

func TestTmuxKillSessionValidate(t *testing.T) {
	for name, ok := range map[string]bool{
		"ph-web-1":               true,
		"my session":             true,
		"":                       false,
		"ph-a-1:":                false, // a target: the session ph-a-1's current window
		"ph-a-1.0":               false,
		"ph-\x1b-1":              false,
		"ph-�-1":                 false,
		strings.Repeat("a", 257): false,
	} {
		p := TmuxKillSessionParams{Name: name}
		if e := p.Validate(); (e == nil) != ok {
			t.Errorf("%q: %v, want ok %v", name, e, ok)
		}
	}
	// A session named by its identity needs both parts, in tmux's form.
	for _, tc := range []struct {
		id, created string
		ok          bool
	}{
		{"$5", "2026-11-06T01:00:00Z", true},
		{"$5", "", false},
		{"", "2026-11-06T01:00:00Z", false},
		{"5", "2026-11-06T01:00:00Z", false},
		{"$5;kill-server", "2026-11-06T01:00:00Z", false},
	} {
		p := TmuxKillSessionParams{Name: "ph-web-2", ID: tc.id, Created: tc.created}
		if e := p.Validate(); (e == nil) != tc.ok {
			t.Errorf("%q %q: %v, want ok %v", tc.id, tc.created, e, tc.ok)
		}
	}
}

func TestTmuxSearchValidate(t *testing.T) {
	// The vector of §6.5.
	m := read(t, `{"jsonrpc":"2.0","id":4,"method":"tmux.search","params":{"session":"ph-web-1","action":"find","text":"error"}}`)
	var p TmuxSearchParams
	if err := (&Request{Method: m.Method, Params: m.Params}).Decode(&p); err != nil || m.Method != MethodTmuxSearch {
		t.Fatalf("%+v: %v", m, err)
	}
	if p != (TmuxSearchParams{Session: "ph-web-1", Action: TmuxSearchFind, Text: "error"}) || p.Validate() != nil {
		t.Fatalf("vector params %+v: %v", p, p.Validate())
	}
	b, _ := json.Marshal(TmuxSearchResult{Active: true, Found: true, Total: 12, Selected: 1})
	if string(b) != `{"active":true,"found":true,"total":12,"selected":1}` {
		t.Errorf("result = %s", b)
	}
	if !slices.Contains(ChannelBMethods, MethodTmuxSearch) {
		t.Error("tmux.search is not among channel B's methods")
	}
	for _, tc := range []struct {
		session, action, text string
		ok                    bool
	}{
		{"my session", TmuxSearchFind, "x", true}, // an external name may be searched
		{"ph-web-1", TmuxSearchNext, "", true},
		{"ph-web-1", TmuxSearchPrevious, "", true},
		{"ph-web-1", TmuxSearchEnd, "", true},
		{"ph-web-1", TmuxSearchFind, "-dash;", true}, // literal, as tmux takes it
		{"ph-web-1", TmuxSearchFind, "错误", true},
		{"ph-web-1", TmuxSearchFind, strings.Repeat("字", MaxTmuxSearchText), true},
		{"ph-web-1", TmuxSearchFind, "", false},
		{"ph-web-1", TmuxSearchFind, "a\nb", false},
		{"ph-web-1", TmuxSearchFind, "a" + string(rune(0x2028)) + "b", false},
		{"ph-web-1", TmuxSearchFind, "a" + string(rune(0x2029)) + "b", false},
		{"ph-web-1", TmuxSearchFind, "a\u200bb", false},
		{"ph-web-1", TmuxSearchFind, strings.Repeat("字", MaxTmuxSearchText+1), false},
		{"ph-web-1", "again", "", false},
		{"ph-web-1", "", "", false},
		{"", TmuxSearchEnd, "", false},
		{"ph-web:1", TmuxSearchEnd, "", false},
		{"ph.web", TmuxSearchEnd, "", false},
	} {
		p := TmuxSearchParams{Session: tc.session, Action: tc.action, Text: tc.text}
		if e := p.Validate(); (e == nil) != tc.ok {
			t.Errorf("%+v: %v, want ok %v", p, e, tc.ok)
		}
	}
}

func TestTmuxRenameValidate(t *testing.T) {
	// The vector of §6.5.
	m := read(t, `{"jsonrpc":"2.0","id":3,"method":"tmux.renameSession","params":{"name":"ph-web-2","newName":"web-login"}}`)
	var p TmuxRenameParams
	if err := (&Request{Method: m.Method, Params: m.Params}).Decode(&p); err != nil || m.Method != MethodTmuxRename {
		t.Fatalf("%+v: %v", m, err)
	}
	if p != (TmuxRenameParams{Name: "ph-web-2", NewName: "web-login"}) || p.Validate() != nil {
		t.Fatalf("vector params %+v: %v", p, p.Validate())
	}
	b, _ := json.Marshal(TmuxRenameResult{Name: "web-login"})
	if string(b) != `{"name":"web-login"}` {
		t.Errorf("result = %s", b)
	}
	for _, tc := range []struct {
		name, newName string
		ok            bool
	}{
		{"my session", "ph-web-3", true}, // an external name may be renamed
		{"a$b", "ph-web-3", true},
		{`a\b`, "ph-web-3", true},
		{"ph-web-1", "ph-web-1", true},
		{"ph-a-1:", "x", false},
		{"", "x", false},
		{"ph-web-1", "web login", false},
		{"ph-web-1", "web.1", false},
		{"ph-web-1", "a$b", false},
		{"ph-web-1", `a\b`, false},
		{"ph-web-1", "web;", true}, // escaped for tmux (§6.5)
		{"ph-web-1", "", false},
		{"ph-web-1", strings.Repeat("a", MaxSessionNameLen+1), false},
	} {
		p := TmuxRenameParams{Name: tc.name, NewName: tc.newName}
		if e := p.Validate(); (e == nil) != tc.ok {
			t.Errorf("%q → %q: %v, want ok %v", tc.name, tc.newName, e, tc.ok)
		}
	}
}

// A request's raw bytes that are not UTF-8 come out of decoding as
// U+FFFD; the params do not pass as what they became.
func TestChannelBDecodedInvalidUTF8(t *testing.T) {
	line := "{\"jsonrpc\":\"2.0\",\"id\":1,\"method\":\"tmux.newSession\",\"params\":{\"name\":\"ph-\xff-1\",\"cwd\":\"/\"}}"
	m := read(t, line)
	var p TmuxNewSessionParams
	if err := (&Request{Method: m.Method, Params: m.Params}).Decode(&p); err != nil {
		t.Fatal(err)
	}
	if e := p.Validate(); e == nil {
		t.Errorf("name %q passed", p.Name)
	}
}

// AfterReply runs after the response is written, so what it sends comes
// after the response; not after an error.
func TestAfterReply(t *testing.T) {
	a, b := net.Pipe()
	server := NewConn(a, ConnOptions{Handler: func(_ context.Context, req *Request) (any, error) {
		if req.Method == "fail" {
			req.AfterReply(func() { req.Notify("after", nil) })
			return nil, Errorf(CodeInvalidParams, "no")
		}
		req.AfterReply(func() { req.Notify("after", map[string]int{"n": 1}) })
		return map[string]int{"n": 0}, nil
	}})
	go server.Run()
	defer server.Close()
	r := NewReader(b)
	w := NewWriter(b)
	defer b.Close()
	w.Write(&Message{ID: json.RawMessage("1"), Method: "ok"})
	first, err := r.Read()
	if err != nil || !first.IsResponse() {
		t.Fatalf("first %+v, %v: want the response", first, err)
	}
	second, err := r.Read()
	if err != nil || second.Method != "after" {
		t.Fatalf("second %+v, %v: want the notification", second, err)
	}
	w.Write(&Message{ID: json.RawMessage("2"), Method: "fail"})
	w.Write(&Message{ID: json.RawMessage("3"), Method: "ok"})
	for _, want := range []string{"2", "3", "after"} {
		m, err := r.Read()
		if err != nil {
			t.Fatal(err)
		}
		if got := string(m.ID) + m.Method; got != want && !(want == "after" && m.Method == "after") {
			t.Fatalf("got id %s method %q, want %s", m.ID, m.Method, want)
		}
	}
}

// Defer lets a slow request answer after the requests behind it, once; an
// error the handler returns after deferring is the response instead.
func TestDeferredResponse(t *testing.T) {
	a, b := net.Pipe()
	release, later, done := make(chan struct{}), make(chan struct{}), make(chan struct{})
	server := NewConn(a, ConnOptions{Handler: func(_ context.Context, req *Request) (any, error) {
		switch req.Method {
		case "slow":
			reply := req.Defer()
			go func() {
				<-release
				reply(map[string]int{"n": 1}, nil)
				reply(map[string]int{"n": 2}, nil)
			}()
			return nil, nil
		case "gives-up":
			reply := req.Defer()
			go func() {
				<-later
				reply(map[string]int{"n": 3}, nil)
				close(done)
			}()
			return nil, Errorf(CodeUnsupported, "no")
		}
		return map[string]int{"n": 0}, nil
	}})
	go server.Run()
	defer server.Close()
	r := NewReader(b)
	w := NewWriter(b)
	defer b.Close()
	w.Write(&Message{ID: json.RawMessage("1"), Method: "slow"})
	w.Write(&Message{ID: json.RawMessage("2"), Method: "fast"})
	if m, err := r.Read(); err != nil || string(m.ID) != "2" || string(m.Result) != `{"n":0}` {
		t.Fatalf("got %+v, %v: want the fast response first", m, err)
	}
	close(release)
	if m, err := r.Read(); err != nil || string(m.ID) != "1" || string(m.Result) != `{"n":1}` {
		t.Fatalf("got %+v, %v: want the deferred response", m, err)
	}
	w.Write(&Message{ID: json.RawMessage("3"), Method: "gives-up"})
	if m, err := r.Read(); err != nil || string(m.ID) != "3" || m.Error == nil || m.Error.Code != CodeUnsupported {
		t.Fatalf("got %+v, %v: want the handler's error", m, err)
	}
	close(later)
	<-done
	w.Write(&Message{ID: json.RawMessage("4"), Method: "fast"})
	if m, err := r.Read(); err != nil || string(m.ID) != "4" {
		t.Fatalf("got %+v, %v: want no second response to 1 or 3", m, err)
	}
}

// An Unqueued request is served as it is read, ahead of a slow request
// served in order, but never before the first request has been served.
func TestUnqueuedRequestsSkipTheOrder(t *testing.T) {
	a, b := net.Pipe()
	hello, release := make(chan struct{}), make(chan struct{})
	server := NewConn(a, ConnOptions{
		First:    "hello",
		Unqueued: func(method string) bool { return method == "poll" },
		Handler: func(_ context.Context, req *Request) (any, error) {
			switch req.Method {
			case "hello":
				<-hello
			case "slow":
				<-release
			case "poll":
				reply := req.Defer()
				go reply(map[string]string{"m": "poll"}, nil)
				return nil, nil
			}
			return map[string]string{"m": req.Method}, nil
		},
	})
	go server.Run()
	defer server.Close()
	r := NewReader(b)
	w := NewWriter(b)
	defer b.Close()
	w.Write(&Message{ID: json.RawMessage("1"), Method: "hello"})
	w.Write(&Message{ID: json.RawMessage("2"), Method: "poll"})
	close(hello)
	for _, want := range []string{"1", "2"} {
		if m, err := r.Read(); err != nil || string(m.ID) != want {
			t.Fatalf("got %+v, %v: want %s, the poll behind hello", m, err, want)
		}
	}
	w.Write(&Message{ID: json.RawMessage("3"), Method: "slow"})
	w.Write(&Message{ID: json.RawMessage("4"), Method: "poll"})
	if m, err := r.Read(); err != nil || string(m.ID) != "4" || string(m.Result) != `{"m":"poll"}` {
		t.Fatalf("got %+v, %v: want the poll ahead of the slow request", m, err)
	}
	w.Write(&Message{ID: json.RawMessage("5"), Method: "fast"})
	close(release)
	for _, want := range []string{"3", "5"} {
		if m, err := r.Read(); err != nil || string(m.ID) != want {
			t.Fatalf("got %+v, %v: want %s in order", m, err, want)
		}
	}
}

// CallWritten reports the write before the response arrives.
func TestCallWritten(t *testing.T) {
	a, b := net.Pipe()
	answer := make(chan struct{})
	server := NewConn(a, ConnOptions{Handler: func(_ context.Context, req *Request) (any, error) {
		<-answer
		return map[string]int{"n": 1}, nil
	}})
	client := NewConn(b, ConnOptions{})
	go server.Run()
	go client.Run()
	defer server.Close()
	defer client.Close()
	written := make(chan struct{})
	done := make(chan error, 1)
	var got map[string]int
	go func() {
		done <- client.CallWritten(context.Background(), "m", nil, &got, func() { close(written) })
	}()
	<-written
	select {
	case err := <-done:
		t.Fatalf("returned before the response: %v", err)
	default:
	}
	close(answer)
	if err := <-done; err != nil || got["n"] != 1 {
		t.Fatalf("got %v, %v", got, err)
	}
}

func TestValidAgentSessionID(t *testing.T) {
	for id, want := range map[string]bool{
		"8f3c2a1e-0b6d-4c1a-9f0e-2d3b4c5d6e7f": true,
		"rollout_2026.10.31":                   true,
		"":                                     false,
		"-rf":                                  false,
		".hidden":                              false,
		"a b":                                  false,
		"a;rm -rf ~":                           false,
		"$(id)":                                false,
		"a\nb":                                 false,
		strings.Repeat("a", 128):               true,
		strings.Repeat("a", 129):               false,
	} {
		if got := ValidAgentSessionID(id); got != want {
			t.Errorf("%q: %v, want %v", id, got, want)
		}
	}
}
