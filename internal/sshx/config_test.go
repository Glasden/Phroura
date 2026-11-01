package sshx

import (
	"os"
	"path/filepath"
	"reflect"
	"strconv"
	"strings"
	"testing"
	"time"
)

const fakeHome = "/home/fake"

// defaults returns what Lookup yields for alias with an empty config.
func defaults(alias string) HostConfig {
	return HostConfig{
		Alias:               alias,
		HostName:            alias,
		User:                localUser(),
		Port:                22,
		ServerAliveCountMax: 3,
	}
}

func mustParse(t *testing.T, text string) *Config {
	t.Helper()
	cfg, err := ParseConfig(strings.NewReader(text), fakeHome)
	if err != nil {
		t.Fatalf("ParseConfig: %v", err)
	}
	return cfg
}

func TestHosts(t *testing.T) {
	tests := []struct {
		name, config string
		want         []string
	}{
		{"empty", "", nil},
		{"global options", "User global\n", nil},
		{"order and multiple aliases", "Host a b c\nHost d\n", []string{"a", "b", "c", "d"}},
		{"wildcards and negations", "Host * ?.example !negative One\nHost two* thr?e !four\nHost Five\n", []string{"One", "Five"}},
		{"excluded by own block", "Host foo !FOO\nHost dev !d*\nHost Good !bad\nHost !* Nope\nHost foo\n", []string{"Good", "foo"}},
		{"first spelling wins", "Host Ora1 ora1 ORA1\nHost Bar\nHost oRa1 bAR\n", []string{"Ora1", "Bar"}},
		{"Match blocks", "User global\nMatch host hidden\nUser skipped\nHost First\nMatch host Hidden Second\nUser skipped\nHost Last\n", []string{"First", "Last"}},
		{"tokens stay literal", "Host %h %% %n\n", []string{"%h", "%%", "%n"}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			cfg, err := ParseConfig(strings.NewReader(tt.config), t.TempDir())
			if err != nil {
				t.Fatal(err)
			}
			if got := cfg.Hosts(); !reflect.DeepEqual(got, tt.want) {
				t.Errorf("Hosts() = %q, want %q", got, tt.want)
			}
		})
	}
	var cfg *Config
	if got := cfg.Hosts(); got != nil {
		t.Errorf("nil Config Hosts() = %q, want nil", got)
	}
	if got := new(Config).Hosts(); got != nil {
		t.Errorf("zero Config Hosts() = %q, want nil", got)
	}
}

func TestTargetConfig(t *testing.T) {
	home := t.TempDir()
	cfg, err := ParseConfig(strings.NewReader(`
Host ora1
  HostName 127.0.0.1
  User configured
  Port 2201
  IdentityFile ~/.ssh/id_%r_%p
  UserKnownHostsFile ~/.ssh/known_hosts
  HostKeyAlias KEY.EXAMPLE
  ProxyJump jump
  IdentitiesOnly yes
  ConnectTimeout 7
`), home)
	if err != nil {
		t.Fatal(err)
	}
	tests := []struct {
		spec, user string
		port       int
	}{
		{"ora1", "configured", 2201},
		{"bob@ora1", "bob", 2201},
		{"ora1:2222", "configured", 2222},
		{"bob@ora1:2222", "bob", 2222},
		{"ssh://bob@ora1:2222", "bob", 2222},
		{" \tora1\r\n", "configured", 2201},
	}
	for _, tt := range tests {
		t.Run(tt.spec, func(t *testing.T) {
			want := HostConfig{
				Alias: "ora1", HostName: "127.0.0.1", User: tt.user, Port: tt.port,
				IdentityFiles:       []string{filepath.Join(home, ".ssh", "id_"+tt.user+"_"+strconv.Itoa(tt.port))},
				UserKnownHostsFiles: []string{filepath.Join(home, ".ssh", "known_hosts")},
				HostKeyAlias:        "key.example", ProxyJump: "jump", IdentitiesOnly: true,
				ConnectTimeout: 7 * time.Second, ServerAliveCountMax: DefaultServerAliveCountMax,
			}
			got, err := cfg.Target(tt.spec)
			if err != nil || !reflect.DeepEqual(got, want) {
				t.Fatalf("Target(%q) = %+v, %v; want %+v", tt.spec, got, err, want)
			}
		})
	}
	for _, alias := range []string{"ora1", "Ora1", "other"} {
		got, err := cfg.Target(alias)
		if want := cfg.Lookup(alias); err != nil || !reflect.DeepEqual(got, want) {
			t.Errorf("Target(%q) = %+v, %v; want Lookup result %+v", alias, got, err, want)
		}
	}
}

func TestTargetNilConfig(t *testing.T) {
	var cfg *Config
	tests := []struct {
		spec, host, user string
		port             int
	}{
		{"host", "host", "", 22},
		{"user@host:2222", "host", "user", 2222},
		{"[::1]:2222", "::1", "", 2222},
		{"[::1]", "::1", "", 22},
		{"user@[::1]:2222", "::1", "user", 2222},
		{"::1", "::1", "", 22},
		{"2001:db8::1", "2001:db8::1", "", 22},
		{"[2001:db8::1]:2200", "2001:db8::1", "", 2200},
		{"[host]:2200", "host", "", 2200},
		{"ssh://user@host:2222", "host", "user", 2222},
		{"host:1", "host", "", 1},
		{"host:65535", "host", "", 65535},
		{strings.Repeat("a", 255), strings.Repeat("a", 255), "", 22},
		{strings.Repeat("界", 85), strings.Repeat("界", 85), "", 22},
	}
	for _, tt := range tests {
		t.Run(tt.spec, func(t *testing.T) {
			want := defaults(tt.host)
			want.Port = tt.port
			if tt.user != "" {
				want.User = tt.user
			}
			got, err := cfg.Target(tt.spec)
			if err != nil || !reflect.DeepEqual(got, want) {
				t.Fatalf("Target(%q) = %+v, %v; want %+v", tt.spec, got, err, want)
			}
		})
	}
}

func TestTargetErrors(t *testing.T) {
	var cfg *Config
	for _, spec := range []string{
		"", " \t\r\n", "host name", "user @host", "host\nname", "host\tname",
		"host\rname", "host\x00name", "host\x1bname", "host\x7fname", "host\u0080name", "host\u00a0name",
		"-host", "user@-host", "ssh://-host", "ssh://user@-host:22", "[-host]:22",
		"@host", "user@", ":22", "[]", "[]:22", "[::1", "[::1]junk", "ssh://",
		"host:0", "host:-1", "host:65536", "host:999999999999999999999999", "host:abc",
		"[::1]:0", "[::1]:65536", "a,b", "a,", ",a", "user,name@host",
		"host:", "user@host:", "[::1]:", "ssh://host:", "host:22:23", "a:b:c", "[host:1]:22", "1.2.3.4:5:6",
		strings.Repeat("a", 256), strings.Repeat("界", 86),
	} {
		t.Run(spec, func(t *testing.T) {
			got, err := cfg.Target(spec)
			if err == nil || !strings.HasPrefix(err.Error(), "ssh: ") || !reflect.DeepEqual(got, HostConfig{}) {
				t.Fatalf("Target(%q) = %+v, %v; want zero config and target error", spec, got, err)
			}
		})
	}
}

func TestLookup(t *testing.T) {
	home := func(elem ...string) string { return filepath.Join(append([]string{fakeHome}, elem...)...) }
	tests := []struct {
		name   string
		config string
		alias  string
		want   func(hc *HostConfig)
	}{
		{
			name:   "HostKeyAlias is lower case",
			config: "Host web\n  hOsTkEyAlIaS Key.Example\n",
			alias:  "web",
			want:   func(hc *HostConfig) { hc.HostKeyAlias = "key.example" },
		},
		{
			name:   "HostKeyAlias first value wins within and across blocks",
			config: "Host web\n  HostKeyAlias first\n  HostKeyAlias second\nHost *\n  HostKeyAlias third\n",
			alias:  "web",
			want:   func(hc *HostConfig) { hc.HostKeyAlias = "first" },
		},
		{
			name:   "global HostKeyAlias wins",
			config: "HostKeyAlias global\nHost web\n  HostKeyAlias local\n",
			alias:  "web",
			want:   func(hc *HostConfig) { hc.HostKeyAlias = "global" },
		},
		{
			name:   "HostKeyAlias Key=Value",
			config: "Host web\n  HostKeyAlias=Key.Example\n",
			alias:  "web",
			want:   func(hc *HostConfig) { hc.HostKeyAlias = "key.example" },
		},
		{
			name:   "HostKeyAlias does not expand tokens",
			config: "Host web\n  HostName real.example\n  HostKeyAlias %h-%n-%p-%%\n",
			alias:  "web",
			want: func(hc *HostConfig) {
				hc.HostName, hc.HostKeyAlias = "real.example", "%h-%n-%p-%%"
			},
		},
		{
			name:   "empty config gives defaults",
			config: "",
			alias:  "plain",
			want:   func(hc *HostConfig) {},
		},
		{
			name: "first value wins across blocks",
			config: `
Host web
  User alice
  Port 2222
Host *
  User bob
  Port 22
  HostName fallback.example
`,
			alias: "web",
			want: func(hc *HostConfig) {
				hc.User, hc.Port, hc.HostName = "alice", 2222, "fallback.example"
			},
		},
		{
			name: "first value wins within a block",
			config: `
Host web
  Port 1
  Port 2
`,
			alias: "web",
			want:  func(hc *HostConfig) { hc.Port = 1 },
		},
		{
			name: "options before the first Host apply to all and win",
			config: `
User global
Port 2200
Host web
  User alice
  HostName web.example
`,
			alias: "web",
			want: func(hc *HostConfig) {
				hc.User, hc.Port, hc.HostName = "global", 2200, "web.example"
			},
		},
		{
			name: "options before the first Host apply to other hosts",
			config: `
User global
Host web
  User alice
`,
			alias: "db",
			want:  func(hc *HostConfig) { hc.User = "global" },
		},
		{
			name: "star wildcard",
			config: `
Host *.example.com
  User star
`,
			alias: "a.b.example.com",
			want:  func(hc *HostConfig) { hc.User = "star" },
		},
		{
			name: "star wildcard needs the dot",
			config: `
Host *.example.com
  User star
`,
			alias: "example.com",
			want:  func(hc *HostConfig) {},
		},
		{
			name: "question mark matches one character",
			config: `
Host web?
  User q
`,
			alias: "web1",
			want:  func(hc *HostConfig) { hc.User = "q" },
		},
		{
			name: "question mark does not match two characters",
			config: `
Host web?
  User q
`,
			alias: "web12",
			want:  func(hc *HostConfig) {},
		},
		{
			name: "negation excludes the block",
			config: `
Host * !bastion
  ProxyJump bastion
`,
			alias: "bastion",
			want:  func(hc *HostConfig) {},
		},
		{
			name: "negation leaves other hosts",
			config: `
Host * !bastion
  ProxyJump bastion
`,
			alias: "web",
			want:  func(hc *HostConfig) { hc.ProxyJump = "bastion" },
		},
		{
			name: "negation alone matches nothing",
			config: `
Host !bastion
  User x
`,
			alias: "web",
			want:  func(hc *HostConfig) {},
		},
		{
			name: "several patterns on one Host line",
			config: `
Host foo bar
  User fb
`,
			alias: "bar",
			want:  func(hc *HostConfig) { hc.User = "fb" },
		},
		{
			name: "patterns and keywords are case-insensitive",
			config: `
HOST WEB
  hostNAME Web.Example
  USER Alice
`,
			alias: "web",
			want:  func(hc *HostConfig) { hc.HostName, hc.User = "Web.Example", "Alice" },
		},
		{
			name: "Key=Value forms",
			config: `
Host=web
  HostName=1.2.3.4
  Port = 2022
  User =carol
  ConnectTimeout= 7
`,
			alias: "web",
			want: func(hc *HostConfig) {
				hc.HostName, hc.Port, hc.User, hc.ConnectTimeout = "1.2.3.4", 2022, "carol", 7*time.Second
			},
		},
		{
			name: "quoted values with spaces",
			config: `
Host "web"
  IdentityFile "~/my keys/id one"
  User 'dan the man'
`,
			alias: "web",
			want: func(hc *HostConfig) {
				hc.IdentityFiles = []string{home("my keys", "id one")}
				hc.User = "dan the man"
			},
		},
		{
			name: "comments, blank lines, CRLF and BOM",
			config: "\uFEFF# leading comment\r\n\r\nHost web # trailing comment\r\n" +
				"  User alice   # who\r\n\t# indented comment\r\n  Port 2022\r\n",
			alias: "web",
			want:  func(hc *HostConfig) { hc.User, hc.Port = "alice", 2022 },
		},
		{
			name: "IdentityFile accumulates across blocks without duplicates",
			config: `
Host web
  IdentityFile ~/.ssh/web_key
  IdentityFile ~/.ssh/shared
Host *
  IdentityFile ~/.ssh/shared
  IdentityFile /abs/key
`,
			alias: "web",
			want: func(hc *HostConfig) {
				hc.IdentityFiles = []string{home(".ssh", "web_key"), home(".ssh", "shared"), filepath.FromSlash("/abs/key")}
			},
		},
		{
			name: "tilde and percent tokens",
			config: `
Host web
  HostName real.example
  User alice
  Port 2022
  IdentityFile %d/.ssh/%h_%r_%u
  IdentityFile ~/.ssh/id_%n_%p
  IdentityFile ~/100%%_%x
  UserKnownHostsFile ~/.ssh/kh_%h /abs/kh2
`,
			alias: "web",
			want: func(hc *HostConfig) {
				hc.HostName, hc.User, hc.Port = "real.example", "alice", 2022
				hc.IdentityFiles = []string{
					home(".ssh", "real.example_alice_"+localUser()),
					home(".ssh", "id_web_2022"),
					home("100%_%x"),
				}
				hc.UserKnownHostsFiles = []string{home(".ssh", "kh_real.example"), filepath.FromSlash("/abs/kh2")}
			},
		},
		{
			name: "expanded paths are cleaned, so spellings of one file are one entry",
			config: `
Host web
  IdentityFile %d//.ssh/./shared
  IdentityFile ~/.ssh/shared
  IdentityFile ~/.ssh/sub/../other
  IdentityFile /abs//dir/./key
  UserKnownHostsFile %d/.ssh/x/../known_hosts
`,
			alias: "web",
			want: func(hc *HostConfig) {
				hc.IdentityFiles = []string{home(".ssh", "shared"), home(".ssh", "other"), filepath.FromSlash("/abs/dir/key")}
				hc.UserKnownHostsFiles = []string{home(".ssh", "known_hosts")}
			},
		},
		{
			name: "relative paths resolve against home",
			config: `
IdentityFile keys/id
`,
			alias: "web",
			want:  func(hc *HostConfig) { hc.IdentityFiles = []string{home("keys", "id")} },
		},
		{
			name: "UserKnownHostsFile first line wins",
			config: `
Host web
  UserKnownHostsFile ~/a ~/b
Host *
  UserKnownHostsFile ~/c
`,
			alias: "web",
			want:  func(hc *HostConfig) { hc.UserKnownHostsFiles = []string{home("a"), home("b")} },
		},
		{
			name: "UserKnownHostsFile none",
			config: `
UserKnownHostsFile none
`,
			alias: "web",
			want:  func(hc *HostConfig) { hc.UserKnownHostsFiles = []string{"none"} },
		},
		{
			name: "HostName expands %h to the alias",
			config: `
Host *.lan
  HostName %h.example.com
`,
			alias: "nas.lan",
			want:  func(hc *HostConfig) { hc.HostName = "nas.lan.example.com" },
		},
		{
			name: "Match block is skipped until the next Host",
			config: `
Host web
  User alice
Match host web
  User mallory
  Port 9999
  Bogus garbage
Match all
  Port 8888
Host web
  Port 2222
`,
			alias: "web",
			want:  func(hc *HostConfig) { hc.User, hc.Port = "alice", 2222 },
		},
		{
			name: "Include and unknown keywords are ignored",
			config: `
Include ~/.ssh/config.d/*
ForwardAgent yes
SomeFutureKeyword
Host web
  User alice
`,
			alias: "web",
			want:  func(hc *HostConfig) { hc.User = "alice" },
		},
		{
			name: "ProxyJump none wins over a later ProxyJump",
			config: `
Host internal
  ProxyJump none
Host *
  ProxyJump bastion
`,
			alias: "internal",
			want:  func(hc *HostConfig) { hc.ProxyJump = "none" },
		},
		{
			name: "ProxyJump from a later block",
			config: `
Host internal
  ProxyJump none
Host *
  ProxyJump alice@bastion:2222,[::1]:22
`,
			alias: "web",
			want:  func(hc *HostConfig) { hc.ProxyJump = "alice@bastion:2222,[::1]:22" },
		},
		{
			name: "ProxyCommand and ProxyJump compete",
			config: `
Host web
  ProxyCommand nc %h %p
Host *
  ProxyJump bastion
`,
			alias: "web",
			want:  func(hc *HostConfig) { hc.ProxyCommand = "nc %h %p" },
		},
		{
			name: "other supported keywords",
			config: `
Host web
  IdentitiesOnly yes
  StrictHostKeyChecking accept-new
  ServerAliveInterval 1m30s
  ServerAliveCountMax 5
  ConnectTimeout 10
`,
			alias: "web",
			want: func(hc *HostConfig) {
				hc.IdentitiesOnly = true
				hc.StrictHostKeyChecking = "accept-new"
				hc.ServerAliveInterval = 90 * time.Second
				hc.ServerAliveCountMax = 5
				hc.ConnectTimeout = 10 * time.Second
			},
		},
		{
			name: "explicit ServerAliveCountMax 0 is kept",
			config: `
ServerAliveCountMax 0
`,
			alias: "web",
			want:  func(hc *HostConfig) { hc.ServerAliveCountMax = 0 },
		},
		{
			name: "IdentityFile none",
			config: `
Host web
  IdentityFile none
`,
			alias: "web",
			want:  func(hc *HostConfig) { hc.IdentityFiles = []string{"none"} },
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			cfg := mustParse(t, tt.config)
			want := defaults(tt.alias)
			tt.want(&want)
			got := cfg.Lookup(tt.alias)
			if !reflect.DeepEqual(got, want) {
				t.Errorf("Lookup(%q)\n got  %+v\n want %+v", tt.alias, got, want)
			}
		})
	}
}

func TestParseConfigErrors(t *testing.T) {
	tests := []struct {
		name, config, wantErr string
	}{
		{"Host without pattern", "Host\n", "line 1: Host needs"},
		{"bad port", "Host a\n  Port http\n", "line 2: bad port"},
		{"port out of range", "Port 70000\n", "line 1: bad port"},
		{"unterminated quote", "User \"alice\n", "line 1: unterminated quote"},
		{"bad interval", "\nServerAliveInterval 5x\n", "line 2: bad serveraliveinterval"},
		{"bad count", "ServerAliveCountMax -1\n", "line 1: bad serveralivecountmax"},
		{"bad yes/no", "IdentitiesOnly maybe\n", "line 1: bad identitiesonly"},
		{"bad ProxyJump", "ProxyJump alice@:22\n", "line 1: bad ProxyJump"},
		{"two values", "HostName a b\n", "line 1: hostname takes exactly one argument"},
		{"missing value", "User\n", "line 1: user takes exactly one argument"},
		{"HostKeyAlias missing value", "HostKeyAlias\n", "line 1: hostkeyalias takes exactly one argument"},
		{"HostKeyAlias two values", "HostKeyAlias a b\n", "line 1: hostkeyalias takes exactly one argument"},
		{"none with others", "UserKnownHostsFile ~/a none\n", "line 1: UserKnownHostsFile \"none\""},
		{"UTF-16LE", "\xff\xfe" + utf16LE("Host web\r\n  User ubuntu\r\n"), "line 1: the file is UTF-16"},
		{"UTF-16BE BOM", "\xfe\xff\x00H\x00o\x00s\x00t\n", "line 1: the file is UTF-16"},
		{"UTF-16 block appended", "Host a\n  User u\n" + utf16LE("Host web\n"), "line 3: the file is UTF-16"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			_, err := ParseConfig(strings.NewReader(tt.config), fakeHome)
			if err == nil || !strings.Contains(err.Error(), tt.wantErr) {
				t.Fatalf("ParseConfig error = %v, want containing %q", err, tt.wantErr)
			}
		})
	}
}

// utf16LE encodes s as UTF-16LE (ASCII only), as Windows PowerShell 5.1's
// > writes it.
func utf16LE(s string) string {
	var b strings.Builder
	for _, r := range s {
		b.WriteByte(byte(r))
		b.WriteByte(0)
	}
	return b.String()
}

func TestSplitArgs(t *testing.T) {
	tests := []struct {
		in   string
		want []string
	}{
		{`a b  c`, []string{"a", "b", "c"}},
		{`"a b" 'c d'`, []string{"a b", "c d"}},
		{`a"b c"d`, []string{"ab cd"}},
		{`C:\Users\me\.ssh\id`, []string{`C:\Users\me\.ssh\id`}},
		{`a\ b \"q\" \\`, []string{"a b", `"q"`, `\`}},
		{`a # comment "unterminated`, []string{"a"}},
		{`a#b`, []string{"a#b"}},
		{`""`, []string{""}},
		{``, nil},
	}
	for _, tt := range tests {
		got, err := splitArgs(tt.in)
		if err != nil {
			t.Errorf("splitArgs(%q): %v", tt.in, err)
			continue
		}
		if !reflect.DeepEqual(got, tt.want) {
			t.Errorf("splitArgs(%q) = %q, want %q", tt.in, got, tt.want)
		}
	}
}

func TestMatchPattern(t *testing.T) {
	tests := []struct {
		pattern, s string
		want       bool
	}{
		{"*", "", true},
		{"*", "anything", true},
		{"web", "web", true},
		{"web", "web1", false},
		{"web*", "web", true},
		{"web*", "webserver", true},
		{"*.example.com", "a.example.com", true},
		{"*.example.com", "example.com", false},
		{"w?b", "web", true},
		{"w?b", "wb", false},
		{"*a*b*c", "xxaxxbxxc", true},
		{"*a*b*c", "xxaxxcxxb", false},
		{"10.0.*.?", "10.0.12.3", true},
	}
	for _, tt := range tests {
		if got := matchPattern(tt.pattern, tt.s); got != tt.want {
			t.Errorf("matchPattern(%q, %q) = %v, want %v", tt.pattern, tt.s, got, tt.want)
		}
	}
}

func TestParseTime(t *testing.T) {
	tests := []struct {
		in   string
		want time.Duration
		ok   bool
	}{
		{"15", 15 * time.Second, true},
		{"90s", 90 * time.Second, true},
		{"1m30s", 90 * time.Second, true},
		{"1H", time.Hour, true},
		{"1d1w", 8 * 24 * time.Hour, true},
		{"", 0, false},
		{"5x", 0, false},
		{"m", 0, false},
		{"-5", 0, false},
	}
	for _, tt := range tests {
		got, err := parseTime(tt.in)
		if (err == nil) != tt.ok || got != tt.want {
			t.Errorf("parseTime(%q) = %v, %v; want %v, ok=%v", tt.in, got, err, tt.want, tt.ok)
		}
	}
}

func TestParseJump(t *testing.T) {
	tests := []struct {
		in   string
		want jumpSpec
		ok   bool
	}{
		{"bastion", jumpSpec{host: "bastion"}, true},
		{"alice@bastion", jumpSpec{user: "alice", host: "bastion"}, true},
		{"alice@bastion:2222", jumpSpec{user: "alice", host: "bastion", port: 2222}, true},
		{"ssh://alice@bastion:2222", jumpSpec{user: "alice", host: "bastion", port: 2222}, true},
		{"a@b@bastion", jumpSpec{user: "a@b", host: "bastion"}, true},
		{"[::1]:2222", jumpSpec{host: "::1", port: 2222}, true},
		{"[::1]", jumpSpec{host: "::1"}, true},
		{"::1", jumpSpec{host: "::1"}, true},
		{"@bastion", jumpSpec{}, false},
		{"alice@", jumpSpec{}, false},
		{"bastion:0", jumpSpec{}, false},
		{"bastion:x", jumpSpec{}, false},
		{"[::1", jumpSpec{}, false},
		{"[::1]x", jumpSpec{}, false},
	}
	for _, tt := range tests {
		got, err := parseJump(tt.in)
		if (err == nil) != tt.ok || (tt.ok && got != tt.want) {
			t.Errorf("parseJump(%q) = %+v, %v; want %+v, ok=%v", tt.in, got, err, tt.want, tt.ok)
		}
	}
	specs, err := parseJumpList("a, b@c:2")
	if err != nil || len(specs) != 2 || specs[0].host != "a" || specs[1] != (jumpSpec{user: "b", host: "c", port: 2}) {
		t.Errorf("parseJumpList = %+v, %v", specs, err)
	}
}

func TestLoadConfig(t *testing.T) {
	cfg, err := LoadConfig(filepath.Join(t.TempDir(), "missing"))
	if err != nil {
		t.Fatalf("LoadConfig(missing): %v", err)
	}
	if got := cfg.Lookup("web"); got.HostName != "web" || got.Port != 22 {
		t.Errorf("Lookup on empty config = %+v", got)
	}

	path := filepath.Join(t.TempDir(), "config")
	if err := os.WriteFile(path, []byte("Host web\n  Port 2022\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	cfg, err = LoadConfig(path)
	if err != nil {
		t.Fatalf("LoadConfig: %v", err)
	}
	if got := cfg.Lookup("web").Port; got != 2022 {
		t.Errorf("Port = %d, want 2022", got)
	}

	if err := os.WriteFile(path, []byte("Port nope\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	if _, err := LoadConfig(path); err == nil || !strings.Contains(err.Error(), path) {
		t.Errorf("LoadConfig(bad) error = %v, want one naming the file", err)
	}

	p, err := DefaultConfigPath()
	if err != nil || filepath.Base(p) != "config" || filepath.Base(filepath.Dir(p)) != ".ssh" {
		t.Errorf("DefaultConfigPath = %q, %v", p, err)
	}
}

func TestNilConfigLookup(t *testing.T) {
	var cfg *Config
	if got, want := cfg.Lookup("web"), defaults("web"); !reflect.DeepEqual(got, want) {
		t.Errorf("nil Config Lookup = %+v, want %+v", got, want)
	}
}
