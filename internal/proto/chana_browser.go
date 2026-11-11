package proto

import (
	"crypto/sha256"
	"encoding/hex"
	"net/netip"
	"strconv"
	"strings"
	"unicode/utf8"
)

// Methods of browser control (§5.5, §5.7, ADR-0035). MethodBrowserNavigate
// is not called by the helper: it is the method of the pending request the
// gateway raises when an agent tab first goes to a host on the user's local
// network.
const (
	MethodBrowserAttach   = "browser.attach"
	MethodBrowserHandoff  = "browser.handoff"
	MethodBrowserNavigate = "browser.navigate"
)

// MaxHandoffWhy is the longest why of browser.handoff, in runes.
const MaxHandoffWhy = 500

// Messages of browser control that agents and the reference skill read.
const (
	// BrowserOffMessage is the message of policy_denied with cause off
	// (§5.3): the user turned the feature off, not refused this request.
	BrowserOffMessage = "browser control is turned off in the terminal's settings"
	// BrowserRestartMessage is the message of not_ready while the switch is
	// on but WebView2 was started without a debugging port.
	BrowserRestartMessage = "restart Phroura to turn browser control on"
	// BrowserNoForwardMessage is the message of unsupported when sshd
	// refuses tcpip-forward.
	BrowserNoForwardMessage = "the server does not allow remote port forwarding (AllowTcpForwarding)"
	// BrowserNoTabMessage is the message of browser.handoff's not_found.
	BrowserNoTabMessage = "this session has no browser tab; open one with phroura browser open <url>"
	// BrowserUserControlMessage is the CDP error of a command sent to a tab
	// the user drives (§5.7).
	BrowserUserControlMessage = "Phroura: the user has control of this tab; wait for it to be handed back"
)

// Causes of browser.* errors: policy_denied uses SpawnCauseOff and
// SpawnCauseUnresolved, whose values §5.3 shares; cancelled uses
// BrowserCauseTabClosed when the tab of a handoff is closed.
const BrowserCauseTabClosed = "tab_closed"

// BrowserAttachParams are the params of browser.attach.
type BrowserAttachParams struct {
	Wait int `json:"wait"`
}

func (p BrowserAttachParams) Validate() *Error {
	if p.Wait < 0 || p.Wait > MaxWait {
		return Errorf(CodeInvalidParams, "wait must be 0-%d", MaxWait)
	}
	return nil
}

// BrowserAttachResult is the result of browser.attach. CDPURL carries the
// endpoint's token: it goes into the environment of agent-browser and
// nowhere else (AGENTS.md invariant 3).
type BrowserAttachResult struct {
	CDPURL  string `json:"cdpUrl"`
	Session string `json:"session"`
	Created bool   `json:"created"`
}

// BrowserHandoffParams are the params of browser.handoff.
type BrowserHandoffParams struct {
	Why  string `json:"why"`
	Wait int    `json:"wait"`
}

func (p BrowserHandoffParams) Validate() *Error {
	switch {
	case strings.TrimSpace(p.Why) == "" || !utf8.ValidString(p.Why) || utf8.RuneCountInString(p.Why) > MaxHandoffWhy:
		return Errorf(CodeInvalidParams, "why is required, at most %d characters", MaxHandoffWhy)
	case p.Wait < 0 || p.Wait > MaxWait:
		return Errorf(CodeInvalidParams, "wait must be 0-%d", MaxWait)
	}
	return nil
}

// BrowserHandoffResult is the result of browser.handoff: the user handed
// the tab back.
type BrowserHandoffResult struct {
	HandedBack bool `json:"handedBack"`
}

// BrowserNavigateResult is the result of a browser.navigate request: the
// user allowed the session's tabs to go to Host.
type BrowserNavigateResult struct {
	Host string `json:"host"`
}

// BrowserSessionName is the agent-browser session of a tmux session, from
// its identity (§5.3): a rename or a reconnection keeps it.
func BrowserSessionName(socket, sessionID string, created int64) string {
	h := sha256.Sum256([]byte(socket + "\x00" + sessionID + "\x00" + strconv.FormatInt(created, 10)))
	return "phroura-" + hex.EncodeToString(h[:8])
}

// BrowserReservedFlags are the agent-browser flags phroura browser refuses
// (§7.9): they would point it at another browser or daemon.
var BrowserReservedFlags = []string{"--cdp", "--session", "--provider", "-p", "--auto-connect", "--engine"}

// localNetworks are the ranges §5.7 counts as the user's local network.
var localNetworks = []netip.Prefix{
	netip.MustParsePrefix("10.0.0.0/8"),
	netip.MustParsePrefix("172.16.0.0/12"),
	netip.MustParsePrefix("192.168.0.0/16"),
	netip.MustParsePrefix("169.254.0.0/16"),
	netip.MustParsePrefix("100.64.0.0/10"),
	netip.MustParsePrefix("fc00::/7"),
	netip.MustParsePrefix("fe80::/10"),
}

// localSuffixes are the host name endings §5.7 counts as local.
var localSuffixes = []string{".local", ".lan", ".internal", ".home.arpa"}

// IsLocalNetworkHost reports whether host is on the user's local network as
// §5.7 defines it, from the literal host without asking DNS. host is a
// URL's Hostname, without brackets; loopback hosts are not local network
// (IsLoopbackHost decides those first).
func IsLocalNetworkHost(host string) bool {
	h := strings.TrimSuffix(strings.ToLower(host), ".")
	if h == "" || IsLoopbackHost(host) {
		return false
	}
	if ip, err := netip.ParseAddr(h); err == nil {
		ip = ip.Unmap().WithZone("")
		for _, p := range localNetworks {
			if p.Contains(ip) {
				return true
			}
		}
		return false
	}
	if !strings.Contains(h, ".") {
		return true
	}
	for _, s := range localSuffixes {
		if strings.HasSuffix(h, s) {
			return true
		}
	}
	return false
}
