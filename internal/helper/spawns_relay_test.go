//go:build linux

package helper

import (
	"context"
	"encoding/json"
	"fmt"
	"net"
	"os"
	"slices"
	"strings"
	"testing"
	"testing/synctest"
	"time"

	"phroura/internal/proto"
)

func relayOffer(id string) proto.SpawnsOfferParams {
	return proto.SpawnsOfferParams{
		RequestID: id,
		Origin: proto.Origin{Via: proto.ViaHook, PID: 123, CWD: "/srv/project", Tmux: &proto.TmuxOrigin{
			Pane: "%7", Socket: "/tmp/tmux-test",
		}},
		Parent: &proto.SpawnParentRef{ID: "$7", Created: standinTestCreated},
		Params: proto.AgentSpawnParams{Children: []proto.AgentSpawnChild{
			{Kind: "codex", Preset: "impl", CWD: "/srv/project", Name: "child", Prompt: "work"},
		}},
		Quiet: true,
	}
}

func relayTestID(n int) string { return fmt.Sprintf("rq_%032x", n) }

func relayTestSpawned() proto.AgentSpawnResult {
	return proto.AgentSpawnResult{Children: []proto.SpawnedChild{
		{ID: "sp_12345678901234567890123456789012", Name: "child", Session: "ph-test-3", Mode: proto.SpawnModeTUI},
	}, Wait: proto.WaitPoll}
}

func relayPeer(t *testing.T, home string) (*servePeer, Env) {
	t.Helper()
	env := testEnv(map[string]string{"HOME": home})
	env.Getuid = os.Getuid
	p := newServePeer(t, env)
	p.hello(t)
	return p, env
}

func sendRelayOffer(t *testing.T, p *servePeer, id string) proto.SpawnsOfferResult {
	t.Helper()
	var result proto.SpawnsOfferResult
	if err := p.call(proto.MethodSpawnsOffer, relayOffer(id), &result); err != nil {
		t.Fatal(err)
	}
	return result
}

func TestSpawnRelayOffer(t *testing.T) {
	cases := []struct {
		name     string
		reply    any
		replyErr error
		hangUp   bool
		outcome  string
		reason   string
	}{
		{name: "pending", reply: proto.PendingResult{Pending: true, RequestID: relayTestID(1)}, outcome: proto.SpawnOutcomePending},
		{name: "allowed", reply: relayTestSpawned(), outcome: proto.SpawnOutcomeAllowed},
		{name: "denied", replyErr: proto.Errorf(proto.CodeDenied, "denied"), outcome: proto.SpawnOutcomeDenied},
		{name: "busy", replyErr: proto.Errorf(proto.CodeBusy, "busy"), outcome: proto.SpawnOutcomeNone, reason: "busy"},
		{name: "invalid pending ID", reply: proto.PendingResult{Pending: true, RequestID: relayTestID(2)}, outcome: proto.SpawnOutcomeNone, reason: "internal_error"},
		{name: "closed during hello", hangUp: true, outcome: proto.SpawnOutcomeNone, reason: proto.SpawnOfferReasonAbsent},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			id := relayTestID(1)
			phone := newFakePhone(t, fakeOpts{hangUp: tc.hangUp, handle: func(context.Context, *proto.Request, *proto.Conn) (any, error) {
				return tc.reply, tc.replyErr
			}})
			p, _ := relayPeer(t, phone.home)
			got := sendRelayOffer(t, p, id)
			if got.Outcome != tc.outcome || got.Reason != tc.reason {
				t.Fatalf("offer = %+v", got)
			}
			if tc.outcome == proto.SpawnOutcomeAllowed && (got.Result == nil || !slices.Equal(got.Result.Children, relayTestSpawned().Children)) {
				t.Fatalf("launched result = %+v", got.Result)
			}
			if tc.hangUp {
				return
			}
			want := relayOffer(id)
			call := phone.lastCall(t)
			var forwarded proto.AgentSpawnOfferParams
			if call.method != proto.MethodAgentSpawnOffer || json.Unmarshal(call.params, &forwarded) != nil ||
				forwarded.RequestID != id || !forwarded.Quiet || forwarded.Params.Wait != 0 ||
				forwarded.Parent == nil || *forwarded.Parent != *want.Parent ||
				len(forwarded.Params.Children) != 1 || forwarded.Params.Children[0].Prompt != want.Params.Children[0].Prompt {
				t.Fatalf("offer RPC = %s %s", call.method, call.params)
			}
			phone.mu.Lock()
			origin := phone.hellos[0].Origin
			phone.mu.Unlock()
			if origin.Via != proto.ViaOffer || origin.PID != want.Origin.PID || origin.CWD != want.Origin.CWD || origin.Tmux == nil || *origin.Tmux != *want.Origin.Tmux {
				t.Fatalf("phone origin = %+v", origin)
			}
			requireCode(t, p.call(proto.MethodSpawnsOffer, want, nil), proto.CodeInvalidParams)
		})
	}
	t.Run("absent socket", func(t *testing.T) {
		p, _ := relayPeer(t, t.TempDir())
		got := sendRelayOffer(t, p, relayTestID(1))
		if got != noSpawnOffer(proto.SpawnOfferReasonAbsent) {
			t.Fatalf("offer = %+v", got)
		}
	})
}

func TestSpawnRelayUnclaimedWaitExpires(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		pending := make(map[string]*spawnRelay)
		origins := make(map[string]proto.Origin)
		for i := range maxPendingSpawnRelays {
			id := relayTestID(i)
			a, b := net.Pipe()
			defer b.Close()
			conn := proto.NewConn(a, proto.ConnOptions{})
			done := make(chan struct{})
			go func() {
				defer close(done)
				_ = conn.Run()
			}()
			pending[id] = &spawnRelay{session: &session{conn: conn, done: done}}
			origins[id] = relayOffer(id).Origin
		}
		relays := &spawnRelays{pending: pending, origins: origins}
		defer relays.close()
		idle, waiting := pending[relayTestID(0)], pending[relayTestID(1)]
		for id, relay := range pending {
			relays.expireWithoutWait(id, relay)
		}
		time.Sleep(60*time.Second - time.Nanosecond)
		if len(relays.pending) != maxPendingSpawnRelays {
			t.Fatal("relay expired before 60 seconds")
		}
		if got, err := relays.takeForWait(relayTestID(1)); got != waiting || err != nil {
			t.Fatalf("wait could not take the relay before timeout: %v", err)
		}
		time.Sleep(time.Nanosecond)
		synctest.Wait()
		if len(relays.pending) != 1 || len(relays.origins) != maxPendingSpawnRelays {
			t.Fatalf("after timeout: pending = %d, origins = %d", len(relays.pending), len(relays.origins))
		}
		select {
		case <-idle.session.done:
		default:
			t.Fatal("expired relay connection survived")
		}
		select {
		case <-waiting.session.done:
			t.Fatal("relay closed with a waiter")
		default:
		}
		_, err := relays.takeForWait(relayTestID(0))
		requireCode(t, err, proto.CodeNotFound)
		_, err = relays.takeForWait(relayTestID(1))
		requireCode(t, err, proto.CodeBusy)
	})
}

func TestSpawnRelayWait(t *testing.T) {
	for _, tc := range []struct {
		name            string
		result          any
		reason, outcome string
		err             error
		close           bool
	}{
		{name: "allowed", result: relayTestSpawned(), outcome: proto.SpawnOutcomeAllowed},
		{name: "denied", err: proto.Errorf(proto.CodeDenied, "refused"), outcome: proto.SpawnOutcomeDenied},
		{name: "withdrawn", err: proto.Errorf(proto.CodeCancelled, "cancelled"), outcome: proto.SpawnOutcomeNone, reason: proto.SpawnOfferReasonWithdrawn},
		{name: "lost", close: true, outcome: proto.SpawnOutcomeNone, reason: proto.SpawnOfferReasonLost},
	} {
		t.Run(tc.name, func(t *testing.T) {
			id := relayTestID(5)
			pending := proto.PendingResult{Pending: true, RequestID: id}
			waits := 0 // one connection serves both waits in order
			phone := newFakePhone(t, fakeOpts{handle: func(_ context.Context, req *proto.Request, conn *proto.Conn) (any, error) {
				switch req.Method {
				case proto.MethodAgentSpawnOffer:
					return pending, nil
				case proto.MethodRequestWait:
					var p proto.RequestWaitParams
					if req.Decode(&p) != nil || p.RequestID != id || p.Seconds() != proto.MaxWait {
						t.Error("incorrect wait parameters")
					}
					waits++
					if waits == 1 {
						return pending, nil
					}
					if tc.close {
						conn.Close()
					}
					return tc.result, tc.err
				default:
					t.Errorf("unexpected phone method %s", req.Method)
					return nil, proto.ErrClosed
				}
			}})
			p, _ := relayPeer(t, phone.home)
			requireCode(t, p.call(proto.MethodSpawnsWait, proto.SpawnsWaitParams{RequestID: id}, nil), proto.CodeNotFound)
			if got := sendRelayOffer(t, p, id); got.Outcome != proto.SpawnOutcomePending {
				t.Fatalf("offer = %+v", got)
			}
			var got proto.SpawnsOfferResult
			if err := p.call(proto.MethodSpawnsWait, proto.SpawnsWaitParams{RequestID: id}, &got); err != nil || got.Reason != tc.reason || got.Outcome != tc.outcome {
				t.Fatalf("wait = %+v, %v", got, err)
			}
			requireCode(t, p.call(proto.MethodSpawnsWait, proto.SpawnsWaitParams{RequestID: id}, nil), proto.CodeNotFound)
			requireCode(t, p.call(proto.MethodSpawnsOffer, relayOffer(id), nil), proto.CodeInvalidParams)
			if n := phone.cliConns(t); n != 1 {
				t.Fatalf("wait opened %d connections", n)
			}
		})
	}
}

func TestSpawnRelayDecide(t *testing.T) {
	id := relayTestID(6)
	waiting, cancelled := make(chan struct{}), make(chan struct{})
	phone := newFakePhone(t, fakeOpts{handle: func(ctx context.Context, req *proto.Request, _ *proto.Conn) (any, error) {
		switch req.Method {
		case proto.MethodAgentSpawnOffer:
			var p proto.AgentSpawnOfferParams
			if req.Decode(&p) != nil {
				t.Error("undecodable offer")
			}
			return proto.PendingResult{Pending: true, RequestID: p.RequestID}, nil
		case proto.MethodRequestWait:
			close(waiting)
			select {
			case <-cancelled:
				return nil, proto.Errorf(proto.CodeCancelled, "desktop decided")
			case <-ctx.Done():
				return nil, proto.ErrClosed
			}
		case proto.MethodRequestCancel:
			var p proto.RequestCancelParams
			if req.Decode(&p) != nil || p.RequestID != id {
				t.Error("incorrect cancel request")
			}
			close(cancelled)
			return nil, proto.Errorf(proto.CodeNotFound, "best-effort cancel response")
		}
		return nil, proto.Errorf(proto.CodeMethodNotFound, "unknown method")
	}})
	p, env := relayPeer(t, phone.home)
	params := proto.SpawnsDecideParams{RequestID: id, Allow: true}
	requireCode(t, p.call(proto.MethodSpawnsDecide, params, nil), proto.CodeNotFound)
	sendRelayOffer(t, p, id)
	waited := make(chan error, 1)
	go func() {
		var r proto.SpawnsOfferResult
		err := p.call(proto.MethodSpawnsWait, proto.SpawnsWaitParams{RequestID: id}, &r)
		if err == nil && r != noSpawnOffer(proto.SpawnOfferReasonWithdrawn) {
			err = fmt.Errorf("unexpected wait result: %+v", r)
		}
		waited <- err
	}()
	select {
	case <-waiting:
	case <-time.After(3 * time.Second):
		t.Fatal("phone did not receive request.wait")
	}
	requireCode(t, p.call(proto.MethodSpawnsWait, proto.SpawnsWaitParams{RequestID: id}, nil), proto.CodeBusy)
	var decision proto.SpawnsDecideResult
	if err := p.call(proto.MethodSpawnsDecide, params, &decision); err != nil || !decision.Claimed {
		t.Fatalf("decide = %+v, %v", decision, err)
	}
	if err := <-waited; err != nil {
		t.Fatal(err)
	}
	phone.mu.Lock()
	offerHello, cancelHello := phone.hellos[0].Origin, phone.hellos[1].Origin
	phone.mu.Unlock()
	if cancelHello.Via != proto.ViaOffer || cancelHello.PID != offerHello.PID ||
		cancelHello.CWD != offerHello.CWD || cancelHello.Tmux == nil || *cancelHello.Tmux != *offerHello.Tmux {
		t.Fatalf("cancellation origin = %+v", cancelHello)
	}

	claimedID := relayTestID(7)
	sendRelayOffer(t, p, claimedID)
	c := cli{env: env}
	if claimed, _, err := c.claimSpawn(claimedID, spawnClaimPhone, false); err != nil || !claimed {
		t.Fatalf("phone claim = %v, %v", claimed, err)
	}
	decision = proto.SpawnsDecideResult{}
	if err := p.call(proto.MethodSpawnsDecide, proto.SpawnsDecideParams{RequestID: claimedID, Allow: true}, &decision); err != nil ||
		decision.Claimed || decision.By != spawnClaimPhone || decision.Allow == nil || *decision.Allow {
		t.Fatalf("previous claim = %+v, %v", decision, err)
	}
}

func TestSpawnRelayCapacityAndShutdown(t *testing.T) {
	waiting, disconnected := make(chan struct{}), make(chan struct{})
	phone := newFakePhone(t, fakeOpts{handle: func(ctx context.Context, req *proto.Request, _ *proto.Conn) (any, error) {
		if req.Method == proto.MethodRequestWait {
			close(waiting)
			<-ctx.Done()
			close(disconnected)
			return nil, proto.ErrClosed
		}
		var p proto.AgentSpawnOfferParams
		if err := req.Decode(&p); err != nil {
			return nil, err
		}
		return proto.PendingResult{Pending: true, RequestID: p.RequestID}, nil
	}})
	p, _ := relayPeer(t, phone.home)
	for i := range maxPendingSpawnRelays {
		if got := sendRelayOffer(t, p, relayTestID(i)); got.Outcome != proto.SpawnOutcomePending {
			t.Fatalf("offer %d = %+v", i, got)
		}
	}
	if got := sendRelayOffer(t, p, relayTestID(maxPendingSpawnRelays)); got.Outcome != proto.SpawnOutcomeNone {
		t.Fatalf("offer at capacity = %+v", got)
	}
	if n := phone.cliConns(t); n != maxPendingSpawnRelays {
		t.Fatalf("opened %d connections", n)
	}
	waited := make(chan error, 1)
	go func() {
		waited <- p.call(proto.MethodSpawnsWait, proto.SpawnsWaitParams{RequestID: relayTestID(0)}, nil)
	}()
	select {
	case <-waiting:
	case <-time.After(3 * time.Second):
		t.Fatal("phone wait did not start")
	}
	p.conn.Close()
	select {
	case <-disconnected:
	case <-time.After(3 * time.Second):
		t.Fatal("phone still connected after serve shutdown")
	}
	<-waited
}

func TestSpawnRelayRedactsPhoneToken(t *testing.T) {
	token := randomToken(t)
	phone := newFakePhone(t, fakeOpts{hello: func(context.Context, *proto.Request, proto.HelloParams) (any, error) {
		return proto.HelloResult{Protocol: proto.Version}, nil
	}, fileToken: token, handle: func(context.Context, *proto.Request, *proto.Conn) (any, error) {
		return nil, proto.Errorf(proto.CodeBusy, "echo %s", token).With("reason", "echo "+token)
	}})
	p, _ := relayPeer(t, phone.home)
	got := sendRelayOffer(t, p, relayTestID(8))
	phone.checkNoToken(t, got.Reason, p.logs.String())
	if got.Outcome != proto.SpawnOutcomeNone || !strings.Contains(got.Reason, "[redacted]") {
		t.Fatal("phone error reason was not redacted")
	}
}
