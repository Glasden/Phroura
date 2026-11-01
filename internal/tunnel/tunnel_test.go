package tunnel

import (
	"context"
	"io"
	"net"
	"strconv"
	"testing"
	"time"
)

// A client that shuts down writing still gets the whole response: join
// passes the half-close on instead of closing the connection.
func TestTunnelHalfClose(t *testing.T) {
	// The server answers once it has read the whole request.
	srv, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer srv.Close()
	go func() {
		for {
			c, err := srv.Accept()
			if err != nil {
				return
			}
			go func() {
				defer c.Close()
				req, _ := io.ReadAll(c)
				c.Write(append([]byte("got "), req...))
			}()
		}
	}()

	d := newFakeDialer()
	port := freePort(t)
	d.route(net.JoinHostPort("127.0.0.1", strconv.Itoa(port)), srv.Addr().String())
	ts := New(d, t.Logf)
	defer ts.Close()
	info, _, err := ts.Ensure(context.Background(), "localhost", port, 0)
	if err != nil {
		t.Fatal(err)
	}

	c, err := net.Dial("tcp", net.JoinHostPort("127.0.0.1", strconv.Itoa(info.LocalPort)))
	if err != nil {
		t.Fatal(err)
	}
	defer c.Close()
	c.SetDeadline(time.Now().Add(5 * time.Second))
	if _, err := c.Write([]byte("request")); err != nil {
		t.Fatal(err)
	}
	if err := c.(*net.TCPConn).CloseWrite(); err != nil {
		t.Fatal(err)
	}
	resp, err := io.ReadAll(c)
	if err != nil {
		t.Fatal(err)
	}
	if string(resp) != "got request" {
		t.Errorf("response %q", resp)
	}
}

func TestListenLocalLoopbackOnly(t *testing.T) {
	ls, port, err := listenLocal(0)
	if err != nil {
		t.Fatal(err)
	}
	defer func() {
		for _, l := range ls {
			l.Close()
		}
	}()
	if port == 0 || len(ls) == 0 {
		t.Fatalf("port %d, %d listeners", port, len(ls))
	}
	for _, l := range ls {
		a := l.Addr().(*net.TCPAddr)
		if !a.IP.IsLoopback() || a.Port != port {
			t.Errorf("listening on %s", a)
		}
	}
	if _, err := listenLoopback("tcp4", "0.0.0.0", 0); err == nil {
		t.Error("listenLoopback accepted 0.0.0.0")
	}
}
