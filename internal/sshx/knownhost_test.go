package sshx

import (
	"bytes"
	"errors"
	"fmt"
	"net"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"golang.org/x/crypto/ssh"
	"golang.org/x/crypto/ssh/knownhosts"
)

func TestAddKnownHostNames(t *testing.T) {
	_, key := newEd25519Signer(t)
	for _, tc := range []struct{ addr, host string }{
		{"example.test:22", "example.test"},
		{"example.test:2200", "[example.test]:2200"},
		{"alias.test:22", "alias.test"},
		{"[::1]:2200", "[::1]:2200"},
	} {
		t.Run(tc.addr, func(t *testing.T) {
			file := filepath.Join(t.TempDir(), "new", ".ssh", "known_hosts")
			check, err := newHostKeyCheck(tc.addr, []string{file})
			if err != nil {
				t.Fatal(err)
			}
			err = check.callback(tc.addr, &net.TCPAddr{}, key.PublicKey())
			var unknown *UnknownHostError
			if !errors.As(err, &unknown) || unknown.Host != tc.host || unknown.File != file || !bytes.Equal(unknown.Key.Marshal(), key.PublicKey().Marshal()) {
				t.Fatalf("unknown=%v", err)
			}
			if err := AddKnownHost(unknown); err != nil {
				t.Fatal(err)
			}
			data, err := os.ReadFile(file)
			if err != nil {
				t.Fatal(err)
			}
			want := knownhosts.Line([]string{tc.host}, key.PublicKey()) + "\n"
			if string(data) != want {
				t.Errorf("known_hosts does not match OpenSSH line")
			}
			check, err = newHostKeyCheck(tc.addr, []string{file})
			if err != nil {
				t.Fatal(err)
			}
			if err := check.callback(tc.addr, &net.TCPAddr{}, key.PublicKey()); err != nil {
				t.Fatal(err)
			}
			info, err := os.Stat(file)
			if err != nil {
				t.Fatal(err)
			}
			if testUnixPermissions && info.Mode().Perm()&0o077 != 0 {
				t.Error("new known_hosts has group/other permissions")
			}
			info, err = os.Stat(filepath.Dir(file))
			if err != nil {
				t.Fatal(err)
			}
			if testUnixPermissions && info.Mode().Perm()&0o077 != 0 {
				t.Error("new directory has group/other permissions")
			}
		})
	}
}

func TestAddKnownHostPreservesBytes(t *testing.T) {
	_, key := newEd25519Signer(t)
	for _, original := range []string{"", "# existing UTF-8 comment 中文", "# existing\r\n", "# existing\n"} {
		t.Run(fmt.Sprintf("bytes=%d", len(original)), func(t *testing.T) {
			file := filepath.Join(t.TempDir(), "known_hosts")
			if err := os.WriteFile(file, []byte(original), 0o640); err != nil {
				t.Fatal(err)
			}
			e := &UnknownHostError{Host: "new.test", Key: key.PublicKey(), File: file}
			if err := AddKnownHost(e); err != nil {
				t.Fatal(err)
			}
			data, err := os.ReadFile(file)
			if err != nil {
				t.Fatal(err)
			}
			prefix := original
			if prefix != "" && !strings.HasSuffix(prefix, "\n") {
				prefix += "\n"
			}
			if string(data) != prefix+knownhosts.Line([]string{e.Host}, e.Key)+"\n" {
				t.Error("append changed existing content or newline format")
			}
		})
	}
}

func TestAddKnownHostRejectsIncomplete(t *testing.T) {
	_, key := newEd25519Signer(t)
	file := filepath.Join(t.TempDir(), "missing", "known_hosts")
	for _, e := range []*UnknownHostError{nil, {Host: "test", File: file}, {Host: "test", Key: key.PublicKey()}, {File: file, Key: key.PublicKey()}} {
		if err := AddKnownHost(e); err == nil {
			t.Fatal("incomplete error was accepted")
		}
		if _, err := os.Stat(filepath.Dir(file)); !errors.Is(err, os.ErrNotExist) {
			t.Fatal("invalid input created directory")
		}
	}
	if err := os.MkdirAll(filepath.Dir(file), 0o700); err != nil {
		t.Fatal(err)
	}
	original := []byte("# preserve sentinel\n")
	if err := os.WriteFile(file, original, 0o600); err != nil {
		t.Fatal(err)
	}
	for _, e := range []*UnknownHostError{{Host: "test", File: file}, {File: file, Key: key.PublicKey()}} {
		if err := AddKnownHost(e); err == nil {
			t.Fatal("incomplete error was accepted")
		}
		got, err := os.ReadFile(file)
		if err != nil {
			t.Fatal(err)
		}
		if !bytes.Equal(got, original) {
			t.Fatal("rejected write altered existing file")
		}
	}
}

func TestDialAfterAddKnownHost(t *testing.T) {
	for _, mode := range []string{"port", "port22", "alias", "jump", "certificate", "default file"} {
		t.Run(mode, func(t *testing.T) {
			f := newFixture(t)
			_, host := newEd25519Signer(t)
			serve := host
			if mode == "certificate" {
				_, ca := newEd25519Signer(t)
				serve = newHostCertSigner(t, ca, host, nil)
			}
			srv := newTestServer(t, f.userKey, serve).start()
			hc := HostConfig{HostName: "127.0.0.1", Alias: "srv", User: "alice", Port: srv.port, IdentityFiles: []string{f.keyPath}, UserKnownHostsFiles: []string{f.khPath}}
			if mode == "alias" {
				hc.HostKeyAlias = "key.test"
			}
			cfg := &Config{home: f.home}
			wantFile := f.khPath
			if mode == "default file" {
				hc.UserKnownHostsFiles = nil
				wantFile = defaultKnownHostsFiles(f.home)[0]
			}
			if mode == "jump" {
				_, jumpHost := newEd25519Signer(t)
				jump := newTestServer(t, f.userKey, jumpHost)
				jump.forward = true
				jump.start()
				writeFile(t, f.khPath, knownHostsLine(srv.addr, host.PublicKey()))
				cfg = f.parse(t, f.hostBlock("jump", jump, "HostKeyAlias jump.key"))
				hc.ProxyJump = "jump"
			}
			if mode == "port22" {
				// The jump fixture redirects port 22 to our ephemeral server;
				// no connection is made to the development machine's sshd.
				_, jumpHost := newEd25519Signer(t)
				jump := newTestServer(t, f.userKey, jumpHost)
				jump.forward, jump.forwardAddr = true, srv.addr
				jump.start()
				writeFile(t, f.khPath, knownHostsLine(jump.addr, jumpHost.PublicKey()))
				cfg = f.parse(t, f.hostBlock("jump", jump))
				hc.ProxyJump, hc.Port = "jump", 22
			}
			_, err := Dial(testCtx(t), cfg, hc, DialOptions{KeepAlive: -1})
			var unknown *UnknownHostError
			if !errors.As(err, &unknown) || unknown.File != wantFile {
				t.Fatalf("error=%v, want writable unknown host", err)
			}
			if mode == "alias" && (unknown.Host != "key.test" || unknown.SSHAlias != "srv") {
				t.Fatal("alias metadata lost")
			}
			if mode == "jump" && (unknown.Host != "jump.key" || unknown.SSHAlias != "jump" || unknown.Jump != "jump") {
				t.Fatal("jump metadata lost")
			}
			if mode != "jump" && unknown.Jump != "" {
				t.Fatalf("destination's key named jump host %q", unknown.Jump)
			}
			if unknown.Strict {
				t.Fatal("Strict without StrictHostKeyChecking yes")
			}
			if mode == "certificate" && !bytes.Equal(unknown.Key.Marshal(), host.PublicKey().Marshal()) {
				t.Fatal("unknown error held certificate instead of certified key")
			}
			if err := AddKnownHost(unknown); err != nil {
				t.Fatal(err)
			}
			client, err := Dial(testCtx(t), cfg, hc, DialOptions{KeepAlive: -1})
			if err != nil {
				t.Fatal(err)
			}
			runEcho(t, client, "trusted")
			client.Close()
			if mode != "jump" && mode != "port22" {
				_, wrong := newEd25519Signer(t)
				writeFile(t, wantFile, knownhosts.Line([]string{unknown.Host}, wrong.PublicKey()))
				_, err = Dial(testCtx(t), cfg, hc, DialOptions{KeepAlive: -1})
				var mismatch *HostKeyMismatchError
				if !errors.As(err, &mismatch) || Retryable(err) {
					t.Fatalf("changed key error=%v", err)
				}
			}
		})
	}
}

func TestUnknownHostWithoutWriteTarget(t *testing.T) {
	f := newFixture(t)
	_, host := newEd25519Signer(t)
	srv := newTestServer(t, f.userKey, host).start()
	hc := HostConfig{HostName: "127.0.0.1", Port: srv.port, UserKnownHostsFiles: []string{"none"}, IdentityFiles: []string{f.keyPath}}
	_, err := Dial(testCtx(t), nil, hc, DialOptions{})
	var unknown *UnknownHostError
	if !errors.As(err, &unknown) || unknown.File != "" || unknown.Key == nil {
		t.Fatalf("error=%v", err)
	}
	if err := AddKnownHost(unknown); err == nil {
		t.Fatal("none allowed write")
	}
	for value, want := range map[string]bool{"yes": true, "Yes": true, "accept-new": false, "no": false, "ask": false} {
		strict := hc
		strict.UserKnownHostsFiles, strict.StrictHostKeyChecking = []string{f.khPath}, value
		_, err = Dial(testCtx(t), nil, strict, DialOptions{})
		if !errors.As(err, &unknown) || unknown.Strict != want {
			t.Fatalf("StrictHostKeyChecking %s: error=%v", value, err)
		}
	}
	custom := &UnknownHostError{Host: "custom", File: f.khPath, Key: host.PublicKey()}
	_, err = Dial(testCtx(t), nil, hc, DialOptions{HostKeyCallback: func(string, net.Addr, ssh.PublicKey) error { return custom }})
	if !errors.As(err, &unknown) || unknown.File != "" || custom.File != f.khPath {
		t.Fatalf("custom callback error=%v", err)
	}
}
