package helper

import (
	"encoding/json"
	"fmt"
	"io"
	"regexp"
	"slices"
	"strings"

	"phroura/internal/proto"
)

// Synopses of browser control (§7.1, §7.9).
const (
	usageBrowser = "usage: phroura browser <agent-browser arguments>..."
	usageHandoff = `usage: phroura handoff --why "reason" [--wait S] [--json]`
)

// agentBrowser is the program phroura browser runs (ADR-0035).
const agentBrowser = "agent-browser"

// The environment variables phroura browser sets for agent-browser (§7.9).
const (
	envBrowserCDP     = "AGENT_BROWSER_CDP"
	envBrowserSession = "AGENT_BROWSER_SESSION"
)

// browserNotInstalled is the error of phroura browser without agent-browser.
var browserNotInstalled = proto.Errorf(proto.CodeUnsupported,
	"agent-browser is not installed; install it with: npm install -g agent-browser")

var (
	validBrowserSession = regexp.MustCompile(`^phroura-[0-9a-f]{16}$`)
	validCDPURL         = regexp.MustCompile(`^ws://127\.0\.0\.1:[0-9]{1,5}/devtools/browser/[A-Za-z0-9_-]{16,128}$`)
	// A browser.navigate host is an ASCII host name or IP address (§5.7).
	validNavigateHost = regexp.MustCompile(`^[a-z0-9._:-]{1,253}$`)
)

// browserHelp is printed by phroura browser --help before agent-browser's.
const browserHelp = usageBrowser + `

Runs agent-browser on a tab in phroura's pane: the tab shares the user's
signed-in state, and phroura asks the user once per session to allow it.
Run it outside the sandbox. When a page needs the user, run
  phroura handoff --why "reason"
and continue once it returns. Install agent-browser with
  npm install -g agent-browser
`

// browser runs agent-browser against the session's CDP endpoint (§7.9).
func (c *cli) browser(args []string) int {
	program := ""
	if c.env.LookPath != nil {
		program, _ = c.env.LookPath(agentBrowser)
	}
	if len(args) == 1 && (args[0] == "--help" || args[0] == "-h") {
		io.WriteString(c.stdout, browserHelp)
		if program == "" {
			return proto.ExitOK
		}
		flush(c.stdout)
		return c.execBrowser(program, args, nil)
	}
	if program == "" {
		return c.fail(browserNotInstalled)
	}
	if len(args) == 0 || len(args) == 1 && (args[0] == "--version" || args[0] == "-V") {
		return c.execBrowser(program, args, nil)
	}
	for _, a := range args {
		if a == "--" {
			break
		}
		name, _, _ := strings.Cut(a, "=")
		if slices.Contains(proto.BrowserReservedFlags, name) {
			return c.usageError("phroura browser sets the browser and the session itself; drop "+name, usageBrowser)
		}
	}
	p := proto.BrowserAttachParams{Wait: defaultConfirmWait}
	s, err := c.connect()
	if err != nil {
		return c.fail(err)
	}
	raw, err := s.call(proto.MethodBrowserAttach, p, pingTimeout+p.Wait)
	s.close()
	if err != nil {
		return c.fail(err)
	}
	if code, ok := c.pending(raw, false); ok {
		return code
	}
	var r proto.BrowserAttachResult
	if json.Unmarshal(raw, &r) != nil || !validCDPURL.MatchString(r.CDPURL) || !validBrowserSession.MatchString(r.Session) {
		return c.fail(errBadAnswer)
	}
	return c.execBrowser(program, args, map[string]string{envBrowserCDP: r.CDPURL, envBrowserSession: r.Session})
}

// execBrowser replaces the helper with agent-browser, its environment
// changed by set. It returns only when that fails.
func (c *cli) execBrowser(program string, args []string, set map[string]string) int {
	var env []string
	if c.env.Environ != nil {
		for _, kv := range c.env.Environ() {
			name, _, _ := strings.Cut(kv, "=")
			if _, ok := set[name]; !ok {
				env = append(env, kv)
			}
		}
	}
	for _, name := range []string{envBrowserCDP, envBrowserSession} {
		if v, ok := set[name]; ok {
			env = append(env, name+"="+v)
		}
	}
	if c.env.Exec == nil {
		return c.fail(fmt.Errorf("cannot run agent-browser here"))
	}
	err := c.env.Exec(program, append([]string{agentBrowser}, args...), env)
	// The environment holds the endpoint's token; the error is execve's.
	return c.fail(fmt.Errorf("cannot run agent-browser: %v", err))
}

// handoff asks the user to take over the session's browser tab (§5.5).
func (c *cli) handoff(args []string) int {
	f, err := parseArgs(args, flagSpec{"why": true, "wait": true, "json": false})
	if err != nil {
		return c.usageError(err.Error(), usageHandoff)
	}
	if f.help {
		fmt.Fprintln(c.stdout, usageHandoff)
		return proto.ExitOK
	}
	if len(f.args) > 0 {
		return c.usageError("handoff takes no arguments; give the reason with --why", usageHandoff)
	}
	p := proto.BrowserHandoffParams{Why: f.values["why"]}
	if p.Wait, err = f.confirmWait(); err != nil {
		return c.usageError(err.Error(), usageHandoff)
	}
	if e := p.Validate(); e != nil {
		return c.usageError(e.Message, usageHandoff)
	}
	return c.displayCommand(proto.MethodBrowserHandoff, p, pingTimeout+p.Wait, f.bools["json"])
}

// browserResult prints the results of browser control that request.wait
// hands back (§5.5, §5.7); ok is false for other results. browser.attach's
// cdpUrl carries the endpoint's token and is never printed, not even with
// --json.
func (c *cli) browserResult(fields map[string]json.RawMessage, asJSON bool) (int, bool) {
	switch {
	case fields["cdpUrl"] != nil && fields["session"] != nil:
		if asJSON {
			delete(fields, "cdpUrl")
			b, err := json.Marshal(fields)
			if err != nil {
				return c.fail(err), true
			}
			c.printRaw(b)
			return proto.ExitOK, true
		}
		fmt.Fprintln(c.stdout, "browser control allowed for this session; run phroura browser again")
		return proto.ExitOK, true
	case asJSON:
		return 0, false
	case len(fields) == 1 && fields["handedBack"] != nil:
		var r proto.BrowserHandoffResult
		if json.Unmarshal(fields["handedBack"], &r.HandedBack) == nil && r.HandedBack {
			fmt.Fprintln(c.stdout, "the user handed the tab back; continue with phroura browser")
			return proto.ExitOK, true
		}
	case len(fields) == 1 && fields["host"] != nil:
		var host string
		if json.Unmarshal(fields["host"], &host) == nil && validNavigateHost.MatchString(host) {
			fmt.Fprintf(c.stdout, "allowed %s for this session's browser tabs; open it again\n", host)
			return proto.ExitOK, true
		}
	}
	return 0, false
}
