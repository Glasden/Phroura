package helper

import (
	"net"
	"testing"
)

func TestListenLoopbackOnly(t *testing.T) {
	l, err := listenLoopback(0)
	if err != nil {
		t.Fatal(err)
	}
	defer l.Close()
	addr, ok := l.Addr().(*net.TCPAddr)
	if !ok || !addr.IP.Equal(net.IPv4(127, 0, 0, 1)) || addr.Port == 0 {
		t.Fatalf("listening on %v", l.Addr())
	}
}
