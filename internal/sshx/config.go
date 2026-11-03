package sshx

import (
	"bufio"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"net/netip"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"time"
	"unicode"
)

// Defaults applied by Lookup and Dial.
const (
	DefaultPort                = 22
	DefaultServerAliveCountMax = 3
)

// HostConfig is the resolved configuration for one host alias.
type HostConfig struct {
	// Alias is the name that was looked up.
	Alias string
	// HostName is the real host name or address; Alias when unset. The %h
	// token expands to the alias.
	HostName string
	// HostKeyAlias replaces HostName for known_hosts and certificate principals,
	// without a port. It is lower case and does not expand tokens.
	HostKeyAlias string
	// User is the remote user; the current local user when unset.
	User string
	// Port is the remote port; 22 when unset.
	Port int
	// IdentityFiles lists the explicit IdentityFile values in order, with ~
	// and tokens expanded and duplicates removed. Empty means "try the
	// default key files". A "none" entry means no key file.
	IdentityFiles []string
	// IdentitiesOnly restricts agent keys to the configured identity files.
	IdentitiesOnly bool
	// IdentityAgent selects an agent socket, "none", or "SSH_AUTH_SOCK".
	// Empty uses SSH_AUTH_SOCK, then the platform default.
	IdentityAgent string
	// ProxyJump is the comma-separated list of jump hosts; "" or "none"
	// means a direct connection.
	ProxyJump string
	// ProxyCommand is recorded only so that Dial can refuse it: it competes
	// with ProxyJump (whichever comes first wins) and is not supported.
	ProxyCommand string
	// UserKnownHostsFiles lists the known_hosts files, expanded. Empty means
	// the defaults (~/.ssh/known_hosts and ~/.ssh/known_hosts2); "none"
	// means no file, so every host is unknown.
	UserKnownHostsFiles []string
	// StrictHostKeyChecking is the value as written, "" when unset. It is
	// informational only: host keys are always checked strictly.
	StrictHostKeyChecking string
	// ServerAliveInterval is 0 when unset.
	ServerAliveInterval time.Duration
	// ServerAliveCountMax is 3 when unset.
	ServerAliveCountMax int
	// ConnectTimeout is 0 when unset.
	ConnectTimeout time.Duration
}

// Config is a parsed ssh_config file. The zero value is an empty
// configuration; a Config is safe for concurrent use.
type Config struct {
	home   string
	blocks []block
}

// block is a Host block; the implicit first block (options before any Host
// line) has no patterns and matches every host.
type block struct {
	patterns []hostPattern
	all      bool
	opts     []option
}

type hostPattern struct {
	original string // as written, for the host list
	pattern  string // lower case
	negate   bool
}

type option struct {
	key  string // canonical lower-case keyword
	val  any    // parsed value, see parseValue
	line int
}

// Keywords understood by the parser, in lower case.
const (
	kwHost                  = "host"
	kwMatch                 = "match"
	kwInclude               = "include"
	kwHostName              = "hostname"
	kwHostKeyAlias          = "hostkeyalias"
	kwUser                  = "user"
	kwPort                  = "port"
	kwIdentityFile          = "identityfile"
	kwIdentityAgent         = "identityagent"
	kwIdentitiesOnly        = "identitiesonly"
	kwProxyJump             = "proxyjump"
	kwProxyCommand          = "proxycommand"
	kwUserKnownHostsFile    = "userknownhostsfile"
	kwStrictHostKeyChecking = "stricthostkeychecking"
	kwServerAliveInterval   = "serveraliveinterval"
	kwServerAliveCountMax   = "serveralivecountmax"
	kwConnectTimeout        = "connecttimeout"
)

// DefaultConfigPath returns <home>/.ssh/config.
func DefaultConfigPath() (string, error) {
	home, err := os.UserHomeDir()
	if err != nil {
		return "", fmt.Errorf("ssh config: %w", err)
	}
	return filepath.Join(home, ".ssh", "config"), nil
}

// LoadConfig reads the ssh_config file at path, using the current user's
// home directory for ~ and %d. A missing file yields an empty Config.
func LoadConfig(path string) (*Config, error) {
	home, err := os.UserHomeDir()
	if err != nil {
		return nil, fmt.Errorf("ssh config: %w", err)
	}
	f, err := os.Open(path)
	if errors.Is(err, fs.ErrNotExist) {
		return &Config{home: home}, nil
	}
	if err != nil {
		return nil, fmt.Errorf("ssh config: %w", err)
	}
	defer f.Close()
	cfg, err := ParseConfig(f, home)
	if err != nil {
		return nil, fmt.Errorf("ssh config %s: %w", path, err)
	}
	return cfg, nil
}

// ParseConfig parses an ssh_config file. home is used to expand ~ and %d and
// to find the default key and known_hosts files. A malformed line or an
// invalid value for a supported keyword is an error naming the line.
func ParseConfig(r io.Reader, home string) (*Config, error) {
	cfg := &Config{home: home, blocks: []block{{all: true}}}
	sc := bufio.NewScanner(r)
	sc.Buffer(make([]byte, 0, 4096), 1<<20)
	inMatch := false
	for n := 1; sc.Scan(); n++ {
		line := sc.Text()
		if n == 1 {
			line = strings.TrimPrefix(line, "\uFEFF") // BOM written by Windows editors
		}
		// Windows PowerShell 5.1's > and >>, and Notepad's "Unicode", write
		// UTF-16: every line would be an unknown keyword, skipped, and the
		// file silently ignored. OpenSSH refuses it too.
		if strings.HasPrefix(line, "\xff\xfe") || strings.HasPrefix(line, "\xfe\xff") || strings.IndexByte(line, 0) >= 0 {
			return nil, fmt.Errorf("line %d: the file is UTF-16 (or has NUL bytes); save it as UTF-8", n)
		}
		key, args, err := splitLine(line)
		if err != nil {
			return nil, fmt.Errorf("line %d: %w", n, err)
		}
		if key == "" {
			continue
		}
		switch key {
		case kwHost:
			if len(args) == 0 {
				return nil, fmt.Errorf("line %d: Host needs at least one pattern", n)
			}
			b := block{}
			for _, a := range args {
				p := hostPattern{original: a, pattern: strings.ToLower(a)}
				if strings.HasPrefix(p.pattern, "!") {
					p.negate, p.pattern = true, p.pattern[1:]
				}
				b.patterns = append(b.patterns, p)
			}
			cfg.blocks = append(cfg.blocks, b)
			inMatch = false
			continue
		case kwMatch:
			inMatch = true
			continue
		case kwInclude:
			continue
		}
		if inMatch {
			continue
		}
		val, known, err := parseValue(key, args)
		if err != nil {
			return nil, fmt.Errorf("line %d: %w", n, err)
		}
		if !known {
			continue
		}
		b := &cfg.blocks[len(cfg.blocks)-1]
		b.opts = append(b.opts, option{key: key, val: val, line: n})
	}
	if err := sc.Err(); err != nil {
		return nil, err
	}
	return cfg, nil
}

// splitLine splits a configuration line into its lower-case keyword and its
// arguments. It returns an empty keyword for blank and comment lines.
func splitLine(line string) (string, []string, error) {
	s := strings.TrimLeft(line, " \t\f\r\n")
	if s == "" || s[0] == '#' {
		return "", nil, nil
	}
	end := strings.IndexAny(s, " \t\f\r\n=")
	if end < 0 {
		end = len(s)
	}
	key := strings.ToLower(s[:end])
	rest := strings.TrimLeft(s[end:], " \t\f\r\n")
	if strings.HasPrefix(rest, "=") {
		rest = strings.TrimLeft(rest[1:], " \t\f\r\n")
	}
	args, err := splitArgs(rest)
	if err != nil {
		return "", nil, err
	}
	return key, args, nil
}

// splitArgs splits arguments like OpenSSH's argv_split: whitespace
// separates, ' and " quote, backslash escapes quotes, backslash and (outside
// quotes) space, any other backslash is kept, and an argument that starts
// with # ends the line.
func splitArgs(s string) ([]string, error) {
	var args []string
	i := 0
	for {
		for i < len(s) && isSpace(s[i]) {
			i++
		}
		if i >= len(s) || s[i] == '#' {
			return args, nil
		}
		var b strings.Builder
		var quote byte
	arg:
		for ; i < len(s); i++ {
			c := s[i]
			switch {
			case c == '\\' && i+1 < len(s) && (s[i+1] == '\'' || s[i+1] == '"' || s[i+1] == '\\' || (quote == 0 && s[i+1] == ' ')):
				i++
				b.WriteByte(s[i])
			case quote == 0 && isSpace(c):
				break arg
			case quote == 0 && (c == '"' || c == '\''):
				quote = c
			case quote != 0 && c == quote:
				quote = 0
			default:
				b.WriteByte(c)
			}
		}
		if quote != 0 {
			return nil, errors.New("unterminated quote")
		}
		args = append(args, b.String())
	}
}

func isSpace(c byte) bool {
	return c == ' ' || c == '\t' || c == '\f' || c == '\r' || c == '\n'
}

// parseValue validates the arguments of a supported keyword and returns the
// parsed value: string, int, bool, time.Duration or []string. known is false
// for keywords this package ignores.
func parseValue(key string, args []string) (val any, known bool, err error) {
	switch key {
	case kwHostName, kwHostKeyAlias, kwUser, kwIdentityFile, kwIdentityAgent, kwStrictHostKeyChecking, kwProxyJump,
		kwPort, kwIdentitiesOnly, kwServerAliveInterval, kwServerAliveCountMax, kwConnectTimeout:
		if len(args) != 1 {
			return nil, true, fmt.Errorf("%s takes exactly one argument", key)
		}
	case kwProxyCommand, kwUserKnownHostsFile:
		if len(args) == 0 {
			return nil, true, fmt.Errorf("%s needs an argument", key)
		}
	default:
		return nil, false, nil
	}
	switch key {
	case kwPort:
		p, err := strconv.Atoi(args[0])
		if err != nil || p < 1 || p > 65535 {
			return nil, true, fmt.Errorf("bad port %q", args[0])
		}
		return p, true, nil
	case kwIdentitiesOnly:
		switch strings.ToLower(args[0]) {
		case "yes", "true":
			return true, true, nil
		case "no", "false":
			return false, true, nil
		}
		return nil, true, fmt.Errorf("bad %s value %q (want yes or no)", key, args[0])
	case kwServerAliveInterval, kwConnectTimeout:
		d, err := parseTime(args[0])
		if err != nil {
			return nil, true, fmt.Errorf("bad %s value %q: %w", key, args[0], err)
		}
		return d, true, nil
	case kwServerAliveCountMax:
		n, err := strconv.Atoi(args[0])
		if err != nil || n < 0 {
			return nil, true, fmt.Errorf("bad %s value %q", key, args[0])
		}
		return n, true, nil
	case kwProxyJump:
		if !strings.EqualFold(args[0], "none") {
			if _, err := parseJumpList(args[0]); err != nil {
				return nil, true, err
			}
		}
		return args[0], true, nil
	case kwProxyCommand:
		return strings.Join(args, " "), true, nil
	case kwUserKnownHostsFile:
		for i, a := range args {
			if strings.EqualFold(a, "none") && (i > 0 || len(args) > 1) {
				return nil, true, errors.New(`UserKnownHostsFile "none" must be the only argument`)
			}
		}
		return slices.Clone(args), true, nil
	default:
		return args[0], true, nil
	}
}

// parseTime parses an OpenSSH time value: a sequence of numbers each with an
// optional unit s, m, h, d or w (case-insensitive); no unit means seconds.
func parseTime(s string) (time.Duration, error) {
	if s == "" {
		return 0, errors.New("empty")
	}
	var total time.Duration
	for s != "" {
		i := 0
		for i < len(s) && s[i] >= '0' && s[i] <= '9' {
			i++
		}
		if i == 0 {
			return 0, errors.New("expected a number")
		}
		n, err := strconv.ParseInt(s[:i], 10, 32)
		if err != nil {
			return 0, err
		}
		unit := time.Second
		s = s[i:]
		if s != "" {
			switch s[0] {
			case 's', 'S':
			case 'm', 'M':
				unit = time.Minute
			case 'h', 'H':
				unit = time.Hour
			case 'd', 'D':
				unit = 24 * time.Hour
			case 'w', 'W':
				unit = 7 * 24 * time.Hour
			default:
				return 0, fmt.Errorf("unknown unit %q", s[0])
			}
			s = s[1:]
		}
		total += time.Duration(n) * unit
		if total < 0 || total > 365*24*time.Hour {
			return 0, errors.New("too large")
		}
	}
	return total, nil
}

// matches reports whether the block applies to the lower-case alias.
func (b *block) matches(alias string) bool {
	if b.all {
		return true
	}
	matched := false
	for _, p := range b.patterns {
		if !matchPattern(p.pattern, alias) {
			continue
		}
		if p.negate {
			return false
		}
		matched = true
	}
	return matched
}

// matchPattern matches s against a pattern with the * (any run of
// characters) and ? (any one character) wildcards.
func matchPattern(pattern, s string) bool {
	p, i := 0, 0
	star, mark := -1, 0
	for i < len(s) {
		switch {
		case p < len(pattern) && (pattern[p] == '?' || pattern[p] == s[i]):
			p++
			i++
		case p < len(pattern) && pattern[p] == '*':
			star, mark = p, i
			p++
		case star >= 0:
			p = star + 1
			mark++
			i = mark
		default:
			return false
		}
	}
	for p < len(pattern) && pattern[p] == '*' {
		p++
	}
	return p == len(pattern)
}

// Hosts lists literal Host aliases in file order, preserving the first spelling
// of each case-insensitive name. Patterns excluded by their own block are skipped.
// A nil Config or one with no literal aliases returns nil. Tokens are not expanded.
func (c *Config) Hosts() []string {
	if c == nil {
		return nil
	}
	var hosts []string
	seen := make(map[string]bool)
	for i := range c.blocks {
		b := &c.blocks[i]
		for _, p := range b.patterns {
			if p.negate || strings.ContainsAny(p.pattern, "*?") || seen[p.pattern] || !b.matches(p.pattern) {
				continue
			}
			seen[p.pattern] = true
			hosts = append(hosts, p.original)
		}
	}
	return hosts
}

// Target resolves one [user@]host[:port] target using the ProxyJump syntax,
// including ssh:// and bracketed IPv6. Explicit user and port override the config.
// It trims surrounding whitespace and rejects empty targets, targets over 255
// bytes, internal whitespace or controls, multiple hops and hosts starting with -.
// A nil Config uses the same defaults as Lookup.
func (c *Config) Target(spec string) (HostConfig, error) {
	spec = strings.TrimSpace(spec)
	if len(spec) == 0 || len(spec) > 255 {
		return HostConfig{}, errors.New("ssh: target must be 1-255 bytes")
	}
	for _, r := range spec {
		if unicode.IsSpace(r) || unicode.IsControl(r) {
			return HostConfig{}, errors.New("ssh: target must not contain whitespace or control characters")
		}
	}
	if strings.Contains(spec, ",") {
		return HostConfig{}, errors.New("ssh: target must contain exactly one host")
	}
	if strings.HasSuffix(spec, ":") {
		return HostConfig{}, errors.New("ssh: target port must not be empty")
	}
	hop, err := parseJump(spec)
	if err != nil {
		return HostConfig{}, fmt.Errorf("ssh: invalid target: %w", err)
	}
	if strings.HasPrefix(hop.host, "-") {
		return HostConfig{}, errors.New("ssh: target host must not start with -")
	}
	// A host with colons can only be an IPv6 address: "host:22:23" is not
	// one host and a port.
	if strings.Contains(hop.host, ":") {
		if ip, err := netip.ParseAddr(hop.host); err != nil || !ip.Is6() {
			return HostConfig{}, errors.New("ssh: target host must be a name or an address; put an IPv6 address in brackets to give a port")
		}
	}
	return c.lookup(hop.host, hop.user, hop.port), nil
}

// Lookup resolves the configuration for alias: the first value obtained for
// each keyword over all matching blocks, then the defaults.
func (c *Config) Lookup(alias string) HostConfig {
	return c.lookup(alias, "", 0)
}

// lookup is Lookup with a user and port that take precedence over the file,
// as given on a ProxyJump hop ("user@host:port").
func (c *Config) lookup(alias, user string, port int) HostConfig {
	hc := HostConfig{Alias: alias, User: user, Port: port}
	seen := map[string]bool{kwUser: user != "", kwPort: port != 0}
	proxySet := false
	var identities []string
	if c != nil {
		lower := strings.ToLower(alias)
		for i := range c.blocks {
			b := &c.blocks[i]
			if !b.matches(lower) {
				continue
			}
			for _, o := range b.opts {
				switch o.key {
				case kwIdentityFile:
					identities = append(identities, o.val.(string))
					continue
				case kwProxyJump, kwProxyCommand:
					// The two compete: whichever comes first wins.
					if proxySet {
						continue
					}
					proxySet = true
				}
				if seen[o.key] {
					continue
				}
				seen[o.key] = true
				switch o.key {
				case kwHostName:
					hc.HostName = o.val.(string)
				case kwHostKeyAlias:
					hc.HostKeyAlias = strings.ToLower(o.val.(string))
				case kwUser:
					hc.User = o.val.(string)
				case kwPort:
					hc.Port = o.val.(int)
				case kwIdentityAgent:
					hc.IdentityAgent = o.val.(string)
				case kwIdentitiesOnly:
					hc.IdentitiesOnly = o.val.(bool)
				case kwProxyJump:
					hc.ProxyJump = o.val.(string)
				case kwProxyCommand:
					hc.ProxyCommand = o.val.(string)
				case kwUserKnownHostsFile:
					hc.UserKnownHostsFiles = slices.Clone(o.val.([]string))
				case kwStrictHostKeyChecking:
					hc.StrictHostKeyChecking = o.val.(string)
				case kwServerAliveInterval:
					hc.ServerAliveInterval = o.val.(time.Duration)
				case kwServerAliveCountMax:
					hc.ServerAliveCountMax = o.val.(int)
				case kwConnectTimeout:
					hc.ConnectTimeout = o.val.(time.Duration)
				}
			}
		}
	}

	if hc.HostName == "" {
		hc.HostName = alias
	} else {
		hc.HostName = expandTokens(hc.HostName, map[byte]func() string{
			'h': func() string { return alias },
		})
	}
	if hc.User == "" {
		hc.User = localUser()
	}
	if hc.Port == 0 {
		hc.Port = DefaultPort
	}
	if !seen[kwServerAliveCountMax] {
		hc.ServerAliveCountMax = DefaultServerAliveCountMax
	}

	home := ""
	if c != nil {
		home = c.home
	}
	tokens := pathTokens(home, hc)
	switch {
	case hc.IdentityAgent == "", strings.EqualFold(hc.IdentityAgent, "none"), hc.IdentityAgent == "SSH_AUTH_SOCK":
	case strings.HasPrefix(hc.IdentityAgent, "$"):
		name := strings.TrimPrefix(hc.IdentityAgent, "$")
		if strings.HasPrefix(name, "{") && strings.HasSuffix(name, "}") {
			name = name[1 : len(name)-1]
		}
		hc.IdentityAgent = os.Getenv(name)
		if hc.IdentityAgent == "" {
			hc.IdentityAgent = "none"
		}
	default:
		hc.IdentityAgent = expandPath(hc.IdentityAgent, home, tokens)
	}
	for _, f := range identities {
		f = expandPath(f, home, tokens)
		if !slices.Contains(hc.IdentityFiles, f) {
			hc.IdentityFiles = append(hc.IdentityFiles, f)
		}
	}
	for i, f := range hc.UserKnownHostsFiles {
		hc.UserKnownHostsFiles[i] = expandPath(f, home, tokens)
	}
	return hc
}

// pathTokens returns the % tokens for IdentityFile and UserKnownHostsFile.
func pathTokens(home string, hc HostConfig) map[byte]func() string {
	return map[byte]func() string{
		'd': func() string { return home },
		'u': localUser,
		'h': func() string { return hc.HostName },
		'r': func() string { return hc.User },
		'p': func() string { return strconv.Itoa(hc.Port) },
		'n': func() string { return hc.Alias },
		'l': func() string {
			h, _ := os.Hostname()
			return h
		},
		'L': func() string {
			h, _ := os.Hostname()
			short, _, _ := strings.Cut(h, ".")
			return short
		},
	}
}

// expandTokens replaces %x tokens; %% is a literal %, unknown tokens are kept
// as written.
func expandTokens(s string, tokens map[byte]func() string) string {
	if !strings.Contains(s, "%") {
		return s
	}
	var b strings.Builder
	for i := 0; i < len(s); i++ {
		if s[i] != '%' || i+1 >= len(s) {
			b.WriteByte(s[i])
			continue
		}
		i++
		if f, ok := tokens[s[i]]; ok {
			b.WriteString(f())
		} else if s[i] == '%' {
			b.WriteByte('%')
		} else {
			b.WriteByte('%')
			b.WriteByte(s[i])
		}
	}
	return b.String()
}

// expandPath expands a leading ~ and the tokens of a local file path,
// resolves a relative result against home and cleans it, so that on Windows
// "%d/.ssh/id" and "~/.ssh/id" both end up as C:\Users\me\.ssh\id. "none" is
// returned unchanged.
func expandPath(p, home string, tokens map[byte]func() string) string {
	if strings.EqualFold(p, "none") {
		return p
	}
	if home != "" {
		switch {
		case p == "~":
			p = home
		case strings.HasPrefix(p, "~/"), strings.HasPrefix(p, `~\`):
			p = filepath.Join(home, p[2:])
		}
	}
	p = expandTokens(p, tokens)
	if p == "" {
		return p
	}
	if home != "" && !isRooted(p) {
		p = filepath.Join(home, p)
	}
	return filepath.Clean(p)
}

// isRooted reports whether p is absolute, starts at a root or names a drive
// (on Windows "\dir" and "C:dir" are not absolute but must not be joined to
// home either).
func isRooted(p string) bool {
	return filepath.IsAbs(p) || p[0] == '/' || p[0] == '\\' || filepath.VolumeName(p) != "" || p[0] == '~'
}
