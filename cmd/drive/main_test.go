package main

import (
	"encoding/json"
	"io"
	"net"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"sync"
	"testing"

	"phroura/internal/drive"
)

type cliRequest struct {
	ID     int                        `json:"id"`
	Method string                     `json:"method"`
	Params map[string]json.RawMessage `json:"params"`
}

// cliSocket handles a single command connection; closing the client ends it.
func cliSocket(t *testing.T, handle func(cliRequest) (any, *drive.Error)) string {
	t.Helper()
	sock := filepath.Join(t.TempDir(), "a.sock")
	l, err := net.Listen("unix", sock)
	if err != nil {
		t.Fatal(err)
	}
	var wg sync.WaitGroup
	wg.Go(func() {
		conn, err := l.Accept()
		if err != nil {
			return
		}
		defer conn.Close()
		dec, enc := json.NewDecoder(conn), json.NewEncoder(conn)
		for {
			var req cliRequest
			if dec.Decode(&req) != nil {
				return
			}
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
	t.Cleanup(func() { l.Close(); wg.Wait() })
	return sock
}

func TestParseSelector(t *testing.T) {
	tree := drive.Tree{Nodes: []drive.Node{
		{ID: "1", Key: json.RawMessage(`"8766"`)},
		{ID: "2", Key: json.RawMessage(`8766`)},
		{ID: "3", Label: "Complete: label"},
	}}
	for _, tc := range []struct{ text, id string }{{"key:8766", "1"}, {"label:Complete: label", "3"}} {
		s, err := parseSelector(tc.text)
		if err != nil {
			t.Fatal(err)
		}
		n, err := tree.One(s)
		if err != nil || n.ID != tc.id {
			t.Fatalf("%s: %v, %v", tc.text, n, err)
		}
	}
	for _, text := range []string{"term", "unknown:term"} {
		if _, err := parseSelector(text); err == nil {
			t.Fatalf("invalid selector accepted: %q", text)
		}
	}
	for _, tc := range []struct {
		text string
		n    int
		ok   bool
	}{{"8766", 8766, true}, {"-42", -42, true}, {"term", 0, false}, {"1.5", 0, false}, {strings.Repeat("9", 50), 0, false}} {
		n, ok := integerKey(tc.text)
		if ok != tc.ok || ok && n != tc.n {
			t.Errorf("integer key %q: %d %v", tc.text, n, ok)
		}
	}
}

func TestActIntegerFallback(t *testing.T) {
	for _, code := range []string{"no_element", "invalid_request", ""} {
		t.Run("error="+code, func(t *testing.T) {
			var mu sync.Mutex
			var keys []string
			sock := cliSocket(t, func(r cliRequest) (any, *drive.Error) {
				mu.Lock()
				defer mu.Unlock()
				key := string(r.Params["key"])
				keys = append(keys, key)
				if key == `"8766"` && code != "" {
					return nil, &drive.Error{Code: code, Message: "string key failed"}
				}
				return struct{}{}, nil
			})
			err := run(sock, "act", []string{"8766", "press"})
			if (err != nil) != (code == "invalid_request") {
				t.Fatalf("act error: %v", err)
			}
			mu.Lock()
			defer mu.Unlock()
			want := []string{`"8766"`}
			if code == "no_element" {
				want = append(want, "8766")
			}
			if !reflect.DeepEqual(keys, want) {
				t.Fatalf("key attempts: %v, want %v", keys, want)
			}
		})
	}
}

func TestClickKeyFallbackAndLabel(t *testing.T) {
	for _, tc := range []struct {
		name, selector string
		stringKey      bool
		x              float64
	}{
		{"integer", "key:8766", false, 20},
		{"string-first", "key:8766", true, 60},
		{"label", "label:Complete label", false, 20},
	} {
		t.Run(tc.name, func(t *testing.T) {
			var mu sync.Mutex
			var events []drive.Event
			sock := cliSocket(t, func(r cliRequest) (any, *drive.Error) {
				mu.Lock()
				defer mu.Unlock()
				if r.Method == "tree" {
					nodes := []drive.Node{{ID: "1", Key: json.RawMessage(`8766`), Label: "Complete label", Bounds: &drive.Rect{X: 10, Y: 10, Width: 20, Height: 20}}}
					if tc.stringKey {
						nodes = append(nodes, drive.Node{ID: "2", Key: json.RawMessage(`"8766"`), Bounds: &drive.Rect{X: 50, Y: 10, Width: 20, Height: 20}})
					}
					return drive.Tree{Nodes: nodes}, nil
				}
				json.Unmarshal(r.Params["events"], &events)
				return struct{}{}, nil
			})
			if err := run(sock, "click", []string{tc.selector}); err != nil {
				t.Fatal(err)
			}
			mu.Lock()
			defer mu.Unlock()
			if !reflect.DeepEqual(events, []drive.Event{drive.Click(tc.x, 20)}) {
				t.Fatalf("click events: %v", events)
			}
		})
	}
}

func commandOutput(t *testing.T, f func() error) (string, error) {
	t.Helper()
	r, w, err := os.Pipe()
	if err != nil {
		t.Fatal(err)
	}
	saved := os.Stdout
	os.Stdout = w
	defer func() { os.Stdout = saved; r.Close(); w.Close() }()
	output := make(chan string, 1)
	go func() { b, _ := io.ReadAll(r); output <- string(b) }()
	err = f()
	w.Close()
	return <-output, err
}

func TestCommandOutputCompatibility(t *testing.T) {
	for _, cmd := range []string{"windows", "tree", "wait-text", "capture", "idle", "type", "key", "call"} {
		t.Run(cmd, func(t *testing.T) {
			sock := cliSocket(t, func(r cliRequest) (any, *drive.Error) {
				switch r.Method {
				case "tree":
					return drive.Tree{Nodes: []drive.Node{{Role: "button", Key: json.RawMessage(`"go"`), Label: "Go", States: []string{"focusable"}}, {Role: "text", Label: "No key"}}}, nil
				case "windows":
					return json.RawMessage(`{"windows":[]}`), nil
				case "capture":
					return map[string]any{"png": []byte("png"), "width": 20, "height": 30}, nil
				}
				return struct{}{}, nil
			})
			var args []string
			want := ""
			switch cmd {
			case "windows":
				want = "{\"windows\":[]}\n"
			case "tree":
				want = "button     key=go label=\"Go\" value=\"\" states=[focusable]\ntext       key=<nil> label=\"No key\" value=\"\" states=[]\n"
			case "wait-text":
				args, want = []string{"Go"}, "found button key=go label=\"Go\" value=\"\"\n"
			case "capture":
				path := filepath.Join(t.TempDir(), "out.png")
				args, want = []string{path}, "captured "+path+" (20x30)\n"
			case "type":
				args = []string{"hello"}
			case "key":
				args = []string{"Escape"}
			case "call":
				args, want = []string{"windows"}, "{\"windows\":[]}\n"
			}
			out, err := commandOutput(t, func() error { return run(sock, cmd, args) })
			if err != nil || out != want {
				t.Fatalf("output: %q, %v; want %q", out, err, want)
			}
		})
	}
}
