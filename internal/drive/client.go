package drive

import (
	"bufio"
	"encoding/json"
	"errors"
	"fmt"
	"net"
	"os"
	"strings"
	"sync"
	"time"
)

// Client serializes requests over one automation socket connection.
type Client struct {
	// Window selects the focused window, else the first, when zero. Set it
	// before issuing calls. Call supplies it when params omit window, except
	// for windows, which does not accept that parameter.
	Window int
	conn   net.Conn
	r      *bufio.Reader
	mu     sync.Mutex
	id     int
}

// Error is a protocol error. Use errors.As to inspect its Code.
type Error struct {
	Code    string `json:"code"`
	Message string `json:"message"`
}

func (e *Error) Error() string { return e.Code + ": " + e.Message }

// Dial retries every 250 ms until wait elapses, allowing the app to start.
// It always attempts at least one connection.
func Dial(sock string, wait time.Duration) (*Client, error) {
	return dialUntil(sock, time.Now().Add(wait), nil)
}

func dialUntil(sock string, deadline time.Time, exited <-chan struct{}) (*Client, error) {
	for {
		select {
		case <-exited:
			return nil, errors.New("app exited before automation was ready")
		default:
		}
		conn, err := net.DialTimeout("unix", sock, min(250*time.Millisecond, max(time.Millisecond, time.Until(deadline))))
		if err == nil {
			return &Client{conn: conn, r: bufio.NewReaderSize(conn, 1<<20)}, nil
		}
		if !time.Now().Before(deadline) {
			return nil, err
		}
		timer := time.NewTimer(min(250*time.Millisecond, time.Until(deadline)))
		select {
		case <-exited:
			timer.Stop()
			return nil, errors.New("app exited before automation was ready")
		case <-timer.C:
		}
	}
}

// Close closes the connection, interrupting any pending Call.
func (c *Client) Close() error { return c.conn.Close() }

// Call sends one request and reads its complete answer line. It is safe to
// call concurrently; results remain paired with their requests. A nil result
// discards the response value, while preserving protocol errors.
func (c *Client) Call(method string, params, result any) error {
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.Window != 0 && method != "windows" {
		b, err := json.Marshal(params)
		if err != nil {
			return err
		}
		p := map[string]json.RawMessage{}
		if err := json.Unmarshal(b, &p); err != nil {
			return err
		}
		if p == nil {
			p = map[string]json.RawMessage{}
		}
		if _, ok := p["window"]; !ok {
			p["window"], _ = json.Marshal(c.Window)
		}
		params = p
	}
	c.id++
	req := struct {
		ID     int    `json:"id"`
		Method string `json:"method"`
		Params any    `json:"params,omitempty"`
	}{c.id, method, params}
	if err := json.NewEncoder(c.conn).Encode(req); err != nil {
		return err
	}
	answer, err := c.r.ReadBytes('\n')
	if err != nil {
		return err
	}
	var res struct {
		Result json.RawMessage `json:"result"`
		Error  *Error          `json:"error"`
	}
	if err := json.Unmarshal(answer, &res); err != nil {
		return err
	}
	if res.Error != nil {
		return res.Error
	}
	if result != nil {
		return json.Unmarshal(res.Result, result)
	}
	return nil
}

// WindowInfo describes a window returned by the automation plugin.
type WindowInfo struct {
	ID            int    `json:"id"`
	Title         string `json:"title"`
	Kind          string `json:"kind"`
	URL           string `json:"url,omitempty"`
	Bounds        Rect   `json:"bounds"`
	ContentBounds Rect   `json:"contentBounds"`
	Focused       bool   `json:"focused"`
	Visible       bool   `json:"visible"`
}

// Windows lists the application's open windows.
func (c *Client) Windows() ([]WindowInfo, error) {
	var result struct {
		Windows []WindowInfo `json:"windows"`
	}
	err := c.Call("windows", nil, &result)
	return result.Windows, err
}

// Tree reads the current accessibility tree.
func (c *Client) Tree() (*Tree, error) {
	var t Tree
	if err := c.Call("tree", nil, &t); err != nil {
		return nil, err
	}
	return &t, nil
}

// Act performs an accessibility action by node ID.
func (c *Client) Act(id, action string, extra map[string]any) error {
	return c.act("id", id, action, extra)
}

// ActKey performs an accessibility action by the key's JSON value.
func (c *Client) ActKey(key any, action string, extra map[string]any) error {
	return c.act("key", key, action, extra)
}

func (c *Client) act(field string, target any, action string, extra map[string]any) error {
	p := make(map[string]any, len(extra)+2)
	for k, v := range extra {
		p[k] = v
	}
	p[field], p["action"] = target, action
	return c.Call("act", p, nil)
}

// Input sends events in order, before the app draws its next frame.
func (c *Client) Input(events ...Event) error {
	return c.Call("input", map[string]any{"events": events}, nil)
}

// Idle waits for the selected window to settle. The wire timeout is milliseconds.
func (c *Client) Idle(timeout time.Duration) error {
	return c.Call("idle", map[string]any{"timeout": timeout.Milliseconds()}, nil)
}

// Capture returns the selected window's PNG and its size in device pixels.
func (c *Client) Capture() (png []byte, width, height int, err error) {
	var result struct {
		PNG    []byte `json:"png"`
		Width  int    `json:"width"`
		Height int    `json:"height"`
	}
	err = c.Call("capture", nil, &result)
	return result.PNG, result.Width, result.Height, err
}

func (c *Client) one(s Selector) (Node, error) {
	t, err := c.Tree()
	if err != nil {
		return Node{}, err
	}
	return t.One(s)
}

// Click scrolls an offscreen element into view, re-reads its bounds, and clicks
// their center through input rather than an accessibility press action. Like
// the other actions of a user below (Hover, Press, Focus, PressKey, Type), it
// returns once the window has settled; Input and Act do not wait. It also
// lets the window settle before it reads the bounds: an element that just
// came may still be growing into its place, as a row of a list, and a click
// at its center then lands beside it.
func (c *Client) Click(s Selector) error {
	if err := c.settle(); err != nil {
		return err
	}
	n, err := c.one(s)
	if err != nil {
		return err
	}
	if n.Has("offscreen") && n.Can("scrollIntoView") {
		if err := c.Act(n.ID, "scrollIntoView", nil); err != nil {
			return err
		}
		if err := c.Idle(5 * time.Second); err != nil {
			return err
		}
		n, err = c.one(s)
		if err != nil {
			return err
		}
	}
	if n.Has("offscreen") {
		return fmt.Errorf("%s is offscreen", s)
	}
	return c.point(s, n, Click)
}

// settle waits for the window to draw what the last input changed, as the
// protocol asks between events that depend on each other. Without it, a key
// sent right after a click meets the window as the frame before the click
// left it: on the Windows desktop, Esc sent right after a click into the
// terminal reached neither the terminal nor the drawer, and with an idle in
// between it reached the terminal. A window still drawing after the wait,
// as one animating, is not an error.
func (c *Client) settle() error {
	err := c.Idle(5 * time.Second)
	var protocolError *Error
	if errors.As(err, &protocolError) && protocolError.Code == "timeout" {
		return nil
	}
	return err
}

// Hover moves the pointer to the element's center, once the window settled
// as for Click.
func (c *Client) Hover(s Selector) error {
	if err := c.settle(); err != nil {
		return err
	}
	n, err := c.one(s)
	if err != nil {
		return err
	}
	return c.point(s, n, PointerMove)
}

func (c *Client) point(s Selector, n Node, event func(float64, float64, ...string) Event) error {
	x, y, ok := n.Center()
	if !ok {
		return fmt.Errorf("%s has no nonempty bounds", s)
	}
	if err := c.Input(event(x, y)); err != nil {
		return err
	}
	return c.settle()
}

// Press performs the element's accessibility press action.
func (c *Client) Press(s Selector) error { return c.action(s, "press") }

// Focus gives the element keyboard focus through its accessibility action.
func (c *Client) Focus(s Selector) error { return c.action(s, "focus") }

func (c *Client) action(s Selector, action string) error {
	n, err := c.one(s)
	if err != nil {
		return err
	}
	if err := c.Act(n.ID, action, nil); err != nil {
		return err
	}
	return c.settle()
}

// ClickAt clicks a point of the window's content, in DIPs, then lets the
// window settle: for what has no element of its own, as a scrim's edge.
func (c *Client) ClickAt(x, y float64, mods ...string) error {
	return c.inputSettled(Click(x, y, mods...))
}

// PressKey presses and releases an accelerator, then lets the window settle.
func (c *Client) PressKey(accel string) error { return c.inputSettled(Key(accel)) }

// Type sends text input to the selected window, then lets it settle.
func (c *Client) Type(text string) error { return c.inputSettled(Text(text)) }

func (c *Client) inputSettled(events ...Event) error {
	if err := c.Input(events...); err != nil {
		return err
	}
	return c.settle()
}

var errWaitTimeout = errors.New("timeout")

// WaitFor polls the tree every 100 ms. Protocol errors, such as no_window while
// starting, count as not ready. On timeout it returns the last successful tree.
func (c *Client) WaitFor(desc string, cond func(*Tree) bool, timeout time.Duration) (*Tree, error) {
	deadline := time.Now().Add(timeout)
	var last *Tree
	for {
		t, err := c.Tree()
		var protocolError *Error
		if err != nil && !errors.As(err, &protocolError) {
			return last, err
		}
		if err == nil {
			last = t
			if cond(t) {
				return t, nil
			}
		}
		if !time.Now().Before(deadline) {
			return last, fmt.Errorf("%w waiting for %s after %v", errWaitTimeout, desc, timeout)
		}
		time.Sleep(min(100*time.Millisecond, time.Until(deadline)))
	}
}

// WaitText waits for a label or value containing text. Timeout errors include
// the last labels seen, making failures useful without a separate tree dump.
func (c *Client) WaitText(text string, timeout time.Duration) (Node, error) {
	var found Node
	last, err := c.WaitFor(fmt.Sprintf("text %q", text), func(t *Tree) bool {
		for _, n := range t.Nodes {
			if strings.Contains(n.Label, text) || strings.Contains(n.Value, text) {
				found = n
				return true
			}
		}
		return false
	}, timeout)
	if errors.Is(err, errWaitTimeout) {
		var labels []string
		if last != nil {
			for _, n := range last.Nodes {
				if n.Label != "" {
					labels = append(labels, n.Label)
				}
			}
		}
		err = fmt.Errorf("no element shows %q after %v; labels: %q", text, timeout, labels)
	}
	return found, err
}

// CaptureFile waits up to five seconds for idle, tolerating an idle timeout,
// then saves a PNG. Other idle errors are returned.
func (c *Client) CaptureFile(path string) (width, height int, err error) {
	if err := c.settle(); err != nil {
		return 0, 0, err
	}
	png, width, height, err := c.Capture()
	if err != nil {
		return 0, 0, err
	}
	return width, height, os.WriteFile(path, png, 0o644)
}
