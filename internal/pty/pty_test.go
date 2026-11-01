package pty

import (
	"crypto/ed25519"
	"crypto/rand"
	"fmt"
	"io"
	"net"
	"sync"
	"testing"
	"time"

	"golang.org/x/crypto/ssh"
)

type terminalSize struct{ Cols, Rows, Width, Height uint32 }
type ptyRequest struct {
	Term string
	terminalSize
	Modes string
}

// A real SSH transport with a small session server makes the TERM, dimensions,
// resize messages and exit status observable without a system sshd or tmux.
func testSSH(t *testing.T, reject string) (*ssh.Client, <-chan ptyRequest, <-chan terminalSize) {
	t.Helper()
	_, key, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	signer, err := ssh.NewSignerFromKey(key)
	if err != nil {
		t.Fatal(err)
	}
	cfg := &ssh.ServerConfig{NoClientAuth: true}
	cfg.AddHostKey(signer)
	l, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	opened, resized := make(chan ptyRequest, 4), make(chan terminalSize, 4)
	var wg sync.WaitGroup
	wg.Add(1)
	go func() {
		defer wg.Done()
		raw, err := l.Accept()
		if err != nil {
			return
		}
		conn, chans, reqs, err := ssh.NewServerConn(raw, cfg)
		if err != nil {
			raw.Close()
			return
		}
		defer conn.Close()
		go ssh.DiscardRequests(reqs)
		for nc := range chans {
			if reject == "session" {
				nc.Reject(ssh.Prohibited, "test rejection")
				continue
			}
			ch, requests, err := nc.Accept()
			if err != nil {
				continue
			}
			wg.Add(1)
			go func() {
				defer wg.Done()
				defer ch.Close()
				for req := range requests {
					switch req.Type {
					case "pty-req":
						var p struct {
							Term                      string
							Cols, Rows, Width, Height uint32
							Modes                     string
						}
						if err := ssh.Unmarshal(req.Payload, &p); err != nil {
							req.Reply(false, nil)
							continue
						}
						opened <- ptyRequest{p.Term, terminalSize{p.Cols, p.Rows, p.Width, p.Height}, p.Modes}
						req.Reply(reject != "pty", nil)
					case "window-change":
						var size terminalSize
						if ssh.Unmarshal(req.Payload, &size) == nil {
							resized <- size
						}
					case "exec":
						if reject == "exec" {
							req.Reply(false, nil)
							continue
						}
						var cmd struct{ Command string }
						ssh.Unmarshal(req.Payload, &cmd)
						req.Reply(true, nil)
						if cmd.Command == "exit" {
							io.WriteString(ch, "done")
							ch.SendRequest("exit-status", false, ssh.Marshal(struct{ Status uint32 }{0}))
							return
						}
						wg.Add(1)
						go func() { defer wg.Done(); io.Copy(ch, ch) }()
					default:
						req.Reply(false, nil)
					}
				}
			}()
		}
	}()
	client, err := ssh.Dial("tcp", l.Addr().String(), &ssh.ClientConfig{User: "test", HostKeyCallback: ssh.FixedHostKey(signer.PublicKey()), Timeout: time.Second})
	if err != nil {
		l.Close()
		t.Fatal(err)
	}
	t.Cleanup(func() { client.Close(); l.Close(); wg.Wait() })
	return client, opened, resized
}

func TestOpenAndWait(t *testing.T) {
	for _, size := range []struct{ cols, rows int }{{0, 0}, {-1, 50}, {100, 30}} {
		t.Run(fmt.Sprintf("%dx%d", size.cols, size.rows), func(t *testing.T) {
			client, opened, _ := testSSH(t, "")
			p, err := Open(client, "exit", size.cols, size.rows)
			if err != nil {
				t.Fatal(err)
			}
			defer p.Close()
			req := <-opened
			cols, rows := size.cols, size.rows
			if cols <= 0 || rows <= 0 {
				cols, rows = 80, 24
			}
			if req.Term != "xterm-256color" || int(req.Cols) != cols || int(req.Rows) != rows {
				t.Fatalf("PTY request: %+v", req)
			}
			out, err := io.ReadAll(p)
			if err != nil || string(out) != "done" {
				t.Fatalf("Read: %q, %v", out, err)
			}
			var wg sync.WaitGroup
			for range 10 {
				wg.Add(1)
				go func() {
					defer wg.Done()
					if err := p.Wait(); err != nil {
						t.Errorf("Wait: %v", err)
					}
				}()
			}
			wg.Wait()
			first, second := p.Close(), p.Close()
			if first != second {
				t.Error("Close changed its result")
			}
		})
	}
}

func TestWriteResizeClose(t *testing.T) {
	client, opened, resized := testSSH(t, "")
	p, err := Open(client, "interactive", 80, 24)
	if err != nil {
		t.Fatal(err)
	}
	defer p.Close()
	<-opened
	if _, err := p.Write([]byte("typed")); err != nil {
		t.Fatal(err)
	}
	got := make([]byte, 5)
	if _, err := io.ReadFull(p, got); err != nil || string(got) != "typed" {
		t.Fatalf("echo: %q, %v", got, err)
	}
	if err := p.Resize(120, 40); err != nil {
		t.Fatal(err)
	}
	select {
	case size := <-resized:
		if size.Cols != 120 || size.Rows != 40 {
			t.Fatalf("Resize: %+v", size)
		}
	case <-time.After(time.Second):
		t.Fatal("no resize request")
	}
	for _, size := range []terminalSize{{Cols: 120, Rows: 40}, {Cols: 0, Rows: 0}} {
		if err := p.Resize(int(size.Cols), int(size.Rows)); err != nil {
			t.Fatal(err)
		}
	}
	// A later resize is a barrier: ignored sizes must not precede it.
	if err := p.Resize(100, 30); err != nil {
		t.Fatal(err)
	}
	select {
	case size := <-resized:
		if size.Cols != 100 || size.Rows != 30 {
			t.Fatalf("unexpected resize before barrier: %+v", size)
		}
	case <-time.After(time.Second):
		t.Fatal("no resize request at barrier")
	}
	var wg sync.WaitGroup
	for range 10 {
		wg.Add(1)
		go func() { defer wg.Done(); p.Close() }()
	}
	wg.Wait()
}

func TestOpenFailures(t *testing.T) {
	for _, reject := range []string{"session", "pty", "exec"} {
		t.Run(reject, func(t *testing.T) {
			client, _, _ := testSSH(t, reject)
			if p, err := Open(client, "exit", 80, 24); err == nil {
				p.Close()
				t.Fatal("Open succeeded")
			}
		})
	}
}
