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

// The file example of protocol §5.5 secret.request (ADR-0132).
func TestSecretRequestFileVectors(t *testing.T) {
	var p SecretRequestParams
	if err := json.Unmarshal([]byte(`{"names": ["S3_USER", "S3_ACCESS_KEY", "S3_SECRET_KEY"], "why": "部署脚本从这个文件读对象存储的凭据", "file": "/home/u/proj/.deploy/s3.env", "wait": 60}`), &p); err != nil {
		t.Fatal(err)
	}
	if err := p.Validate(); err != nil || p.File != "/home/u/proj/.deploy/s3.env" {
		t.Fatal("file params", err)
	}
	raw := `{"requestId":"rq_8","file":"/home/u/proj/.deploy/s3.env","secrets":[{"name":"S3_USER","path":"/home/u/proj/.deploy/s3.env","kept":true},{"name":"S3_ACCESS_KEY","path":"/home/u/proj/.deploy/s3.env"},{"name":"S3_SECRET_KEY","path":"/home/u/proj/.deploy/s3.env"}],"usage":"values are in /home/u/proj/.deploy/s3.env (mode 600); do not cat, echo, or print the file"}`
	var r SecretRequestResult
	if err := json.Unmarshal([]byte(raw), &r); err != nil {
		t.Fatal(err)
	}
	b, _ := json.Marshal(r)
	var expected, actual any
	json.Unmarshal([]byte(raw), &expected)
	json.Unmarshal(b, &actual)
	if !reflect.DeepEqual(actual, expected) || !r.Secrets[0].Kept || r.Secrets[1].Kept || strings.Contains(string(b), `"scope"`) || strings.Contains(string(b), `"expiresAt"`) {
		t.Fatalf("file result vector: %s", b)
	}
}

func TestSecretRequestFileValidation(t *testing.T) {
	valid := func() SecretRequestParams {
		return SecretRequestParams{Names: []string{"KEY"}, Why: "reason", File: "/home/u/proj/.env"}
	}
	for name, change := range map[string]func(*SecretRequestParams){
		"relative":  func(p *SecretRequestParams) { p.File = "proj/.env" },
		"unclean":   func(p *SecretRequestParams) { p.File = "/home/u/proj/../.env" },
		"dir":       func(p *SecretRequestParams) { p.File = "/home/u/proj/" },
		"root":      func(p *SecretRequestParams) { p.File = "/" },
		"control":   func(p *SecretRequestParams) { p.File = "/home/u/.env\n" },
		"bidi":      func(p *SecretRequestParams) { p.File = "/home/u/\u202e.env" },
		"long":      func(p *SecretRequestParams) { p.File = "/" + strings.Repeat("a", MaxSecretFilePath) },
		"scope":     func(p *SecretRequestParams) { p.Scope = "global" },
		"session":   func(p *SecretRequestParams) { p.Scope = "session" },
		"ttl":       func(p *SecretRequestParams) { p.TTL = 3600 },
		"multiline": func(p *SecretRequestParams) { p.Multiline = true },
	} {
		p := valid()
		change(&p)
		if p.Validate() == nil {
			t.Fatalf("%s: accepted invalid parameters", name)
		}
	}
	var p SecretRequestParams
	json.Unmarshal([]byte(`{"names":["KEY"],"why":"why","file":"/home/u/.env","ttl":86400}`), &p)
	if p.Validate() == nil {
		t.Fatal("explicit ttl with file")
	}
	ok := valid()
	ok.File = "/" + strings.Repeat("a", MaxSecretFilePath-1)
	if ok.Validate() != nil {
		t.Fatal("boundary rejected")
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
