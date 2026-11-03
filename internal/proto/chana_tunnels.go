package proto

import (
	"net/netip"
	"regexp"
	"strings"
)

// Tunnel methods of channel A (§5.5).
const (
	MethodTunnelOpen  = "tunnel.open"
	MethodTunnelList  = "tunnel.list"
	MethodTunnelClose = "tunnel.close"
	// DefaultTunnelHost is tunnel.open's remoteHost when none is given: the
	// tunnel preview.open and the ports panel share.
	DefaultTunnelHost = "localhost"
)

// Values of TunnelEntry.CreatedBy.
const (
	TunnelByAgent = "agent"
	TunnelByUser  = "user"
	TunnelByAuto  = "auto"
)

var (
	tunnelIDPattern  = regexp.MustCompile(`^tn_[0-9]{1,18}$`)
	previewIDPattern = regexp.MustCompile(`^pv_[0-9]{1,18}$`)
)

// ValidTunnelID reports whether s is a tunnel ID as the terminal makes them.
func ValidTunnelID(s string) bool { return tunnelIDPattern.MatchString(s) }

// ValidPreviewID reports whether s is a preview ID as the terminal makes them.
func ValidPreviewID(s string) bool { return previewIDPattern.MatchString(s) }

// NormalizeHost validates a tunnel's remote host without resolving DNS
// (§5.5 tunnel.open): a literal IP, or a host name of ASCII letters, digits
// and hyphens, lower-cased and without one trailing dot; "0.0.0.0" and
// "::" stand for 127.0.0.1 and ::1. It does not classify loopback: decide
// that with IsLoopbackHost on the host as it was given.
func NormalizeHost(host string) (string, *Error) {
	host = strings.TrimSuffix(strings.ToLower(host), ".")
	if host == "localhost" {
		return host, nil
	}
	if ip, err := netip.ParseAddr(host); err == nil && ip.Zone() == "" {
		if ip.IsUnspecified() {
			if ip.Is4() {
				return "127.0.0.1", nil
			}
			return "::1", nil
		}
		return ip.String(), nil
	}
	if len(host) == 0 || len(host) > 253 {
		return "", Errorf(CodeInvalidParams, "invalid host")
	}
	for _, label := range strings.Split(host, ".") {
		if len(label) == 0 || len(label) > 63 || label[0] == '-' || label[len(label)-1] == '-' {
			return "", Errorf(CodeInvalidParams, "invalid host")
		}
		for _, ch := range label {
			if !(ch >= 'a' && ch <= 'z' || ch >= '0' && ch <= '9' || ch == '-') {
				return "", Errorf(CodeInvalidParams, "invalid host")
			}
		}
	}
	return host, nil
}

// TunnelOpenParams are the params of tunnel.open (§5.5).
type TunnelOpenParams struct {
	RemotePort int    `json:"remotePort"`
	RemoteHost string `json:"remoteHost,omitempty"` // DefaultTunnelHost when empty
	LocalPort  int    `json:"localPort,omitempty"`  // the remote port's number when 0
	Wait       int    `json:"wait"`
}

// Host returns RemoteHost as it was given, DefaultTunnelHost when empty.
func (p TunnelOpenParams) Host() string {
	if p.RemoteHost == "" {
		return DefaultTunnelHost
	}
	return p.RemoteHost
}

func (p TunnelOpenParams) Validate() *Error {
	if p.RemotePort < 1 || p.RemotePort > 65535 {
		return Errorf(CodeInvalidParams, "remotePort must be 1-65535")
	}
	if p.LocalPort < 0 || p.LocalPort > 65535 {
		return Errorf(CodeInvalidParams, "localPort must be 1-65535")
	}
	if _, err := NormalizeHost(p.Host()); err != nil {
		return Errorf(CodeInvalidParams, "remoteHost must be an IP address or a host name")
	}
	if p.Wait < 0 || p.Wait > MaxWait {
		return Errorf(CodeInvalidParams, "wait must be 0-%d", MaxWait)
	}
	return nil
}

// TunnelOpenResult is the result of tunnel.open.
type TunnelOpenResult struct {
	ID         string   `json:"id"`
	RemoteHost string   `json:"remoteHost"`
	RemotePort int      `json:"remotePort"`
	LocalPort  int      `json:"localPort"`
	Created    bool     `json:"created"`
	Warnings   []string `json:"warnings"` // never null on the wire
}

// TunnelListParams are the params of tunnel.list: none.
type TunnelListParams struct{}

// TunnelListResult is the result of tunnel.list.
type TunnelListResult struct {
	Tunnels []TunnelEntry `json:"tunnels"` // never null on the wire
}

// TunnelEntry is one tunnel of the connection.
type TunnelEntry struct {
	ID          string  `json:"id"`
	RemoteHost  string  `json:"remoteHost"`
	RemotePort  int     `json:"remotePort"`
	LocalPort   int     `json:"localPort"`
	CreatedBy   string  `json:"createdBy"` // TunnelByAgent, TunnelByUser or TunnelByAuto
	Session     *string `json:"session"`   // the agent's session; null for the others
	Connections int     `json:"connections"`
}

// TunnelCloseParams are the params of tunnel.close: an ID or a remote port.
type TunnelCloseParams struct {
	ID         string `json:"id,omitempty"`
	RemotePort int    `json:"remotePort,omitempty"`
	Wait       int    `json:"wait,omitempty"`
}

func (p TunnelCloseParams) Validate() *Error {
	switch {
	case (p.ID == "") == (p.RemotePort == 0):
		return Errorf(CodeInvalidParams, "give either id or remotePort")
	case p.ID != "" && !ValidTunnelID(p.ID):
		return Errorf(CodeInvalidParams, "id is not a tunnel ID")
	case p.RemotePort < 0 || p.RemotePort > 65535:
		return Errorf(CodeInvalidParams, "remotePort must be 1-65535")
	case p.Wait < 0 || p.Wait > MaxWait:
		return Errorf(CodeInvalidParams, "wait must be 0-%d", MaxWait)
	}
	return nil
}

// TunnelCloseResult is the result of tunnel.close: the tunnel closed.
type TunnelCloseResult struct {
	ID string `json:"id"`
}
