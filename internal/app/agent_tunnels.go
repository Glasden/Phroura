package app

import (
	"context"
	"encoding/json"
	"net"
	"strconv"

	"phroura/internal/chana"
	"phroura/internal/proto"
	"phroura/internal/tunnel"
	"phroura/internal/ui/view"
)

// connectionTunnels opens, lists and closes c's tunnels for its agents
// (protocol §5.5 tunnel.*): the same tunnels the panel shows, which
// preview.open and the tunnel panel share. Its methods run on channel
// goroutines.
type connectionTunnels struct {
	app *App
	c   *connection
}

func (t connectionTunnels) OpenTunnel(ctx context.Context, p proto.TunnelOpenParams, remote bool, owner *proto.SessionInfo) (proto.TunnelOpenResult, error) {
	session := ""
	if owner != nil {
		session = owner.Name
	}
	info, warnings, err := t.c.tunnels.Open(ctx, tunnel.Request{Host: p.Host(), RemotePort: p.RemotePort, LocalPort: p.LocalPort,
		Source: tunnel.Agent, Session: session, Remote: remote})
	if err != nil {
		return proto.TunnelOpenResult{}, err
	}
	host, _ := proto.NormalizeHost(p.Host())
	t.app.o.Platform.Post(func() {
		if t.app.live(t.c) {
			t.app.watchTunnels(t.c)
			t.app.syncTunnels(t.c)
		}
	})
	if warnings == nil {
		warnings = []string{}
	}
	return proto.TunnelOpenResult{ID: info.ID, RemoteHost: host, RemotePort: info.RemotePort, LocalPort: info.LocalPort,
		Created: info.Created, Warnings: warnings}, nil
}

func (t connectionTunnels) ListTunnels() []proto.TunnelEntry {
	entries := t.c.tunnels.Entries()
	out := make([]proto.TunnelEntry, 0, len(entries))
	for _, e := range entries {
		out = append(out, tunnelEntry(e))
	}
	return out
}

func tunnelEntry(e tunnel.Entry) proto.TunnelEntry {
	out := proto.TunnelEntry{ID: e.ID, RemoteHost: e.RemoteHost, RemotePort: e.RemotePort, LocalPort: e.LocalPort,
		CreatedBy: string(e.Source), Connections: e.Conns}
	if e.Source == tunnel.Agent && e.Session != "" {
		session := e.Session
		out.Session = &session
	}
	return out
}

func (t connectionTunnels) CloseTunnel(ctx context.Context, id string) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	found := false
	for _, e := range t.c.tunnels.Entries() {
		found = found || e.ID == id
	}
	if !found {
		return proto.Errorf(proto.CodeNotFound, "no such tunnel")
	}
	t.c.tunnels.Close(id)
	a := t.app
	a.o.Platform.Post(func() {
		if a.live(t.c) {
			a.cancelTunnelExpiry(t.c, id)
			a.syncTunnels(t.c)
		}
	})
	return nil
}

// tunnelSubject is the card of tunnel.open or tunnel.close (DESIGN §9.3):
// the target, the local address asked for or listened on, and for a close
// who opened the tunnel and what it carries.
func tunnelSubject(r chana.PendingRequest) view.Request {
	q := &view.Confirm{Method: view.ConfirmTunnel, Target: r.Target}
	if r.Method == proto.MethodTunnelClose {
		q.Method = view.ConfirmCloseTunnel
		if e := r.Tunnel; e != nil {
			q.Local = net.JoinHostPort("127.0.0.1", strconv.Itoa(e.LocalPort))
			q.Conns = e.Connections
			if e.Session != nil {
				q.Owner = *e.Session
			}
		}
		return view.Request{Kind: view.ReqConfirm, Confirm: q}
	}
	var p proto.TunnelOpenParams
	if json.Unmarshal(r.Params, &p) == nil && p.LocalPort != 0 {
		q.Local = net.JoinHostPort("127.0.0.1", strconv.Itoa(p.LocalPort))
	}
	return view.Request{Kind: view.ReqConfirm, Confirm: q}
}

// tunnelEvent records an agent's tunnel.open or tunnel.close in the
// activity stream, the ones no card asked about included (protocol §5.6
// rule 4). UI thread.
func (a *App) tunnelEvent(e chana.Event) {
	act := view.Activity{Time: e.Time, Kind: view.ActTunnelOpen}
	if e.Method == proto.MethodTunnelClose {
		act.Kind = view.ActTunnelClose
	}
	if e.Session != nil {
		act.Session = e.Session.Name
	}
	if e.Tunnel != nil {
		act.Detail, act.Count = e.Tunnel.Target, e.Tunnel.LocalPort
	}
	if e.Err != nil {
		act.Error = errorReason(e.Err)
	}
	a.addActivity(act)
}
