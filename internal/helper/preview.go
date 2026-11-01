package helper

import (
	"encoding/json"
	"fmt"
	"net/url"
	"strconv"
	"strings"
	"unicode/utf8"

	"glaterm/internal/proto"
)

// defaultConfirmWait is how long a command that may need the user waits
// for them unless --wait says otherwise (§7.1).
const defaultConfirmWait = 60

// preview opens a page in the terminal's preview pane (preview.open,
// §5.5).
func (c *cli) preview(args []string) int {
	f, err := parseArgs(args, flagSpec{"title": true, "port-wait": true, "wait": true, "no-reload": false, "json": false})
	if err != nil {
		return c.usageError(err.Error(), usagePreview)
	}
	if f.help {
		fmt.Fprintf(c.stdout, "%s\n%s", usagePreview, previewFlagsHelp)
		return proto.ExitOK
	}
	switch len(f.args) {
	case 0:
		return c.usageError("missing target: a port or a URL", usagePreview)
	case 1:
	default:
		return c.usageError("preview takes one target", usagePreview)
	}
	target, err := NormalizePreviewTarget(f.args[0])
	if err != nil {
		return c.usageError(err.Error(), usagePreview)
	}
	params := proto.PreviewOpenParams{URL: target, Title: f.values["title"]}
	if utf8.RuneCountInString(params.Title) > proto.MaxTitleLen {
		return c.usageError(fmt.Sprintf("--title is longer than %d characters", proto.MaxTitleLen), usagePreview)
	}
	if params.PortWait, _, err = f.seconds("port-wait", proto.MaxPortWait); err != nil {
		return c.usageError(err.Error(), usagePreview)
	}
	wait, given, err := f.seconds("wait", proto.MaxWait)
	if err != nil {
		return c.usageError(err.Error(), usagePreview)
	}
	// Whether the terminal asks the user is up to it: a page off this
	// server needs confirmation, and the user may make every preview.open
	// confirm (§5.3). It uses wait only when it asks (§5.5), so the default
	// goes with every target.
	if !given {
		wait = defaultConfirmWait
	}
	params.Wait = wait
	if f.bools["no-reload"] {
		reload := false
		params.Reload = &reload
	}
	if _, e := params.Validate(); e != nil { // what the terminal checks, before connecting
		return c.usageError(e.Message, usagePreview)
	}

	s, err := c.connect()
	if err != nil {
		return c.fail(err)
	}
	defer s.close()
	raw, err := s.call(proto.MethodPreviewOpen, &params, previewBaseTimeout+params.PortWait+params.Wait)
	if err != nil {
		return c.fail(err)
	}
	if code, ok := c.pending(raw, f.bools["json"]); ok {
		return code
	}
	var r proto.PreviewOpenResult
	if err := json.Unmarshal(raw, &r); err != nil {
		return c.fail(errBadAnswer)
	}
	if f.bools["json"] { // the warnings are in the JSON
		c.printRaw(raw)
		return proto.ExitOK
	}
	line := fmt.Sprintf("opened %s in glaterm (%s)", r.LocalURL, r.PreviewID)
	if t := r.Tunnel; t != nil {
		line += fmt.Sprintf("; tunnel remote:%d -> local:%d", t.RemotePort, t.LocalPort)
		if !t.Created {
			line += " (reused)"
		}
	}
	fmt.Fprintln(c.stdout, line)
	for _, w := range r.Warnings {
		c.stderr.printf("glaterm: warning: %s\n", w)
	}
	return proto.ExitOK
}

// NormalizePreviewTarget turns the target of "glaterm preview" into the
// URL preview.open takes (§5.5): a port ("5173" or ":5173") becomes
// http://localhost:<port>/; host:port with an optional path and query
// ("127.0.0.1:3000/admin?x=1") gets the http scheme; an http or https URL
// is checked and returned as it is, with "/" for an empty path. Ports
// must be 1-65535. Anything else is an error.
func NormalizePreviewTarget(s string) (string, error) {
	s = strings.TrimSpace(s)
	if i := strings.Index(s, "://"); i > 0 && isScheme(s[:i]) {
		u, err := url.Parse(s)
		if err != nil {
			return "", invalidTarget(s)
		}
		if u.Scheme != "http" && u.Scheme != "https" {
			return "", fmt.Errorf("invalid target %q: the scheme must be http or https", s)
		}
		if u.Hostname() == "" {
			return "", fmt.Errorf("invalid target %q: the URL has no host", s)
		}
		if p := u.Port(); p != "" {
			if err := checkPort(p, s); err != nil {
				return "", err
			}
		}
		return withRootPath(s, u), nil
	}
	if isDigits(s) {
		if err := checkPort(s, s); err != nil {
			return "", err
		}
		n, _ := strconv.Atoi(s)
		return fmt.Sprintf("http://localhost:%d/", n), nil
	}
	hostPort := s
	if strings.HasPrefix(s, ":") {
		hostPort = "localhost" + s
	}
	full := "http://" + hostPort
	u, err := url.Parse(full)
	if err != nil || u.Hostname() == "" || u.Port() == "" {
		return "", invalidTarget(s)
	}
	if err := checkPort(u.Port(), s); err != nil {
		return "", err
	}
	return withRootPath(full, u), nil
}

// invalidTarget is the error for a target of no known form.
func invalidTarget(s string) error {
	return fmt.Errorf("invalid target %q: give a port (5173), host:port (localhost:5173) or an http(s) URL", s)
}

// checkPort checks a port of target.
func checkPort(port, target string) error {
	n, err := strconv.Atoi(port)
	if err != nil || n < 1 || n > 65535 || !isDigits(port) {
		return fmt.Errorf("invalid target %q: the port must be 1-65535", target)
	}
	return nil
}

// withRootPath returns s, the text of u, with "/" as its path when the
// path is empty: http://localhost:5173 becomes http://localhost:5173/.
func withRootPath(s string, u *url.URL) string {
	if u.Path != "" {
		return s
	}
	start := strings.Index(s, "://") + len("://")
	if i := strings.IndexAny(s[start:], "?#"); i >= 0 {
		return s[:start+i] + "/" + s[start+i:]
	}
	return s + "/"
}

// isScheme reports whether s is a URL scheme (RFC 3986 §3.1).
func isScheme(s string) bool {
	for i, r := range s {
		switch {
		case 'a' <= r && r <= 'z', 'A' <= r && r <= 'Z':
		case i > 0 && ('0' <= r && r <= '9' || r == '+' || r == '-' || r == '.'):
		default:
			return false
		}
	}
	return s != ""
}

// isDigits reports whether s is a non-empty string of ASCII digits.
func isDigits(s string) bool {
	for _, r := range s {
		if r < '0' || r > '9' {
			return false
		}
	}
	return s != ""
}
