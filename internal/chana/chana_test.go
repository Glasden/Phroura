package chana

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"slices"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"golang.org/x/crypto/ssh"

	"phroura/internal/proto"
	"phroura/internal/tunnel"
	"phroura/internal/version"
)

// Tokens of the unit tests. Failure messages never print them.
const (
	testToken  = "test-token-Q2hhbm5lbEEgdW5pdCB0ZXN0IHRva2Vu"
	wrongToken = "wrong-token-bm90IHRoZSByaWdodCBvbmUgYXQgYWxs"
)

// recorder keeps a channel's Events and log lines.
type recorder struct {
	mu     sync.Mutex
	events []Event
	logs   []string
}

func (r *recorder) event(e Event) {
	r.mu.Lock()
	r.events = append(r.events, e)
	r.mu.Unlock()
}

func (r *recorder) logf(format string, args ...any) {
	s := fmt.Sprintf(format, args...)
	r.mu.Lock()
	r.logs = append(r.logs, s)
	r.mu.Unlock()
}

func (r *recorder) snapshot() ([]Event, []string) {
	r.mu.Lock()
	defer r.mu.Unlock()
	return append([]Event(nil), r.events...), append([]string(nil), r.logs...)
}

// methods returns the methods of the Events so far.
func (r *recorder) methods() []string {
	events, _ := r.snapshot()
	var ms []string
	for _, e := range events {
		ms = append(ms, e.Method)
	}
	return ms
}

// checkNoSecrets fails the test when an Event or a log line holds one of
// tokens. It names the entry, never the token.
func checkNoSecrets(t *testing.T, r *recorder, tokens ...string) {
	t.Helper()
	events, logs := r.snapshot()
	for i, e := range events {
		texts := []string{e.Method, e.Summary, fmt.Sprintf("%+v", e)}
		if e.Err != nil {
			texts = append(texts, e.Err.Error())
			if pe, ok := proto.AsError(e.Err); ok {
				b, _ := json.Marshal(pe)
				texts = append(texts, string(b))
			}
		}
		for _, tok := range tokens {
			for _, s := range texts {
				if strings.Contains(s, tok) {
					t.Errorf("event %d (%s) holds a token", i, e.Method)
				}
			}
		}
	}
	for i, l := range logs {
		for _, tok := range tokens {
			if strings.Contains(l, tok) {
				t.Errorf("log line %d holds a token", i)
			}
		}
	}
}

// fakeDialer dials local addresses in place of the server's: routes maps a
// server address such as "127.0.0.1:5173" to a local one. Other addresses
// fail as sshd fails a direct-tcpip channel to a port nobody listens on.
type fakeDialer struct {
	mu     sync.Mutex
	routes map[string]string
	err    error // when set, every dial fails with it
	dials  int
}

func newFakeDialer() *fakeDialer { return &fakeDialer{routes: map[string]string{}} }

func (d *fakeDialer) route(serverAddr, localAddr string) {
	d.mu.Lock()
	d.routes[serverAddr] = localAddr
	d.mu.Unlock()
}

func (d *fakeDialer) Dial(network, addr string) (net.Conn, error) {
	d.mu.Lock()
	d.dials++
	to, ok := d.routes[addr]
	err := d.err
	d.mu.Unlock()
	switch {
	case network != "tcp":
		return nil, fmt.Errorf("fake dialer: network %s", network)
	case err != nil:
		return nil, err
	case !ok:
		return nil, &ssh.OpenChannelError{Reason: ssh.ConnectionFailed, Message: "Connection refused"}
	}
	return net.Dial("tcp", to)
}

func (d *fakeDialer) failAll(err error) {
	d.mu.Lock()
	d.err = err
	d.mu.Unlock()
}

func (d *fakeDialer) count() int {
	d.mu.Lock()
	defer d.mu.Unlock()
	return d.dials
}

// fakeHost is a Previewer that fetches the page, as the web view would,
// unless show says otherwise.
type fakeHost struct {
	mu       sync.Mutex
	show     func(ctx context.Context, url, title string) ([]string, error)
	calls    []string // the URLs asked for
	reloads  []bool   // and whether to reload them
	previews []Preview
	bodies   []string
}

func hostFunc(show func(ctx context.Context, url, title string) ([]string, error)) *fakeHost {
	return &fakeHost{show: show}
}

func (h *fakeHost) setShow(show func(ctx context.Context, url, title string) ([]string, error)) {
	h.mu.Lock()
	h.show = show
	h.mu.Unlock()
}

func (h *fakeHost) ShowPreview(ctx context.Context, p Preview) ([]string, error) {
	h.mu.Lock()
	h.calls = append(h.calls, p.URL)
	h.previews = append(h.previews, p)
	h.reloads = append(h.reloads, p.Reload)
	show := h.show
	h.mu.Unlock()
	if show != nil {
		return show(ctx, p.URL, p.Title)
	}
	body, err := get(ctx, p.URL)
	if err != nil {
		return nil, proto.Errorf(proto.CodeLoadFailed, "load failed").With("detail", err.Error())
	}
	h.mu.Lock()
	h.bodies = append(h.bodies, body)
	h.mu.Unlock()
	return nil, nil
}

func (h *fakeHost) snapshot() (calls, bodies []string) {
	h.mu.Lock()
	defer h.mu.Unlock()
	return append([]string(nil), h.calls...), append([]string(nil), h.bodies...)
}

// get fetches url and returns its body.
func get(ctx context.Context, url string) (string, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, url, nil)
	if err != nil {
		return "", err
	}
	client := &http.Client{Transport: &http.Transport{DisableKeepAlives: true}}
	resp, err := client.Do(req)
	if err != nil {
		return "", err
	}
	defer resp.Body.Close()
	b, err := io.ReadAll(resp.Body)
	return string(b), err
}

// pageServer serves "page <path>?<query>".
func pageServer(t *testing.T) *httptest.Server {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		fmt.Fprintf(w, "page %s?%s", r.URL.Path, r.URL.RawQuery)
	}))
	t.Cleanup(srv.Close)
	return srv
}

// freePort returns a port free on 127.0.0.1 and, when there is IPv6
// loopback, on ::1, to stand for a server port the tests route.
func freePort(t *testing.T) int {
	t.Helper()
	for range 20 {
		ls, err := listenPair(0, hasIPv6Loopback())
		if err != nil {
			continue
		}
		p := portOf(ls[0])
		for _, l := range ls {
			l.Close()
		}
		return p
	}
	t.Fatal("no free port")
	return 0
}

// harness is a Channel served on a local TCP listener, with a fake dialer.
type harness struct {
	a       *Channel
	addr    string
	rec     *recorder
	d       *fakeDialer
	tunnels *tunnel.Manager
}

func newHarness(t *testing.T, host Previewer, tweak func(a *Channel)) *harness {
	t.Helper()
	h := &harness{rec: &recorder{}, d: newFakeDialer()}
	h.tunnels = tunnel.New(h.d, h.rec.logf)
	h.a = newChannel(Options{
		Previewer: host,
		Tunnels:   h.tunnels,
		Session: func(o proto.Origin) *proto.SessionInfo {
			if o.Tmux == nil {
				return nil
			}
			return &proto.SessionInfo{Name: "ph-test-1", Visible: true}
		},
		SessionIdentity: fixtureSessionIdentity,
		SessionByIdentity: func(id SessionIdentity) *proto.SessionInfo {
			if fixtureSessionIdentity(id.ID) != id {
				return nil
			}
			return &proto.SessionInfo{Name: id.ID}
		},
		OnEvent: h.rec.event,
		Logf:    h.rec.logf,
	}, testToken)
	if tweak != nil {
		tweak(h.a)
	}
	l, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	h.addr = l.Addr().String()
	h.a.start(l)
	t.Cleanup(func() {
		h.a.Close()
		h.tunnels.Close()
		checkNoSecrets(t, h.rec, testToken, wrongToken)
		if t.Failed() {
			_, logs := h.rec.snapshot()
			for _, line := range logs {
				t.Log("log: " + strings.ReplaceAll(line, testToken, "[token]"))
			}
		}
	})
	return h
}

func fixtureSessionIdentity(name string) SessionIdentity {
	return SessionIdentity{Socket: "/tmp/tmux-1000/default", ID: name, Created: "1700000000"}
}

// dial connects a client to the channel.
func (h *harness) dial(t *testing.T) *proto.Conn {
	t.Helper()
	nc, err := net.Dial("tcp", h.addr)
	if err != nil {
		t.Fatal(err)
	}
	c := proto.NewConn(nc, proto.ConnOptions{})
	go c.Run()
	t.Cleanup(func() { c.Close() })
	return c
}

// call calls method with a timeout.
func call(t *testing.T, c *proto.Conn, method string, params, result any) error {
	ctx, cancel := context.WithTimeout(t.Context(), 10*time.Second)
	defer cancel()
	return c.Call(ctx, method, params, result)
}

// hello sends hello with token, returning its result.
func hello(t *testing.T, c *proto.Conn, token string, protocol int) (proto.HelloResult, error) {
	var res proto.HelloResult
	err := call(t, c, proto.MethodHello, proto.HelloParams{
		Protocol: protocol,
		Helper:   "0.1.0-test",
		Token:    token,
		Origin: proto.Origin{PID: 4242, CWD: "/home/u/proj", Via: proto.ViaCLI,
			Tmux: &proto.TmuxOrigin{Pane: "%3", Socket: "/tmp/tmux-1000/default"}},
	}, &res)
	return res, err
}

// helloed returns a client that has said hello.
func (h *harness) helloed(t *testing.T) *proto.Conn {
	t.Helper()
	c := h.dial(t)
	if _, err := hello(t, c, testToken, proto.Version); err != nil {
		t.Fatalf("hello: %v", err)
	}
	return c
}

// wantCode fails unless err is a *proto.Error with code.
func wantCode(t *testing.T, err error, code int) *proto.Error {
	t.Helper()
	e, ok := proto.AsError(err)
	if !ok {
		t.Fatalf("error %v, want %s", err, proto.ReasonOf(code))
	}
	if e.Code != code {
		t.Fatalf("error %v, want %s", e, proto.ReasonOf(code))
	}
	return e
}

// waitClosed fails unless c closes within d.
func waitClosed(t *testing.T, c *proto.Conn, d time.Duration) {
	t.Helper()
	select {
	case <-c.Done():
	case <-time.After(d):
		t.Fatalf("connection still open after %v", d)
	}
}

func preview(t *testing.T, c *proto.Conn, p proto.PreviewOpenParams) (proto.PreviewOpenResult, error) {
	var res proto.PreviewOpenResult
	err := call(t, c, proto.MethodPreviewOpen, p, &res)
	return res, err
}

// dialRaw connects a rawClient to the channel.
func (h *harness) dialRaw(t *testing.T) *rawClient {
	t.Helper()
	nc, err := net.Dial("tcp", h.addr)
	if err != nil {
		t.Fatal(err)
	}
	return newRawClient(t, nc)
}

// Whatever comes before hello is refused and closes the connection, with no
// event: a request, a notification, a line that is no message (§5.1).
func TestHelloFirst(t *testing.T) {
	h := newHarness(t, &fakeHost{}, nil)
	c := h.dialRaw(t)
	if e := wantError(t, c.call(t, proto.MethodPing, struct{}{}), proto.CodeUnauthorized); e.Message != "the first message must be hello" {
		t.Errorf("message %q", e.Message)
	}
	c.wantEOF(t)

	for _, first := range []string{`{"jsonrpc":"2.0","method":"ping"}`, `not json`} {
		c := h.dialRaw(t)
		c.nc.SetDeadline(time.Now().Add(10 * time.Second))
		if _, err := c.nc.Write([]byte(first + "\n")); err != nil {
			t.Fatal(err)
		}
		m, err := c.r.Read()
		if err != nil {
			t.Fatalf("%s: %v", first, err)
		}
		wantError(t, m, proto.CodeUnauthorized)
		c.wantEOF(t)
	}
	if ms := h.rec.methods(); len(ms) != 0 {
		t.Errorf("events %v", ms)
	}
}

func TestHelloBadToken(t *testing.T) {
	h := newHarness(t, &fakeHost{}, nil)
	c := h.dialRaw(t)
	if e := wantError(t, c.hello(t, wrongToken, proto.Version), proto.CodeUnauthorized); e.Message != "bad token" {
		t.Errorf("message %q", e.Message)
	}
	c.wantEOF(t)

	// An empty token is refused too.
	c = h.dialRaw(t)
	wantError(t, c.hello(t, "", proto.Version), proto.CodeUnauthorized)
	c.wantEOF(t)

	events, _ := h.rec.snapshot()
	if len(events) != 2 {
		t.Fatalf("%d events, want 2", len(events))
	}
	// The event does not attribute the origin a refused hello claims.
	e := events[0]
	if e.Method != proto.MethodHello || e.Err == nil || e.Origin.PID != 0 || e.Summary != "helper 0.1.0-test" {
		t.Errorf("event %s %q pid %d err %v", e.Method, e.Summary, e.Origin.PID, e.Err)
	}
}

// What a hello says reaches the activity log only as it may show: no
// control characters that would forge lines, a known agent kind. A caller
// outside tmux has no session (§5.2).
func TestHelloOrigin(t *testing.T) {
	h := newHarness(t, &fakeHost{}, nil)
	c := h.dial(t)
	var res proto.HelloResult
	err := call(t, c, proto.MethodHello, proto.HelloParams{
		Protocol: proto.Version,
		Helper:   "1\n2026/10/31 12:00:01 activity: forged\x1b[2J\u202e",
		Token:    testToken,
		Origin: proto.Origin{PID: 7, CWD: "/", Via: proto.ViaCLI,
			Agent: &proto.AgentOrigin{Kind: strings.Repeat("k", 1<<16), Name: "x", PID: 8}},
	}, &res)
	if err != nil {
		t.Fatalf("hello: %v", err)
	}
	if res.Session != nil {
		t.Errorf("session %+v for a caller outside tmux, want null", res.Session)
	}
	events, _ := h.rec.snapshot()
	e := events[0]
	if want := "helper 1?2026/10/31 12:00:01 activity: forged?[2J?"; e.Summary != want {
		t.Errorf("summary %q, want %q", e.Summary, want)
	}
	if e.Origin.Agent == nil || e.Origin.Agent.Kind != proto.AgentOther || e.Origin.PID != 7 {
		t.Errorf("origin %+v agent %+v", e.Origin, e.Origin.Agent)
	}
}

func TestShownOriginAgentKinds(t *testing.T) {
	for _, kind := range []string{proto.AgentClaude, proto.AgentCodex, proto.AgentGemini, proto.AgentOther, "unregistered"} {
		original := proto.Origin{PID: 7, Agent: &proto.AgentOrigin{Kind: kind, Name: "process", PID: 8}}
		shown := shownOrigin(original)
		if shown.Agent.Kind != proto.ShownAgentKind(kind) || shown.Agent.Name != "process" || shown.Agent.PID != 8 || shown.PID != 7 {
			t.Errorf("wrong shown origin: %+v", shown)
		}
		if original.Agent.Kind != kind || shown.Agent == original.Agent {
			t.Fatal("display normalization changed the original identity")
		}
	}
}

func TestHelloProtocolMismatch(t *testing.T) {
	h := newHarness(t, &fakeHost{}, nil)
	c := h.dialRaw(t)
	e := wantError(t, c.hello(t, testToken, proto.Version+1), proto.CodeProtocolMismatch)
	if got, _ := e.Data["expected"].(float64); int(got) != proto.Version {
		t.Errorf("data.expected %v, want %d", e.Data["expected"], proto.Version)
	}
	c.wantEOF(t)
}

func TestHelloTwice(t *testing.T) {
	h := newHarness(t, &fakeHost{}, nil)
	c := h.helloed(t)
	_, err := hello(t, c, testToken, proto.Version)
	wantCode(t, err, proto.CodeInvalidRequest)
	// The connection stays usable.
	if err := call(t, c, proto.MethodPing, nil, nil); err != nil {
		t.Fatalf("ping after a second hello: %v", err)
	}
}

func TestHelloAndPing(t *testing.T) {
	h := newHarness(t, &fakeHost{}, nil)
	c := h.dial(t)
	res, err := hello(t, c, testToken, proto.Version)
	if err != nil {
		t.Fatalf("hello: %v", err)
	}
	if res.Protocol != proto.Version || res.Terminal != version.Version ||
		strings.Join(res.Methods, ",") != "ping,request.wait,request.cancel,preview.open" ||
		res.Session == nil || res.Session.Name != "ph-test-1" || !res.Session.Visible {
		t.Errorf("hello result %+v", res)
	}
	var ping proto.PingResult
	if err := call(t, c, proto.MethodPing, nil, &ping); err != nil {
		t.Fatalf("ping: %v", err)
	}
	tm, err := time.Parse(time.RFC3339, ping.Time)
	if err != nil || !strings.HasSuffix(ping.Time, "Z") || time.Since(tm) > time.Minute {
		t.Errorf("ping time %q", ping.Time)
	}
	err = call(t, c, "no.such.method", nil, nil)
	wantCode(t, err, proto.CodeMethodNotFound)

	events, _ := h.rec.snapshot()
	if len(events) != 3 {
		t.Fatalf("%d events, want 3", len(events))
	}
	for _, e := range events[:2] {
		if e.Err != nil || e.Origin.PID != 4242 || e.Origin.CWD != "/home/u/proj" {
			t.Errorf("event %s: err %v origin %+v", e.Method, e.Err, e.Origin)
		}
	}
	if events[2].Err == nil {
		t.Errorf("event of an unknown method has no error")
	}
}

func TestHelloWithoutHost(t *testing.T) {
	h := newHarness(t, nil, nil)
	c := h.dial(t)
	res, err := hello(t, c, testToken, proto.Version)
	if err != nil {
		t.Fatalf("hello: %v", err)
	}
	if strings.Join(res.Methods, ",") != "ping,request.wait,request.cancel" {
		t.Errorf("methods %v", res.Methods)
	}
	_, err = preview(t, c, proto.PreviewOpenParams{URL: fmt.Sprintf("http://localhost:%d/", freePort(t))})
	wantCode(t, err, proto.CodeNotReady)
	if n := h.d.count(); n != 0 {
		t.Errorf("%d dials without a preview pane", n)
	}
}

func TestIdleClose(t *testing.T) {
	const idle = 300 * time.Millisecond
	host := hostFunc(func(ctx context.Context, url, title string) ([]string, error) {
		time.Sleep(3 * idle) // longer than idle: a request being served is not idle
		return nil, nil
	})
	h := newHarness(t, host, func(a *Channel) { a.idle = idle })
	srv := pageServer(t)
	port := freePort(t)
	h.d.route(net.JoinHostPort("127.0.0.1", strconv.Itoa(port)), srv.Listener.Addr().String())

	t.Run("no hello", func(t *testing.T) {
		c := h.dial(t)
		waitClosed(t, c, 3*time.Second)
	})
	t.Run("after hello", func(t *testing.T) {
		c := h.helloed(t)
		start := time.Now()
		waitClosed(t, c, 3*time.Second)
		if d := time.Since(start); d < idle/2 {
			t.Errorf("closed after %v", d)
		}
	})
	t.Run("busy is not idle", func(t *testing.T) {
		c := h.helloed(t)
		if _, err := preview(t, c, proto.PreviewOpenParams{URL: fmt.Sprintf("http://localhost:%d/", port)}); err != nil {
			t.Fatalf("preview: %v", err)
		}
		waitClosed(t, c, 3*time.Second)
	})
}

func TestPreviewNonLoopback(t *testing.T) {
	host := &fakeHost{}
	h := newHarness(t, host, nil)
	c := h.helloed(t)
	for _, u := range []string{"http://example.com/", "https://10.0.0.1:8443/x", "http://[2001:db8::1]:80/"} {
		_, err := preview(t, c, proto.PreviewOpenParams{URL: u})
		wantCode(t, err, proto.CodeNotReady)
	}
	if calls, _ := host.snapshot(); len(calls) != 0 {
		t.Errorf("ShowPreview called for a non-loopback host: %v", calls)
	}
	if n := h.d.count(); n != 0 {
		t.Errorf("%d dials for a non-loopback host", n)
	}
}

func TestPreviewInvalidParams(t *testing.T) {
	h := newHarness(t, &fakeHost{}, nil)
	c := h.helloed(t)
	for _, u := range []string{"", "ftp://localhost/", "http://localhost:99999/"} {
		_, err := preview(t, c, proto.PreviewOpenParams{URL: u})
		wantCode(t, err, proto.CodeInvalidParams)
	}
}

func TestPreviewTunnel(t *testing.T) {
	host := &fakeHost{}
	h := newHarness(t, host, nil)
	srv := pageServer(t)
	port := freePort(t)
	h.d.route(net.JoinHostPort("127.0.0.1", strconv.Itoa(port)), srv.Listener.Addr().String())
	c := h.helloed(t)

	res, err := preview(t, c, proto.PreviewOpenParams{URL: fmt.Sprintf("http://user:pw@localhost:%d/admin?x=1#top", port), Title: "Admin"})
	if err != nil {
		t.Fatalf("preview: %v", err)
	}
	want := fmt.Sprintf("http://localhost:%d/admin?x=1#top", port)
	first := res.PreviewID
	if !proto.ValidPreviewID(first) || res.LocalURL != want || res.Warnings == nil || len(res.Warnings) != 0 {
		t.Errorf("result %+v, want localUrl %s and no warnings", res, want)
	}
	if res.Tunnel == nil || res.Tunnel.ID != "tn_1" || res.Tunnel.RemotePort != port || res.Tunnel.LocalPort != port || !res.Tunnel.Created {
		t.Errorf("tunnel %+v", res.Tunnel)
	}
	calls, bodies := host.snapshot()
	if len(calls) != 1 || calls[0] != want {
		t.Errorf("ShowPreview calls %v", calls)
	}
	if len(bodies) != 1 || bodies[0] != "page /admin?x=1" {
		t.Errorf("bodies %q", bodies)
	}

	// A second preview of the port reuses the tunnel.
	res, err = preview(t, c, proto.PreviewOpenParams{URL: fmt.Sprintf("http://localhost:%d", port)})
	if err != nil {
		t.Fatalf("second preview: %v", err)
	}
	if !proto.ValidPreviewID(res.PreviewID) || res.PreviewID == first || res.LocalURL != fmt.Sprintf("http://localhost:%d/", port) ||
		res.Tunnel == nil || res.Tunnel.ID != "tn_1" || res.Tunnel.Created {
		t.Errorf("second result %+v tunnel %+v", res, res.Tunnel)
	}
	if _, bodies := host.snapshot(); len(bodies) != 2 || bodies[1] != "page /?" {
		t.Errorf("bodies %q", bodies)
	}
	// reload reaches the host: true unless the call says false.
	noReload := false
	if _, err := preview(t, c, proto.PreviewOpenParams{URL: fmt.Sprintf("http://localhost:%d", port), Reload: &noReload}); err != nil {
		t.Fatalf("third preview: %v", err)
	}
	host.mu.Lock()
	reloads := slices.Clone(host.reloads)
	host.mu.Unlock()
	if !slices.Equal(reloads, []bool{true, true, false}) {
		t.Errorf("reloads %v, want [true true false]", reloads)
	}
	tuns := h.tunnels.List()
	if len(tuns) != 1 || tuns[0].ID != "tn_1" || tuns[0].RemotePort != port || tuns[0].Created {
		t.Errorf("Tunnels() %+v", tuns)
	}

	events, _ := h.rec.snapshot()
	last := events[len(events)-1]
	wantSummary := fmt.Sprintf("preview http://localhost:%d (tunnel remote:%d -> local:%d)", port, port, port)
	if last.Method != proto.MethodPreviewOpen || last.Summary != wantSummary || last.Err != nil {
		t.Errorf("event %s %q %v, want summary %q", last.Method, last.Summary, last.Err, wantSummary)
	}
	if first := events[1]; strings.Contains(first.Summary, "pw") {
		t.Errorf("summary %q holds the URL's password", first.Summary)
	}
}

func TestPreviewDefaultPort(t *testing.T) {
	host := &fakeHost{}
	h := newHarness(t, host, nil)
	srv := pageServer(t)
	h.d.route("127.0.0.1:80", srv.Listener.Addr().String())
	c := h.helloed(t)
	res, err := preview(t, c, proto.PreviewOpenParams{URL: "http://localhost/"})
	if err != nil {
		t.Fatalf("preview: %v", err)
	}
	if res.Tunnel == nil || res.Tunnel.RemotePort != 80 {
		t.Fatalf("tunnel %+v", res.Tunnel)
	}
	if _, bodies := host.snapshot(); len(bodies) != 1 || bodies[0] != "page /?" {
		t.Errorf("bodies %q", bodies)
	}
}

func TestPreviewIPv6Server(t *testing.T) {
	if !hasIPv6Loopback() {
		t.Skip("no IPv6 loopback")
	}
	host := &fakeHost{}
	h := newHarness(t, host, nil)
	srv := pageServer(t)
	port := freePort(t)
	// The server listens on ::1 only.
	h.d.route(net.JoinHostPort("::1", strconv.Itoa(port)), srv.Listener.Addr().String())
	c := h.helloed(t)
	if _, err := preview(t, c, proto.PreviewOpenParams{URL: fmt.Sprintf("http://[::1]:%d/v6", port)}); err != nil {
		t.Fatalf("preview: %v", err)
	}
	if _, bodies := host.snapshot(); len(bodies) != 1 || bodies[0] != "page /v6?" {
		t.Errorf("bodies %q", bodies)
	}
}

func TestPreviewPortNotListening(t *testing.T) {
	host := &fakeHost{}
	h := newHarness(t, host, nil)
	c := h.helloed(t)
	port := freePort(t)
	_, err := preview(t, c, proto.PreviewOpenParams{URL: fmt.Sprintf("http://localhost:%d/", port)})
	e := wantCode(t, err, proto.CodePortNotListening)
	if want := fmt.Sprintf("remote port %d is not listening", port); e.Message != want {
		t.Errorf("message %q, want %q", e.Message, want)
	}
	if n := h.d.count(); n != 2 { // 127.0.0.1, then ::1
		t.Errorf("%d dials, want 2", n)
	}
	if calls, _ := host.snapshot(); len(calls) != 0 {
		t.Errorf("ShowPreview called: %v", calls)
	}
	if tuns := h.tunnels.List(); len(tuns) != 0 {
		t.Errorf("tunnels %+v", tuns)
	}
}

func TestPreviewForwardingProhibited(t *testing.T) {
	h := newHarness(t, &fakeHost{}, nil)
	h.d.failAll(&ssh.OpenChannelError{Reason: ssh.Prohibited, Message: "administratively prohibited"})
	c := h.helloed(t)
	_, err := preview(t, c, proto.PreviewOpenParams{URL: fmt.Sprintf("http://localhost:%d/", freePort(t)), PortWait: 5})
	wantCode(t, err, proto.CodeTunnelFailed)
}

func TestPreviewPortWait(t *testing.T) {
	host := &fakeHost{}
	h := newHarness(t, host, nil)
	srv := pageServer(t)
	port := freePort(t)
	c := h.helloed(t)
	// The server starts listening after a second.
	timer := time.AfterFunc(time.Second, func() {
		h.d.route(net.JoinHostPort("127.0.0.1", strconv.Itoa(port)), srv.Listener.Addr().String())
	})
	defer timer.Stop()
	start := time.Now()
	res, err := preview(t, c, proto.PreviewOpenParams{URL: fmt.Sprintf("http://localhost:%d/late", port), PortWait: 5})
	if err != nil {
		t.Fatalf("preview: %v", err)
	}
	if d := time.Since(start); d < 900*time.Millisecond || d > 4*time.Second {
		t.Errorf("took %v", d)
	}
	if !res.Tunnel.Created {
		t.Errorf("tunnel %+v", res.Tunnel)
	}
	if _, bodies := host.snapshot(); len(bodies) != 1 || bodies[0] != "page /late?" {
		t.Errorf("bodies %q", bodies)
	}
}

func TestPreviewPortWaitTimesOut(t *testing.T) {
	h := newHarness(t, &fakeHost{}, nil)
	c := h.helloed(t)
	start := time.Now()
	_, err := preview(t, c, proto.PreviewOpenParams{URL: "http://localhost:1/", PortWait: 1})
	wantCode(t, err, proto.CodePortNotListening)
	if d := time.Since(start); d < time.Second || d > 3*time.Second {
		t.Errorf("took %v", d)
	}
	if n := h.d.count(); n < 4 {
		t.Errorf("%d dials in a second of retries every 500ms", n)
	}
}

func TestPreviewStillLoading(t *testing.T) {
	var gotDeadline atomic.Bool
	host := hostFunc(func(ctx context.Context, url, title string) ([]string, error) {
		_, ok := ctx.Deadline()
		gotDeadline.Store(ok)
		<-ctx.Done()
		return []string{"from host"}, ctx.Err()
	})
	h := newHarness(t, host, func(a *Channel) { a.loadTimeout = 200 * time.Millisecond })
	srv := pageServer(t)
	port := freePort(t)
	h.d.route(net.JoinHostPort("127.0.0.1", strconv.Itoa(port)), srv.Listener.Addr().String())
	c := h.helloed(t)
	res, err := preview(t, c, proto.PreviewOpenParams{URL: fmt.Sprintf("http://localhost:%d/", port)})
	if err != nil {
		t.Fatalf("preview: %v", err)
	}
	if !gotDeadline.Load() {
		t.Error("ShowPreview's context has no deadline")
	}
	if strings.Join(res.Warnings, "|") != "from host|page still loading" {
		t.Errorf("warnings %q", res.Warnings)
	}
}

func TestPreviewLoadErrors(t *testing.T) {
	var mu sync.Mutex
	var next error
	host := hostFunc(func(ctx context.Context, url, title string) ([]string, error) {
		mu.Lock()
		defer mu.Unlock()
		return nil, next
	})
	h := newHarness(t, host, nil)
	srv := pageServer(t)
	port := freePort(t)
	h.d.route(net.JoinHostPort("127.0.0.1", strconv.Itoa(port)), srv.Listener.Addr().String())
	c := h.helloed(t)
	url := fmt.Sprintf("http://localhost:%d/", port)

	mu.Lock()
	next = errors.New("net::ERR_CONNECTION_REFUSED")
	mu.Unlock()
	_, err := preview(t, c, proto.PreviewOpenParams{URL: url})
	e := wantCode(t, err, proto.CodeLoadFailed)
	if e.Data["detail"] != "net::ERR_CONNECTION_REFUSED" {
		t.Errorf("data %v", e.Data)
	}

	mu.Lock()
	next = proto.Errorf(proto.CodeNotReady, "web view not ready")
	mu.Unlock()
	_, err = preview(t, c, proto.PreviewOpenParams{URL: url})
	if e := wantCode(t, err, proto.CodeNotReady); e.Message != "web view not ready" {
		t.Errorf("message %q", e.Message)
	}
}

func TestPreviewLocalPortBusy(t *testing.T) {
	host := &fakeHost{}
	h := newHarness(t, host, nil)
	srv := pageServer(t)
	port := freePort(t)
	h.d.route(net.JoinHostPort("127.0.0.1", strconv.Itoa(port)), srv.Listener.Addr().String())
	busy, err := net.Listen("tcp4", net.JoinHostPort("127.0.0.1", strconv.Itoa(port)))
	if err != nil {
		t.Fatal(err)
	}
	defer busy.Close()
	c := h.helloed(t)
	res, err := preview(t, c, proto.PreviewOpenParams{URL: fmt.Sprintf("http://localhost:%d/busy", port)})
	if err != nil {
		t.Fatalf("preview: %v", err)
	}
	if res.Tunnel.LocalPort == port || res.Tunnel.RemotePort != port {
		t.Errorf("tunnel %+v", res.Tunnel)
	}
	want := fmt.Sprintf("local port differs from remote (%d -> %d); hard-coded callback URLs may break", port, res.Tunnel.LocalPort)
	if len(res.Warnings) != 1 || res.Warnings[0] != want {
		t.Errorf("warnings %q", res.Warnings)
	}
	if res.LocalURL != fmt.Sprintf("http://localhost:%d/busy", res.Tunnel.LocalPort) {
		t.Errorf("localUrl %s", res.LocalURL)
	}
	if _, bodies := host.snapshot(); len(bodies) != 1 || bodies[0] != "page /busy?" {
		t.Errorf("bodies %q", bodies)
	}
}

func TestPreviewLocalPortBusyOnIPv6(t *testing.T) {
	if !hasIPv6Loopback() {
		t.Skip("no IPv6 loopback")
	}
	h := newHarness(t, &fakeHost{}, nil)
	srv := pageServer(t)
	port := freePort(t)
	h.d.route(net.JoinHostPort("127.0.0.1", strconv.Itoa(port)), srv.Listener.Addr().String())
	busy, err := net.Listen("tcp6", net.JoinHostPort("::1", strconv.Itoa(port)))
	if err != nil {
		t.Fatal(err)
	}
	defer busy.Close()
	c := h.helloed(t)
	res, err := preview(t, c, proto.PreviewOpenParams{URL: fmt.Sprintf("http://localhost:%d/", port)})
	if err != nil {
		t.Fatalf("preview: %v", err)
	}
	if res.Tunnel.LocalPort == port || len(res.Warnings) != 1 {
		t.Errorf("tunnel %+v warnings %q: ::1 is taken on the port", res.Tunnel, res.Warnings)
	}
}

func TestClose(t *testing.T) {
	host := &fakeHost{}
	h := newHarness(t, host, nil)
	// An echo server: a connection through the tunnel stays open.
	echo, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer echo.Close()
	go func() {
		for {
			c, err := echo.Accept()
			if err != nil {
				return
			}
			go func() { io.Copy(c, c); c.Close() }()
		}
	}()
	port := freePort(t)
	h.d.route(net.JoinHostPort("127.0.0.1", strconv.Itoa(port)), echo.Addr().String())
	host.setShow(func(ctx context.Context, url, title string) ([]string, error) { return nil, nil })
	c := h.helloed(t)
	res, err := preview(t, c, proto.PreviewOpenParams{URL: fmt.Sprintf("http://localhost:%d/", port)})
	if err != nil {
		t.Fatalf("preview: %v", err)
	}
	local := net.JoinHostPort("127.0.0.1", strconv.Itoa(res.Tunnel.LocalPort))
	live, err := net.Dial("tcp", local)
	if err != nil {
		t.Fatal(err)
	}
	defer live.Close()
	if _, err := live.Write([]byte("ping")); err != nil {
		t.Fatal(err)
	}
	buf := make([]byte, 4)
	if _, err := io.ReadFull(live, buf); err != nil || string(buf) != "ping" {
		t.Fatalf("echo through the tunnel: %q %v", buf, err)
	}
	// A second client waits in the middle of a slow preview.
	slow := h.helloed(t)
	host.setShow(func(ctx context.Context, url, title string) ([]string, error) {
		<-ctx.Done()
		return nil, ctx.Err()
	})
	slowDone := make(chan error, 1)
	go func() {
		_, err := preview(t, slow, proto.PreviewOpenParams{URL: fmt.Sprintf("http://localhost:%d/", port)})
		slowDone <- err
	}()
	time.Sleep(200 * time.Millisecond)

	closed := make(chan struct{})
	go func() { h.a.Close(); close(closed) }()
	select {
	case <-closed:
	case <-time.After(5 * time.Second):
		t.Fatal("Close did not return")
	}
	waitClosed(t, c, 2*time.Second)
	waitClosed(t, slow, 2*time.Second)
	if err := <-slowDone; err == nil {
		t.Error("the slow preview succeeded")
	}
	if len(h.tunnels.List()) != 1 {
		t.Fatal("Channel.Close closed the tunnels")
	}
	if _, err := live.Write([]byte("pong")); err != nil {
		t.Fatal(err)
	}
	live.SetReadDeadline(time.Now().Add(2 * time.Second))
	if _, err := io.ReadFull(live, buf); err != nil || string(buf) != "pong" {
		t.Fatalf("tunnel after Channel.Close: %v", err)
	}
	h.tunnels.Close()
	live.SetReadDeadline(time.Now().Add(2 * time.Second))
	if n, err := live.Read(buf); err == nil {
		t.Errorf("tunnel connection still open: read %d bytes", n)
	}
	if conn, err := net.DialTimeout("tcp", local, time.Second); err == nil {
		conn.Close()
		t.Error("tunnel still listening after Close")
	}
	if conn, err := net.DialTimeout("tcp", h.addr, time.Second); err == nil {
		conn.Close()
		t.Error("channel still listening after Close")
	}
	if tuns := h.tunnels.List(); len(tuns) != 0 {
		t.Errorf("Tunnels() after Close: %+v", tuns)
	}
	if err := h.a.Close(); err != nil {
		t.Errorf("second Close: %v", err)
	}
}

func TestLocalURL(t *testing.T) {
	for _, tc := range []struct{ in, want string }{
		{"http://localhost:5173/admin", "http://localhost:5173/admin"},
		{"http://localhost:5173", "http://localhost:5173/"},
		{"http://localhost:5173?x=1", "http://localhost:5173/?x=1"},
		{"https://127.0.0.1:8443/a%20b?q=%2F#frag", "https://localhost:5173/a%20b?q=%2F#frag"},
		{"http://u:p@[::1]:80/x", "http://localhost:5173/x"},
	} {
		p := proto.PreviewOpenParams{URL: tc.in}
		u, err := p.Validate()
		if err != nil {
			t.Fatalf("%s: %v", tc.in, err)
		}
		if got := localURLOf(u, 5173); got != tc.want {
			t.Errorf("localURLOf(%s) = %s, want %s", tc.in, got, tc.want)
		}
	}
}

func TestClip(t *testing.T) {
	if got := clip("héllo", 10); got != "héllo" {
		t.Errorf("clip short = %q", got)
	}
	if got := clip("héllo wörld", 5); got != "héll…" {
		t.Errorf("clip long = %q", got)
	}
}

func TestRunDirOf(t *testing.T) {
	for in, want := range map[string]string{"": proto.RunDir, ".phroura-it-1/run/": ".phroura-it-1/run", "a/../b": "b"} {
		if got, err := runDirOf(in); err != nil || got != want {
			t.Errorf("runDirOf(%q) = %q, %v; want %q", in, got, err, want)
		}
	}
	for _, in := range []string{"/abs/run", ".", "..", "../x", "a/../../x"} {
		if _, err := runDirOf(in); err == nil {
			t.Errorf("runDirOf(%q) accepted", in)
		}
	}
}

func listenPair(port int, v6 bool) ([]net.Listener, error) {
	l4, err := net.Listen("tcp4", net.JoinHostPort("127.0.0.1", strconv.Itoa(port)))
	if err != nil {
		return nil, err
	}
	if !v6 {
		return []net.Listener{l4}, nil
	}
	l6, err := net.Listen("tcp6", net.JoinHostPort("::1", strconv.Itoa(portOf(l4))))
	if err != nil {
		l4.Close()
		return nil, err
	}
	return []net.Listener{l4, l6}, nil
}
func portOf(l net.Listener) int { return l.Addr().(*net.TCPAddr).Port }
func hasIPv6Loopback() bool {
	l, err := net.Listen("tcp6", "[::1]:0")
	if err != nil {
		return false
	}
	l.Close()
	return true
}
