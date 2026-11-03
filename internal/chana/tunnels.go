package chana

import (
	"context"
	"fmt"
	"net"
	"strconv"
	"time"

	"phroura/internal/proto"
)

// AgentTunnels opens, lists and closes the connection's tunnels for agents
// (protocol §5.5 tunnel.*). Its methods run on channel goroutines.
type AgentTunnels interface {
	// OpenTunnel opens or reuses the tunnel p names, recording owner's
	// session as its creator. remote lets it reach past the server's
	// loopback: the channel passes it only once the user confirmed.
	OpenTunnel(ctx context.Context, p proto.TunnelOpenParams, remote bool, owner *proto.SessionInfo) (proto.TunnelOpenResult, error)
	// ListTunnels returns every tunnel of the connection, the user's and
	// the automatic ones included. It must not block or call back into
	// the channel: tunnel.close's permission reads it under the channel's
	// locks.
	ListTunnels() []proto.TunnelEntry
	// CloseTunnel closes the tunnel id, or fails with not_found.
	CloseTunnel(ctx context.Context, id string) error
}

// tunnelOpen opens a tunnel (§5.5). A target past the server's loopback
// needs the user's confirmation; its grant is per normalized host.
func (s *session) tunnelOpen(ctx context.Context, req *proto.Request) (any, string, error) {
	summary := "tunnel open"
	var p proto.TunnelOpenParams
	if err := req.Decode(&p); err != nil {
		return nil, summary, err
	}
	if err := p.Validate(); err != nil {
		return nil, summary, err
	}
	if s.a.containsToken(p.Host()) {
		return nil, summary, proto.Errorf(proto.CodeInvalidParams, "remoteHost contains protected channel data")
	}
	host, _ := proto.NormalizeHost(p.Host())
	target := net.JoinHostPort(host, strconv.Itoa(p.RemotePort))
	summary += " " + target
	// The host as given decides loopback, as for preview.open (§5.5): the
	// normalized one would make "127.0.0.1." loopback again.
	loopback := proto.IsLoopbackHost(p.Host())
	securityHost := ""
	if loopback {
		securityHost = "localhost"
	}
	origin := s.origin
	result, err := s.authorize(ctx, req, Situation{Host: securityHost}, p.Wait, target, host,
		func(ctx context.Context, owner *proto.SessionInfo, _ any) (any, error) {
			res, err := s.a.opts.AgentTunnels.OpenTunnel(ctx, p, !loopback, owner)
			event := Event{Time: time.Now(), Method: proto.MethodTunnelOpen, Origin: origin, Session: owner, Summary: summary, Err: err,
				Tunnel: &TunnelEvent{Target: target}}
			if err == nil {
				event.Summary += fmt.Sprintf(" (%s, local %d)", res.ID, res.LocalPort)
				event.Tunnel.ID, event.Tunnel.LocalPort = res.ID, res.LocalPort
			}
			s.a.emit(event)
			if err != nil {
				return nil, err
			}
			if res.Warnings == nil {
				res.Warnings = []string{}
			}
			return res, nil
		})
	return result, summary, err
}

// tunnelList lists the connection's tunnels (§5.5).
func (s *session) tunnelList(ctx context.Context, req *proto.Request) (any, string, error) {
	summary := "tunnel list"
	var p proto.TunnelListParams
	if err := req.Decode(&p); err != nil {
		return nil, summary, err
	}
	origin := s.origin
	result, err := s.authorize(ctx, req, Situation{}, 0, "", "", func(_ context.Context, owner *proto.SessionInfo, _ any) (any, error) {
		tunnels := s.a.opts.AgentTunnels.ListTunnels()
		if tunnels == nil {
			tunnels = []proto.TunnelEntry{}
		}
		s.a.emit(Event{Time: time.Now(), Method: proto.MethodTunnelList, Origin: origin, Session: owner, Summary: summary})
		return proto.TunnelListResult{Tunnels: tunnels}, nil
	})
	return result, summary, err
}

// tunnelClose closes a tunnel by ID or remote port (§5.5). Closing one this
// session's agent did not open needs confirmation by default, and never
// has a grant.
func (s *session) tunnelClose(ctx context.Context, req *proto.Request) (any, string, error) {
	summary := "tunnel close"
	var p proto.TunnelCloseParams
	if err := req.Decode(&p); err != nil {
		return nil, summary, err
	}
	if err := p.Validate(); err != nil {
		return nil, summary, err
	}
	var matches []proto.TunnelEntry
	for _, e := range s.a.opts.AgentTunnels.ListTunnels() {
		if p.ID != "" && e.ID == p.ID || p.ID == "" && e.RemotePort == p.RemotePort {
			matches = append(matches, e)
		}
	}
	switch len(matches) {
	case 0:
		return nil, summary, proto.Errorf(proto.CodeNotFound, "no such tunnel")
	case 1:
	default:
		ids := make([]string, len(matches))
		for i, e := range matches {
			ids[i] = e.ID
		}
		return nil, summary, proto.Errorf(proto.CodeAmbiguous, "%d tunnels go to remote port %d; close one by id", len(matches), p.RemotePort).With("ids", ids)
	}
	tun := matches[0]
	summary += " " + tun.ID
	target := net.JoinHostPort(tun.RemoteHost, strconv.Itoa(tun.RemotePort))
	origin := s.origin
	situation := func(owner *proto.SessionInfo) Situation {
		// The tunnel's recorded session against the verified one this call
		// resolved to: never the session shown in the window (§5.3). The
		// tunnel as it is now, not as listed above: its session may have
		// gone since, and a new one taken the name.
		now, found := tun, false
		for _, e := range s.a.opts.AgentTunnels.ListTunnels() {
			if e.ID == tun.ID {
				now, found = e, true
			}
		}
		owned := found && now.CreatedBy == proto.TunnelByAgent && now.Session != nil && owner != nil && *now.Session == owner.Name
		return Situation{Owned: owned, Tunnel: &now}
	}
	result, err := s.authorizeWith(ctx, req, situation, p.Wait, target, "",
		func(ctx context.Context, owner *proto.SessionInfo, _ any) (any, error) {
			err := s.a.opts.AgentTunnels.CloseTunnel(ctx, tun.ID)
			s.a.emit(Event{Time: time.Now(), Method: proto.MethodTunnelClose, Origin: origin, Session: owner, Summary: summary, Err: err,
				Tunnel: &TunnelEvent{ID: tun.ID, Target: target, LocalPort: tun.LocalPort}})
			if err != nil {
				return nil, err
			}
			return proto.TunnelCloseResult{ID: tun.ID}, nil
		})
	return result, summary, err
}
