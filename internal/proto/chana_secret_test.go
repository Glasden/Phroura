package proto

import (
	"encoding/json"
	"reflect"
	"strings"
	"testing"
)

func TestSecretRequestVectors(t *testing.T) {
	for _, raw := range []string{
		`{"names":["OPENAI_API_KEY"],"why":"调用 embedding 接口跑测试","multiline":false,"scope":"session","ttl":86400,"wait":60}`,
		`{"names":["OPENAI_API_KEY"],"why":"跑 embedding 测试","wait":60}`,
	} {
		var p SecretRequestParams
		if err := json.Unmarshal([]byte(raw), &p); err != nil {
			t.Fatal(err)
		}
		if err := p.Validate(); err != nil {
			t.Fatal(err)
		}
		if p.Lifetime() != 86400 {
			t.Fatal("default TTL")
		}
	}
	raw := `{"requestId":"rq_7","secrets":[{"name":"OPENAI_API_KEY","scope":"ph-web-1","path":"/dev/shm/phroura-1000/secrets/ph-web-1/OPENAI_API_KEY","expiresAt":"2026-11-01T20:30:00Z"}],"usage":"phroura secret run OPENAI_API_KEY -- <command>"}`
	var r SecretRequestResult
	if err := json.Unmarshal([]byte(raw), &r); err != nil {
		t.Fatal(err)
	}
	b, _ := json.Marshal(r)
	var expected, actual any
	json.Unmarshal([]byte(raw), &expected)
	json.Unmarshal(b, &actual)
	if !reflect.DeepEqual(actual, expected) || len(r.Secrets) != 1 || r.RequestID != "rq_7" || strings.Contains(string(b), `"value"`) {
		t.Fatal("result vector")
	}
}
func TestSecretRequestValidation(t *testing.T) {
	valid := func() SecretRequestParams { return SecretRequestParams{Names: []string{"KEY"}, Why: "reason"} }
	for _, change := range []func(*SecretRequestParams){
		func(p *SecretRequestParams) { p.Names = nil }, func(p *SecretRequestParams) { p.Names = make([]string, 11) },
		func(p *SecretRequestParams) { p.Names = []string{"KEY", "KEY"} }, func(p *SecretRequestParams) { p.Names = []string{"key"} },
		func(p *SecretRequestParams) { p.Names = []string{strings.Repeat("A", 65)} }, func(p *SecretRequestParams) { p.Why = " " },
		func(p *SecretRequestParams) { p.Why = strings.Repeat("字", 501) }, func(p *SecretRequestParams) { p.Scope = "other" },
		func(p *SecretRequestParams) { p.TTL = 59 }, func(p *SecretRequestParams) { p.TTL = 604801 },
		func(p *SecretRequestParams) { p.Wait = -1 }, func(p *SecretRequestParams) { p.Wait = 601 },
	} {
		p := valid()
		change(&p)
		if p.Validate() == nil {
			t.Fatal("accepted invalid parameters")
		}
	}
	var p SecretRequestParams
	json.Unmarshal([]byte(`{"names":["KEY"],"why":"why","ttl":0}`), &p)
	if p.Validate() == nil {
		t.Fatal("explicit zero ttl")
	}
	for _, ttl := range []int{60, 604800} {
		p := valid()
		p.TTL = ttl
		p.Wait = 600
		if p.Validate() != nil {
			t.Fatal("boundary rejected")
		}
	}
}
