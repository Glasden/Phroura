package sshx

import (
	"bufio"
	"bytes"
	"crypto/ed25519"
	"crypto/rand"
	"errors"
	"fmt"
	"io/fs"
	"net"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"

	"golang.org/x/crypto/ssh"
	"golang.org/x/crypto/ssh/knownhosts"
)

// UnknownHostError reports a host whose key is not in known_hosts.
type UnknownHostError struct {
	// Host is the known_hosts name: "host" for port 22, "[host]:port"
	// otherwise. With HostKeyAlias it is the alias without a port.
	Host string
	// SSHAlias is the ssh_config Host name for the suggested OpenSSH command
	// when HostKeyAlias overrides Host. Empty falls back to Host and its port.
	SSHAlias string
	// KeyType is the type of the key the server presented, e.g. ssh-ed25519.
	// For a host certificate that could not be verified, it is the type of
	// the certified key.
	KeyType string
	// Fingerprint is the SHA256 fingerprint of that key ("SHA256:...").
	Fingerprint string
	// Key is the presented key, or the certified key of an unverified host
	// certificate: what AddKnownHost writes.
	Key ssh.PublicKey
	// File is the first UserKnownHostsFile, else ~/.ssh/known_hosts.
	// Empty means the first entry is "none", or a custom callback is used.
	File string
	// Jump is the ProxyJump host's alias when the key is a jump host's,
	// "" for the destination's.
	Jump string
	// Strict is set when ssh_config says StrictHostKeyChecking yes for the
	// hop: the user asked never to add a host, so the UI offers no trust
	// (ADR-0012).
	Strict bool
}

func (e *UnknownHostError) Error() string {
	args := e.SSHAlias
	if args == "" {
		args = sshArgs(e.Host)
	}
	// No shell command here: ">>" in Windows PowerShell 5.1 writes UTF-16,
	// which makes the whole known_hosts file unreadable.
	return fmt.Sprintf("ssh: host key for %s is not in known_hosts (%s %s); "+
		"verify this fingerprint with the server's administrator, then connect once with OpenSSH (ssh %s) to add it",
		e.Host, e.KeyType, e.Fingerprint, args)
}

// AddKnownHost appends the key of e to e.File as one known_hosts line
// in OpenSSH's format (host names not hashed), creating the file and its
// directory when missing. It never rewrites what the file holds.
func AddKnownHost(e *UnknownHostError) error {
	if e == nil || e.Key == nil || e.File == "" || e.Host == "" {
		return errors.New("ssh: incomplete unknown host; cannot add known_hosts entry")
	}
	if err := os.MkdirAll(filepath.Dir(e.File), 0o700); err != nil {
		return fmt.Errorf("ssh: add known host: %w", err)
	}
	// Read only the last byte; O_APPEND on the writer preserves existing data.
	prefix := ""
	r, err := os.Open(e.File)
	if err == nil {
		info, statErr := r.Stat()
		if statErr != nil {
			r.Close()
			return fmt.Errorf("ssh: add known host: %w", statErr)
		}
		if info.Size() > 0 {
			var last [1]byte
			_, err = r.ReadAt(last[:], info.Size()-1)
			if err == nil && last[0] != '\n' {
				prefix = "\n"
			}
		}
		r.Close()
	}
	if err != nil && !errors.Is(err, fs.ErrNotExist) {
		return fmt.Errorf("ssh: add known host: %w", err)
	}
	f, err := os.OpenFile(e.File, os.O_APPEND|os.O_CREATE|os.O_WRONLY, 0o600)
	if err != nil {
		return fmt.Errorf("ssh: add known host: %w", err)
	}
	_, writeErr := f.WriteString(prefix + knownhosts.Line([]string{e.Host}, e.Key) + "\n")
	return errors.Join(writeErr, f.Close())
}

// HostKeyMismatchError reports a server whose key differs from the one
// known_hosts has for it. It may mean a man-in-the-middle attack.
type HostKeyMismatchError struct {
	// Host is the known_hosts name: "host" for port 22, "[host]:port"
	// otherwise. With HostKeyAlias it is the alias without a port.
	Host string
	// KeyType and Fingerprint describe the key the server presented.
	KeyType     string
	Fingerprint string
	// KnownFile and KnownLine locate the known key that did not match.
	KnownFile string
	KnownLine int
	// Jump is the ProxyJump host's alias when the key is a jump host's,
	// "" for the destination's.
	Jump string
}

func (e *HostKeyMismatchError) Error() string {
	return fmt.Sprintf("ssh: HOST KEY MISMATCH for %s: the server presented %s %s, "+
		"which differs from the key in %s line %d; this may be a man-in-the-middle attack. "+
		"If the server's host key was changed on purpose, remove the old entry (ssh-keygen -R %q -f %q) and add the new key",
		e.Host, e.KeyType, e.Fingerprint, e.KnownFile, e.KnownLine, e.Host, e.KnownFile)
}

// sshArgs turns a known_hosts name into the host arguments of ssh.
func sshArgs(host string) string {
	if strings.HasPrefix(host, "[") {
		if h, p, err := net.SplitHostPort(host); err == nil {
			return "-p " + p + " " + h
		}
	}
	return host
}

// hostKeyCheck is the host key verification for one hop.
type hostKeyCheck struct {
	callback ssh.HostKeyCallback
	// algorithms are the host key algorithms to offer; nil keeps the
	// default list.
	algorithms []string
}

// newHostKeyCheck builds the strict known_hosts check for addr ("host:port",
// or "alias:22" for HostKeyAlias). files are the known_hosts files; missing
// files and "none" are skipped, so with no file at all every host is unknown.
func newHostKeyCheck(addr string, files []string) (*hostKeyCheck, error) {
	var existing []string
	for _, f := range files {
		if strings.EqualFold(f, "none") {
			continue
		}
		if _, err := os.Stat(f); err != nil {
			if errors.Is(err, fs.ErrNotExist) {
				continue
			}
			return nil, fmt.Errorf("ssh: known_hosts: %w", err)
		}
		existing = append(existing, f)
	}
	kh, err := knownhosts.New(existing...)
	if err != nil {
		return nil, fmt.Errorf("ssh: known_hosts: %w (fix or remove that line)", err)
	}
	authorities, err := readAuthorityLines(existing)
	if err != nil {
		return nil, fmt.Errorf("ssh: known_hosts: %w", err)
	}
	file := ""
	if len(files) > 0 && !strings.EqualFold(files[0], "none") {
		file = files[0]
	}
	db := &knownHosts{kh: kh, authorities: authorities, file: file}
	return &hostKeyCheck{
		callback:   db.check,
		algorithms: hostKeyAlgorithms(db.entries(addr)),
	}, nil
}

// defaultKnownHostsFiles are read when UserKnownHostsFile is not set.
func defaultKnownHostsFiles(home string) []string {
	return []string{
		filepath.Join(home, ".ssh", "known_hosts"),
		filepath.Join(home, ".ssh", "known_hosts2"),
	}
}

// lineRef locates a line of a known_hosts file.
type lineRef struct {
	file string
	line int
}

// knownHosts wraps the knownhosts callback with what it does not tell: which
// lines are @cert-authority lines. knownhosts.KeyError.Want lists every line
// that matches the host, CA keys included, so without this a host covered
// only by a CA would look like a host whose key changed.
type knownHosts struct {
	file        string
	kh          ssh.HostKeyCallback
	authorities map[lineRef]bool
}

// knownEntry is a known_hosts line that matches a host.
type knownEntry struct {
	knownhosts.KnownKey
	authority bool // an @cert-authority line: Key is a CA key
}

// readAuthorityLines finds the @cert-authority lines of the files, numbering
// lines the way knownhosts does. The files are read a second time after
// knownhosts.New; should one change in between, a line may be misclassified,
// which affects the offered algorithms and the error reported but never lets
// a key through: accepting a key is always knownhosts' decision.
func readAuthorityLines(files []string) (map[lineRef]bool, error) {
	lines := make(map[lineRef]bool)
	for _, name := range files {
		if err := scanAuthorityLines(name, lines); err != nil {
			return nil, err
		}
	}
	return lines, nil
}

func scanAuthorityLines(name string, into map[lineRef]bool) error {
	f, err := os.Open(name)
	if err != nil {
		return err
	}
	defer f.Close()
	sc := bufio.NewScanner(f)
	n := 0
	for sc.Scan() {
		n++
		line := bytes.TrimLeft(sc.Bytes(), " \t")
		if end := bytes.IndexAny(line, " \t"); end >= 0 {
			line = line[:end]
		}
		if string(line) == "@cert-authority" {
			into[lineRef{name, n}] = true
		}
	}
	if err := sc.Err(); err != nil {
		return fmt.Errorf("%s: %w", name, err)
	}
	return nil
}

// probeKey is a throwaway public key that no known_hosts file contains;
// checking it reveals every line that matches a host.
var probeKey = sync.OnceValue(func() ssh.PublicKey {
	pub, _, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		panic("sshx: generate probe key: " + err.Error())
	}
	key, err := ssh.NewPublicKey(pub)
	if err != nil {
		panic("sshx: probe key: " + err.Error())
	}
	return key
})

// entries returns the known_hosts lines that match addr ("host:port"), host
// keys and CA keys, in file order.
func (db *knownHosts) entries(addr string) []knownEntry {
	var keyErr *knownhosts.KeyError
	if !errors.As(db.kh(addr, &net.TCPAddr{}, probeKey()), &keyErr) {
		return nil
	}
	out := make([]knownEntry, 0, len(keyErr.Want))
	for _, w := range keyErr.Want {
		out = append(out, knownEntry{KnownKey: w, authority: db.authorities[lineRef{w.Filename, w.Line}]})
	}
	return out
}

// hostKeys drops the CA entries from known keys.
func (db *knownHosts) hostKeys(known []knownhosts.KnownKey) []knownhosts.KnownKey {
	return slices.DeleteFunc(slices.Clone(known), func(k knownhosts.KnownKey) bool {
		return db.authorities[lineRef{k.Filename, k.Line}]
	})
}

// trustsAuthority reports whether an @cert-authority line for hostname
// holds ca.
func (db *knownHosts) trustsAuthority(hostname string, ca ssh.PublicKey) bool {
	for _, e := range db.entries(hostname) {
		if e.authority && bytes.Equal(e.Key.Marshal(), ca.Marshal()) {
			return true
		}
	}
	return false
}

// check is the host key callback. Plain keys are checked against the host
// key lines. A host certificate is accepted when an @cert-authority line for
// the host signed it and it is valid; otherwise, as in OpenSSH, the key it
// certifies is checked like a plain key, unless the certificate's CA is
// marked @revoked.
func (db *knownHosts) check(hostname string, remote net.Addr, key ssh.PublicKey) error {
	err := db.kh(hostname, remote, key)
	if err == nil {
		return nil
	}
	cert, ok := key.(*ssh.Certificate)
	if !ok {
		return db.translate(err, hostname, key)
	}
	host := knownhosts.Normalize(hostname)
	caFP := ssh.FingerprintSHA256(cert.SignatureKey)
	// The CA key checked as a host key reports whether it is revoked.
	var revoked *knownhosts.RevokedError
	if errors.As(db.kh(hostname, remote, cert.SignatureKey), &revoked) {
		return fmt.Errorf("ssh: the host certificate of %s is signed by a CA (%s %s) that is marked @revoked in %s line %d; refusing to connect",
			host, cert.SignatureKey.Type(), caFP, revoked.Revoked.Filename, revoked.Revoked.Line)
	}
	plainErr := db.kh(hostname, remote, cert.Key)
	if plainErr == nil {
		return nil
	}
	var keyErr *knownhosts.KeyError
	if errors.As(plainErr, &keyErr) && len(db.hostKeys(keyErr.Want)) == 0 && db.trustsAuthority(hostname, cert.SignatureKey) {
		// A trusted CA signed it, so it is not an unknown host: the
		// certificate itself is wrong (expired, other principals...).
		return fmt.Errorf("ssh: the host certificate of %s (%s, signed by CA %s %s) is not valid: %w; "+
			"the server's certificate must be renewed or reissued for this host name",
			host, cert.Key.Type(), cert.SignatureKey.Type(), caFP, err)
	}
	return db.translate(plainErr, hostname, cert.Key)
}

// translate turns a knownhosts error for a plain key into the package's
// errors.
func (db *knownHosts) translate(err error, hostname string, key ssh.PublicKey) error {
	if err == nil {
		return nil
	}
	host := knownhosts.Normalize(hostname)
	fp := ssh.FingerprintSHA256(key)
	var keyErr *knownhosts.KeyError
	if errors.As(err, &keyErr) {
		// CA keys are not host keys: a host known only through a CA is
		// unknown when it presents a plain key.
		known := db.hostKeys(keyErr.Want)
		if len(known) == 0 {
			return &UnknownHostError{Host: host, KeyType: key.Type(), Fingerprint: fp, Key: key, File: db.file}
		}
		// Report the known key of the presented type: that is the one that
		// changed. Otherwise the first known key.
		want := known[0]
		for _, w := range known {
			if w.Key.Type() == key.Type() {
				want = w
				break
			}
		}
		return &HostKeyMismatchError{
			Host: host, KeyType: key.Type(), Fingerprint: fp,
			KnownFile: want.Filename, KnownLine: want.Line,
		}
	}
	var revoked *knownhosts.RevokedError
	if errors.As(err, &revoked) {
		return fmt.Errorf("ssh: host key for %s (%s %s) is marked @revoked in %s line %d; refusing to connect",
			host, key.Type(), fp, revoked.Revoked.Filename, revoked.Revoked.Line)
	}
	return fmt.Errorf("ssh: host key for %s rejected: %w", host, err)
}

// hostKeyAlgorithms returns the host key algorithms to offer for a host
// with the given known_hosts entries, or nil for x/crypto's default list.
//
// With host keys known, only their algorithms are offered, so that a server
// with several host keys presents one that can be verified. They are
// followed by the certificate algorithms for the same key types, for a
// server that presents only a certificate: its certified key is then checked
// (see knownHosts.check). With a CA known as well, all certificate
// algorithms are offered, first (OpenSSH also prefers certificates when a CA
// is known). With no host key known, the default list applies: it offers
// certificates first, so a server with a certificate from a known CA
// presents it, and any other server fails as unknown.
func hostKeyAlgorithms(entries []knownEntry) []string {
	var types []string
	authority := false
	for _, e := range entries {
		if e.authority {
			authority = true
			continue
		}
		types = append(types, e.Key.Type())
	}
	plain := algorithmsForKeyTypes(types)
	if len(plain) == 0 {
		return nil
	}
	var certs []string
	for _, a := range certAlgorithms() {
		if authority || slices.Contains(types, certKeyType(a)) {
			certs = append(certs, a)
		}
	}
	var algos []string
	if authority {
		algos = append(certs, plain...)
	} else {
		algos = append(plain, certs...)
	}
	// The other algorithms follow, as OpenSSH orders them
	// (order_hostkeyalgs): a server that still has a known key type
	// presents it, as x/crypto takes the first of ours the server has,
	// while one whose key type changed presents its new key, which the
	// check then reports as a mismatch with its fingerprint instead of the
	// handshake failing with "no common algorithm".
	for _, a := range ssh.SupportedAlgorithms().HostKeys {
		if certKeyType(a) != "" && !authority {
			continue
		}
		if !slices.Contains(algos, a) {
			algos = append(algos, a)
		}
	}
	return algos
}

// certAlgorithms returns the host certificate algorithms x/crypto implements,
// in its order of preference, without DSA.
func certAlgorithms() []string {
	var algos []string
	for _, a := range slices.Concat(ssh.SupportedAlgorithms().HostKeys, ssh.InsecureAlgorithms().HostKeys) {
		if certKeyType(a) != "" && a != ssh.InsecureCertAlgoDSAv01 && !slices.Contains(algos, a) {
			algos = append(algos, a)
		}
	}
	return algos
}

// certKeyType returns the type of the key a certificate algorithm certifies
// ("ssh-ed25519" for ssh-ed25519-cert-v01@openssh.com, "ssh-rsa" for the
// RSA ones), or "" when algo is not a certificate algorithm.
func certKeyType(algo string) string {
	name, _, _ := strings.Cut(algo, "@")
	base, ok := strings.CutSuffix(name, "-cert-v01")
	if !ok {
		return ""
	}
	if base == "rsa-sha2-256" || base == "rsa-sha2-512" {
		return ssh.KeyAlgoRSA
	}
	return base
}

// algorithmsForKeyTypes maps public key types to the host key algorithms
// that present them, keeping only algorithms x/crypto implements.
func algorithmsForKeyTypes(types []string) []string {
	supported := slices.Concat(ssh.SupportedAlgorithms().HostKeys, ssh.InsecureAlgorithms().HostKeys)
	var algos []string
	add := func(a string) {
		if slices.Contains(supported, a) && !slices.Contains(algos, a) {
			algos = append(algos, a)
		}
	}
	for _, t := range types {
		if t == ssh.KeyAlgoRSA {
			add(ssh.KeyAlgoRSASHA512)
			add(ssh.KeyAlgoRSASHA256)
			add(ssh.KeyAlgoRSA)
			continue
		}
		add(t)
	}
	return algos
}
