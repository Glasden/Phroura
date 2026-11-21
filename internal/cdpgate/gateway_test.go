package cdpgate

import (
	"bufio"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/url"
	"strings"
	"sync"
	"testing"
	"time"
)

// fakeBrowser answers as a browser with the user's tab "USER" and the tabs
// fakeHost makes, recording every method it is sent. Sessions are "S-" plus
// the target ID.
type fakeBrowser struct {
	t  *testing.T
	ln net.Listener

	mu      sync.Mutex
	targets []string // page targets besides USER
	seen    []message
	conns   []*wsConn
}

func newFakeBrowser(t *testing.T) *fakeBrowser {
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	b := &fakeBrowser{t: t, ln: ln}
	t.Cleanup(func() { ln.Close() })
	go func() {
		for {
			c, err := ln.Accept()
			if err != nil {
				return
			}
			go b.serve(c)
		}
	}()
	return b
}

func (b *fakeBrowser) url() string { return "ws://" + b.ln.Addr().String() + "/devtools/browser/fake" }

func (b *fakeBrowser) serve(c net.Conn) {
	br := bufio.NewReader(c)
	h, err := readHandshake(c, br)
	if err != nil || h.key == "" {
		c.Close()
		return
	}
	wc, err := upgrade(c, br, h.key)
	if err != nil {
		return
	}
	b.mu.Lock()
	b.conns = append(b.conns, wc)
	b.mu.Unlock()
	defer wc.Close()
	for {
		raw, err := wc.Read()
		if err != nil {
			return
		}
		var m message
		json.Unmarshal(raw, &m)
		b.mu.Lock()
		b.seen = append(b.seen, m)
		targets := append([]string{"USER"}, b.targets...)
		b.mu.Unlock()
		result := `{}`
		switch m.Method {
		case "Target.getTargets":
			var infos []string
			for _, id := range targets {
				infos = append(infos, fmt.Sprintf(`{"targetId":%q,"type":"page","url":"http://x/"}`, id))
			}
			result = `{"targetInfos":[` + strings.Join(infos, ",") + `]}`
		case "Target.attachToTarget":
			var p struct {
				TargetID string `json:"targetId"`
			}
			json.Unmarshal(m.Params, &p)
			result = fmt.Sprintf(`{"sessionId":"S-%s"}`, p.TargetID)
		}
		out, _ := json.Marshal(&message{ID: m.ID, SessionID: m.SessionID, Result: json.RawMessage(result)})
		wc.Write(out)
	}
}

// push sends an event on every connection to the browser.
func (b *fakeBrowser) push(event string) {
	b.mu.Lock()
	defer b.mu.Unlock()
	for _, c := range b.conns {
		c.Write([]byte(event))
	}
}

// methods returns what the browser was sent since the last call, as
// "method" or "method session".
func (b *fakeBrowser) methods() []string {
	time.Sleep(50 * time.Millisecond)
	b.mu.Lock()
	defer b.mu.Unlock()
	var out []string
	for _, m := range b.seen {
		s := m.Method
		if m.SessionID != "" {
			s += " " + m.SessionID
		}
		out = append(out, s)
	}
	b.seen = nil
	return out
}

func (b *fakeBrowser) sent(method string) []message {
	time.Sleep(50 * time.Millisecond)
	b.mu.Lock()
	defer b.mu.Unlock()
	var out []message
	for _, m := range b.seen {
		if m.Method == method {
			out = append(out, m)
		}
	}
	return out
}

// fakeHost makes tabs in the fake browser and applies simple address
// rules: localhost:5173 is a tunnel to local 15173; 192.168.* asks.
type fakeHost struct {
	b *fakeBrowser

	mu      sync.Mutex
	n       int
	loads   []string
	closed  []string
	failNew bool
}

func (h *fakeHost) Upstream(context.Context) (string, error) { return h.b.url(), nil }

func (h *fakeHost) NewTab(_ context.Context, _ *Endpoint, load string) (string, error) {
	h.mu.Lock()
	defer h.mu.Unlock()
	if h.failNew {
		return "", errors.New("no window")
	}
	h.n++
	id := fmt.Sprintf("T%d", h.n)
	h.loads = append(h.loads, load)
	h.b.mu.Lock()
	h.b.targets = append(h.b.targets, id)
	h.b.mu.Unlock()
	return id, nil
}

func (h *fakeHost) CloseTab(_ *Endpoint, id string) {
	h.mu.Lock()
	defer h.mu.Unlock()
	h.closed = append(h.closed, id)
}

func (h *fakeHost) CheckURL(_ context.Context, _ *Endpoint, raw string) (string, error) {
	u, _ := url.Parse(raw)
	switch {
	case strings.HasPrefix(u.Host, "192.168."):
		return "", errors.New("Phroura: " + u.Hostname() + " is on the user's local network; asked the user (rq_1): run phroura wait rq_1 then open it again")
	case u.Host == "localhost:5173":
		return "http://localhost:15173" + u.Path, nil
	}
	return raw, nil
}

func (h *fakeHost) Reachable(_ *Endpoint, raw string) bool {
	u, err := url.Parse(raw)
	if err != nil {
		return false
	}
	return !(u.Hostname() == "localhost" && u.Port() != "15173") && !strings.HasPrefix(u.Host, "192.168.")
}

// client is a plain CDP client of the gateway.
type client struct {
	t      *testing.T
	c      *wsConn
	next   int64
	mu     sync.Mutex
	events []message
	resps  map[int64]chan message
}

func dialClient(t *testing.T, addr, path string) (*client, error) {
	c, err := dialWS("ws://"+addr+path, 5*time.Second)
	if err != nil {
		return nil, err
	}
	cl := &client{t: t, c: c, resps: map[int64]chan message{}}
	t.Cleanup(func() { c.Close() })
	go func() {
		for {
			b, err := c.Read()
			if err != nil {
				return
			}
			var m message
			json.Unmarshal(b, &m)
			cl.mu.Lock()
			if m.ID != nil {
				if ch := cl.resps[*m.ID]; ch != nil {
					ch <- m
				}
			} else {
				cl.events = append(cl.events, m)
			}
			cl.mu.Unlock()
		}
	}()
	return cl, nil
}

// call sends a command and returns its result, or its error message.
func (cl *client) call(session, method string, params any) (json.RawMessage, string) {
	cl.t.Helper()
	cl.mu.Lock()
	cl.next++
	id := cl.next
	ch := make(chan message, 1)
	cl.resps[id] = ch
	cl.mu.Unlock()
	p, _ := json.Marshal(params)
	b, _ := json.Marshal(&message{ID: &id, Method: method, Params: p, SessionID: session})
	if err := cl.c.Write(b); err != nil {
		cl.t.Fatal(err)
	}
	select {
	case m := <-ch:
		if m.Error != nil {
			var e struct {
				Message string `json:"message"`
			}
			json.Unmarshal(m.Error, &e)
			return nil, e.Message
		}
		return m.Result, ""
	case <-time.After(5 * time.Second):
		cl.t.Fatalf("%s: no response", method)
		return nil, ""
	}
}

func (cl *client) takeEvents() []string {
	time.Sleep(50 * time.Millisecond)
	cl.mu.Lock()
	defer cl.mu.Unlock()
	var out []string
	for _, m := range cl.events {
		out = append(out, m.Method)
	}
	cl.events = nil
	return out
}

type setup struct {
	b    *fakeBrowser
	h    *fakeHost
	g    *Gateway
	e    *Endpoint
	addr string
	logs *strings.Builder
}

func newSetup(t *testing.T) *setup {
	b := newFakeBrowser(t)
	h := &fakeHost{b: b}
	var logs strings.Builder
	var lmu sync.Mutex
	g := New(h, func(format string, args ...any) {
		lmu.Lock()
		defer lmu.Unlock()
		fmt.Fprintf(&logs, format+"\n", args...)
	})
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { ln.Close(); g.Close() })
	go g.Serve(ln)
	e, err := g.NewEndpoint("ph-web-1")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		lmu.Lock()
		defer lmu.Unlock()
		if strings.Contains(logs.String(), e.Token()) {
			t.Error("the token went into the log")
		}
	})
	return &setup{b: b, h: h, g: g, e: e, addr: ln.Addr().String(), logs: &logs}
}

// tab makes a tab through the client and attaches to it.
func (s *setup) tab(t *testing.T, cl *client) (target, session string) {
	t.Helper()
	res, errText := cl.call("", "Target.createTarget", map[string]string{"url": "about:blank"})
	if errText != "" {
		t.Fatal(errText)
	}
	var v struct {
		TargetID string `json:"targetId"`
	}
	json.Unmarshal(res, &v)
	res, errText = cl.call("", "Target.attachToTarget", map[string]any{"targetId": v.TargetID, "flatten": true})
	if errText != "" {
		t.Fatal(errText)
	}
	var a struct {
		SessionID string `json:"sessionId"`
	}
	json.Unmarshal(res, &a)
	return v.TargetID, a.SessionID
}

func TestTokenIsTheOnlyDoor(t *testing.T) {
	s := newSetup(t)
	for _, path := range []string{"/devtools/browser/wrong", "/devtools/browser/", "/json/version", "/devtools/browser/" + s.e.Token() + "x"} {
		if _, err := dialClient(t, s.addr, path); err == nil {
			t.Errorf("%s connected", path)
		}
	}
	// A refusal never echoes the request.
	c, err := net.Dial("tcp", s.addr)
	if err != nil {
		t.Fatal(err)
	}
	fmt.Fprintf(c, "GET /devtools/browser/SECRETPATH HTTP/1.1\r\nHost: x\r\nUpgrade: websocket\r\nConnection: Upgrade\r\nSec-WebSocket-Key: a2V5a2V5a2V5a2V5a2V5a2V5\r\nSec-WebSocket-Version: 13\r\n\r\n")
	resp, _ := io.ReadAll(c)
	c.Close()
	if !strings.HasPrefix(string(resp), "HTTP/1.1 404 ") || strings.Contains(string(resp), "SECRETPATH") {
		t.Errorf("refusal %q", resp)
	}
	if _, err := dialClient(t, s.addr, s.e.Path()); err != nil {
		t.Fatal(err)
	}
	// Another endpoint's token does not open this one.
	other, _ := s.g.NewEndpoint("ph-web-2")
	cl, err := dialClient(t, s.addr, other.Path())
	if err != nil {
		t.Fatal(err)
	}
	if res, _ := cl.call("", "Target.getTargets", struct{}{}); string(res) != `{"targetInfos":[]}` {
		t.Errorf("other endpoint sees %s", res)
	}
}

func TestHandshakeLimits(t *testing.T) {
	s := newSetup(t)
	// Not an upgrade.
	c, _ := net.Dial("tcp", s.addr)
	fmt.Fprintf(c, "GET %s HTTP/1.1\r\nHost: x\r\n\r\n", s.e.Path())
	resp, _ := io.ReadAll(c)
	c.Close()
	if !strings.HasPrefix(string(resp), "HTTP/1.1 404 ") {
		t.Errorf("plain GET: %q", resp)
	}
	// Too large an opening request is cut off without an answer.
	c, _ = net.Dial("tcp", s.addr)
	fmt.Fprintf(c, "GET %s HTTP/1.1\r\nX: %s\r\n", s.e.Path(), strings.Repeat("a", maxHandshake))
	resp, _ = io.ReadAll(c)
	c.Close()
	if len(resp) != 0 {
		t.Errorf("oversized: %q", resp)
	}
}

func TestOnlyTheEndpointsTabs(t *testing.T) {
	s := newSetup(t)
	cl, err := dialClient(t, s.addr, s.e.Path())
	if err != nil {
		t.Fatal(err)
	}
	if res, _ := cl.call("", "Target.getTargets", struct{}{}); string(res) != `{"targetInfos":[]}` {
		t.Fatalf("before any tab: %s", res)
	}
	if _, errText := cl.call("", "Target.attachToTarget", map[string]any{"targetId": "USER", "flatten": true}); errText != "No target with given id found" {
		t.Fatalf("attach to the user's tab: %q", errText)
	}
	if _, errText := cl.call("", "Target.closeTarget", map[string]any{"targetId": "USER"}); errText != "No target with given id found" {
		t.Fatalf("close the user's tab: %q", errText)
	}
	for _, raw := range []string{"file:///C:/Windows/win.ini", "data:text/html,x", "javascript:alert(1)", "edge://settings", "chrome://version"} {
		if _, errText := cl.call("", "Target.createTarget", map[string]string{"url": raw}); !strings.HasPrefix(errText, "Phroura: ") {
			t.Errorf("createTarget %s: %q", raw, errText)
		}
	}
	if _, errText := cl.call("", "Target.createTarget", map[string]string{"url": "http://192.168.1.20/"}); !strings.Contains(errText, "local network") {
		t.Errorf("local network: %q", errText)
	}
	if _, errText := cl.call("", "Target.createTarget", map[string]string{"url": "http://localhost:5173/app"}); errText != "" {
		t.Fatal(errText)
	}
	if got := s.h.loads; len(got) != 1 || got[0] != "http://localhost:15173/app" {
		t.Fatalf("loads %q", got)
	}
	res, _ := cl.call("", "Target.getTargets", struct{}{})
	if !strings.Contains(string(res), `"T1"`) || strings.Contains(string(res), "USER") {
		t.Fatalf("targets %s", res)
	}
	// Events about the user's tab stay in the gateway.
	cl.takeEvents()
	s.b.push(`{"method":"Target.targetCreated","params":{"targetInfo":{"targetId":"USER2","type":"page"}}}`)
	s.b.push(`{"method":"Target.targetInfoChanged","params":{"targetInfo":{"targetId":"T1","type":"page"}}}`)
	if ev := cl.takeEvents(); len(ev) != 1 || ev[0] != "Target.targetInfoChanged" {
		t.Fatalf("events %v", ev)
	}
	if _, errText := cl.call("", "Target.closeTarget", map[string]any{"targetId": "T1"}); errText != "" || len(s.h.closed) != 1 {
		t.Fatalf("close: %q %v", errText, s.h.closed)
	}
	if len(s.e.Tabs()) != 0 {
		t.Fatal("closed tab still owned")
	}
	if strings.Contains(strings.Join(s.b.methods(), ","), "Target.createTarget") {
		t.Fatal("Target.createTarget reached the browser")
	}
}

func TestTabLimit(t *testing.T) {
	s := newSetup(t)
	cl, _ := dialClient(t, s.addr, s.e.Path())
	for i := 0; i < MaxTabs; i++ {
		if _, errText := cl.call("", "Target.createTarget", map[string]string{"url": ""}); errText != "" {
			t.Fatal(errText)
		}
	}
	if _, errText := cl.call("", "Target.createTarget", map[string]string{}); !strings.Contains(errText, "at most") {
		t.Fatalf("tab %d: %q", MaxTabs+1, errText)
	}
	s.h.failNew = true
	s.e.Forget("T1")
	if _, errText := cl.call("", "Target.createTarget", map[string]string{}); errText != "Phroura: could not open a tab" {
		t.Fatalf("failed tab: %q", errText)
	}
	s.h.failNew = false
	if _, errText := cl.call("", "Target.createTarget", map[string]string{}); errText != "" {
		t.Fatalf("room after a failure: %q", errText)
	}
}

func TestMethods(t *testing.T) {
	s := newSetup(t)
	cl, _ := dialClient(t, s.addr, s.e.Path())
	_, sid := s.tab(t, cl)
	s.b.methods()
	// Refused, and never sent: protocol §5.7 names these.
	for _, method := range []string{
		"DOM.setFileInputFiles", "Page.setDownloadBehavior", "Page.setInterceptFileChooserDialog", "Input.dispatchDragEvent",
		"Network.getAllCookies", "Network.getCookies", "Network.setCookie", "Network.setCookies", "Network.deleteCookies",
		"Network.clearBrowserCookies", "Network.clearBrowserCache", "Network.loadNetworkResource", "Storage.getCookies",
		"Storage.clearDataForOrigin", "Browser.grantPermissions", "Browser.getWindowForTarget", "Target.createBrowserContext",
		"SystemInfo.getInfo", "Security.setIgnoreCertificateErrors", "Emulation.setScriptExecutionDisabled",
		"Input.setIgnoreInputEvents", "Page.crash", "Debugger.enable", "Network.getRequestPostData", "Tracing.start",
	} {
		for _, session := range []string{"", sid} {
			if _, errText := cl.call(session, method, struct{}{}); !strings.HasPrefix(errText, "Phroura: "+method+" is not available") {
				t.Errorf("%s (session %q): %q", method, session, errText)
			}
		}
	}
	if got := s.b.methods(); len(got) != 0 {
		t.Fatalf("refused methods reached the browser: %v", got)
	}
	// Answered {} without the browser.
	for _, method := range []string{"Browser.close", "Browser.setDownloadBehavior", "Browser.setContentsSize", "Target.activateTarget", "Target.setAutoAttach"} {
		if res, errText := cl.call("", method, struct{}{}); errText != "" || string(res) != "{}" {
			t.Errorf("%s: %s %q", method, res, errText)
		}
	}
	if res, errText := cl.call(sid, "Page.bringToFront", struct{}{}); errText != "" || string(res) != "{}" {
		t.Errorf("Page.bringToFront: %s %q", res, errText)
	}
	if got := s.b.methods(); len(got) != 0 {
		t.Fatalf("local methods reached the browser: %v", got)
	}
	// Forwarded.
	for _, method := range []string{"Runtime.evaluate", "Accessibility.getFullAXTree", "Input.dispatchMouseEvent", "Page.captureScreenshot", "Target.setAutoAttach"} {
		if _, errText := cl.call(sid, method, struct{}{}); errText != "" {
			t.Errorf("%s: %q", method, errText)
		}
	}
	if got := s.b.methods(); len(got) != 5 || got[4] != "Target.setAutoAttach "+sid {
		t.Fatalf("forwarded %v", got)
	}
	if _, errText := cl.call("nope", "Runtime.evaluate", struct{}{}); errText == "" {
		t.Error("a session the client was not given answered")
	}
}

func TestPolicyTablesAgree(t *testing.T) {
	for method := range refusals {
		if sessionMethods[method] != deny || browserMethods[method] != deny {
			t.Errorf("%s is both refused and listed", method)
		}
	}
	for method, v := range sessionMethods {
		if v == deny {
			t.Errorf("%s listed as deny", method)
		}
	}
}

func TestNavigate(t *testing.T) {
	s := newSetup(t)
	cl, _ := dialClient(t, s.addr, s.e.Path())
	target, sid := s.tab(t, cl)
	s.b.methods()
	for _, raw := range []string{"file:///etc/passwd", "view-source:http://x/", "javascript:1"} {
		if _, errText := cl.call(sid, "Page.navigate", map[string]string{"url": raw}); !strings.HasPrefix(errText, "Phroura: ") {
			t.Errorf("%s: %q", raw, errText)
		}
	}
	if _, errText := cl.call(sid, "Page.navigate", map[string]string{"url": "http://192.168.0.5/"}); !strings.Contains(errText, "rq_1") {
		t.Errorf("local network: %q", errText)
	}
	if _, errText := cl.call(sid, "Page.navigate", map[string]any{"url": "http://localhost:5173/x", "transitionType": "typed"}); errText != "" {
		t.Fatal(errText)
	}
	navs := s.b.sent("Page.navigate")
	if len(navs) != 1 || !strings.Contains(string(navs[0].Params), `"url":"http://localhost:15173/x"`) || !strings.Contains(string(navs[0].Params), `"transitionType":"typed"`) {
		t.Fatalf("sent %+v", navs)
	}
	if s.e.LastTab() != target {
		t.Fatal("last tab not kept")
	}
}

func TestControl(t *testing.T) {
	s := newSetup(t)
	cl, _ := dialClient(t, s.addr, s.e.Path())
	target, sid := s.tab(t, cl)
	cl.call(sid, "Network.enable", map[string]int{"maxTotalBufferSize": 1000})
	cl.call(sid, "Fetch.enable", map[string]any{"patterns": []any{}})
	s.b.methods()
	cl.takeEvents()

	if err := s.e.SetControl("NOPE", User); !errors.Is(err, ErrNoTab) {
		t.Fatal(err)
	}
	if err := s.e.SetControl(target, User); err != nil {
		t.Fatal(err)
	}
	if got := strings.Join(s.b.methods(), ","); got != "Fetch.disable "+sid+",Network.disable "+sid {
		t.Fatalf("on taking over: %s", got)
	}
	if _, errText := cl.call(sid, "Runtime.evaluate", struct{}{}); errText != "Phroura: the user has control of this tab; wait for it to be handed back" {
		t.Fatalf("while the user drives: %q", errText)
	}
	s.b.push(`{"method":"Network.requestWillBeSent","sessionId":"` + sid + `","params":{"requestId":"9","request":{"url":"https://login.example/","postData":"pass=secret"}}}`)
	s.b.push(`{"method":"Page.frameNavigated","sessionId":"` + sid + `","params":{}}`)
	if ev := cl.takeEvents(); len(ev) != 0 {
		t.Fatalf("events while the user drives: %v", ev)
	}
	if s.e.Tabs()[target] != User {
		t.Fatal("Tabs")
	}
	if err := s.e.SetControl(target, Agent); err != nil {
		t.Fatal(err)
	}
	enables := s.b.sent("Network.enable")
	if len(enables) != 1 || string(enables[0].Params) != `{"maxTotalBufferSize":1000}` || len(s.b.sent("Fetch.enable")) != 1 {
		t.Fatalf("on handing back: %+v", s.b.methods())
	}
	s.b.push(`{"method":"Page.loadEventFired","sessionId":"` + sid + `","params":{}}`)
	if ev := cl.takeEvents(); len(ev) != 1 || ev[0] != "Page.loadEventFired" {
		t.Fatalf("after handing back: %v", ev)
	}
	if _, errText := cl.call(sid, "Runtime.evaluate", struct{}{}); errText != "" {
		t.Fatal(errText)
	}
}

func TestPageRequestsToUnreachablePlaces(t *testing.T) {
	s := newSetup(t)
	cl, _ := dialClient(t, s.addr, s.e.Path())
	_, sid := s.tab(t, cl)
	cl.takeEvents()
	s.b.methods()
	ev := func(method, params string) {
		s.b.push(`{"method":"` + method + `","sessionId":"` + sid + `","params":` + params + `}`)
	}
	ev("Network.requestWillBeSent", `{"requestId":"1","request":{"url":"https://example.com/"}}`)
	ev("Network.requestWillBeSent", `{"requestId":"2","request":{"url":"http://localhost:8888/api/contents"}}`)
	ev("Network.responseReceived", `{"requestId":"2","response":{"url":"http://localhost:8888/api/contents"}}`)
	ev("Network.loadingFinished", `{"requestId":"2"}`)
	ev("Network.requestWillBeSent", `{"requestId":"3","request":{"url":"http://localhost:15173/"}}`)
	ev("Network.loadingFinished", `{"requestId":"1"}`)
	if got := strings.Join(cl.takeEvents(), ","); got != "Network.requestWillBeSent,Network.requestWillBeSent,Network.loadingFinished" {
		t.Fatalf("events %s", got)
	}
	if _, errText := cl.call(sid, "Network.getResponseBody", map[string]string{"requestId": "2"}); !strings.HasPrefix(errText, "Phroura: ") {
		t.Fatalf("body of a blocked request: %q", errText)
	}
	if _, errText := cl.call(sid, "Network.getResponseBody", map[string]string{"requestId": "1"}); errText != "" {
		t.Fatal(errText)
	}
	if _, errText := cl.call(sid, "Fetch.continueRequest", map[string]string{"requestId": "f1", "url": "http://192.168.1.1/"}); !strings.HasPrefix(errText, "Phroura: ") {
		t.Fatalf("rewrite to the local network: %q", errText)
	}
	s.b.methods()
	ev("Fetch.requestPaused", `{"requestId":"f2","networkId":"4","request":{"url":"http://localhost:8888/"}}`)
	if got := cl.takeEvents(); len(got) != 0 {
		t.Fatalf("paused blocked request reached the client: %v", got)
	}
	fails := s.b.sent("Fetch.failRequest")
	if len(fails) != 1 || !strings.Contains(string(fails[0].Params), `"requestId":"f2"`) {
		t.Fatalf("the gateway did not fail it: %+v", fails)
	}
}

func TestEndpointClose(t *testing.T) {
	s := newSetup(t)
	cl, _ := dialClient(t, s.addr, s.e.Path())
	s.tab(t, cl)
	s.e.Close()
	select {
	case <-s.e.Done():
	default:
		t.Fatal("Done not closed")
	}
	time.Sleep(50 * time.Millisecond)
	if err := cl.c.Write([]byte(`{"id":99,"method":"Browser.getVersion"}`)); err == nil {
		if _, err := cl.c.Read(); err == nil {
			t.Fatal("client still connected")
		}
	}
	if _, err := dialClient(t, s.addr, s.e.Path()); err == nil {
		t.Fatal("a closed endpoint's token still works")
	}
	if _, err := s.g.NewEndpoint("x"); err != nil {
		t.Fatal(err)
	}
	s.g.Close()
	if _, err := s.g.NewEndpoint("y"); !errors.Is(err, ErrClosed) {
		t.Fatal(err)
	}
}

// TestEndpointCloseStopsCommands checks a closed endpoint lets no command
// through from a client still connected, while its connection closes apart
// (protocol §5.3: the endpoints end at once).
func TestEndpointCloseStopsCommands(t *testing.T) {
	s := newSetup(t)
	cl, _ := dialClient(t, s.addr, s.e.Path())
	_, sid := s.tab(t, cl)
	s.e.Close()
	_ = cl.c.Write([]byte(`{"id":98,"sessionId":"` + sid + `","method":"Page.reload"}`))
	time.Sleep(100 * time.Millisecond)
	if got := s.b.sent("Page.reload"); len(got) != 0 {
		t.Fatalf("a closed endpoint forwarded %+v", got)
	}
}

func TestConnLimit(t *testing.T) {
	s := newSetup(t)
	for i := 0; i < MaxConns; i++ {
		if _, err := dialClient(t, s.addr, s.e.Path()); err != nil {
			t.Fatal(err)
		}
	}
	if _, err := dialClient(t, s.addr, s.e.Path()); err == nil || !strings.Contains(err.Error(), "503") {
		t.Fatalf("connection %d: %v", MaxConns+1, err)
	}
}

func TestMessageLimit(t *testing.T) {
	s := newSetup(t)
	c, err := dialWS("ws://"+s.addr+s.e.Path(), 5*time.Second)
	if err != nil {
		t.Fatal(err)
	}
	defer c.Close()
	big := make([]byte, MaxMessage+1)
	if err := c.Write(big); err == nil {
		t.Fatal("wrote past the limit")
	}
	// A frame header claiming too much closes the connection.
	h := []byte{0x81, 0x80 | 127, 0, 0, 0, 0, 0x10, 0, 0, 0, 1, 2, 3, 4}
	c.c.Write(h)
	if _, err := c.Read(); err == nil {
		t.Fatal("still open")
	}
}

func TestFindTarget(t *testing.T) {
	b := newFakeBrowser(t)
	b.targets = []string{"M"}
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
	defer cancel()
	if id, err := FindTarget(ctx, b.url(), "http://x/"); err != nil || id != "USER" {
		t.Fatalf("%q %v", id, err)
	}
	ctx2, cancel2 := context.WithTimeout(context.Background(), 200*time.Millisecond)
	defer cancel2()
	if _, err := FindTarget(ctx2, b.url(), "about:blank#none"); err == nil {
		t.Fatal("found a missing target")
	}
}
