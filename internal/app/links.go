package app

import (
	"context"
	"net"
	"net/url"
	"path"
	"regexp"
	"strconv"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"

	"github.com/egoist/mygo/ui"

	"phroura/internal/chana"
	"phroura/internal/chanb"
	"phroura/internal/proto"
	"phroura/internal/textsafe"
	"phroura/internal/textsafe/urltext"
	"phroura/internal/tunnel"
	"phroura/internal/ui/locales"
	"phroura/internal/ui/view"
	"phroura/internal/ui/widget"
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

// fileLine is the #L19 or #L19-L20 an agent puts after the path of a file: URL.
var fileLine = regexp.MustCompile(`^L[0-9]{1,9}(?:-L?[0-9]{1,9})?$`)

// winDrive is the C: a file: URL of a Windows path starts with.
var winDrive = regexp.MustCompile(`^/[A-Za-z]:`)

// fileURLText is the text path.resolve takes for link, a file: URL that names a path
// of the server's, and whether link is one (ADR-0090 §6). Agents link their files so,
// Antigravity always, with the lines as #L19-L20. The host is empty or localhost: one
// of another machine's names nothing on the server, and neither does a Windows path.
// The file is the server's, so nothing of it reaches this machine's handler of URLs.
func fileURLText(link string) (string, bool) {
	if len(link) < len("file:") || !strings.EqualFold(link[:len("file:")], "file:") {
		return "", false
	}
	u, err := url.Parse(link)
	if err != nil || u.Opaque != "" || u.User != nil || u.Host != "" && !strings.EqualFold(u.Host, "localhost") {
		return "", false
	}
	// Path comes percent-decoded: what it decodes to is checked as the raw link was.
	p := u.Path
	if !path.IsAbs(p) || winDrive.MatchString(p) || !utf8.ValidString(p) {
		return "", false
	}
	for _, r := range p {
		if unicode.IsControl(r) || unicode.Is(unicode.Cf, r) {
			return "", false
		}
	}
	if fileLine.MatchString(u.Fragment) {
		p += "#" + u.Fragment
	}
	return p, true
}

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
	if _, ok := fileURLText(link); ok {
		return linkPath, nil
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
		if text, ok := fileURLText(link); ok {
			link = text
		}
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
	a.previewLoopback(c, u, "terminal link")
}

// previewLoopback forwards u's port on the server's loopback and previews
// u through the tunnel in the session shown as it is ready: the user's
// click, from a terminal link or the "+" menu. what names it in the log.
func (a *App) previewLoopback(c *connection, u *url.URL, what string) {
	port := 80
	if u.Scheme == "https" {
		port = 443
	}
	if u.Port() != "" {
		port, _ = strconv.Atoi(u.Port()) // classifyLink validated the port.
	}
	a.watchTunnels(c)
	a.worker(func() {
		info, _, err := c.tunnels.EnsureFrom(c.ctx, u.Hostname(), port, 0, tunnel.User, "")
		if err != nil {
			a.logf("%s forwarding failed (%s)", what, codeReason(err))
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
			a.syncTunnels(c)
			a.openUserPreview(chana.Preview{URL: local.String(), Remote: port, Local: info.LocalPort})
		})
	})
}

// linkToast is consumed by buildTerminal on the next frame, like notices.
// Keep it here because view.Notice currently only accepts fixed enum texts.
type linkToast struct {
	resolving bool
	close     bool
	dir       string
	// unsupported: a link of a Chat's that opens nothing, as one of another scheme.
	unsupported bool
}

func (a *App) showLinkToasts(c *ui.Context) {
	tx := locales.In(c.Locale())
	for _, n := range a.linkToasts {
		if n.close {
			c.CloseToast(a.linkToastID())
			continue
		}
		title := tx.LinkNotFoundNoDir()
		if n.resolving {
			title = tx.LinkResolving()
		} else if n.unsupported {
			title = tx.LinkUnsupported()
		} else if n.dir != "" {
			title = tx.LinkNotFound(textsafe.MiddlePath(n.dir, 64))
		}
		c.AddToast(ui.Toast{ID: a.linkToastID(), Title: title, Type: widget.ToastInfo, Timeout: 2500 * time.Millisecond})
	}
	a.linkToasts = nil
}

// linkToastID is the ID of the server's path toast: one at a time each,
// another server's apart (ADR-0088).
func (a *App) linkToastID() string { return "path-link\x00" + a.o.Host }

func (a *App) openPathLink(tab *terminalTab, text string) {
	started := a.now()
	owner := ""
	for name, terminal := range a.terminals {
		if terminal == tab {
			owner = name
			break
		}
	}
	dir := a.sessionDir(owner)
	params := proto.PathResolveParams{Text: text}
	if a.tmux != nil {
		for _, session := range a.tmux.Sessions {
			if session.Name == owner {
				if pane, _ := sessionPanes(session); pane != nil {
					id := pane.ID
					params.Pane = &id
					dir = pane.CWD
				}
				break
			}
		}
	}
	if params.Pane == nil && path.IsAbs(dir) {
		params.CWD = &dir
	}
	missing := func() { a.linkToasts = append(a.linkToasts, linkToast{dir: dir}) }
	c := a.current
	if owner == "" || c == nil || !a.live(c) || tab.connection != c {
		missing()
		return
	}
	serve := c.serveClient()
	if serve == nil {
		missing()
		return
	}
	if _, ready := serve.Hello(); !ready {
		missing()
		return
	}
	deadline := started.Add(3 * time.Second)
	done := false // UI thread only, including the timer callbacks
	resolving := false
	slow := a.after(300*time.Millisecond, func() {
		if !done && a.live(c) {
			resolving = true
			a.linkToasts = append(a.linkToasts, linkToast{resolving: true})
		}
	})
	timeout := a.after(3*time.Second, func() {
		if done {
			return
		}
		done = true
		slow()
		if a.live(c) {
			missing()
		}
	})
	a.worker(func() {
		// UI timers abandon the reply, never the shared serve connection.
		ctx, cancel := context.WithTimeout(c.ctx, chanb.CallTimeout)
		defer cancel()
		result, err := serve.PathResolve(ctx, params)
		a.o.Platform.Post(func() {
			if done {
				return
			}
			done = true
			slow()
			timeout()
			if !a.live(c) || a.terminals[owner] != tab {
				return
			}
			if !a.now().Before(deadline) || err != nil || result.Path == nil || !path.IsAbs(*result.Path) {
				missing()
				return
			}
			switch result.Kind {
			case "file":
				a.openUserFile(owner, *result.Path, result.Line, nil, view.OpenInAsk, started)
			case "dir":
				a.openBrowse(owner, *result.Path, "")
			default:
				missing()
				return
			}
			if resolving {
				a.linkToasts = append(a.linkToasts, linkToast{close: true})
			}
		})
	})
}
