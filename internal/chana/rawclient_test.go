package chana

import (
	"encoding/json"
	"errors"
	"io"
	"net"
	"strconv"
	"testing"
	"time"

	"phroura/internal/proto"
)

// rawClient talks to channel A without proto.Conn, reading each response
// and the end of the stream itself. Tests of refused hellos and of what may
// come before hello use it: they send lines proto.Conn would not, and check
// that the connection ends right after the response.
type rawClient struct {
	nc net.Conn
	r  *proto.Reader
	w  *proto.Writer
	id int
}

func newRawClient(t *testing.T, nc net.Conn) *rawClient {
	t.Cleanup(func() { nc.Close() })
	return &rawClient{nc: nc, r: proto.NewReader(nc), w: proto.NewWriter(nc)}
}

// call sends a request and returns the next message, its response.
func (c *rawClient) call(t *testing.T, method string, params any) *proto.Message {
	t.Helper()
	raw, err := json.Marshal(params)
	if err != nil {
		t.Fatal(err)
	}
	c.id++
	c.nc.SetDeadline(time.Now().Add(10 * time.Second))
	if err := c.w.Write(&proto.Message{ID: json.RawMessage(strconv.Itoa(c.id)), Method: method, Params: raw}); err != nil {
		t.Fatalf("write %s: %v", method, err)
	}
	m, err := c.r.Read()
	if err != nil {
		t.Fatalf("read the response to %s: %v", method, err)
	}
	if string(m.ID) != strconv.Itoa(c.id) {
		t.Fatalf("response id %s, want %d", m.ID, c.id)
	}
	return m
}

// hello sends hello with token, from a CLI in a tmux pane.
func (c *rawClient) hello(t *testing.T, token string, protocol int) *proto.Message {
	t.Helper()
	return c.call(t, proto.MethodHello, proto.HelloParams{
		Protocol: protocol,
		Helper:   "0.1.0-test",
		Token:    token,
		Origin: proto.Origin{PID: 4242, CWD: "/home/u/proj", Via: proto.ViaCLI,
			Tmux: &proto.TmuxOrigin{Pane: "%3", Socket: "/tmp/tmux-1000/default"}},
	})
}

// wantEOF fails unless the other end closes the connection next.
func (c *rawClient) wantEOF(t *testing.T) {
	t.Helper()
	c.nc.SetDeadline(time.Now().Add(3 * time.Second))
	if m, err := c.r.Read(); !errors.Is(err, io.EOF) {
		t.Fatalf("after the response: message %v, error %v; want the end of the stream", m != nil, err)
	}
}

// wantError fails unless m is an error response with code.
func wantError(t *testing.T, m *proto.Message, code int) *proto.Error {
	t.Helper()
	if m.Error == nil {
		t.Fatalf("result %s, want %s", m.Result, proto.ReasonOf(code))
	}
	if m.Error.Code != code {
		t.Fatalf("error %v, want %s", m.Error, proto.ReasonOf(code))
	}
	return m.Error
}
