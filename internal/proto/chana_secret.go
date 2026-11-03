package proto

import (
	"encoding/json"
	"regexp"
	"strings"
	"unicode/utf8"
)

const MethodSecretRequest = "secret.request"
const MaxRequestSecretTTL = 604800

var requestSecretName = regexp.MustCompile(`^[A-Z_][A-Z0-9_]{0,63}$`)

// SecretRequestParams never accepts prefilled values.
type SecretRequestParams struct {
	Names       []string `json:"names"`
	Why         string   `json:"why"`
	Multiline   bool     `json:"multiline,omitempty"`
	Scope       string   `json:"scope,omitempty"`
	TTL         int      `json:"ttl,omitempty"`
	Wait        int      `json:"wait,omitempty"`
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
	seen := map[string]bool{}
	for _, name := range p.Names {
		if !requestSecretName.MatchString(name) || seen[name] {
			return Errorf(CodeInvalidParams, "invalid or duplicate secret name")
		}
		seen[name] = true
	}
	return nil
}
func (p SecretRequestParams) Lifetime() int {
	if p.TTL == 0 {
		return DefaultSecretTTL
	}
	return p.TTL
}

type RequestedSecret struct {
	Name      string `json:"name"`
	Scope     string `json:"scope"`
	Path      string `json:"path"`
	ExpiresAt string `json:"expiresAt"`
}
type SecretRequestResult struct {
	RequestID string            `json:"requestId"`
	Secrets   []RequestedSecret `json:"secrets"`
	Usage     string            `json:"usage"`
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
