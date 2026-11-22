package app

import (
	"context"
	"fmt"
	"testing"
	"testing/synctest"
	"time"

	"phroura/internal/chana"
	"phroura/internal/proto"
	"phroura/internal/ui/view"
)

func TestSpawnPresetPublicationRetriesLatestSettings(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		h := &harness{p: &fakePlatform{}}
		h.a = New(Options{Host: "it", Platform: h.p})
		t.Cleanup(func() { h.a.Shutdown(); h.a.Teardown(time.Second); h.p.drain() })
		c := permissionConnection(t, h)
		h.a.connections = []*connection{c}
		attempts := make(chan proto.PresetsSetParams, 1)
		replies := make(chan error, 1)
		f := &fakeServe{snapshot: appSpawnSnapshot(), extra: func(ctx context.Context, req *proto.Request) (any, error) {
			if req.Method != proto.MethodPresetsSet {
				return nil, proto.Errorf(proto.CodeMethodNotFound, "unknown method")
			}
			var p proto.PresetsSetParams
			if err := req.Decode(&p); err != nil {
				return nil, err
			}
			attempts <- p
			select {
			case err := <-replies:
				return proto.PresetsSetResult{Changed: err == nil}, err
			case <-ctx.Done():
				return nil, ctx.Err()
			}
		}}
		h.a.o.ServeDial = f.dial
		h.a.m.ServerCard = &view.ServerCard{}
		h.a.startServe(c, "/helper")
		readyFileServe(t, h.p, c)
		h.a.m.ServerCard = nil
		readAttempt := func() proto.PresetsSetParams {
			t.Helper()
			synctest.Wait()
			select {
			case p := <-attempts:
				return p
			default:
				t.Fatal("expected a presets.set attempt")
				return proto.PresetsSetParams{}
			}
		}
		reply := func(err error) {
			replies <- err
			synctest.Wait()
			h.p.drain()
			synctest.Wait()
		}
		awaitRetry := func(delay time.Duration) proto.PresetsSetParams {
			t.Helper()
			time.Sleep(delay - time.Millisecond)
			synctest.Wait()
			h.p.drain()
			synctest.Wait()
			if len(attempts) != 0 {
				t.Fatalf("retried before %v", delay)
			}
			time.Sleep(time.Millisecond)
			synctest.Wait()
			h.p.drain()
			return readAttempt()
		}

		h.a.permissions.SetLevel(proto.MethodAgentSpawn, chana.Auto)
		h.a.syncPublishedPresets()
		if p := readAttempt(); p.Off || p.Disabled || findPublishedPreset(p, proto.AgentCodex, "default").Level != "auto" {
			t.Fatal("expected an initially published auto preset")
		}
		reply(nil)
		h.a.permissions.SetLevel(proto.MethodAgentSpawn, chana.Disabled)
		h.a.syncPublishedPresets()
		if p := readAttempt(); !p.Disabled || len(p.Presets) != 0 {
			t.Fatal("expected the desktop's stricter permission")
		}
		failure := proto.Errorf(proto.CodeInternalError, "write failed")
		reply(failure)
		if c.presetsSent != nil {
			t.Fatal("failed write remained cached")
		}
		// A settings edit during backoff must be included in the retry.
		h.a.m.Settings.Subagents.Off = true
		h.a.syncSpawnSettings()
		h.a.syncPublishedPresets()
		delays := []time.Duration{2, 4, 8, 16, 32, 60, 60}
		for i, seconds := range delays {
			p := awaitRetry(seconds * time.Second)
			if !p.Off || !p.Disabled || len(p.Presets) != 0 {
				t.Fatalf("retry used outdated permissions: %+v", p)
			}
			if i == len(delays)-1 {
				reply(nil)
			} else {
				reply(failure)
			}
		}
		if c.presetsBusy || c.presetsSent == nil {
			t.Fatal("successful retry did not settle publication")
		}

		h.a.permissions.SetLevel(proto.MethodAgentPresets, chana.Disabled)
		h.a.syncPublishedPresets()
		if p := readAttempt(); !p.ListDisabled {
			t.Fatal("stricter listing permission was not published")
		}
		reply(failure)
		if p := awaitRetry(2 * time.Second); !p.ListDisabled {
			t.Fatal("retry lost the listing permission")
		}
		reply(failure)
		c.cancel()
		time.Sleep(time.Minute)
		synctest.Wait()
		h.p.drain()
		if len(attempts) != 0 {
			t.Fatal("publication retried after the connection ended")
		}
	})
}

func TestInvalidPresetsArePublishedAsDisabled(t *testing.T) {
	p := proto.PresetsSetParams{Presets: []proto.PublishedPreset{}}
	for i := range 65 {
		p.Presets = append(p.Presets, proto.PublishedPreset{Kind: proto.AgentCodex, Name: fmt.Sprintf("p%d", i), Mode: proto.SpawnModeTUI, Level: "auto", Command: "codex"})
	}
	got, valid := publishable(p)
	if valid || !got.Disabled || !got.ListDisabled || len(got.Presets) != 0 || got.Validate() != nil {
		t.Fatalf("invalid settings published as %+v (valid=%v)", got, valid)
	}
	p.Presets = p.Presets[:1]
	if got, valid := publishable(p); !valid || len(got.Presets) != 1 || got.Disabled {
		t.Fatalf("valid settings changed: %+v", got)
	}
}
