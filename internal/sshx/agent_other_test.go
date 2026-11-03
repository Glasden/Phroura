//go:build !windows

package sshx

import (
	"context"
	"os"
	"path/filepath"
	"syscall"
	"testing"
	"time"

	"golang.org/x/crypto/ssh"
	"golang.org/x/crypto/ssh/agent"
)

const testUnixPermissions = true

func TestAgentDoesNotReadPrivateFilesOnSuccess(t *testing.T) {
	priv, signer := newEd25519Signer(t)
	keyring := agent.NewKeyring()
	if err := keyring.Add(agent.AddedKey{PrivateKey: priv}); err != nil {
		t.Fatal(err)
	}
	path, closed, _ := serveTestAgent(t, keyring)
	file := filepath.Join(t.TempDir(), "blocked-identity")
	if err := syscall.Mkfifo(file, 0o600); err != nil {
		t.Fatal(err)
	}
	_, host := newEd25519Signer(t)
	srv := newTestServer(t, signer.PublicKey(), host).start()
	ctx, cancel := context.WithCancel(testCtx(t))
	defer cancel()
	done := make(chan error, 1)
	go func() {
		client, err := Dial(ctx, nil, HostConfig{HostName: "127.0.0.1", Port: srv.port, IdentityFiles: []string{file}, IdentityAgent: path}, DialOptions{HostKeyCallback: ssh.InsecureIgnoreHostKey(), KeepAlive: -1})
		if client != nil {
			client.Close()
		}
		done <- err
	}()
	select {
	case err := <-done:
		if err != nil {
			t.Fatal(err)
		}
		expectAgentClosed(t, closed)
	case <-time.After(2 * time.Second):
		cancel()
		// Release a mistaken ReadFile before failing the test.
		if writer, err := os.OpenFile(file, os.O_WRONLY|syscall.O_NONBLOCK, 0); err == nil {
			writer.Close()
		}
		t.Fatal("agent authentication read a private identity file")
	}
}
