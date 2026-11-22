package helper

import (
	"context"
	"crypto/sha256"
	"crypto/subtle"
	"encoding/json"
	"net"
	"sync"
	"time"

	"phroura/internal/proto"
	"phroura/internal/version"
)

type standinPeer struct {
	*standin
	helloed bool
	origin  proto.Origin
}

type standinStream struct{ *net.UnixConn }

func (stream standinStream) Write(data []byte) (int, error) {
	if err := stream.SetWriteDeadline(time.Now().Add(standinIdle)); err != nil {
		return 0, err
	}
	return stream.UnixConn.Write(data)
}

func (st *standin) serveConn(nc *net.UnixConn) {
	p := &standinPeer{standin: st}
	defer nc.Close()
	stop := context.AfterFunc(st.ctx, func() { nc.Close() })
	defer stop()
	var handling sync.Mutex
	_ = nc.SetReadDeadline(time.Now().Add(standinIdle))
	conn := proto.NewConn(standinStream{nc}, proto.ConnOptions{
		First: proto.MethodHello,
		Handler: func(ctx context.Context, req *proto.Request) (any, error) {
			handling.Lock()
			defer handling.Unlock()
			if ctx.Err() != nil || st.ctx.Err() != nil {
				return nil, proto.ErrClosed
			}
			_ = nc.SetReadDeadline(time.Time{})
			idle := standinIdle
			defer func() { _ = nc.SetReadDeadline(time.Now().Add(idle)) }()
			result, err := p.dispatch(ctx, req)
			if st.ctx.Err() != nil {
				nc.Close()
				return nil, proto.ErrClosed
			}
			if err != nil && p.tokens().contains(standinJSON(err)) {
				err = proto.Errorf(proto.CodeInternalError, "protected channel data in response")
			}
			if pending, ok := result.(proto.PendingResult); ok && pending.Pending && p.origin.Via == proto.ViaOffer {
				// Give the desktop relay time to pass this connection to spawns.wait.
				idle = spawnRelayWaitTTL + standinIdle
			}
			return result, err
		},
	})
	_ = conn.Run()
	// Run closes its context before returning. Wait for the in-flight handler.
	handling.Lock()
	handling.Unlock()
}

func (p *standinPeer) dispatch(ctx context.Context, req *proto.Request) (any, error) {
	if !p.helloed && req.Method != proto.MethodHello {
		req.CloseAfterReply()
		return nil, proto.Errorf(proto.CodeUnauthorized, "send hello first")
	}
	switch req.Method {
	case proto.MethodHello:
		if p.helloed {
			return nil, proto.Errorf(proto.CodeInvalidRequest, "hello was already sent")
		}
		return p.hello(ctx, req)
	case proto.MethodRequestWait:
		if !p.unattended {
			return p.requestWait(ctx, req)
		}
	case proto.MethodRequestCancel:
		if !p.unattended {
			return p.requestCancel(ctx, req)
		}
	case proto.MethodAgentPresets:
		if p.unattended || p.origin.Via != proto.ViaOffer {
			return p.agentPresets(ctx, req)
		}
	case proto.MethodAgentSpawn:
		if p.unattended || p.origin.Via != proto.ViaOffer {
			return p.agentSpawn(ctx, req)
		}
	case proto.MethodAgentSpawnOffer:
		if !p.unattended && p.origin.Via == proto.ViaOffer {
			return p.agentSpawn(ctx, req)
		}
	}
	return nil, proto.Errorf(proto.CodeMethodNotFound, "unknown method")
}

func (p *standinPeer) hello(ctx context.Context, req *proto.Request) (any, error) {
	var hello proto.HelloParams
	switch err := req.Decode(&hello); {
	case err != nil:
		req.CloseAfterReply()
		return nil, proto.Errorf(proto.CodeInvalidParams, "invalid hello parameters")
	case hello.Protocol != proto.Version:
		req.CloseAfterReply()
		return nil, proto.Errorf(proto.CodeProtocolMismatch, "protocol %d is not supported; the terminal speaks %d", hello.Protocol, proto.Version).With("expected", proto.Version)
	case subtle.ConstantTimeCompare([]byte(hello.Token), []byte(p.socket.token)) != 1:
		req.CloseAfterReply()
		return nil, proto.Errorf(proto.CodeUnauthorized, "bad token")
	}
	if p.unattended {
		if _, err := p.readPresets(); err != nil {
			req.CloseAfterReply()
			return nil, err
		}
	}
	p.helloed, p.origin = true, hello.Origin
	ctx, cancel := context.WithTimeout(ctx, standinIdle)
	defer cancel()
	result := proto.HelloResult{
		Protocol: proto.Version, Terminal: version.Version,
		Methods: []string{proto.MethodHello, proto.MethodAgentPresets, proto.MethodAgentSpawn},
	}
	if !p.unattended {
		result.Methods = append(result.Methods, proto.MethodRequestWait, proto.MethodRequestCancel, proto.MethodAgentSpawnOffer)
	}
	if !p.unattended || p.origin.Tmux != nil {
		if snapshot, err := p.serve.spawnSnapshot(ctx); err == nil {
			if session := standinSession(snapshot, p.origin.Tmux); session != nil {
				result.Session = &proto.SessionInfo{Name: p.tokens().safe(session.Name)}
			}
		}
	}
	return result, nil
}

func standinSession(snapshot proto.TmuxSnapshot, origin *proto.TmuxOrigin) *proto.TmuxSession {
	if origin == nil || origin.Pane == "" || origin.Socket == "" || origin.Socket != snapshot.Socket {
		return nil
	}
	var owner *proto.TmuxSession
	for i := range snapshot.Sessions {
		session := &snapshot.Sessions[i]
		for _, w := range session.Windows {
			for _, pane := range w.Panes {
				if pane.ID != origin.Pane {
					continue
				}
				if owner != nil && owner != session || !proto.ValidTmuxSessionID(session.ID) || session.Created == "" {
					return nil
				}
				owner = session
			}
		}
	}
	return owner
}

type standinSource struct {
	socket, id, created string
	other               [sha256.Size]byte
}

func newStandinSource(snapshot proto.TmuxSnapshot, owner *proto.TmuxSession, origin proto.Origin) standinSource {
	if owner != nil {
		return standinSource{socket: snapshot.Socket, id: owner.ID, created: owner.Created}
	}
	// Use the strongest available origin key for list-only rate limiting.
	switch {
	case origin.Tmux != nil && origin.Tmux.Socket != "" && origin.Tmux.Pane != "":
		return standinSource{other: sha256.Sum256([]byte("tmux" + standinJSON(origin.Tmux)))}
	case origin.Tab != nil:
		return standinSource{other: sha256.Sum256([]byte("tab" + *origin.Tab))}
	case origin.Agent != nil && origin.Agent.PID > 0:
		origin.PID, origin.CWD = origin.Agent.PID, origin.Agent.CWD
	}
	return standinSource{other: sha256.Sum256([]byte(standinJSON([]any{origin.PID, origin.CWD})))}
}

func (st *standin) tokens() standinTokens {
	return append(st.serve.cli.publishedChannelTokens(), st.socket.token)
}

func standinJSON(value any) string {
	b, _ := json.Marshal(value)
	return string(b)
}
