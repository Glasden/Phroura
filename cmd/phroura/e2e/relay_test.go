package e2e

import (
	"fmt"
	"net"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"phroura/internal/sshx"
)

// relay stands between the terminal and the test host on this machine, for
// the scenarios to drop the connection, keep it down as long as they like
// and bring it back, without touching the server.
type relay struct {
	t      *testing.T
	target string
	addr   string
	silent atomic.Bool

	mu    sync.Mutex
	ln    net.Listener
	conns map[net.Conn]struct{}
}

// throughRelay starts a relay to the test host and points the terminal's
// ssh config at it. extra are more lines of the host's block.
func (r *rig) throughRelay(extra ...string) *relay {
	r.t.Helper()
	cfg, err := sshx.LoadConfig(*sshConfig)
	if err != nil {
		r.t.Fatal(err)
	}
	hc, err := cfg.Target(*testHost)
	if err != nil {
		r.t.Fatal(err)
	}
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		r.t.Fatal(err)
	}
	rl := &relay{
		t:      r.t,
		target: net.JoinHostPort(hc.HostName, strconv.Itoa(hc.Port)),
		addr:   ln.Addr().String(),
		ln:     ln,
		conns:  map[net.Conn]struct{}{},
	}
	r.t.Cleanup(rl.close)
	go rl.accept(ln)

	alias := hc.HostKeyAlias
	if alias == "" {
		alias = hc.HostName
	}
	lines := []string{
		"Host " + *testHost,
		"    HostName 127.0.0.1",
		"    Port " + strconv.Itoa(ln.Addr().(*net.TCPAddr).Port),
		"    HostKeyAlias " + alias,
		"    User " + hc.User,
		"    IdentitiesOnly yes",
	}
	for _, f := range hc.IdentityFiles {
		lines = append(lines, fmt.Sprintf("    IdentityFile %q", filepath.ToSlash(f)))
	}
	for _, f := range hc.UserKnownHostsFiles {
		lines = append(lines, fmt.Sprintf("    UserKnownHostsFile %q", filepath.ToSlash(f)))
	}
	for _, l := range extra {
		lines = append(lines, "    "+l)
	}
	r.config = filepath.Join(r.dir, "ssh_config")
	if err := os.WriteFile(r.config, []byte(strings.Join(lines, "\n")+"\n"), 0o600); err != nil {
		r.t.Fatal(err)
	}
	return rl
}

func (rl *relay) accept(ln net.Listener) {
	for {
		c, err := ln.Accept()
		if err != nil {
			return
		}
		go rl.carry(c)
	}
}

// carry connects c to the test host and passes bytes both ways until either
// side ends.
func (rl *relay) carry(c net.Conn) {
	up, err := net.DialTimeout("tcp", rl.target, waitLong)
	if err != nil {
		rl.t.Logf("relay: reaching the test host: %v", err)
		c.Close()
		return
	}
	rl.mu.Lock()
	if rl.conns == nil {
		rl.mu.Unlock()
		c.Close()
		up.Close()
		return
	}
	rl.conns[c], rl.conns[up] = struct{}{}, struct{}{}
	rl.mu.Unlock()
	var wg sync.WaitGroup
	wg.Add(2)
	go func() { defer wg.Done(); rl.pump(up, c) }()
	go func() { defer wg.Done(); rl.pump(c, up) }()
	wg.Wait()
	rl.mu.Lock()
	if rl.conns != nil {
		delete(rl.conns, c)
		delete(rl.conns, up)
	}
	rl.mu.Unlock()
}

// pump copies src to dst, dropping what comes while the relay is silent.
func (rl *relay) pump(dst, src net.Conn) {
	defer dst.Close()
	defer src.Close()
	buf := make([]byte, 32<<10)
	for {
		n, err := src.Read(buf)
		if n > 0 && !rl.silent.Load() {
			if _, werr := dst.Write(buf[:n]); werr != nil {
				return
			}
		}
		if err != nil {
			return
		}
	}
}

// stopListening makes dials fail. With mu held.
func (rl *relay) stopListening() {
	if rl.ln != nil {
		rl.ln.Close()
		rl.ln = nil
	}
}

// cut ends the connection, as the server going away does: the terminal sees
// it end at once, and dials are refused until restore.
func (rl *relay) cut() {
	rl.mu.Lock()
	defer rl.mu.Unlock()
	rl.stopListening()
	for c := range rl.conns {
		c.Close()
	}
}

// silence stops the connection's bytes and leaves it open, as a sleeping
// laptop or a changed network does: only the keepalive finds out. Dials are
// refused until restore.
func (rl *relay) silence() {
	rl.silent.Store(true)
	rl.mu.Lock()
	defer rl.mu.Unlock()
	rl.stopListening()
}

// restore brings the relay back on its address, for the terminal's next
// dial. What silence left open ends: it would never carry a byte again.
func (rl *relay) restore() {
	rl.t.Helper()
	rl.mu.Lock()
	defer rl.mu.Unlock()
	for c := range rl.conns {
		c.Close()
	}
	rl.silent.Store(false)
	var err error
	for range 40 {
		var ln net.Listener
		if ln, err = net.Listen("tcp", rl.addr); err == nil {
			rl.ln = ln
			go rl.accept(ln)
			return
		}
		time.Sleep(250 * time.Millisecond)
	}
	rl.t.Fatalf("listening on %s again: %v", rl.addr, err)
}

func (rl *relay) close() {
	rl.cut()
	rl.mu.Lock()
	rl.conns = nil
	rl.mu.Unlock()
}
