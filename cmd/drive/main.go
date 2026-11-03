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
//	drive [-sock path] click <selector>     (key:<key> or label:<complete label>)
//	drive [-sock path] call <method> [json-params]
//
// The socket defaults to $MYGO_AUTOMATION.
package main

import (
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"os"
	"strconv"
	"strings"
	"time"

	"phroura/internal/drive"
)

func main() {
	sock := flag.String("sock", os.Getenv("MYGO_AUTOMATION"), "automation socket")
	flag.Usage = func() {
		fmt.Fprintln(os.Stderr, "usage: drive [-sock path] windows|tree|wait-text|capture|idle|type|key|act|click|call ...")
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

func run(sock, cmd string, args []string) error {
	fs := flag.NewFlagSet(cmd, flag.ExitOnError)
	timeout := fs.Duration("timeout", 60*time.Second, "how long to wait")
	fs.Parse(args)
	args = fs.Args()

	// The app may still be starting: wait for its socket as long as the
	// command waits.
	c, err := drive.Dial(sock, *timeout)
	if err != nil {
		return err
	}
	defer c.Close()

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
		tree, err := c.Tree()
		if err != nil {
			return err
		}
		for _, n := range tree.Nodes {
			fmt.Printf("%-10s key=%v label=%q value=%q states=%v\n", n.Role, cliKey(n), n.Label, n.Value, n.States)
		}
		return nil
	case "wait-text":
		if err := need(1); err != nil {
			return err
		}
		n, err := c.WaitText(args[0], *timeout)
		if err != nil {
			return err
		}
		fmt.Printf("found %s key=%v label=%q value=%q\n", n.Role, cliKey(n), n.Label, n.Value)
		return nil
	case "capture":
		if err := need(1); err != nil {
			return err
		}
		width, height, err := c.CaptureFile(args[0])
		if err != nil {
			return err
		}
		fmt.Printf("captured %s (%dx%d)\n", args[0], width, height)
		return nil
	case "idle":
		return c.Idle(*timeout)
	case "type":
		if err := need(1); err != nil {
			return err
		}
		return c.Type(args[0])
	case "key":
		if err := need(1); err != nil {
			return err
		}
		return c.PressKey(args[0])
	case "act":
		if err := need(2); err != nil {
			return err
		}
		return act(c, args[0], args[1])
	case "click":
		if err := need(1); err != nil {
			return err
		}
		return click(c, args[0])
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

func printCall(c *drive.Client, method string, params any) error {
	var raw json.RawMessage
	if err := c.Call(method, params, &raw); err != nil {
		return err
	}
	fmt.Println(string(raw))
	return nil
}

// cliKey preserves the old CLI's %v rendering, including <nil> for absent keys.
func cliKey(n drive.Node) any {
	var key any
	json.Unmarshal(n.Key, &key)
	return key
}

// integerKey is a fallback: a numeric-looking string key takes precedence.
func integerKey(text string) (int, bool) {
	key, err := strconv.Atoi(text)
	return key, err == nil
}

func act(c *drive.Client, key, action string) error {
	err := c.ActKey(key, action, nil)
	var protocolError *drive.Error
	if errors.As(err, &protocolError) && protocolError.Code == "no_element" {
		if number, ok := integerKey(key); ok {
			return c.ActKey(number, action, nil)
		}
	}
	return err
}

func parseSelector(text string) (drive.Selector, error) {
	kind, value, ok := strings.Cut(text, ":")
	if ok {
		switch kind {
		case "key":
			return drive.ByKey(value), nil
		case "label":
			return drive.ByLabel(value), nil
		}
	}
	return drive.Selector{}, fmt.Errorf("invalid selector %q: want key:<key> or label:<complete label>", text)
}

func click(c *drive.Client, text string) error {
	selector, err := parseSelector(text)
	if err != nil {
		return err
	}
	kind, value, _ := strings.Cut(text, ":")
	if number, ok := integerKey(value); kind == "key" && ok {
		tree, err := c.Tree()
		if err != nil {
			return err
		}
		// Resolve the fallback before Click. A click error after finding the
		// string key must not accidentally target an unrelated integer key.
		if len(tree.Find(selector)) == 0 {
			selector = drive.ByKey(number)
		}
	}
	return c.Click(selector)
}
