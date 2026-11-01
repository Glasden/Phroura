package sshx

import (
	"context"
	"crypto/x509"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
	"sync"

	"golang.org/x/crypto/ssh"
)

// TriedIdentity is a key file that could not be used, and why. Reason never
// contains key material.
type TriedIdentity struct {
	File   string
	Reason string
}

// NoIdentityError reports that none of the key files yielded a usable key.
type NoIdentityError struct {
	// Target is "user@host:port".
	Target string
	// Tried lists the files in the order they were tried.
	Tried []TriedIdentity
}

func (e *NoIdentityError) Error() string {
	parts := make([]string, len(e.Tried))
	for i, t := range e.Tried {
		parts[i] = t.File + " (" + t.Reason + ")"
	}
	tried := strings.Join(parts, ", ")
	if tried == "" {
		tried = "no files (IdentityFile none)"
	}
	return fmt.Sprintf("ssh: no usable private key for %s; tried %s. "+
		"Set IdentityFile in ~/.ssh/config or create a key with ssh-keygen", e.Target, tried)
}

// Reasons reported in TriedIdentity.
const (
	reasonNotFound       = "not found"
	reasonUnreadable     = "unreadable"
	reasonInvalid        = "not a supported private key"
	reasonEncrypted      = "encrypted, and no passphrase prompt is available"
	reasonNoPassphrase   = "encrypted, no passphrase given"
	reasonBadPassphrase  = "incorrect passphrase"
	reasonInvalidDecrypt = "cannot decrypt"
)

// defaultIdentityFiles are tried when no IdentityFile is configured.
func defaultIdentityFiles(home string) []string {
	return []string{
		filepath.Join(home, ".ssh", "id_ed25519"),
		filepath.Join(home, ".ssh", "id_ecdsa"),
		filepath.Join(home, ".ssh", "id_rsa"),
	}
}

// identities loads the signers of one hop on first use, during the
// handshake, so that no passphrase is asked for when the host key check
// fails.
type identities struct {
	ctx        context.Context
	target     string
	files      []string
	passphrase func(file string) ([]byte, error)
	// pause and resume suspend the handshake timeout while keys are loaded:
	// the user may be typing a passphrase, and decrypting a key is slow.
	pause, resume func()

	once    sync.Once
	started bool
	signers []ssh.Signer
	used    []string // files of signers, parallel to signers
	err     error
}

// callback is the ssh.PublicKeysCallback.
func (l *identities) callback() ([]ssh.Signer, error) {
	l.once.Do(l.load)
	return l.signers, l.err
}

// authStarted reports whether the server got as far as authentication.
// Only valid after the handshake returned.
func (l *identities) authStarted() bool { return l.started }

func (l *identities) load() {
	l.started = true
	l.pause()
	defer l.resume()
	var tried []TriedIdentity
	for _, f := range l.files {
		if strings.EqualFold(f, "none") {
			continue
		}
		signer, reason := l.loadFile(f)
		if err := l.ctx.Err(); err != nil {
			l.err = err
			return
		}
		if signer == nil {
			tried = append(tried, TriedIdentity{File: f, Reason: reason})
			continue
		}
		l.signers = append(l.signers, signer)
		l.used = append(l.used, f)
	}
	if len(l.signers) == 0 {
		l.err = &NoIdentityError{Target: l.target, Tried: tried}
	}
}

// loadFile returns the signer of one key file, or nil and the reason it is
// unusable. Errors from the key parser are not passed on: they could quote
// parts of the file.
func (l *identities) loadFile(file string) (ssh.Signer, string) {
	data, err := os.ReadFile(file)
	if err != nil {
		if errors.Is(err, fs.ErrNotExist) {
			return nil, reasonNotFound
		}
		return nil, reasonUnreadable
	}
	defer clear(data)
	signer, err := ssh.ParsePrivateKey(data)
	if err == nil {
		return signer, ""
	}
	var missing *ssh.PassphraseMissingError
	if !errors.As(err, &missing) {
		return nil, reasonInvalid
	}
	if l.passphrase == nil {
		return nil, reasonEncrypted
	}
	pass, err := l.askPassphrase(file)
	if err != nil || len(pass) == 0 {
		return nil, reasonNoPassphrase
	}
	defer clear(pass)
	signer, err = ssh.ParsePrivateKeyWithPassphrase(data, pass)
	if errors.Is(err, x509.IncorrectPasswordError) {
		return nil, reasonBadPassphrase
	}
	if err != nil {
		return nil, reasonInvalidDecrypt
	}
	return signer, ""
}

// askPassphrase calls the Passphrase callback and gives up when ctx is done
// (the callback's answer is then discarded).
func (l *identities) askPassphrase(file string) ([]byte, error) {
	type answer struct {
		pass []byte
		err  error
	}
	ch := make(chan answer, 1)
	go func() {
		p, err := l.passphrase(file)
		ch <- answer{p, err}
	}()
	select {
	case a := <-ch:
		return a.pass, a.err
	case <-l.ctx.Done():
		go func() { clear((<-ch).pass) }()
		return nil, l.ctx.Err()
	}
}
