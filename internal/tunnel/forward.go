package tunnel

import (
	"errors"
	"net"

	"golang.org/x/crypto/ssh"
)

// FreeLoopbackPort returns a port that was free on 127.0.0.1 a moment ago,
// for a process that binds it itself: WebView2's DevTools port (ADR-0035,
// protocol §5.7), which Chromium binds to 127.0.0.1.
func FreeLoopbackPort() (int, error) {
	l, err := listenLoopback("tcp4", "127.0.0.1", 0)
	if err != nil {
		return 0, err
	}
	defer l.Close()
	return portOf(l), nil
}

// RemoteLoopback asks the server for a remote forward on its own loopback,
// on a port sshd picks (protocol §5.7), and returns it and its port. What
// connects to it there comes over client; nothing listens on this machine.
func RemoteLoopback(client *ssh.Client) (net.Listener, int, error) {
	l, err := client.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		return nil, 0, err
	}
	addr, ok := l.Addr().(*net.TCPAddr)
	if !ok || addr.Port == 0 || !addr.IP.IsLoopback() {
		l.Close()
		return nil, 0, errors.New("the remote forward has no loopback port")
	}
	return l, addr.Port, nil
}
