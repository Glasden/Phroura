package chana

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net"
	"reflect"
	"strconv"
	"strings"
	"testing"
	"time"

	"glaterm/internal/proto"
)

func TestSessionResolver(t *testing.T) {
	for _, mode := range []string{"resolved", "nil function", "nil result"} {
		t.Run(mode, func(t *testing.T) {
			var got []proto.Origin
			tab := "t_4"
			want := &proto.SessionInfo{Name: "gt-resolved-2", Tab: &tab, Visible: true}
			h := newHarness(t, nil, func(a *Channel) {
				a.opts.Session = nil
				if mode != "nil function" {
					a.opts.Session = func(o proto.Origin) *proto.SessionInfo {
						got = append(got, o)
						if mode == "resolved" {
							return want
						}
						return nil
					}
				}
			})
			c := h.dial(t)
			origin := proto.Origin{PID: 99, CWD: "/home/project", Via: proto.ViaCLI}
			var result proto.HelloResult
			if err := call(t, c, proto.MethodHello, proto.HelloParams{Protocol: proto.Version, Token: testToken, Origin: origin}, &result); err != nil {
				t.Fatal(err)
			}
			if mode == "nil function" {
				if len(got) != 0 {
					t.Fatal("nil resolver called")
				}
			} else if !reflect.DeepEqual(got, []proto.Origin{origin}) {
				t.Fatalf("resolver origins = %+v", got)
			}
			if mode != "resolved" {
				want = nil
			}
			if !reflect.DeepEqual(result.Session, want) {
				t.Fatalf("hello session = %+v; want %+v", result.Session, want)
			}
			if err := call(t, c, proto.MethodPing, nil, nil); err != nil {
				t.Fatal(err)
			}
			events, _ := h.rec.snapshot()
			for _, e := range events {
				if !reflect.DeepEqual(e.Session, want) {
					t.Errorf("%s session = %+v; want %+v", e.Method, e.Session, want)
				}
			}
		})
	}
}

func TestPreviewIdentityAndEvents(t *testing.T) {
	host := hostFunc(func(context.Context, string, string) ([]string, error) { return nil, nil })
	h := newHarness(t, host, nil)
	srv := pageServer(t)
	port := freePort(t)
	h.d.route(net.JoinHostPort("127.0.0.1", strconv.Itoa(port)), srv.Listener.Addr().String())
	c := h.helloed(t)
	u := fmt.Sprintf("http://user:password@LOCALHOST:%d/a%%20b?token=query-secret#fragment-secret", port)
	result, err := preview(t, c, proto.PreviewOpenParams{URL: u, Title: "Untrusted\nTitle"})
	if err != nil {
		t.Fatal(err)
	}
	host.mu.Lock()
	p := host.previews[0]
	host.mu.Unlock()
	events, _ := h.rec.snapshot()
	event := events[len(events)-1]
	if event.Preview == nil {
		t.Fatal("missing PreviewEvent")
	}
	if result.PreviewID == "" || p.ID != result.PreviewID || event.Preview.ID != result.PreviewID {
		t.Fatal("preview IDs differ")
	}
	agentURL := strings.ReplaceAll(u, "user:password@", "")
	if p.AgentURL != agentURL || event.Preview.URL != agentURL || p.URL != result.LocalURL || p.Title != "Untrusted\nTitle" || event.Preview.Title != p.Title {
		t.Fatalf("preview params differ: %+v, %+v", p, event.Preview)
	}
	if p.Remote != port || p.Local != result.Tunnel.LocalPort || p.TunnelID != result.Tunnel.ID || p.Origin.PID != 4242 || !reflect.DeepEqual(p.Session, event.Session) {
		t.Fatalf("resolved preview = %+v", p)
	}
	for _, secret := range []string{"user", "password", "query-secret", "fragment-secret", "?", "#"} {
		if strings.Contains(event.Summary, secret) {
			t.Errorf("summary contains %q", secret)
		}
	}

	for _, tc := range []struct {
		url    string
		code   int
		parsed bool
	}{
		{"http://%zz", proto.CodeInvalidParams, false},
		{"ftp://localhost/a?secret=x#y", proto.CodeInvalidParams, true},
		{"http://example.com/?secret=x#y", proto.CodeNotReady, true},
		{"http://localhost:99999/", proto.CodeInvalidParams, true},
	} {
		_, err := preview(t, c, proto.PreviewOpenParams{URL: tc.url, Title: "failed title"})
		wantCode(t, err, tc.code)
		events, _ := h.rec.snapshot()
		e := events[len(events)-1]
		if e.Preview == nil || e.Preview.ID != "" || e.Preview.Title != "failed title" || (e.Preview.URL != "") != tc.parsed {
			t.Fatalf("failed preview event = %+v", e.Preview)
		}
	}
	// Decoding failures are the only preview.open events without PreviewEvent.
	if err := call(t, c, proto.MethodPreviewOpen, map[string]any{"url": true}, nil); err == nil {
		t.Fatal("bad params accepted")
	}
	events, _ = h.rec.snapshot()
	if events[len(events)-1].Preview != nil {
		t.Fatal("undecoded params have a PreviewEvent")
	}

	host.setShow(func(context.Context, string, string) ([]string, error) { return nil, errors.New("load failed") })
	_, err = preview(t, c, proto.PreviewOpenParams{URL: fmt.Sprintf("http://localhost:%d/", port)})
	wantCode(t, err, proto.CodeLoadFailed)
	events, _ = h.rec.snapshot()
	e := events[len(events)-1]
	host.mu.Lock()
	last := host.previews[len(host.previews)-1]
	host.mu.Unlock()
	if e.Preview == nil || e.Preview.ID == "" || e.Preview.ID != last.ID {
		t.Fatal("failed ShowPreview lost its ID")
	}
}

type tunnelsFunc func(context.Context, string, int, time.Duration) (proto.TunnelInfo, []string, error)

func (f tunnelsFunc) Ensure(ctx context.Context, host string, port int, wait time.Duration) (proto.TunnelInfo, []string, error) {
	return f(ctx, host, port, wait)
}

func TestConnectionCloseCancelsPortWait(t *testing.T) {
	for _, closeChannel := range []bool{false, true} {
		t.Run(fmt.Sprint(closeChannel), func(t *testing.T) {
			h := newHarness(t, &fakeHost{}, nil)
			entered, exited := make(chan struct{}), make(chan struct{})
			h.a.opts.Tunnels = tunnelsFunc(func(ctx context.Context, host string, port int, wait time.Duration) (proto.TunnelInfo, []string, error) {
				close(entered)
				defer close(exited)
				return h.tunnels.Ensure(ctx, host, port, wait)
			})
			c := h.helloed(t)
			done := make(chan error, 1)
			go func() {
				done <- c.Call(t.Context(), proto.MethodPreviewOpen, proto.PreviewOpenParams{URL: "http://localhost:1/", PortWait: 300}, nil)
			}()
			select {
			case <-entered:
			case <-time.After(time.Second):
				t.Fatal("Ensure was not called")
			}
			if closeChannel {
				closed := make(chan struct{})
				go func() { h.a.Close(); close(closed) }()
				select {
				case <-closed:
				case <-time.After(time.Second):
					t.Fatal("Channel.Close blocked in portWait")
				}
				select {
				case <-exited:
				default:
					t.Fatal("Channel.Close returned before Ensure ended")
				}
			} else {
				c.Close()
			}
			select {
			case <-exited:
			case <-time.After(time.Second):
				t.Fatal("Ensure did not end with its connection")
			}
			select {
			case err := <-done:
				if err == nil {
					t.Error("canceled preview succeeded")
				}
			case <-time.After(time.Second):
				t.Fatal("request did not return")
			}
		})
	}
}

func TestTokenNeverInDiagnostics(t *testing.T) {
	host := hostFunc(func(context.Context, string, string) ([]string, error) {
		return nil, proto.Errorf(proto.CodeLoadFailed, "failed "+testToken).With("detail", map[string]any{"nested": []string{testToken}})
	})
	h := newHarness(t, host, nil)
	checkErr := func(err error) {
		t.Helper()
		if err != nil && strings.Contains(err.Error(), testToken) {
			t.Error("error string contains token")
		}
	}
	// Refused hello, including a token echoed in a field that is logged.
	bad := h.dial(t)
	checkErr(call(t, bad, proto.MethodHello, proto.HelloParams{Protocol: proto.Version, Token: wrongToken, Helper: testToken}, nil))
	c := h.dial(t)
	checkErr(call(t, c, proto.MethodHello, proto.HelloParams{Protocol: proto.Version, Token: testToken, Helper: testToken, Origin: proto.Origin{CWD: testToken, Agent: &proto.AgentOrigin{Kind: proto.AgentClaude, Name: testToken, CWD: testToken}}}, nil))
	srv := pageServer(t)
	port := freePort(t)
	h.d.route(net.JoinHostPort("127.0.0.1", strconv.Itoa(port)), srv.Listener.Addr().String())
	_, err := preview(t, c, proto.PreviewOpenParams{URL: fmt.Sprintf("http://user:%s@localhost:%d/%s?secret=%s#%s", testToken, port, testToken, testToken, testToken), Title: "failed title"})
	checkErr(err)
	wantCode(t, err, proto.CodeInvalidParams)
	// A separate load error still exercises redaction of peer-provided details.
	_, err = preview(t, c, proto.PreviewOpenParams{URL: fmt.Sprintf("http://localhost:%d/", port)})
	checkErr(err)
	wantCode(t, err, proto.CodeLoadFailed)
	checkErr(call(t, c, "unknown."+testToken, nil, nil))
	// Errors that decode params may echo the offending string.
	checkErr(call(t, c, proto.MethodPreviewOpen, map[string]any{"portWait": testToken}, nil))
	h.a.logf("diagnostic %s", testToken)
	h.a.Close()
	events, logs := h.rec.snapshot()
	if len(events) < 5 || len(logs) == 0 {
		t.Fatal("diagnostic paths were not exercised")
	}
	for _, e := range events {
		b, err := json.Marshal(e)
		if err != nil {
			t.Fatal(err)
		}
		if strings.Contains(string(b), testToken) {
			t.Error("serialized Event contains token")
		}
	}
	checkNoSecrets(t, h.rec, testToken, wrongToken)
}
