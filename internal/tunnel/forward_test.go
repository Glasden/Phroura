package tunnel

import (
	"crypto/ed25519"
	"crypto/rand"
	"encoding/binary"
	"net"
	"testing"

	"golang.org/x/crypto/ssh"
)

func TestFreeLoopbackPort(t *testing.T) {
	port, err := FreeLoopbackPort()
	if err != nil || port == 0 {
		t.Fatalf("port %d, %v", port, err)
	}
	// Free again: nothing of ours holds it.
	l, err := listenLoopback("tcp4", "127.0.0.1", port)
	if err != nil {
		t.Fatal(err)
	}
	l.Close()
}

// forwardServer is an in-process sshd that answers tcpip-forward with port
// as the port it picked, or refuses when port is 0. asked gets the address
// the forward was asked on.
func forwardServer(t *testing.T, port uint32) (*ssh.Client, <-chan string) {
	t.Helper()
	_, key, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	signer, err := ssh.NewSignerFromKey(key)
	if err != nil {
		t.Fatal(err)
	}
	config := &ssh.ServerConfig{NoClientAuth: true}
	config.AddHostKey(signer)
	// Not net.Pipe: both ends write their version first, and it has no
	// buffer.
	ln, err := listenLoopback("tcp4", "127.0.0.1", 0)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { ln.Close() })
	asked := make(chan string, 1)
	go func() {
		server, err := ln.Accept()
		if err != nil {
			return
		}
		defer server.Close()
		_, chans, reqs, err := ssh.NewServerConn(server, config)
		if err != nil {
			return
		}
		go func() {
			for c := range chans {
				c.Reject(ssh.Prohibited, "no")
			}
		}()
		for r := range reqs {
			if r.Type != "tcpip-forward" {
				r.Reply(false, nil)
				continue
			}
			var p struct {
				Addr string
				Port uint32
			}
			_ = ssh.Unmarshal(r.Payload, &p)
			select {
			case asked <- p.Addr:
			default:
			}
			if port == 0 {
				r.Reply(false, nil)
				continue
			}
			reply := make([]byte, 4)
			binary.BigEndian.PutUint32(reply, port)
			r.Reply(true, reply)
		}
	}()
	client, err := net.Dial("tcp", ln.Addr().String())
	if err != nil {
		t.Fatal(err)
	}
	conn, chans, reqs, err := ssh.NewClientConn(client, "test", &ssh.ClientConfig{User: "u", HostKeyCallback: ssh.InsecureIgnoreHostKey()})
	if err != nil {
		t.Fatal(err)
	}
	c := ssh.NewClient(conn, chans, reqs)
	t.Cleanup(func() { c.Close() })
	return c, asked
}

// The forward is asked on the server's loopback, on the port sshd picks
// (protocol §5.7); a refusal is an error.
func TestRemoteLoopback(t *testing.T) {
	client, asked := forwardServer(t, 40123)
	l, port, err := RemoteLoopback(client)
	if err != nil {
		t.Fatal(err)
	}
	defer l.Close()
	if port != 40123 {
		t.Fatalf("port %d", port)
	}
	if addr := <-asked; addr != "127.0.0.1" {
		t.Fatalf("forward asked on %q", addr)
	}
	refusing, _ := forwardServer(t, 0)
	if _, _, err := RemoteLoopback(refusing); err == nil {
		t.Fatal("a refused forward listened")
	}
}
