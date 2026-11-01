package tunnel

import (
	"fmt"
	"golang.org/x/crypto/ssh"
	"net"
	"sync"
	"testing"
)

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
