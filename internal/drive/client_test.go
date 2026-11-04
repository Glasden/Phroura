package drive

import (
	"encoding/json"
	"errors"
	"net"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"sync"
	"testing"
	"time"
)

type testRequest struct {
	ID     int                        `json:"id"`
	Method string                     `json:"method"`
	Params map[string]json.RawMessage `json:"params"`
}

type requestLog struct {
	mu   sync.Mutex
	list []testRequest
}

func (l *requestLog) requests() []testRequest {
	l.mu.Lock()
	defer l.mu.Unlock()
	return append([]testRequest(nil), l.list...)
}

func fakeSocket(t *testing.T, handle func(testRequest) (any, *Error)) (string, *requestLog) {
	t.Helper()
	sock := filepath.Join(t.TempDir(), "a.sock")
	l, err := net.Listen("unix", sock)
	if err != nil {
		t.Fatal(err)
	}
	log := &requestLog{}
	var mu sync.Mutex
	var conns []net.Conn
	closed := false
	var wg sync.WaitGroup
	wg.Go(func() {
		for {
			conn, err := l.Accept()
			if err != nil {
				return
			}
			mu.Lock()
			if closed {
				mu.Unlock()
				conn.Close()
				return
			}
			conns = append(conns, conn)
			mu.Unlock()
			wg.Go(func() {
				defer conn.Close()
				dec, enc := json.NewDecoder(conn), json.NewEncoder(conn)
				for {
					var req testRequest
					if dec.Decode(&req) != nil {
						return
					}
					log.mu.Lock()
					log.list = append(log.list, req)
					log.mu.Unlock()
					result, protocolError := handle(req)
					response := map[string]any{"id": req.ID, "result": result}
					if protocolError != nil {
						response = map[string]any{"id": req.ID, "error": protocolError}
					}
					if enc.Encode(response) != nil {
						return
					}
				}
			})
		}
	})
	t.Cleanup(func() {
		l.Close()
		mu.Lock()
		closed = true
		for _, conn := range conns {
			conn.Close()
		}
		mu.Unlock()
		wg.Wait()
	})
	return sock, log
}

func testClient(t *testing.T, handle func(testRequest) (any, *Error)) (*Client, *requestLog) {
	t.Helper()
	sock, log := fakeSocket(t, handle)
	c, err := Dial(sock, time.Second)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { c.Close() })
	return c, log
}

func TestCall(t *testing.T) {
	large := strings.Repeat("x", 2<<20)
	c, log := testClient(t, func(r testRequest) (any, *Error) {
		if r.Method == "bad" {
			return nil, &Error{Code: "no_element", Message: "missing"}
		}
		if r.Method == "large" {
			return large, nil
		}
		return r.Params, nil
	})
	c.Window = 7
	var result map[string]json.RawMessage
	if err := c.Call("echo", map[string]any{"text": "hello"}, &result); err != nil {
		t.Fatal(err)
	}
	if string(result["text"]) != `"hello"` || string(result["window"]) != "7" {
		t.Fatalf("result: %s", result)
	}
	if err := c.Call("echo", map[string]any{"window": 3}, &result); err != nil || string(result["window"]) != "3" {
		t.Fatalf("explicit window: %v, %v", result, err)
	}
	if err := c.Call("windows", nil, nil); err != nil {
		t.Fatal(err)
	}
	if log.requests()[2].Params != nil {
		t.Fatal("windows must not receive a window parameter")
	}
	var protocolError *Error
	if err := c.Call("bad", nil, nil); !errors.As(err, &protocolError) || protocolError.Code != "no_element" || protocolError.Message != "missing" {
		t.Fatalf("protocol error: %v", err)
	}
	var got string
	if err := c.Call("large", nil, &got); err != nil || got != large {
		t.Fatalf("large answer: len=%d, err=%v", len(got), err)
	}
	// Distinct replies must stay paired with concurrent callers.
	var wg sync.WaitGroup
	for i := range 12 {
		wg.Go(func() {
			var got struct{ Number int }
			if err := c.Call("echo", map[string]any{"number": i}, &got); err != nil || got.Number != i {
				t.Errorf("concurrent echo %d: %v, %v", i, got, err)
			}
		})
	}
	wg.Wait()
	requests := log.requests()
	for i, r := range requests {
		if r.ID != i+1 {
			t.Fatalf("request IDs not serialized: %+v", requests)
		}
	}
}

func TestClickScrollsAndRereadsBounds(t *testing.T) {
	trees := 0
	c, log := testClient(t, func(r testRequest) (any, *Error) {
		if r.Method == "tree" {
			trees++
			n := Node{ID: "1", Role: "button", Key: json.RawMessage(`"target"`), Bounds: &Rect{X: 10, Y: 900, Width: 40, Height: 20}}
			if trees == 1 {
				n.States, n.Actions = []string{"offscreen"}, []string{"scrollIntoView"}
			} else {
				n.ID, n.Bounds.Y = "2", 30
			}
			return Tree{Window: 3, Nodes: []Node{n}}, nil
		}
		return struct{}{}, nil
	})
	c.Window = 3
	if err := c.Click(ByKey("target")); err != nil {
		t.Fatal(err)
	}
	requests := log.requests()
	var methods []string
	for _, r := range requests {
		methods = append(methods, r.Method)
		if string(r.Params["window"]) != "3" {
			t.Fatalf("window missing: %+v", r)
		}
	}
	if !reflect.DeepEqual(methods, []string{"idle", "tree", "act", "idle", "tree", "input", "idle"}) {
		t.Fatalf("request order: %v", methods)
	}
	if string(requests[2].Params["id"]) != `"1"` || string(requests[2].Params["action"]) != `"scrollIntoView"` || string(requests[3].Params["timeout"]) != "5000" {
		t.Fatalf("scroll/idle params: %+v", requests[2:4])
	}
	var events []Event
	if err := json.Unmarshal(requests[5].Params["events"], &events); err != nil || !reflect.DeepEqual(events, []Event{Click(30, 40)}) {
		t.Fatalf("click events: %v, %v", events, err)
	}
}

func TestWaitForAndWaitText(t *testing.T) {
	calls := 0
	c, _ := testClient(t, func(r testRequest) (any, *Error) {
		calls++
		if calls == 1 {
			return nil, &Error{Code: "no_window", Message: "starting"}
		}
		return Tree{Nodes: []Node{{ID: "1", Label: "Ready", Value: "hello world"}}}, nil
	})
	if _, err := c.WaitFor("a ready window", func(t *Tree) bool { return len(t.Nodes) == 1 }, time.Second); err != nil {
		t.Fatal(err)
	}
	if n, err := c.WaitText("world", time.Second); err != nil || n.ID != "1" {
		t.Fatalf("value match: %v, %v", n, err)
	}
	if n, err := c.WaitText("Ready", time.Second); err != nil || n.ID != "1" {
		t.Fatalf("label match: %v, %v", n, err)
	}
	if _, err := c.WaitText("absent", time.Millisecond); err == nil || !strings.Contains(err.Error(), "Ready") || !strings.Contains(err.Error(), "absent") {
		t.Fatalf("wait-text timeout: %v", err)
	}
	if _, err := c.WaitFor("the spinner to disappear", func(*Tree) bool { return false }, time.Millisecond); err == nil || !strings.Contains(err.Error(), "the spinner to disappear") {
		t.Fatalf("condition timeout: %v", err)
	}
}

func TestWaitForStopsOnTransportError(t *testing.T) {
	c, _ := testClient(t, func(testRequest) (any, *Error) { return struct{}{}, nil })
	c.Close()
	start := time.Now()
	if _, err := c.WaitFor("never", func(*Tree) bool { return false }, time.Second); err == nil {
		t.Fatal("closed connection should fail")
	}
	if time.Since(start) >= 500*time.Millisecond {
		t.Fatal("transport error was retried")
	}
}

func TestCaptureFile(t *testing.T) {
	png := []byte("test png bytes")
	c, log := testClient(t, func(r testRequest) (any, *Error) {
		if r.Method == "idle" {
			return nil, &Error{Code: "timeout", Message: "animation"}
		}
		return map[string]any{"png": png, "width": 40, "height": 30}, nil
	})
	path := filepath.Join(t.TempDir(), "capture.png")
	w, h, err := c.CaptureFile(path)
	if err != nil || w != 40 || h != 30 {
		t.Fatalf("capture: %dx%d, %v", w, h, err)
	}
	if got, err := os.ReadFile(path); err != nil || string(got) != string(png) {
		t.Fatalf("file contents: %q, %v", got, err)
	}
	if requests := log.requests(); len(requests) != 2 || requests[0].Method != "idle" || requests[1].Method != "capture" {
		t.Fatalf("capture order: %v", requests)
	}
}

func TestActions(t *testing.T) {
	c, log := testClient(t, func(r testRequest) (any, *Error) {
		if r.Method == "tree" {
			return Tree{Nodes: []Node{{ID: "9", Key: json.RawMessage(`5173`), Bounds: &Rect{Width: 20, Height: 30}}}}, nil
		}
		return struct{}{}, nil
	})
	for _, action := range []func() error{
		func() error { return c.ActKey(5173, "setValue", map[string]any{"text": "hello"}) },
		func() error { return c.Press(ByKey(5173)) },
		func() error { return c.Focus(ByKey(5173)) },
		func() error { return c.Hover(ByKey(5173)) },
		func() error { return c.PressKey("Escape") },
		func() error { return c.Type("hello") },
	} {
		if err := action(); err != nil {
			t.Fatal(err)
		}
	}
	requests := log.requests()
	var methods []string
	for _, r := range requests {
		methods = append(methods, r.Method)
	}
	// ActKey is raw; the actions of a user settle after what they send.
	want := []string{"act", "tree", "act", "idle", "tree", "act", "idle", "idle", "tree", "input", "idle", "input", "idle", "input", "idle"}
	if !reflect.DeepEqual(methods, want) {
		t.Fatalf("request order: %v, want %v", methods, want)
	}
	if string(requests[0].Params["key"]) != "5173" || string(requests[0].Params["text"]) != `"hello"` {
		t.Fatalf("ActKey: %+v", requests[0])
	}
	if string(requests[2].Params["id"]) != `"9"` || string(requests[2].Params["action"]) != `"press"` || string(requests[5].Params["action"]) != `"focus"` {
		t.Fatalf("Press/Focus: %+v", requests)
	}
	for i, event := range []Event{PointerMove(10, 15), Key("Escape"), Text("hello")} {
		var events []Event
		if err := json.Unmarshal(requests[9+2*i].Params["events"], &events); err != nil || !reflect.DeepEqual(events, []Event{event}) {
			t.Fatalf("input: %v, %v", events, err)
		}
	}
}
