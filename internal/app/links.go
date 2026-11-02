package app

import (
	"net"
	"net/url"
	"regexp"
	"strconv"
	"strings"
	"unicode"
	"unicode/utf8"

	"glaterm/internal/chana"
	"glaterm/internal/proto"
	"glaterm/internal/textsafe/urltext"
)

type linkKind uint8

const (
	linkDiscard linkKind = iota
	linkLoopback
	linkExternal
	linkPath
)

var linkScheme = regexp.MustCompile(`^[A-Za-z][A-Za-z0-9+.-]*:`)
var fileLink = regexp.MustCompile(`^[\w@+-][\w.@+-]*\.\w+(?::\d+(?::\d+)?)?$`)

// classifyLink treats terminal text and OSC 8 targets as untrusted input.
// No rejected target may reach the platform's system URL handler.
func classifyLink(link string) (linkKind, *url.URL) {
	if link == "" || !utf8.ValidString(link) || strings.Contains(link, `\`) || strings.HasPrefix(link, "//") {
		return linkDiscard, nil
	}
	for _, r := range link {
		if unicode.IsControl(r) || unicode.IsSpace(r) || unicode.Is(unicode.Cf, r) {
			return linkDiscard, nil
		}
	}
	if !linkScheme.MatchString(link) || fileLink.MatchString(link) {
		if strings.Contains(link, "/") || fileLink.MatchString(link) {
			return linkPath, nil
		}
		return linkDiscard, nil
	}
	u, err := url.Parse(link)
	if err != nil || u.Hostname() == "" || (u.Scheme != "http" && u.Scheme != "https") {
		return linkDiscard, nil
	}
	// Match channel A's literal-host policy before browser normalization.
	loopback := proto.IsLoopbackHost(u.Hostname())
	shown, err := urltext.Parse(link)
	if err != nil {
		return linkDiscard, nil
	}
	u.Scheme, u.Host, u.User = shown.Scheme, shown.Host, nil
	if port := u.Port(); port != "" {
		n, err := strconv.Atoi(port)
		if err != nil || n < 1 || n > 65535 {
			return linkDiscard, nil
		}
	}
	if loopback {
		return linkLoopback, u
	}
	return linkExternal, u
}

// openTerminalLink always takes the click, including malformed or unsupported
// targets: returning false delegates URLs to the system (ShellExecute).
func (a *App) openTerminalLink(tab *terminalTab, link string) bool {
	kind, u := classifyLink(link)
	if a.shutdown {
		return true
	}
	switch kind {
	case linkLoopback:
		a.openLoopbackLink(tab, u)
	case linkExternal:
		a.o.Platform.OpenExternal(u.String())
	case linkPath:
		a.openPathLink(tab, link)
	}
	return true
}

func (a *App) openLoopbackLink(tab *terminalTab, u *url.URL) {
	c := a.current
	if c == nil || !a.live(c) || c.tunnels == nil || tab.connection != c {
		a.logf("terminal link preview unavailable")
		return
	}
	port := 80
	if u.Scheme == "https" {
		port = 443
	}
	if u.Port() != "" {
		port, _ = strconv.Atoi(u.Port()) // classifyLink validated the port.
	}
	a.worker(func() {
		info, _, err := c.tunnels.Ensure(c.ctx, u.Hostname(), port, 0)
		if err != nil {
			a.logf("terminal link forwarding failed (%s)", codeReason(err))
			return
		}
		local := *u
		local.User = nil
		local.Host = net.JoinHostPort("localhost", strconv.Itoa(info.LocalPort))
		if local.Path == "" {
			local.Path = "/"
		}
		a.o.Platform.Post(func() {
			if !a.live(c) {
				return
			}
			a.portForwarded(c, port, info.LocalPort)
			a.openUserPreview(chana.Preview{URL: local.String(), Remote: port, Local: info.LocalPort})
			a.syncPortPreviews()
		})
	})
}

func (a *App) openPathLink(tab *terminalTab, text string) {
	// The file viewer will use path.resolve with this terminal tab's pane
	// to open a server file or directory, including relative paths.
}
