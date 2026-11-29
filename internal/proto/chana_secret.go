package proto

import (
	"encoding/json"
	"path"
	"regexp"
	"strings"
	"unicode/utf8"
)

const MethodSecretRequest = "secret.request"
const MaxRequestSecretTTL = 604800

var requestSecretName = regexp.MustCompile(`^[A-Z_][A-Z0-9_]{0,63}$`)

// SecretRequestParams never accepts prefilled values.
type SecretRequestParams struct {
	Names     []string `json:"names"`
	Why       string   `json:"why"`
	Multiline bool     `json:"multiline,omitempty"`
	Scope     string   `json:"scope,omitempty"`
	TTL       int      `json:"ttl,omitempty"`
	// File asks for the values to be merged into this dotenv file on the
	// server instead of its memory; it excludes Scope, TTL and Multiline
	// (ADR-0132).
	File        string `json:"file,omitempty"`
	Wait        int    `json:"wait,omitempty"`
	ttlProvided bool
}

func (p *SecretRequestParams) UnmarshalJSON(b []byte) error {
	type plain SecretRequestParams
	var decoded plain
	if err := json.Unmarshal(b, &decoded); err != nil {
		return err
	}
	var fields map[string]json.RawMessage
	if err := json.Unmarshal(b, &fields); err != nil {
		return err
	}
	*p = SecretRequestParams(decoded)
	_, p.ttlProvided = fields["ttl"]
	return nil
}
func (p SecretRequestParams) Validate() *Error {
	if len(p.Names) < 1 || len(p.Names) > 10 || strings.TrimSpace(p.Why) == "" || !utf8.ValidString(p.Why) || utf8.RuneCountInString(p.Why) > 500 || p.Scope != "" && p.Scope != "session" && p.Scope != "global" || (p.TTL != 0 || p.ttlProvided) && (p.TTL < 60 || p.TTL > MaxRequestSecretTTL) || p.Wait < 0 || p.Wait > MaxWait {
		return Errorf(CodeInvalidParams, "invalid secret request parameters")
	}
	if p.File != "" && (!ValidSecretFile(p.File) || p.Scope != "" || p.TTL != 0 || p.ttlProvided || p.Multiline) {
		return Errorf(CodeInvalidParams, "invalid secret request parameters")
	}
	seen := map[string]bool{}
	for _, name := range p.Names {
		if !requestSecretName.MatchString(name) || seen[name] {
			return Errorf(CodeInvalidParams, "invalid or duplicate secret name")
		}
		seen[name] = true
	}
	return nil
}

// MaxSecretFilePath bounds the dotenv file of a secret request in bytes.
const MaxSecretFilePath = 4096

// ValidSecretFile is the rule for the dotenv file private values are
// written into (protocol §5.5 secret.request, ADR-0132): an absolute, clean
// server path other than the root, without control characters.
func ValidSecretFile(p string) bool {
	return path.IsAbs(p) && path.Clean(p) == p && p != "/" && len(p) <= MaxSecretFilePath && !hasControl(p)
}
func (p SecretRequestParams) Lifetime() int {
	if p.TTL == 0 {
		return DefaultSecretTTL
	}
	return p.TTL
}

// RequestedSecret is one value provided. Written into a file (ADR-0132) it
// has no Scope or ExpiresAt, its Path is the file, and Kept says the user
// kept the value already there.
type RequestedSecret struct {
	Name      string `json:"name"`
	Scope     string `json:"scope,omitempty"`
	Path      string `json:"path"`
	ExpiresAt string `json:"expiresAt,omitempty"`
	Kept      bool   `json:"kept,omitempty"`
}
type SecretRequestResult struct {
	RequestID string `json:"requestId"`
	// File is the dotenv file written, for a request that named one.
	File    string            `json:"file,omitempty"`
	Secrets []RequestedSecret `json:"secrets"`
	Usage   string            `json:"usage"`
}

// SecretScopeDir applies the storage rule of protocol §6.10. Original scope
// identity remains in metadata so a sanitization collision can be rejected.
func SecretScopeDir(scope string) string {
	return strings.Map(func(r rune) rune {
		if r >= 'a' && r <= 'z' || r >= 'A' && r <= 'Z' || r >= '0' && r <= '9' || r == '_' || r == '-' {
			return r
		}
		return '_'
	}, scope)
}
