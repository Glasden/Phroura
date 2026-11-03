package sshx

import (
	"bytes"
	"crypto/ed25519"
	"crypto/rand"
	"crypto/rsa"
	"encoding/pem"
	"errors"
	"fmt"
	"io"
	"net"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	"golang.org/x/crypto/ssh"
	"golang.org/x/crypto/ssh/knownhosts"
)

// Keep every test independent of a developer's real agent.
func TestMain(m *testing.M) {
	if err := os.Setenv("SSH_AUTH_SOCK", ""); err != nil {
		panic(err)
	}
	// Empty SSH_AUTH_SOCK still selects Windows' built-in pipe. Override
	// that fallback with an absent temporary socket, never the real agent.
	dir := ""
	if defaultAgentPath() != "" {
		var err error
		dir, err = os.MkdirTemp("", "phroura-test-agent-")
		if err != nil {
			panic(err)
		}
		if err := os.Setenv("SSH_AUTH_SOCK", filepath.Join(dir, "absent.sock")); err != nil {
			panic(err)
		}
	}
	code := m.Run()
	if dir != "" {
		os.RemoveAll(dir)
	}
	os.Exit(code)
}

// newEd25519Signer generates an ed25519 key pair.
func newEd25519Signer(t *testing.T) (ed25519.PrivateKey, ssh.Signer) {
	t.Helper()
	_, priv, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	signer, err := ssh.NewSignerFromKey(priv)
	if err != nil {
		t.Fatal(err)
	}
	return priv, signer
}

// rsaHostKey is generated once: RSA key generation is slow under -race.
var rsaHostKey = sync.OnceValues(func() (ssh.Signer, error) {
	key, err := rsa.GenerateKey(rand.Reader, 2048)
	if err != nil {
		return nil, err
	}
	return ssh.NewSignerFromKey(key)
})

func newRSASigner(t *testing.T) ssh.Signer {
	t.Helper()
	s, err := rsaHostKey()
	if err != nil {
		t.Fatal(err)
	}
	return s
}

// writeUserKey writes a new unencrypted ed25519 private key in OpenSSH
// format and returns its public key.
func writeUserKey(t *testing.T, path string) ssh.PublicKey {
	t.Helper()
	priv, signer := newEd25519Signer(t)
	block, err := ssh.MarshalPrivateKey(priv, "test")
	if err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, pem.EncodeToMemory(block), 0o600); err != nil {
		t.Fatal(err)
	}
	return signer.PublicKey()
}

// testPassphrase protects the key from writeEncryptedKey.
const testPassphrase = "correct horse battery staple"

// encryptedKey is generated once: bcrypt_pbkdf takes seconds under -race.
var encryptedKey = sync.OnceValues(func() ([]byte, ssh.PublicKey) {
	_, priv, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		panic(err)
	}
	block, err := ssh.MarshalPrivateKeyWithPassphrase(priv, "test", []byte(testPassphrase))
	if err != nil {
		panic(err)
	}
	signer, err := ssh.NewSignerFromKey(priv)
	if err != nil {
		panic(err)
	}
	return pem.EncodeToMemory(block), signer.PublicKey()
})

// writeEncryptedKey writes an ed25519 key encrypted with testPassphrase.
func writeEncryptedKey(t *testing.T, path string) ssh.PublicKey {
	t.Helper()
	data, pub := encryptedKey()
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, data, 0o600); err != nil {
		t.Fatal(err)
	}
	return pub
}

// knownHostsLine returns a known_hosts line for addr ("host:port").
func knownHostsLine(addr string, key ssh.PublicKey) string {
	return knownhosts.Line([]string{knownhosts.Normalize(addr)}, key)
}

func writeFile(t *testing.T, path string, lines ...string) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte(strings.Join(lines, "\n")+"\n"), 0o600); err != nil {
		t.Fatal(err)
	}
}

// testServer is an in-process SSH server on 127.0.0.1. It accepts one user
// key, runs "echo" in sessions and, when forward is set, opens direct-tcpip
// channels (acting as a jump host).
type testServer struct {
	t        *testing.T
	ln       net.Listener
	addr     string
	port     int
	hostKeys []ssh.Signer
	config   *ssh.ServerConfig

	forward     bool   // accept direct-tcpip
	forwardAddr string // optional in-process target, including tests of port 22
	dropGlobal  bool   // never answer global requests

	closed chan struct{} // one value per finished connection

	mu       sync.Mutex
	conns    []net.Conn
	users    []string // users that authenticated
	forwards int      // direct-tcpip channels opened
}

func newTestServer(t *testing.T, userKey ssh.PublicKey, hostKeys ...ssh.Signer) *testServer {
	t.Helper()
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	s := &testServer{
		t:        t,
		ln:       ln,
		addr:     ln.Addr().String(),
		port:     ln.Addr().(*net.TCPAddr).Port,
		hostKeys: hostKeys,
		closed:   make(chan struct{}, 64),
	}
	s.config = &ssh.ServerConfig{
		PublicKeyCallback: func(meta ssh.ConnMetadata, key ssh.PublicKey) (*ssh.Permissions, error) {
			if userKey != nil && bytes.Equal(key.Marshal(), userKey.Marshal()) {
				s.mu.Lock()
				s.users = append(s.users, meta.User())
				s.mu.Unlock()
				return &ssh.Permissions{}, nil
			}
			return nil, errors.New("key not authorized")
		},
	}
	for _, k := range hostKeys {
		s.config.AddHostKey(k)
	}
	t.Cleanup(s.close)
	return s
}

func (s *testServer) start() *testServer {
	go s.serve()
	return s
}

func (s *testServer) serve() {
	for {
		c, err := s.ln.Accept()
		if err != nil {
			return
		}
		s.mu.Lock()
		s.conns = append(s.conns, c)
		s.mu.Unlock()
		go s.handle(c)
	}
}

// close stops the listener and drops every connection.
func (s *testServer) close() {
	s.ln.Close()
	s.dropConns()
}

func (s *testServer) dropConns() {
	s.mu.Lock()
	defer s.mu.Unlock()
	for _, c := range s.conns {
		c.Close()
	}
	s.conns = nil
}

func (s *testServer) authenticatedUsers() []string {
	s.mu.Lock()
	defer s.mu.Unlock()
	return append([]string(nil), s.users...)
}

func (s *testServer) forwardCount() int {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.forwards
}

// waitClosed waits until n connections have finished.
func (s *testServer) waitClosed(t *testing.T, n int) {
	t.Helper()
	for i := 0; i < n; i++ {
		select {
		case <-s.closed:
		case <-time.After(5 * time.Second):
			t.Fatalf("server %s: connection %d of %d still open", s.addr, i+1, n)
		}
	}
}

func (s *testServer) handle(c net.Conn) {
	defer func() {
		c.Close()
		s.closed <- struct{}{}
	}()
	sc, chans, reqs, err := ssh.NewServerConn(c, s.config)
	if err != nil {
		return
	}
	defer sc.Close()
	go func() {
		for r := range reqs {
			if s.dropGlobal {
				continue
			}
			if r.WantReply {
				r.Reply(r.Type == keepAliveRequest, nil)
			}
		}
	}()
	for nc := range chans {
		switch {
		case nc.ChannelType() == "session":
			go s.session(nc)
		case nc.ChannelType() == "direct-tcpip" && s.forward:
			go s.directTCPIP(nc)
		default:
			nc.Reject(ssh.UnknownChannelType, "unsupported")
		}
	}
}

// session supports "exec echo ...".
func (s *testServer) session(nc ssh.NewChannel) {
	ch, reqs, err := nc.Accept()
	if err != nil {
		return
	}
	defer ch.Close()
	for r := range reqs {
		if r.Type != "exec" {
			r.Reply(false, nil)
			continue
		}
		var exec struct{ Command string }
		if err := ssh.Unmarshal(r.Payload, &exec); err != nil {
			r.Reply(false, nil)
			continue
		}
		arg, ok := strings.CutPrefix(exec.Command, "echo ")
		r.Reply(ok, nil)
		if !ok {
			continue
		}
		fmt.Fprintln(ch, arg)
		ch.SendRequest("exit-status", false, ssh.Marshal(struct{ Status uint32 }{0}))
		return
	}
}

func (s *testServer) directTCPIP(nc ssh.NewChannel) {
	var p struct {
		Host     string
		Port     uint32
		OrigHost string
		OrigPort uint32
	}
	if err := ssh.Unmarshal(nc.ExtraData(), &p); err != nil {
		nc.Reject(ssh.ConnectionFailed, "bad payload")
		return
	}
	addr := net.JoinHostPort(p.Host, strconv.Itoa(int(p.Port)))
	if s.forwardAddr != "" {
		addr = s.forwardAddr
	}
	target, err := net.Dial("tcp", addr)
	if err != nil {
		nc.Reject(ssh.ConnectionFailed, err.Error())
		return
	}
	ch, reqs, err := nc.Accept()
	if err != nil {
		target.Close()
		return
	}
	s.mu.Lock()
	s.forwards++
	s.mu.Unlock()
	go ssh.DiscardRequests(reqs)
	done := make(chan struct{}, 2)
	go func() {
		io.Copy(target, ch)
		target.(*net.TCPConn).CloseWrite()
		done <- struct{}{}
	}()
	go func() {
		io.Copy(ch, target)
		ch.CloseWrite()
		done <- struct{}{}
	}()
	<-done
	<-done
	ch.Close()
	target.Close()
}

// stallListener accepts TCP connections and never says anything.
func stallListener(t *testing.T) string {
	t.Helper()
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	var mu sync.Mutex
	var conns []net.Conn
	go func() {
		for {
			c, err := ln.Accept()
			if err != nil {
				return
			}
			mu.Lock()
			conns = append(conns, c)
			mu.Unlock()
		}
	}()
	t.Cleanup(func() {
		ln.Close()
		mu.Lock()
		defer mu.Unlock()
		for _, c := range conns {
			c.Close()
		}
	})
	return ln.Addr().String()
}

// runEcho runs "echo <arg>" on the client and checks the output.
func runEcho(t *testing.T, client *ssh.Client, arg string) {
	t.Helper()
	sess, err := client.NewSession()
	if err != nil {
		t.Fatalf("NewSession: %v", err)
	}
	defer sess.Close()
	out, err := sess.Output("echo " + arg)
	if err != nil {
		t.Fatalf("exec echo: %v", err)
	}
	if got := string(out); got != arg+"\n" {
		t.Fatalf("echo output = %q, want %q", got, arg+"\n")
	}
}

// newHostCertSigner certifies host's public key with ca as a host
// certificate for 127.0.0.1 that never expires, after edit (if any) has
// changed it, and returns a signer presenting the certificate.
func newHostCertSigner(t *testing.T, ca, host ssh.Signer, edit func(*ssh.Certificate)) ssh.Signer {
	t.Helper()
	cert := &ssh.Certificate{
		Key:             host.PublicKey(),
		CertType:        ssh.HostCert,
		KeyId:           "test host",
		ValidPrincipals: []string{"127.0.0.1"},
		ValidBefore:     ssh.CertTimeInfinity,
	}
	if edit != nil {
		edit(cert)
	}
	if err := cert.SignCert(rand.Reader, ca); err != nil {
		t.Fatal(err)
	}
	signer, err := ssh.NewCertSigner(cert, host)
	if err != nil {
		t.Fatal(err)
	}
	return signer
}

// caLine returns an @cert-authority known_hosts line for addr.
func caLine(addr string, ca ssh.PublicKey) string {
	return "@cert-authority " + knownHostsLine(addr, ca)
}

// revokedLine returns a known_hosts line revoking key.
func revokedLine(key ssh.PublicKey) string {
	return "@revoked " + knownhosts.Line([]string{"*"}, key)
}
