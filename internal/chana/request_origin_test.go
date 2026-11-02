package chana

import (
	"sync/atomic"
	"testing"

	"phroura/internal/proto"
)

func dialRequestOrigin(t *testing.T, h *harness, origin proto.Origin) *proto.Conn {
	t.Helper()
	c := h.dial(t)
	if err := call(t, c, proto.MethodHello, proto.HelloParams{Protocol: proto.Version, Token: testToken, Origin: origin}, nil); err != nil {
		t.Fatal(err)
	}
	return c
}

func TestRequestOriginRouteChanges(t *testing.T) {
	for _, change := range []string{"route_ready", "route_expired"} {
		for _, cancelID := range []string{"explicit", "omitted"} {
			t.Run(change+"/cancel_"+cancelID, func(t *testing.T) {
				var ready atomic.Bool
				ready.Store(change == "route_expired")
				h, cards, _ := permissionHarness(t, func(a *Channel) {
					a.opts.Session = func(proto.Origin) *proto.SessionInfo {
						if ready.Load() {
							return &proto.SessionInfo{Name: "ph-e2e-1"}
						}
						return nil
					}
				})
				origin := proto.Origin{PID: 6, CWD: "/project", Tmux: &proto.TmuxOrigin{Socket: "/tmux/default", Pane: "%6"}}
				creator := dialRequestOrigin(t, h, origin)
				p := pendingPreview(t, creator, "http://example.com/")
				r := receiveCard(t, cards)
				if (r.Session != nil) != ready.Load() {
					t.Fatal("request has incorrect initial session ownership")
				}
				creator.Close()
				ready.Store(!ready.Load())
				h.a.opts.Policy.InvalidateRoutes()
				// A new CLI process in the same pane keeps its raw origin key.
				origin.PID++
				origin.CWD = "/project/next"
				caller := dialRequestOrigin(t, h, origin)
				for _, id := range []string{p.RequestID, ""} {
					var got proto.PendingResult
					if err := call(t, caller, proto.MethodRequestWait, waitParams(id, 0), &got); err != nil || !got.Pending || got.RequestID != p.RequestID {
						t.Fatalf("wait %q after %s: %+v, %v", id, change, got, err)
					}
				}
				id := p.RequestID
				if cancelID == "omitted" {
					id = ""
				}
				if err := call(t, caller, proto.MethodRequestCancel, proto.RequestCancelParams{RequestID: id}, nil); err != nil {
					t.Fatal(err)
				}
				if r.Resolution().Reason != "cancelled" {
					t.Fatal("cancel did not close the original request")
				}
				wantCode(t, call(t, caller, proto.MethodRequestWait, waitParams(p.RequestID, 0), nil), proto.CodeCancelled)
			})
		}
	}
}

func TestRequestOriginVerifiedSessionIsolation(t *testing.T) {
	for _, creation := range []string{"unknown", "verified"} {
		t.Run(creation, func(t *testing.T) {
			var ready, invalidate atomic.Bool
			ready.Store(creation == "verified")
			h, cards, _ := permissionHarness(t, func(a *Channel) {
				a.opts.Session = func(o proto.Origin) *proto.SessionInfo {
					if !ready.Load() || o.Tmux == nil || o.Tmux.Socket != "/tmux/default" {
						return nil
					}
					if invalidate.Load() {
						a.opts.Policy.InvalidateRoutes()
					}
					switch o.Tmux.Pane {
					case "%6", "%7":
						return &proto.SessionInfo{Name: "ph-e2e-1"}
					case "%8":
						return &proto.SessionInfo{Name: "ph-other-1"}
					}
					return nil
				}
			})
			owner := dialRequestOrigin(t, h, proto.Origin{Tmux: &proto.TmuxOrigin{Socket: "/tmux/default", Pane: "%6"}})
			p := pendingPreview(t, owner, "http://example.com/")
			r := receiveCard(t, cards)
			ready.Store(true)
			h.a.opts.Policy.InvalidateRoutes()
			for _, tc := range []struct {
				name, socket, pane string
				invalidate         bool
			}{
				{"same_session", "/tmux/default", "%7", false},
				{"other_session", "/tmux/default", "%8", false},
				{"other_socket", "/tmux/other", "%6", false},
				{"unknown_pane", "/tmux/default", "%99", false},
				{"stale_resolution", "/tmux/default", "%7", true},
			} {
				t.Run(tc.name, func(t *testing.T) {
					invalidate.Store(tc.invalidate)
					caller := dialRequestOrigin(t, h, proto.Origin{Tmux: &proto.TmuxOrigin{Socket: tc.socket, Pane: tc.pane}})
					for _, id := range []string{p.RequestID, ""} {
						var got proto.PendingResult
						err := call(t, caller, proto.MethodRequestWait, waitParams(id, 0), &got)
						if tc.name == "same_session" && creation == "verified" {
							if err != nil || !got.Pending || got.RequestID != p.RequestID {
								t.Fatalf("same verified session could not wait: %+v, %v", got, err)
							}
						} else {
							wantCode(t, err, proto.CodeNotFound)
							wantCode(t, call(t, caller, proto.MethodRequestCancel, proto.RequestCancelParams{RequestID: id}, nil), proto.CodeNotFound)
						}
					}
					select {
					case <-r.Closed:
						t.Fatal("request was cancelled by a different origin")
					default:
					}
				})
			}
			r.Decide(Deny)
		})
	}
}
