package sshx

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"strconv"
	"strings"
	"testing"

	"golang.org/x/crypto/ssh"
	"golang.org/x/crypto/ssh/knownhosts"
)

func TestDialHostKeyAliasCertificate(t *testing.T) {
	for _, principal := range []string{"key.example", "127.0.0.1"} {
		t.Run(principal, func(t *testing.T) {
			f := newFixture(t)
			_, ca := newEd25519Signer(t)
			_, hostKey := newEd25519Signer(t)
			cert := newHostCertSigner(t, ca, hostKey, func(c *ssh.Certificate) {
				c.ValidPrincipals = []string{principal}
			})
			srv := newTestServer(t, f.userKey, cert).start()
			writeFile(t, f.khPath, caLine("key.example:22", ca.PublicKey()))
			cfg := f.parse(t, f.hostBlock("forwarded", srv, "HostKeyAlias KEY.EXAMPLE"))
			client, err := dialAlias(t, cfg, "forwarded", DialOptions{})
			if principal == "key.example" {
				if err != nil {
					t.Fatalf("Dial: %v", err)
				}
				runEcho(t, client, "certified alias")
				return
			}
			var unknown *UnknownHostError
			var mismatch *HostKeyMismatchError
			if err == nil || errors.As(err, &unknown) || errors.As(err, &mismatch) ||
				!strings.Contains(err.Error(), "host certificate of key.example") ||
				!strings.Contains(err.Error(), "not valid") {
				t.Fatalf("Dial error = %v, want invalid certificate for the alias", err)
			}
			if users := srv.authenticatedUsers(); len(users) != 0 {
				t.Errorf("authenticated although the certificate check failed: %q", users)
			}
		})
	}
}

// Host certificates against in-process servers: an @cert-authority line is a
// CA, never a host key.
func TestDialCertAuthority(t *testing.T) {
	f := newFixture(t)
	_, ca := newEd25519Signer(t)
	_, otherCA := newEd25519Signer(t)
	_, hostKey := newEd25519Signer(t)
	_, otherKey := newEd25519Signer(t)
	certByCA := newHostCertSigner(t, ca, hostKey, nil)
	certByOther := newHostCertSigner(t, otherCA, hostKey, nil)
	expired := newHostCertSigner(t, ca, hostKey, func(c *ssh.Certificate) { c.ValidBefore = 1 })
	otherPrincipal := newHostCertSigner(t, ca, hostKey, func(c *ssh.Certificate) {
		c.ValidPrincipals = []string{"other.example"}
	})

	tests := []struct {
		name  string
		serve []ssh.Signer
		known func(addr string) []string
		// The expected outcome: success when all are zero.
		wantUnknown  bool   // *UnknownHostError for hostKey
		wantMismatch int    // *HostKeyMismatchError for hostKey at this line
		wantErr      string // another error containing this
	}{
		{
			name:  "certificate only",
			serve: []ssh.Signer{certByCA},
			known: func(a string) []string { return []string{caLine(a, ca.PublicKey())} },
		},
		{
			name:  "certificate and plain key",
			serve: []ssh.Signer{certByCA, hostKey},
			known: func(a string) []string { return []string{caLine(a, ca.PublicKey())} },
		},
		{
			name:  "plain key with only a CA known is unknown, not changed",
			serve: []ssh.Signer{hostKey},
			known: func(a string) []string {
				// The CA line is found after a comment, a blank line and
				// with tabs around the marker.
				return []string{"# comment", "", "\t@cert-authority\t" + knownHostsLine(a, ca.PublicKey())}
			},
			wantUnknown: true,
		},
		{
			name:  "changed plain key with a CA known reports the host key line",
			serve: []ssh.Signer{hostKey},
			known: func(a string) []string {
				return []string{caLine(a, ca.PublicKey()), knownHostsLine(a, otherKey.PublicKey())}
			},
			wantMismatch: 2,
		},
		{
			name:        "certificate from another CA is judged by its key",
			serve:       []ssh.Signer{certByOther},
			known:       func(a string) []string { return []string{caLine(a, ca.PublicKey())} },
			wantUnknown: true,
		},
		{
			name:  "certificate from another CA whose key is known",
			serve: []ssh.Signer{certByOther},
			known: func(a string) []string {
				return []string{caLine(a, ca.PublicKey()), knownHostsLine(a, hostKey.PublicKey())}
			},
		},
		{
			name:  "certificate-only server whose key is known, no CA",
			serve: []ssh.Signer{certByCA},
			known: func(a string) []string { return []string{knownHostsLine(a, hostKey.PublicKey())} },
		},
		{
			name:        "certificate-only server, nothing known",
			serve:       []ssh.Signer{certByCA},
			known:       func(a string) []string { return nil },
			wantUnknown: true,
		},
		{
			name:    "expired certificate from the trusted CA",
			serve:   []ssh.Signer{expired},
			known:   func(a string) []string { return []string{caLine(a, ca.PublicKey())} },
			wantErr: "host certificate of [127.0.0.1]:",
		},
		{
			name:  "certificate for other principals whose key is known",
			serve: []ssh.Signer{otherPrincipal},
			known: func(a string) []string {
				return []string{caLine(a, ca.PublicKey()), knownHostsLine(a, hostKey.PublicKey())}
			},
		},
		{
			name:  "revoked CA wins over a known key",
			serve: []ssh.Signer{certByCA},
			known: func(a string) []string {
				return []string{caLine(a, ca.PublicKey()), knownHostsLine(a, hostKey.PublicKey()), revokedLine(ca.PublicKey())}
			},
			wantErr: "marked @revoked",
		},
		{
			name:  "revoked certified key",
			serve: []ssh.Signer{certByCA},
			known: func(a string) []string {
				return []string{caLine(a, ca.PublicKey()), revokedLine(hostKey.PublicKey())}
			},
			wantErr: "marked @revoked",
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			srv := newTestServer(t, f.userKey, tt.serve...).start()
			kh := filepath.Join(t.TempDir(), "known_hosts")
			writeFile(t, kh, tt.known(srv.addr)...)
			// The first UserKnownHostsFile wins over the block's own.
			cfg := f.parse(t, fmt.Sprintf("UserKnownHostsFile %q\n", kh)+f.hostBlock("srv", srv))
			client, err := dialAlias(t, cfg, "srv", DialOptions{})

			ok := !tt.wantUnknown && tt.wantMismatch == 0 && tt.wantErr == ""
			if ok {
				if err != nil {
					t.Fatalf("Dial: %v", err)
				}
				runEcho(t, client, "certified")
				return
			}
			if err == nil {
				t.Fatal("Dial succeeded")
			}
			if users := srv.authenticatedUsers(); len(users) != 0 {
				t.Errorf("authenticated although the host key check failed: %q", users)
			}
			host := "[127.0.0.1]:" + strconv.Itoa(srv.port)
			fp := ssh.FingerprintSHA256(hostKey.PublicKey())
			var unknown *UnknownHostError
			var mismatch *HostKeyMismatchError
			switch {
			case tt.wantUnknown:
				want := UnknownHostError{Host: host, KeyType: ssh.KeyAlgoED25519, Fingerprint: fp, Key: hostKey.PublicKey(), File: kh}
				if !errors.As(err, &unknown) || !reflect.DeepEqual(*unknown, want) {
					t.Fatalf("Dial error = %v, want %+v", err, want)
				}
			case tt.wantMismatch != 0:
				want := HostKeyMismatchError{Host: host, KeyType: ssh.KeyAlgoED25519, Fingerprint: fp, KnownFile: kh, KnownLine: tt.wantMismatch}
				if !errors.As(err, &mismatch) || *mismatch != want {
					t.Fatalf("Dial error = %v, want %+v", err, want)
				}
			default:
				if errors.As(err, &unknown) || errors.As(err, &mismatch) || !strings.Contains(err.Error(), tt.wantErr) {
					t.Fatalf("Dial error = %v, want one containing %q", err, tt.wantErr)
				}
			}
		})
	}
}

func TestReadAuthorityLines(t *testing.T) {
	dir := t.TempDir()
	a := filepath.Join(dir, "a")
	b := filepath.Join(dir, "b")
	if err := os.WriteFile(a, []byte("# @cert-authority in a comment\r\n\r\n"+
		"  @cert-authority\t*.example ssh-ed25519 AAAA\r\n"+
		"host ssh-ed25519 AAAA\r\n"+
		"@cert-authorityX host ssh-ed25519 AAAA\r\n"+
		"@revoked * ssh-ed25519 AAAA\r\n"+
		"@cert-authority host ssh-ed25519 AAAA"), 0o600); err != nil {
		t.Fatal(err)
	}
	writeFile(t, b, "@cert-authority host ssh-ed25519 AAAA")
	got, err := readAuthorityLines([]string{a, b})
	if err != nil {
		t.Fatal(err)
	}
	want := map[lineRef]bool{{a, 3}: true, {a, 7}: true, {b, 1}: true}
	if !reflect.DeepEqual(got, want) {
		t.Errorf("readAuthorityLines = %v, want %v", got, want)
	}
	if _, err := readAuthorityLines([]string{filepath.Join(dir, "missing")}); err == nil {
		t.Error("readAuthorityLines(missing) succeeded")
	}
}

func TestHostKeyAlgorithms(t *testing.T) {
	_, ed := newEd25519Signer(t)
	rsaKey := newRSASigner(t)
	plain := func(s ssh.Signer) knownEntry { return knownEntry{KnownKey: knownhosts.KnownKey{Key: s.PublicKey()}} }
	authority := func(s ssh.Signer) knownEntry {
		e := plain(s)
		e.authority = true
		return e
	}
	allCerts := certAlgorithms()
	for _, a := range []string{ssh.CertAlgoED25519v01, ssh.CertAlgoECDSA256v01, ssh.CertAlgoRSASHA512v01, ssh.CertAlgoRSASHA256v01, ssh.CertAlgoRSAv01} {
		if !slices.Contains(allCerts, a) {
			t.Errorf("certAlgorithms() = %q, missing %s", allCerts, a)
		}
	}
	for _, a := range allCerts {
		if certKeyType(a) == "" || a == ssh.InsecureCertAlgoDSAv01 {
			t.Errorf("certAlgorithms() contains %s", a)
		}
	}

	// rest appends the plain default algorithms not in known, as OpenSSH's
	// order_hostkeyalgs does, and the certificate ones too when withCerts.
	rest := func(known []string, withCerts bool) []string {
		out := slices.Clone(known)
		for _, a := range ssh.SupportedAlgorithms().HostKeys {
			if (withCerts || certKeyType(a) == "") && !slices.Contains(out, a) {
				out = append(out, a)
			}
		}
		return out
	}
	tests := []struct {
		name    string
		entries []knownEntry
		want    []string
	}{
		{"nothing known", nil, nil},
		{"only a CA", []knownEntry{authority(ed)}, nil},
		{"ed25519 key", []knownEntry{plain(ed)}, rest([]string{ssh.KeyAlgoED25519, ssh.CertAlgoED25519v01}, false)},
		{"RSA key", []knownEntry{plain(rsaKey)}, rest([]string{
			ssh.KeyAlgoRSASHA512, ssh.KeyAlgoRSASHA256, ssh.KeyAlgoRSA,
			ssh.CertAlgoRSASHA256v01, ssh.CertAlgoRSASHA512v01, ssh.CertAlgoRSAv01,
		}, false)},
		{"CA and ed25519 key", []knownEntry{authority(rsaKey), plain(ed)}, rest(append(slices.Clone(allCerts), ssh.KeyAlgoED25519), true)},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := hostKeyAlgorithms(tt.entries); !reflect.DeepEqual(got, tt.want) {
				t.Errorf("hostKeyAlgorithms = %q, want %q", got, tt.want)
			}
		})
	}
}

func TestCertKeyType(t *testing.T) {
	tests := map[string]string{
		ssh.CertAlgoED25519v01:   ssh.KeyAlgoED25519,
		ssh.CertAlgoECDSA384v01:  ssh.KeyAlgoECDSA384,
		ssh.CertAlgoRSASHA512v01: ssh.KeyAlgoRSA,
		ssh.CertAlgoRSASHA256v01: ssh.KeyAlgoRSA,
		ssh.CertAlgoRSAv01:       ssh.KeyAlgoRSA,
		ssh.CertAlgoMLDSA44v01Go: ssh.KeyAlgoMLDSA44,
		ssh.KeyAlgoED25519:       "",
		ssh.KeyAlgoRSASHA512:     "",
	}
	for algo, want := range tests {
		if got := certKeyType(algo); got != want {
			t.Errorf("certKeyType(%q) = %q, want %q", algo, got, want)
		}
	}
}
