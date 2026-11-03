package sshx

import (
	"context"
	"crypto/sha256"
	"crypto/x509"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"slices"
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

// NoIdentityError reports that neither the agent nor the files yielded a usable key.
type NoIdentityError struct {
	// Target is "user@host:port".
	Target string
	// Tried lists the agent (when unavailable) and files in attempt order.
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
	passphrase func(PassphraseRequest) ([]byte, error)
	keys       *KeyCache
	// pause and resume suspend the handshake timeout while keys are loaded:
	// the user may be typing a passphrase, and decrypting a key is slow.
	pause, resume func()

	agentPath      string
	identitiesOnly bool
	agent          *agentConnection
	authStep       int
	remainingAgent []ssh.Signer
	agentKeys      map[string]bool
	triedAgent     []TriedIdentity

	once     sync.Once
	signers  []ssh.Signer
	used     []string // offered agent identities and files
	err      error
	unlocked bool // a passphrase unlocked a key into the KeyCache
}

// nextAuth follows OpenSSH's order: agent keys selected by identity files,
// the files themselves, then any remaining agent keys. Separate methods let
// file signers take over after an agent signing failure.
func (l *identities) nextAuth(state *ssh.ClientAuthContext) (ssh.AuthMethod, error) {
	if err := l.ctx.Err(); err != nil {
		return nil, err
	}
	if l.err != nil {
		return nil, l.err
	}
	if !slices.Contains(state.AllowedMethods, "publickey") {
		return nil, nil
	}
	for l.authStep < 3 {
		step := l.authStep
		l.authStep++
		var signers []ssh.Signer
		var err error
		switch step {
		case 0:
			signers, err = l.loadAgent()
		case 1:
			signers, err = l.callback()
		case 2:
			signers = l.remainingAgent
		}
		if err != nil {
			return nil, err
		}
		if len(signers) > 0 {
			if step != 1 {
				for range signers {
					l.used = append(l.used, "ssh-agent ("+l.agentPath+")")
				}
			}
			return ssh.PublicKeys(signers...), nil
		}
	}
	return nil, nil
}

// callback is the ssh.PublicKeysCallback.
func (l *identities) callback() ([]ssh.Signer, error) {
	l.once.Do(l.load)
	return l.signers, l.err
}

func (l *identities) load() {
	l.pause()
	defer l.resume()
	tried := slices.Clone(l.triedAgent)
	for _, f := range l.files {
		if strings.EqualFold(f, "none") {
			continue
		}
		if len(l.agentKeys) > 0 {
			if pub := identityPublicKey(f); pub != nil && l.agentKeys[string(pub.Marshal())] {
				continue
			}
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
	if len(l.used) == 0 && len(l.remainingAgent) == 0 {
		l.err = &NoIdentityError{Target: l.target, Tried: tried}
	}
}

// loadFile returns the signer of one key file, or nil and the reason it is
// unusable. Errors from the key parser are not passed on: they could quote
// parts of the file.
func (l *identities) loadFile(file string) (ssh.Signer, string) {
	data, err := readIdentityFile(file)
	if err != nil {
		if errors.Is(err, fs.ErrNotExist) {
			return nil, reasonNotFound
		}
		return nil, reasonUnreadable
	}
	defer clear(data)
	hash := sha256.Sum256(data)
	cached, generation := l.keys.get(file, hash)
	if cached != nil {
		return cached, ""
	}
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
	pub := missing.PublicKey
	if pub == nil {
		pub = readPublicKey(file + ".pub")
	}
	if pub != nil {
		// Keep only the encrypted bytes until the server accepts this key.
		return &lazySigner{owner: l, file: file, pub: pub, encrypted: slices.Clone(data), hash: hash, generation: generation}, ""
	}
	// Old PEM files without a .pub cannot be offered before decrypting.
	return l.decrypt(file, data, hash, generation)
}

func (l *identities) decrypt(file string, data []byte, hash [32]byte, generation uint64) (ssh.Signer, string) {
	for attempt := 1; attempt <= 3; attempt++ {
		pass, err := l.askPassphrase(file, attempt)
		if err != nil || len(pass) == 0 {
			clear(pass)
			return nil, reasonNoPassphrase
		}
		signer, err := ssh.ParsePrivateKeyWithPassphrase(data, pass)
		clear(pass)
		if errors.Is(err, x509.IncorrectPasswordError) {
			continue
		}
		if err != nil {
			return nil, reasonInvalidDecrypt
		}
		if l.keys.put(file, hash, signer, generation) {
			l.unlocked = true
		}
		return signer, ""
	}
	return nil, reasonBadPassphrase
}

// identityPublicKey never prompts and also handles public-only identities,
// which OpenSSH permits as selectors for keys held by the agent.
func identityPublicKey(file string) ssh.PublicKey {
	if strings.EqualFold(file, "none") {
		return nil
	}
	data, err := readIdentityFile(file)
	if err == nil {
		defer clear(data)
		if signer, err := ssh.ParsePrivateKey(data); err == nil {
			return signer.PublicKey()
		} else {
			var missing *ssh.PassphraseMissingError
			if errors.As(err, &missing) && missing.PublicKey != nil {
				return missing.PublicKey
			}
		}
		if pub, _, _, _, err := ssh.ParseAuthorizedKey(data); err == nil {
			return pub
		}
	}
	return readPublicKey(file + ".pub")
}

func readPublicKey(file string) ssh.PublicKey {
	data, err := readIdentityFile(file)
	if err != nil {
		return nil
	}
	defer clear(data)
	pub, _, _, _, _ := ssh.ParseAuthorizedKey(data)
	return pub
}

// Identity discovery must not block on devices or FIFOs before agent auth.
func readIdentityFile(file string) ([]byte, error) {
	info, err := os.Stat(file)
	if err != nil {
		return nil, err
	}
	if !info.Mode().IsRegular() {
		return nil, fs.ErrInvalid
	}
	return os.ReadFile(file)
}

// lazySigner is confined to one hop's authentication goroutine.
// ParsePrivateKeyWithPassphrase creates software signers: RSA supports SHA2
// and SHA1, other key types their own algorithm. These are the same sets as
// x/crypto's parsed MultiAlgorithmSigners, so AlgorithmSigner can advertise
// the public key's full set before decryption. We also check the delegate's
// actual set before signing, and never silently fall back to SHA1.
type lazySigner struct {
	owner      *identities
	file       string
	pub        ssh.PublicKey
	encrypted  []byte
	hash       [32]byte
	generation uint64
	signer     ssh.Signer
}

var _ ssh.AlgorithmSigner = (*lazySigner)(nil)

func (s *lazySigner) PublicKey() ssh.PublicKey { return s.pub }

func (s *lazySigner) Sign(rand io.Reader, data []byte) (*ssh.Signature, error) {
	return s.SignWithAlgorithm(rand, data, "")
}

func (s *lazySigner) SignWithAlgorithm(rand io.Reader, data []byte, algorithm string) (*ssh.Signature, error) {
	if s.signer == nil {
		s.owner.pause()
		signer, reason := s.owner.decrypt(s.file, s.encrypted, s.hash, s.generation)
		clear(s.encrypted)
		s.encrypted = nil
		s.owner.resume()
		if signer == nil {
			var err error = &PassphraseError{Target: s.owner.target, File: s.file, Canceled: reason == reasonNoPassphrase}
			if ctxErr := s.owner.ctx.Err(); ctxErr != nil {
				err = ctxErr
			} else if reason == reasonInvalidDecrypt {
				err = fmt.Errorf("ssh: identity %s for %s: %s", s.file, s.owner.target, reason)
			}
			s.owner.err = err
			return nil, err
		}
		if !slices.Equal(signer.PublicKey().Marshal(), s.pub.Marshal()) {
			s.owner.err = fmt.Errorf("ssh: public key does not match identity %s", s.file)
			return nil, s.owner.err
		}
		s.signer = signer
	}
	if algorithm == "" {
		algorithm = s.pub.Type()
	}
	if multi, ok := s.signer.(ssh.MultiAlgorithmSigner); ok && !slices.Contains(multi.Algorithms(), algorithm) {
		return nil, errors.New("ssh: decrypted identity does not support the selected signature algorithm")
	}
	if signer, ok := s.signer.(ssh.AlgorithmSigner); ok {
		return signer.SignWithAlgorithm(rand, data, algorithm)
	}
	if algorithm != s.pub.Type() {
		return nil, errors.New("ssh: decrypted identity does not support the selected signature algorithm")
	}
	return s.signer.Sign(rand, data)
}

// askPassphrase calls the Passphrase callback and gives up when ctx is done
// (the callback's answer is then discarded).
func (l *identities) askPassphrase(file string, attempt int) ([]byte, error) {
	if err := l.ctx.Err(); err != nil {
		return nil, err
	}
	type answer struct {
		pass []byte
		err  error
	}
	ch := make(chan answer, 1)
	go func() {
		p, err := l.passphrase(PassphraseRequest{File: file, Target: l.target, Attempt: attempt})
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
