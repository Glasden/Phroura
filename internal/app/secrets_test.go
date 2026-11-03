package app

import (
	"context"
	"fmt"
	"reflect"
	"strings"
	"testing"
	"time"

	"phroura/internal/proto"
	"phroura/internal/ui/view"
)

func TestSecretsAutomaticListAndDelete(t *testing.T) {
	created := "2026-11-01T12:00:00Z"
	expires := "2026-11-02T12:00:00Z"
	f := &fakeServe{secrets: []proto.SecretMetadata{
		{Scope: "z", Name: "METADATA_NAME", Why: "private-why", CreatedAt: created, ExpiresAt: expires},
		{Scope: "a", Name: "B", CreatedAt: "invalid", ExpiresAt: expires},
		{Scope: "a", Name: "A", CreatedAt: created, ExpiresAt: "invalid"},
	}}
	a, p := serveApp(t, f)
	var logs strings.Builder
	a.o.Logf = func(format string, args ...any) { fmt.Fprintf(&logs, format, args...) }
	until(t, p.drain, func() bool { return a.m.Settings.Secrets.State == view.SecretsReady })
	list := a.m.Settings.Secrets.List
	if len(list) != 3 || list[0].Name != "A" || list[1].Name != "B" || list[2].Scope != "z" || list[2].Why != "private-why" || list[2].Created.Format(time.RFC3339) != created || list[2].Expires.Format(time.RFC3339) != expires || !list[0].Expires.IsZero() || !list[1].Created.IsZero() {
		t.Fatal("metadata was not sorted or parsed independently")
	}
	a.m.Settings.Secrets.Deleting = "z/METADATA_NAME"
	a.do(view.Action{Kind: view.DoSecretDelete, Session: "z", Name: "METADATA_NAME"})
	until(t, p.drain, func() bool {
		return a.m.Settings.Secrets.State == view.SecretsReady && len(a.m.Settings.Secrets.List) == 2
	})
	if a.m.Settings.Secrets.Deleting != "" {
		t.Fatal("delete marker not cleared")
	}
	f.mu.Lock()
	deleted := append([]proto.SecretDeleteParams(nil), f.secretDeletes...)
	f.secretDeleteFail = true
	lists := f.secretLists
	f.mu.Unlock()
	if !reflect.DeepEqual(deleted, []proto.SecretDeleteParams{{Scope: "z", Name: "METADATA_NAME"}}) {
		t.Fatal("delete parameters differ")
	}
	a.m.Settings.Secrets.Deleting = "a/A"
	a.do(view.Action{Kind: view.DoSecretDelete, Session: "a", Name: "A"})
	until(t, p.drain, func() bool {
		f.mu.Lock()
		defer f.mu.Unlock()
		return f.secretLists > lists && a.m.Settings.Secrets.State == view.SecretsReady && a.m.Settings.Secrets.Deleting == ""
	})
	if len(a.m.Settings.Secrets.List) != 2 {
		t.Fatal("failed delete removed metadata")
	}
	f.mu.Lock()
	f.secretListFail = true
	f.mu.Unlock()
	a.do(view.Action{Kind: view.DoSecretsLoad})
	until(t, p.drain, func() bool { return a.m.Settings.Secrets.State == view.SecretsFailed })
	if strings.Contains(logs.String(), "METADATA_NAME") || strings.Contains(logs.String(), "private-why") || len(p.notifications) != 0 {
		t.Fatal("metadata or error text leaked into logs or notifications")
	}
	a.disconnect()
	if !reflect.DeepEqual(a.m.Settings.Secrets, view.Secrets{State: view.SecretsIdle}) {
		t.Fatal("disconnect retained secret metadata")
	}
}

func TestSecretsWorkerAndLateResult(t *testing.T) {
	f := &fakeServe{secrets: []proto.SecretMetadata{{Scope: "a", Name: "old"}}}
	a, p := serveApp(t, f)
	until(t, p.drain, func() bool { return a.m.Settings.Secrets.State == view.SecretsReady })
	gate := make(chan struct{})
	defer close(gate)
	f.mu.Lock()
	f.secretGate = gate
	calls := f.secretLists
	f.mu.Unlock()
	a.do(view.Action{Kind: view.DoSecretsLoad})
	until(t, func() {}, func() bool { f.mu.Lock(); defer f.mu.Unlock(); return f.secretLists > calls })
	if a.m.Settings.Secrets.State != view.SecretsLoading {
		t.Fatal("list blocked UI or changed it outside Post")
	}
	// Retire while the list is still waiting; its eventual Post must be discarded.
	a.disconnect()
	ctx, cancel := context.WithCancel(a.ctx)
	defer cancel()
	a.current = &connection{ctx: ctx, cancel: cancel}
	a.workers.Wait()
	p.drain()
	if !reflect.DeepEqual(a.m.Settings.Secrets, view.Secrets{State: view.SecretsIdle}) {
		t.Fatal("retired list replaced idle state")
	}
}

func TestSecretsWithoutChannelAndHostReplacement(t *testing.T) {
	s, _ := testShell(t, shellOptions(t))
	for _, action := range []view.ActionKind{view.DoSecretsLoad, view.DoSecretDelete} {
		s.do(view.Action{Kind: action, Session: "a", Name: "A"})
		if s.Model().Settings.Secrets.State != view.SecretsFailed || s.Model().Settings.Secrets.Deleting != "" {
			t.Fatal("idle secrets action did not fail")
		}
	}
	s.Model().Settings.Secrets = view.Secrets{State: view.SecretsReady, List: []view.SavedSecret{{Name: "old"}}, Deleting: "a/A"}
	s.Model().Settings.Grants = []view.Grant{{Session: "a", Method: "file.open", Key: "old"}}
	s.Connect("next")
	if !reflect.DeepEqual(s.Model().Settings.Secrets, view.Secrets{State: view.SecretsIdle}) || len(s.Model().Settings.Grants) != 0 {
		t.Fatal("host replacement retained private metadata or grants")
	}
	s.app.do(view.Action{Kind: view.DoSecretsLoad})
	if s.Model().Settings.Secrets.State != view.SecretsFailed {
		t.Fatal("app without serve did not fail")
	}
}
