package chana

import (
	"context"
	"encoding/json"
	"net"
	"reflect"
	"sync/atomic"
	"testing"
	"time"

	"phroura/internal/proto"
	"phroura/internal/spawnrules"
)

type phoneRelayFake struct {
	offer  func(proto.SpawnsOfferParams) (proto.SpawnsOfferResult, error)
	wait   func(context.Context, proto.SpawnsWaitParams) (proto.SpawnsOfferResult, error)
	decide func(context.Context, proto.SpawnsDecideParams) (proto.SpawnsDecideResult, error)
}

func (f phoneRelayFake) SpawnsOffer(_ context.Context, p proto.SpawnsOfferParams) (proto.SpawnsOfferResult, error) {
	return f.offer(p)
}
func (f phoneRelayFake) SpawnsWait(ctx context.Context, p proto.SpawnsWaitParams) (proto.SpawnsOfferResult, error) {
	return f.wait(ctx, p)
}
func (f phoneRelayFake) SpawnsDecide(ctx context.Context, p proto.SpawnsDecideParams) (proto.SpawnsDecideResult, error) {
	return f.decide(ctx, p)
}

func takePhone[T any](t *testing.T, ch <-chan T) T {
	t.Helper()
	select {
	case v := <-ch:
		return v
	case <-time.After(3 * time.Second):
		t.Fatal("timed out waiting for spawn relay")
		var zero T
		return zero
	}
}

func phoneReply(outcome string) proto.SpawnsOfferResult {
	p := proto.SpawnsOfferResult{Outcome: outcome}
	if outcome == proto.SpawnOutcomeAllowed {
		p.Result = &proto.AgentSpawnResult{
			Children: []proto.SpawnedChild{{ID: "sp_1234567890abcdef", Session: "from-phone", Name: "auth", Mode: proto.SpawnModeExec}},
			Wait:     proto.WaitBackground,
		}
	}
	return p
}

func TestSpawnPhoneOfferAndWait(t *testing.T) {
	for _, tc := range []struct{ initial, final, reason string }{
		{initial: proto.SpawnOutcomePending, final: proto.SpawnOutcomeAllowed},
		{initial: proto.SpawnOutcomePending, final: proto.SpawnOutcomeDenied},
		{initial: proto.SpawnOutcomePending, final: proto.SpawnOutcomeNone},
		{initial: proto.SpawnOutcomeAllowed, final: proto.SpawnOutcomeAllowed},
		{initial: proto.SpawnOutcomeNone, final: proto.SpawnOutcomeNone, reason: proto.SpawnOfferReasonAbsent},
		{initial: proto.SpawnOutcomeNone, final: proto.SpawnOutcomeNone, reason: proto.ReasonOf(proto.CodeBusy)},
	} {
		name := tc.initial + "/" + tc.final
		if tc.reason != "" {
			name += "/" + tc.reason
		}
		t.Run(name, func(t *testing.T) {
			offers := make(chan proto.SpawnsOfferParams, 1)
			waiting := make(chan proto.SpawnsWaitParams, 1)
			reply := make(chan proto.SpawnsOfferResult, 1)
			claims := make(chan proto.SpawnsDecideParams, 1)
			h, cards, spawner := spawnHarness(t, func(a *Channel, _ *fakeSpawner) {
				a.opts.SpawnPhone = phoneRelayFake{
					offer: func(p proto.SpawnsOfferParams) (proto.SpawnsOfferResult, error) {
						offers <- p
						result := phoneReply(tc.initial)
						result.Reason = tc.reason
						return result, nil
					},
					wait: func(ctx context.Context, p proto.SpawnsWaitParams) (proto.SpawnsOfferResult, error) {
						waiting <- p
						select {
						case result := <-reply:
							return result, nil
						case <-ctx.Done():
							return proto.SpawnsOfferResult{}, ctx.Err()
						}
					},
					decide: func(_ context.Context, p proto.SpawnsDecideParams) (proto.SpawnsDecideResult, error) {
						claims <- p
						return proto.SpawnsDecideResult{Claimed: true}, nil
					},
				}
			})
			stream, err := net.Dial("tcp", h.addr)
			if err != nil {
				t.Fatal(err)
			}
			offered := make(chan proto.RequestOfferedParams, 1)
			c := proto.NewConn(stream, proto.ConnOptions{OnNotify: func(method string, raw json.RawMessage) {
				if method == proto.NotifyRequestOffered {
					var p proto.RequestOfferedParams
					if err := json.Unmarshal(raw, &p); err != nil {
						t.Error(err)
					}
					offered <- p
				}
			}})
			go c.Run()
			t.Cleanup(func() { c.Close() })
			origin := proto.Origin{PID: 7, CWD: "/raw/origin", Via: proto.ViaCLI,
				Tmux:  &proto.TmuxOrigin{Pane: "%3", Socket: "/tmp/tmux-1000/default"},
				Agent: &proto.AgentOrigin{Kind: "unknown-original-kind", Name: "raw-agent"}}
			if err := call(t, c, proto.MethodHello, proto.HelloParams{Protocol: proto.Version, Token: testToken, Origin: origin}, nil); err != nil {
				t.Fatal(err)
			}
			p := spawnParams(1)
			p.Wait = 6
			var result proto.AgentSpawnResult
			final := make(chan error, 1)
			go func() { final <- call(t, c, proto.MethodAgentSpawn, p, &result) }()
			card := receiveCard(t, cards)
			got := takePhone(t, offers)
			want := p
			want.Wait = 0
			if got.RequestID != card.ID || !reflect.DeepEqual(got.Params, want) || !reflect.DeepEqual(got.Origin, origin) || card.Origin.Agent.Kind == got.Origin.Agent.Kind {
				t.Fatal("offer failed to preserve the original origin and parameters")
			}
			session := spawnSnapshot().Sessions[0]
			if got.Parent == nil || *got.Parent != (proto.SpawnParentRef{ID: session.ID, Created: session.Created}) {
				t.Fatalf("offer parent = %+v, want the resolved session identity", got.Parent)
			}
			relayed := tc.initial == proto.SpawnOutcomePending
			if relayed {
				if takePhone(t, offered).RequestID != card.ID || takePhone(t, waiting).RequestID != card.ID {
					t.Fatal("wait or CLI notification used a different request ID")
				}
				reply <- phoneReply(tc.final)
			}
			switch tc.final {
			case proto.SpawnOutcomeAllowed:
				if err := takePhone(t, final); err != nil || !reflect.DeepEqual(&result, phoneReply(tc.final).Result) ||
					card.Resolution().Reason != string(EndPhoneAllowed) {
					t.Fatalf("phone result %+v, %v, resolution %+v", result, err, card.Resolution())
				}
				if kept := waitSpawn(t, c, card.ID); !reflect.DeepEqual(kept, result) {
					t.Fatal("phone result was not retained")
				}
			case proto.SpawnOutcomeDenied:
				wantCode(t, takePhone(t, final), proto.CodeDenied)
				if card.Resolution().Reason != string(EndPhoneDenied) {
					t.Fatalf("resolution: %+v", card.Resolution())
				}
			case proto.SpawnOutcomeNone:
				select {
				case <-card.Closed:
					t.Fatal("phone without an outcome closed the desktop card")
				default:
				}
				if !card.Decide(Allow) || relayed && !takePhone(t, claims).Allow {
					t.Fatal("could not claim the desktop action after the phone wait")
				}
				if err := takePhone(t, final); err != nil || len(spawner.launches()) != 1 || len(result.Children) != 1 {
					t.Fatalf("desktop result %+v, %v", result, err)
				}
			}
			if tc.final != proto.SpawnOutcomeNone && len(spawner.launches()) != 0 || len(claims) != 0 {
				t.Fatal("a phone result caused a desktop claim or launch")
			}
			if !relayed && (len(offered) != 0 || len(waiting) != 0) {
				t.Fatal("an offer with an immediate outcome started a wait")
			}
		})
	}
}

func TestSpawnPhoneOfferRequiresParentIdentity(t *testing.T) {
	a := &Channel{opts: Options{SpawnPhone: phoneRelayFake{}}}
	origin := proto.Origin{Via: proto.ViaCLI}
	for _, parent := range []spawnrules.SpawnParent{{ID: "$3"}, {Created: "1793448000"}} {
		if got := a.spawnOffer(origin, parent, spawnParams(1)); got != nil {
			t.Fatalf("created an offer with incomplete parent identity: %+v", got.Parent)
		}
	}
}

func TestSpawnPhoneInconclusiveOfferRequiresClaim(t *testing.T) {
	for _, tc := range []struct {
		name, reason string
		offerErr     error
		wantClaim    bool
	}{
		{name: "phone still starting", reason: proto.ReasonOf(proto.CodeNotReady), wantClaim: true},
		{name: "phone claim error", reason: proto.ReasonOf(proto.CodeInternalError), wantClaim: true},
		{name: "missing reason", wantClaim: true},
		{name: "lost", reason: proto.SpawnOfferReasonLost, wantClaim: true},
		{name: "duplicate offer", offerErr: proto.Errorf(proto.CodeInvalidParams, "request already offered"), wantClaim: true},
		{name: "oversized response", offerErr: proto.Errorf(proto.CodeTooLarge, "response too large"), wantClaim: true},
		{name: "unsupported", offerErr: proto.Errorf(proto.CodeMethodNotFound, "unknown method")},
	} {
		t.Run(tc.name, func(t *testing.T) {
			offered := make(chan struct{})
			claims := make(chan proto.SpawnsDecideParams, 1)
			h, cards, spawner := spawnHarness(t, func(a *Channel, s *fakeSpawner) {
				s.check = func(proto.AgentCheckCwdParams) (proto.AgentCheckCwdResult, error) {
					return proto.AgentCheckCwdResult{CWD: "/srv/work"}, nil
				}
				a.opts.SpawnPhone = phoneRelayFake{
					offer: func(proto.SpawnsOfferParams) (proto.SpawnsOfferResult, error) {
						close(offered)
						return proto.SpawnsOfferResult{Outcome: proto.SpawnOutcomeNone, Reason: tc.reason}, tc.offerErr
					},
					decide: func(_ context.Context, p proto.SpawnsDecideParams) (proto.SpawnsDecideResult, error) {
						claims <- p
						allow := true
						return proto.SpawnsDecideResult{By: "phone", Allow: &allow}, nil
					},
				}
			})
			c := h.helloed(t)
			if err := call(t, c, proto.MethodAgentSpawn, spawnParams(1), nil); err != nil {
				t.Fatal(err)
			}
			card := receiveCard(t, cards)
			takePhone(t, offered)
			if !card.Decide(Allow) {
				t.Fatal("desktop approval was rejected")
			}
			err := call(t, c, proto.MethodRequestWait, waitParams(card.ID, 2), nil)
			if tc.wantClaim {
				wantCode(t, err, proto.CodeCancelled)
				if got := takePhone(t, claims); got != (proto.SpawnsDecideParams{RequestID: card.ID, Allow: true}) {
					t.Fatalf("unexpected claim: %+v", got)
				}
				if len(spawner.launches()) != 0 || card.Resolution().Reason != string(EndPhoneHandled) {
					t.Fatal("desktop proceeded after the phone won the claim")
				}
			} else if err != nil || len(claims) != 0 || len(spawner.launches()) != 1 {
				t.Fatalf("rejected offer did not stay local: %v", err)
			}
		})
	}
}

func TestSpawnPhoneDisconnectDoesNotClaim(t *testing.T) {
	waiting := make(chan struct{}, 1)
	h, cards, _ := spawnHarness(t, func(a *Channel, _ *fakeSpawner) {
		a.opts.SpawnPhone = phoneRelayFake{
			offer: func(proto.SpawnsOfferParams) (proto.SpawnsOfferResult, error) {
				return phoneReply(proto.SpawnOutcomePending), nil
			},
			wait: func(ctx context.Context, _ proto.SpawnsWaitParams) (proto.SpawnsOfferResult, error) {
				waiting <- struct{}{}
				<-ctx.Done()
				return proto.SpawnsOfferResult{}, ctx.Err()
			},
			decide: func(context.Context, proto.SpawnsDecideParams) (proto.SpawnsDecideResult, error) {
				t.Error("disconnect tried to claim the phone's card")
				return proto.SpawnsDecideResult{}, nil
			},
		}
	})
	if err := call(t, h.helloed(t), proto.MethodAgentSpawn, spawnParams(1), nil); err != nil {
		t.Fatal(err)
	}
	card := receiveCard(t, cards)
	takePhone(t, waiting)
	if err := h.a.Close(); err != nil {
		t.Fatal(err)
	}
	if reason := card.Resolution().Reason; reason != string(EndConnectionLost) {
		t.Fatalf("connection closed with %q", reason)
	}
}

func TestSpawnPhoneClaim(t *testing.T) {
	for _, tc := range []struct {
		name, end string
		claimed   bool
		errCode   int
		reason    EndReason
	}{
		{name: "allow", claimed: true},
		{name: "phone wins", reason: EndPhoneAllowed},
		{name: "deny", end: "deny", claimed: true, errCode: proto.CodeDenied, reason: "denied"},
		{name: "settings", end: "settings", claimed: true, errCode: proto.CodePolicyDenied, reason: EndSpawnOff},
		{name: "CLI cancellation", end: "cancel", claimed: true, errCode: proto.CodeCancelled, reason: "cancelled"},
		{name: "expiration", end: "expire", claimed: true, errCode: proto.CodeExpired, reason: "expired"},
		{name: "session closure phone wins", end: "session", reason: EndPhoneAllowed},
		{name: "claim error", errCode: proto.CodeInternalError, reason: EndSpawnClaimFailed},
	} {
		t.Run(tc.name, func(t *testing.T) {
			offerStarted := make(chan struct{}, 1)
			offerReply := make(chan struct{})
			waitReply := make(chan proto.SpawnsOfferResult, 1)
			claimStarted := make(chan proto.SpawnsDecideParams, 1)
			claimReply := make(chan struct{})
			h, cards, spawner := spawnHarness(t, func(a *Channel, _ *fakeSpawner) {
				a.opts.SpawnPhone = phoneRelayFake{
					offer: func(proto.SpawnsOfferParams) (proto.SpawnsOfferResult, error) {
						offerStarted <- struct{}{}
						select {
						case <-offerReply:
							return phoneReply(proto.SpawnOutcomePending), nil
						case <-a.requestCtx.Done():
							return proto.SpawnsOfferResult{}, a.requestCtx.Err()
						}
					},
					wait: func(ctx context.Context, _ proto.SpawnsWaitParams) (proto.SpawnsOfferResult, error) {
						select {
						case p := <-waitReply:
							return p, nil
						case <-ctx.Done():
							return proto.SpawnsOfferResult{}, ctx.Err()
						}
					},
					decide: func(ctx context.Context, p proto.SpawnsDecideParams) (proto.SpawnsDecideResult, error) {
						claimStarted <- p
						select {
						case <-claimReply:
						case <-ctx.Done():
							return proto.SpawnsDecideResult{}, ctx.Err()
						}
						if tc.errCode == proto.CodeInternalError {
							return proto.SpawnsDecideResult{}, proto.Errorf(proto.CodeInternalError, "protected remote error")
						}
						return proto.SpawnsDecideResult{Claimed: tc.claimed}, nil
					},
				}
			})
			c := h.helloed(t)
			p := spawnParams(1)
			p.Wait = 6
			var result proto.AgentSpawnResult
			final := make(chan error, 1)
			go func() { final <- call(t, c, proto.MethodAgentSpawn, p, &result) }()
			card := receiveCard(t, cards)
			takePhone(t, offerStarted)
			switch tc.end {
			case "deny":
				card.Decide(Deny)
			case "settings":
				card.End(EndSpawnOff)
			case "cancel":
				if err := call(t, h.helloed(t), proto.MethodRequestCancel, proto.RequestCancelParams{RequestID: card.ID}, nil); err != nil {
					t.Fatal(err)
				}
			case "expire":
				h.a.requestsMu.Lock()
				r := h.a.requests[card.ID]
				h.a.requestsMu.Unlock()
				h.a.decide(r, Cancel, "expired", nil)
			case "session":
				h.a.ForgetSession(card.Session.Name)
			default:
				card.Decide(Allow)
			}
			if len(claimStarted) != 0 || len(spawner.launches()) != 0 {
				t.Fatal("a local action raced the unfinished offer")
			}
			close(offerReply)
			if claim := takePhone(t, claimStarted); claim.RequestID != card.ID || claim.Allow != (tc.end == "") {
				t.Fatalf("claim: %+v", claim)
			}
			if len(spawner.launches()) != 0 {
				t.Fatal("launched before claim result")
			}
			close(claimReply)
			if tc.reason == EndPhoneAllowed {
				takePhone(t, card.Closed)
				if res := card.Resolution(); res.Reason != string(EndPhoneHandled) || !res.Deferred {
					t.Fatalf("while waiting for the winning phone: %+v", res)
				}
				waitReply <- phoneReply(proto.SpawnOutcomeAllowed)
			} else {
				waitReply <- phoneReply(proto.SpawnOutcomeNone)
			}
			err := takePhone(t, final)
			if tc.errCode != 0 {
				wantCode(t, err, tc.errCode)
			} else if err != nil || len(result.Children) != 1 {
				t.Fatalf("spawn result %+v, %v", result, err)
			}
			if got := card.Resolution().Reason; got != string(tc.reason) {
				t.Fatalf("resolution %q, want %q", got, tc.reason)
			}
			if want := tc.claimed && tc.end == ""; (len(spawner.launches()) == 1) != want {
				t.Fatal("only an acknowledged desktop allow may launch on the desktop")
			}
		})
	}
}

type timedSpawnFake struct {
	*fakeSpawner
	lastInputFor func(proto.TmuxLastInputParams) time.Time
}

func (f timedSpawnFake) LastInputFor(_ context.Context, p proto.TmuxLastInputParams) time.Time {
	return f.lastInputFor(p)
}

func TestSpawnLastInputLookupOutsidePermissionLocks(t *testing.T) {
	for _, recentAtFirstCheck := range []bool{true, false} {
		t.Run(map[bool]string{true: "card", false: "auto recheck"}[recentAtFirstCheck], func(t *testing.T) {
			var calls atomic.Int32
			h, cards, spawner := spawnHarness(t, func(a *Channel, f *fakeSpawner) {
				a.opts.Policy.SetLevel(proto.MethodAgentSpawn, Auto)
				a.opts.SpawnState.Update(delegationSnapshot("auth", "$3", false))
				a.opts.Spawner = timedSpawnFake{f, func(p proto.TmuxLastInputParams) time.Time {
					if want := (proto.TmuxLastInputParams{Session: prevSession, ID: "$5", Created: prevCreated}); p != want {
						t.Errorf("last input identity %+v, want %+v", p, want)
					}
					if !a.opts.Policy.mu.TryLock() {
						t.Error("holding permission policy during input lookup")
					} else {
						a.opts.Policy.mu.Unlock()
					}
					if !a.requestsMu.TryLock() {
						t.Error("holding requests lock during input lookup")
					} else {
						a.requestsMu.Unlock()
					}
					if calls.Add(1) == 1 && !recentAtFirstCheck {
						return time.Now().Add(-3 * time.Minute)
					}
					return time.Now()
				}}
			})
			c := h.helloed(t)
			if recentAtFirstCheck {
				var pending proto.PendingResult
				if err := call(t, c, proto.MethodAgentSpawn, sendParams(), &pending); err != nil || !pending.Pending {
					t.Fatalf("recent input didn't require confirmation: %+v, %v", pending, err)
				}
				r := receiveCard(t, cards)
				if !r.Spawn[0].RecentInput || !r.Decide(Allow) {
					t.Fatal("card did not reflect recent input")
				}
				takePhone(t, r.Completed)
			} else {
				wantCode(t, call(t, c, proto.MethodAgentSpawn, sendParams(), nil), proto.CodePolicyDenied)
			}
			if n := len(spawner.launches()); (n == 1) != recentAtFirstCheck || calls.Load() != 2 {
				t.Fatalf("with two input checks, launches = %d, checks = %d", n, calls.Load())
			}
		})
	}
}

func TestSpawnPhoneDoesNotSendProtectedOrigin(t *testing.T) {
	h, cards, _ := spawnHarness(t, func(a *Channel, _ *fakeSpawner) {
		a.opts.SpawnPhone = phoneRelayFake{offer: func(proto.SpawnsOfferParams) (proto.SpawnsOfferResult, error) {
			t.Error("offered a protected origin")
			return phoneReply(proto.SpawnOutcomeNone), nil
		}}
	})
	c := h.dial(t)
	origin := proto.Origin{CWD: "/" + testToken, Via: proto.ViaCLI,
		Tmux: &proto.TmuxOrigin{Pane: "%3", Socket: "/tmp/tmux-1000/default"}}
	if err := call(t, c, proto.MethodHello, proto.HelloParams{Protocol: proto.Version, Token: testToken, Origin: origin}, nil); err != nil {
		t.Fatal(err)
	}
	if err := call(t, c, proto.MethodAgentSpawn, spawnParams(1), nil); err != nil {
		t.Fatal(err)
	}
	r := receiveCard(t, cards)
	r.Decide(Deny)
	takePhone(t, r.Completed)
}
