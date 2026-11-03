// Command drive talks to a running app through mygo's automation socket
// (docs/plugins/automation.md of mygo): it lists windows, reads the element
// tree, waits for a text to show, sends input and captures PNGs. It runs on
// the machine of the app, as the socket is a local Unix socket.
//
//	drive [-sock path] windows
//	drive [-sock path] tree
//	drive [-sock path] wait-text [-timeout 60s] <text>
//	drive [-sock path] capture <out.png>
//	drive [-sock path] idle [-timeout 5s]
//	drive [-sock path] type <text>
//	drive [-sock path] key <key>            (as menu accelerators: Enter, CmdOrCtrl+A)
//	drive [-sock path] act <key> <action>   (an element's Key, e.g. press)
//	drive [-sock path] call <method> [json-params]
//
// The socket defaults to $MYGO_AUTOMATION.
package main

import (
	"bufio"
	"encoding/base64"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"net"
	"os"
	"strings"
	"time"
)

type client struct {
	conn net.Conn
	r    *bufio.Reader
	id   int
}

type rpcError struct {
	Code    string `json:"code"`
	Message string `json:"message"`
}

func (e *rpcError) Error() string { return e.Code + ": " + e.Message }

func (c *client) call(method string, params any) (json.RawMessage, error) {
	c.id++
	req := map[string]any{"id": c.id, "method": method}
	if params != nil {
		req["params"] = params
	}
	line, err := json.Marshal(req)
	if err != nil {
		return nil, err
	}
	if _, err := c.conn.Write(append(line, '\n')); err != nil {
		return nil, err
	}
	answer, err := c.r.ReadBytes('\n')
	if err != nil {
		return nil, err
	}
	var res struct {
		Result json.RawMessage `json:"result"`
		Error  *rpcError       `json:"error"`
	}
	if err := json.Unmarshal(answer, &res); err != nil {
		return nil, err
	}
	if res.Error != nil {
		return nil, res.Error
	}
	return res.Result, nil
}

type node struct {
	ID     string   `json:"id"`
	Role   string   `json:"role"`
	Key    any      `json:"key,omitempty"`
	Label  string   `json:"label,omitempty"`
	Value  string   `json:"value,omitempty"`
	States []string `json:"states,omitempty"`
	Bounds *struct {
		X, Y, Width, Height float64
	} `json:"bounds,omitempty"`
}

func (c *client) tree() ([]node, error) {
	raw, err := c.call("tree", nil)
	if err != nil {
		return nil, err
	}
	var t struct {
		Nodes []node `json:"nodes"`
	}
	err = json.Unmarshal(raw, &t)
	return t.Nodes, err
}

func main() {
	sock := flag.String("sock", os.Getenv("MYGO_AUTOMATION"), "automation socket")
	flag.Usage = func() {
		fmt.Fprintln(os.Stderr, "usage: drive [-sock path] windows|tree|wait-text|capture|idle|type|key|act|call ...")
		flag.PrintDefaults()
	}
	flag.Parse()
	if flag.NArg() == 0 || *sock == "" {
		flag.Usage()
		os.Exit(2)
	}
	if err := run(*sock, flag.Arg(0), flag.Args()[1:]); err != nil {
		fmt.Fprintln(os.Stderr, "drive:", err)
		os.Exit(1)
	}
}

func dial(sock string, wait time.Duration) (*client, error) {
	deadline := time.Now().Add(wait)
	for {
		conn, err := net.Dial("unix", sock)
		if err == nil {
			return &client{conn: conn, r: bufio.NewReaderSize(conn, 1<<20)}, nil
		}
		if time.Now().After(deadline) {
			return nil, err
		}
		time.Sleep(250 * time.Millisecond)
	}
}

func run(sock, cmd string, args []string) error {
	fs := flag.NewFlagSet(cmd, flag.ExitOnError)
	timeout := fs.Duration("timeout", 60*time.Second, "how long to wait")
	fs.Parse(args)
	args = fs.Args()

	// The app may still be starting: wait for its socket as long as the
	// command waits.
	c, err := dial(sock, *timeout)
	if err != nil {
		return err
	}
	defer c.conn.Close()

	need := func(n int) error {
		if len(args) < n {
			return fmt.Errorf("%s needs %d argument(s)", cmd, n)
		}
		return nil
	}
	switch cmd {
	case "windows":
		return printCall(c, "windows", nil)
	case "tree":
		nodes, err := c.tree()
		if err != nil {
			return err
		}
		for _, n := range nodes {
			fmt.Printf("%-10s key=%v label=%q value=%q states=%v\n", n.Role, n.Key, n.Label, n.Value, n.States)
		}
		return nil
	case "wait-text":
		if err := need(1); err != nil {
			return err
		}
		return waitText(c, args[0], *timeout)
	case "capture":
		if err := need(1); err != nil {
			return err
		}
		c.call("idle", map[string]any{"timeout": 5000})
		raw, err := c.call("capture", nil)
		if err != nil {
			return err
		}
		var img struct {
			PNG           string `json:"png"`
			Width, Height int
		}
		if err := json.Unmarshal(raw, &img); err != nil {
			return err
		}
		data, err := base64.StdEncoding.DecodeString(img.PNG)
		if err != nil {
			return err
		}
		if err := os.WriteFile(args[0], data, 0o644); err != nil {
			return err
		}
		fmt.Printf("captured %s (%dx%d)\n", args[0], img.Width, img.Height)
		return nil
	case "idle":
		_, err := c.call("idle", map[string]any{"timeout": timeout.Milliseconds()})
		return err
	case "type":
		if err := need(1); err != nil {
			return err
		}
		_, err := c.call("input", map[string]any{"events": []any{map[string]any{"type": "text", "text": args[0]}}})
		return err
	case "key":
		if err := need(1); err != nil {
			return err
		}
		_, err := c.call("input", map[string]any{"events": []any{map[string]any{"type": "key", "key": args[0]}}})
		return err
	case "act":
		if err := need(2); err != nil {
			return err
		}
		_, err := c.call("act", map[string]any{"key": args[0], "action": args[1]})
		return err
	case "call":
		if err := need(1); err != nil {
			return err
		}
		var params any
		if len(args) > 1 {
			if err := json.Unmarshal([]byte(args[1]), &params); err != nil {
				return fmt.Errorf("params: %w", err)
			}
		}
		return printCall(c, args[0], params)
	}
	return fmt.Errorf("unknown command %q", cmd)
}

func printCall(c *client, method string, params any) error {
	raw, err := c.call(method, params)
	if err != nil {
		return err
	}
	fmt.Println(string(raw))
	return nil
}

// waitText polls the tree until an element's label or value contains text.
func waitText(c *client, text string, timeout time.Duration) error {
	deadline := time.Now().Add(timeout)
	var last []node
	for {
		nodes, err := c.tree()
		var rerr *rpcError
		if err != nil && !errors.As(err, &rerr) {
			return err
		}
		for _, n := range nodes {
			if strings.Contains(n.Label, text) || strings.Contains(n.Value, text) {
				fmt.Printf("found %s key=%v label=%q value=%q\n", n.Role, n.Key, n.Label, n.Value)
				return nil
			}
		}
		if nodes != nil {
			last = nodes
		}
		if time.Now().After(deadline) {
			var labels []string
			for _, n := range last {
				if n.Label != "" {
					labels = append(labels, n.Label)
				}
			}
			return fmt.Errorf("no element shows %q after %v; labels: %q", text, timeout, labels)
		}
		time.Sleep(500 * time.Millisecond)
	}
}
