package proto

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"net"
	"strings"
	"testing"
	"time"
)

// Vectors from docs/protocol.md §4.2, §5.2 and appendix A.
var vectors = []struct {
	line string
	kind string
}{
	{`{"jsonrpc":"2.0","id":1,"method":"preview.open","params":{"url":"http://localhost:5173/"}}`, "request"},
	{`{"jsonrpc":"2.0","id":1,"result":{"previewId":"pv_3"}}`, "response"},
	{`{"jsonrpc":"2.0","id":1,"error":{"code":3002,"message":"remote port 5173 is not listening","data":{"reason":"port_not_listening"}}}`, "response"},
	{`{"jsonrpc":"2.0","method":"request.pending","params":{"requestId":"rq_7","kind":"input","method":"secret.request"}}`, "notification"},
	{`{"jsonrpc":"2.0","id":0,"method":"hello","params":{"protocol":1,"helper":"0.1.0","token":"q3V…","origin":{"pid":48211,"cwd":"/home/u/proj","tmux":{"pane":"%3","socket":"/tmp/tmux-1000/default"},"tab":null,"agent":{"kind":"claude","name":"claude","pid":47002,"cwd":"/home/u/proj"},"via":"cli"}}}`, "request"},
	{`{"jsonrpc":"2.0","id":0,"result":{"protocol":1,"terminal":"0.1.0","methods":["…"],"session":{"name":"ph-web-1","tab":"t_2","visible":false}}}`, "response"},
	{`{"jsonrpc":"2.0","id":1,"result":{"pending":true,"requestId":"rq_7"}}`, "response"},
}

func TestVectors(t *testing.T) {
	for _, v := range vectors {
		m, err := NewReader(strings.NewReader(v.line + "\n")).Read()
		if err != nil {
			t.Fatalf("%s: %v", v.line, err)
		}
		kind := map[bool]string{true: "request"}[m.IsRequest()]
		if m.IsNotification() {
			kind = "notification"
		} else if m.IsResponse() {
			kind = "response"
		}
		if kind != v.kind {
			t.Errorf("%s: kind %q, want %q", v.line, kind, v.kind)
		}
	}
}

func TestHelloVector(t *testing.T) {
	m, err := NewReader(strings.NewReader(vectors[4].line)).Read()
	if err != nil {
		t.Fatal(err)
	}
	var p HelloParams
	if err := (&Request{Method: m.Method, Params: m.Params}).Decode(&p); err != nil {
		t.Fatal(err)
	}
	if p.Protocol != 1 || p.Origin.Tmux == nil || p.Origin.Tmux.Pane != "%3" || p.Origin.Tab != nil ||
		p.Origin.Agent == nil || p.Origin.Agent.Kind != AgentClaude || p.Origin.Via != ViaCLI {
		t.Errorf("decoded %+v", p)
	}
	// Null fields stay null on the wire.
	out, _ := json.Marshal(Origin{PID: 1, CWD: "/", Via: ViaCLI})
	if want := `{"pid":1,"cwd":"/","tmux":null,"tab":null,"agent":null,"via":"cli"}`; string(out) != want {
		t.Errorf("origin %s, want %s", out, want)
	}
	out, _ = json.Marshal(PreviewOpenResult{PreviewID: "pv_1", LocalURL: "http://localhost:1/", Warnings: []string{}})
	if !strings.Contains(string(out), `"tunnel":null`) || !strings.Contains(string(out), `"warnings":[]`) {
		t.Errorf("preview result %s", out)
	}
}

func TestReaderErrors(t *testing.T) {
	r := NewReader(strings.NewReader("not json\n\n" + `{"jsonrpc":"1.0","id":5,"method":"ping"}` + "\n" + `{"jsonrpc":"2.0","id":2,"method":"ping"}`))
	if _, err := r.Read(); !isCode(err, CodeParseError) {
		t.Fatalf("got %v, want parse_error", err)
	}
	m, err := r.Read()
	if !isCode(err, CodeInvalidRequest) || string(m.ID) != "5" {
		t.Fatalf("got %v %v, want invalid_request with id 5", m, err)
	}
	m, err = r.Read() // the last line has no newline
	if err != nil || m.Method != "ping" {
		t.Fatalf("got %v %v", m, err)
	}
	if _, err := r.Read(); err != io.EOF {
		t.Fatalf("got %v, want EOF", err)
	}

	// JSON that is no message object is invalid_request (§4.4), not
	// parse_error; its id is kept when it is a string or a number.
	for line, id := range map[string]string{
		`[{"jsonrpc":"2.0","id":1,"method":"ping"}]`: "",
		`[]`:                                  "",
		`5`:                                   "",
		`"x"`:                                 "",
		`{"jsonrpc":"2.0","id":1,"method":5}`: "1",
		`{"jsonrpc":"2.0","id":"a","method":["ping"]}`: `"a"`,
		`{"jsonrpc":"2.0","id":{"x":1},"method":5}`:    "",
	} {
		m, err := NewReader(strings.NewReader(line)).Read()
		if !isCode(err, CodeInvalidRequest) || m == nil || string(m.ID) != id {
			t.Errorf("%s: got %v %v, want invalid_request with id %q", line, m, err, id)
		}
	}

	big := `{"jsonrpc":"2.0","method":"x","params":"` + strings.Repeat("a", MaxMessageSize) + `"}` + "\n"
	if _, err := NewReader(strings.NewReader(big)).Read(); !errors.Is(err, ErrTooLarge) {
		t.Fatalf("got %v, want ErrTooLarge", err)
	}
	// A message of exactly the limit passes.
	pad := MaxMessageSize - len(`{"jsonrpc":"2.0","method":"x","params":""}`)
	exact := `{"jsonrpc":"2.0","method":"x","params":"` + strings.Repeat("a", pad) + `"}` + "\r\n"
	if _, err := NewReader(strings.NewReader(exact)).Read(); err != nil {
		t.Fatalf("message at the limit: %v", err)
	}
}

func TestWriterEscapes(t *testing.T) {
	var b strings.Builder
	if err := NewWriter(&b).Write(&Message{Method: "notify", Params: json.RawMessage(`{"body":"a\nb <c>"}`)}); err != nil {
		t.Fatal(err)
	}
	if strings.Count(b.String(), "\n") != 1 || !strings.HasSuffix(b.String(), "\n") || !strings.Contains(b.String(), `"jsonrpc":"2.0"`) {
		t.Errorf("wrote %q", b.String())
	}
}

func TestErrors(t *testing.T) {
	e := Errorf(CodePortNotListening, "remote port %d is not listening", 5173)
	if e.Error() != "port_not_listening: remote port 5173 is not listening" || e.ExitCode() != ExitNotFound {
		t.Errorf("%q exit %d", e.Error(), e.ExitCode())
	}
	if ExitCodeOf(CodeUnauthorized) != ExitNotConnected || ExitCodeOf(CodeExpired) != ExitPending ||
		ExitCodeOf(CodeInvalidParams) != ExitUsage || ExitCodeOf(CodeDenied) != ExitDenied || ExitCodeOf(9999) != ExitError {
		t.Error("exit code table")
	}
	if e := Errorf(CodeProtocolMismatch, "x").With("expected", 2); e.Data["expected"] != 2 || e.Reason() != "protocol_mismatch" {
		t.Errorf("%+v", e)
	}
}

func TestIsLoopbackHost(t *testing.T) {
	for host, want := range map[string]bool{
		"localhost": true, "LOCALHOST.": true, "127.0.0.1": true, "127.1.2.3": true, "::1": true,
		"0.0.0.0": true, "::": true, "example.com": false, "10.0.0.1": false, "localhost.example.com": false,
	} {
		if IsLoopbackHost(host) != want {
			t.Errorf("IsLoopbackHost(%q) != %v", host, want)
		}
	}
}

func TestPreviewValidate(t *testing.T) {
	for _, p := range []PreviewOpenParams{
		{URL: ""}, {URL: "ftp://localhost/"}, {URL: "http:///x"}, {URL: "http://localhost:1/", Title: strings.Repeat("字", 41)},
		{URL: "http://localhost:1/", Wait: 601}, {URL: "http://localhost:1/", PortWait: -1},
	} {
		if _, err := p.Validate(); err == nil || err.Code != CodeInvalidParams {
			t.Errorf("%+v: got %v", p, err)
		}
	}
	p := PreviewOpenParams{URL: "http://localhost:5173/admin", Title: strings.Repeat("字", 40), Wait: 600, PortWait: 300}
	if u, err := p.Validate(); err != nil || u.Port() != "5173" || !p.ReloadOrDefault() {
		t.Errorf("valid params: %v %v", u, err)
	}
}

// pair returns two Conns joined by a pipe, both running.
func pair(t *testing.T, server, client ConnOptions) (*Conn, *Conn) {
	a, b := net.Pipe()
	s, c := NewConn(a, server), NewConn(b, client)
	go s.Run()
	go c.Run()
	t.Cleanup(func() { s.Close(); c.Close() })
	return s, c
}

func TestCallNotifyOrder(t *testing.T) {
	var heard []string
	_, c := pair(t, ConnOptions{Handler: func(ctx context.Context, req *Request) (any, error) {
		switch req.Method {
		case MethodPing:
			return PingResult{Time: "2026-10-31T12:00:00Z"}, nil
		case "slow":
			req.Notify(NotifyRequestPending, RequestPendingParams{RequestID: "rq_1", Kind: "confirm", Method: "slow"})
			return PendingResult{Pending: true, RequestID: "rq_1"}, nil
		case "boom":
			panic("secret value must not leak")
		case "plain":
			return nil, errors.New("secret value must not leak")
		}
		return nil, Errorf(CodeMethodNotFound, "unknown method %s", req.Method)
	}}, ConnOptions{OnNotify: func(method string, params json.RawMessage) { heard = append(heard, method) }})

	ctx := context.Background()
	var ping PingResult
	if err := c.Call(ctx, MethodPing, nil, &ping); err != nil || ping.Time == "" {
		t.Fatalf("ping: %v %+v", err, ping)
	}
	var pending PendingResult
	if err := c.Call(ctx, "slow", nil, &pending); err != nil || !pending.Pending {
		t.Fatalf("slow: %v", err)
	}
	if len(heard) != 1 || heard[0] != NotifyRequestPending {
		t.Errorf("heard %v before the response", heard)
	}
	for _, m := range []string{"boom", "plain"} {
		err := c.Call(ctx, m, nil, nil)
		if !isCode(err, CodeInternalError) || strings.Contains(err.Error(), "secret") {
			t.Errorf("%s: %v", m, err)
		}
	}
	if err := c.Call(ctx, "nope", nil, nil); !isCode(err, CodeMethodNotFound) {
		t.Errorf("nope: %v", err)
	}
}

func TestCloseAfterReply(t *testing.T) {
	s, c := pair(t, ConnOptions{Handler: func(ctx context.Context, req *Request) (any, error) {
		req.CloseAfterReply()
		return nil, Errorf(CodeUnauthorized, "hello first")
	}}, ConnOptions{})
	if err := c.Call(context.Background(), MethodPing, nil, nil); !isCode(err, CodeUnauthorized) {
		t.Fatalf("got %v", err)
	}
	select {
	case <-s.Done():
	case <-time.After(2 * time.Second):
		t.Fatal("server did not close")
	}
	if err := c.Call(context.Background(), MethodPing, nil, nil); err == nil {
		t.Fatal("call on a closed connection succeeded")
	}
}

// With First, anything but a request of that method first is refused with
// unauthorized and closes the connection (§5.1); the method first goes to
// the Handler, and so do the requests after it.
func TestFirst(t *testing.T) {
	handler := func(ctx context.Context, req *Request) (any, error) { return nil, nil }
	tests := []struct {
		name, first string
		wantID      string // the id of the refusal
	}{
		{"another request", `{"jsonrpc":"2.0","id":3,"method":"ping"}`, "3"},
		{"notification", `{"jsonrpc":"2.0","method":"hello"}`, "null"},
		{"response", `{"jsonrpc":"2.0","id":7,"result":{}}`, "null"},
		{"not JSON", `not json`, "null"},
		{"invalid request", `{"jsonrpc":"1.0","id":4,"method":"hello"}`, "null"},
		{"batch", `[{"jsonrpc":"2.0","id":1,"method":"hello"}]`, "null"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			a, b := net.Pipe()
			s := NewConn(a, ConnOptions{Handler: handler, First: MethodHello})
			done := make(chan error, 1)
			go func() { done <- s.Run() }()
			defer b.Close()
			b.SetDeadline(time.Now().Add(5 * time.Second))
			go b.Write([]byte(tt.first + "\n" + `{"jsonrpc":"2.0","id":9,"method":"hello"}` + "\n"))
			m, err := NewReader(b).Read()
			if err != nil || m.Error == nil || m.Error.Code != CodeUnauthorized || string(m.ID) != tt.wantID {
				t.Fatalf("got %+v %v, want unauthorized with id %s", m, err, tt.wantID)
			}
			// Closed: the hello after it gets no answer.
			if m, err := NewReader(b).Read(); err == nil {
				t.Fatalf("read %+v after the refusal", m)
			}
			select {
			case <-done:
			case <-time.After(5 * time.Second):
				t.Fatal("Run did not return")
			}
		})
	}

	_, c := pair(t, ConnOptions{Handler: handler, First: MethodHello}, ConnOptions{})
	for _, method := range []string{MethodHello, MethodPing, MethodHello} {
		if err := c.Call(context.Background(), method, nil, nil); err != nil {
			t.Fatalf("%s: %v", method, err)
		}
	}
}

func TestNoHandler(t *testing.T) {
	_, c := pair(t, ConnOptions{}, ConnOptions{})
	if err := c.Call(context.Background(), MethodPing, nil, nil); !isCode(err, CodeMethodNotFound) {
		t.Fatalf("got %v", err)
	}
}

func TestCallContext(t *testing.T) {
	release := make(chan struct{})
	_, c := pair(t, ConnOptions{Handler: func(ctx context.Context, req *Request) (any, error) {
		<-release
		return nil, nil
	}}, ConnOptions{})
	defer close(release)
	ctx, cancel := context.WithTimeout(context.Background(), 50*time.Millisecond)
	defer cancel()
	if err := c.Call(ctx, MethodPing, nil, nil); !errors.Is(err, context.DeadlineExceeded) {
		t.Fatalf("got %v", err)
	}
}

func isCode(err error, code int) bool {
	e, ok := AsError(err)
	return ok && e.Code == code
}
