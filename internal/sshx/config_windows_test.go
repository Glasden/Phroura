package sshx

import (
	"reflect"
	"strings"
	"testing"
)

const testUnixPermissions = false

// On Windows, a file written with / or \ separators, through %d or ~, must
// expand to one spelling, so that duplicates are recognized.
func TestLookupWindowsPathSeparators(t *testing.T) {
	const home = `C:\Users\me`
	cfg, err := ParseConfig(strings.NewReader(`
Host web
  IdentityFile %d/.ssh/id
  IdentityFile ~/.ssh/id
  IdentityFile ~\.ssh\id
  IdentityFile C:/Users/me/.ssh/id
  IdentityFile D:/keys//other
  UserKnownHostsFile %d/.ssh/known_hosts
`), home)
	if err != nil {
		t.Fatalf("ParseConfig: %v", err)
	}
	hc := cfg.Lookup("web")
	if want := []string{`C:\Users\me\.ssh\id`, `D:\keys\other`}; !reflect.DeepEqual(hc.IdentityFiles, want) {
		t.Errorf("IdentityFiles = %q, want %q", hc.IdentityFiles, want)
	}
	if want := []string{`C:\Users\me\.ssh\known_hosts`}; !reflect.DeepEqual(hc.UserKnownHostsFiles, want) {
		t.Errorf("UserKnownHostsFiles = %q, want %q", hc.UserKnownHostsFiles, want)
	}
}
