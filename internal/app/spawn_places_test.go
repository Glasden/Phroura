package app

import (
	"reflect"
	"slices"
	"testing"

	"phroura/internal/chana"
	"phroura/internal/localsettings"
	"phroura/internal/proto"
	"phroura/internal/ui/view"
)

func TestSpawnSubjectAllowedPlaces(t *testing.T) {
	rows := []chana.SpawnRow{
		{CWD: "/repo/sub", Repo: "/repo/.git"},
		{CWD: "/worktree", Repo: "/repo/.git"},
		{CWD: "/scratch"},
		{CWD: "/scratch"},
		{CWD: "/parent", Repo: "/parent/.git", SameRepo: true},
		{CWD: "/allowed", Repo: "/allowed/.git", Allowed: true},
	}
	got := spawnSubject(chana.PendingRequest{Spawn: rows}).Confirm
	want := []view.SpawnPlace{{Repo: "/repo/.git"}, {Dir: "/scratch"}}
	if !slices.Equal(got.Places, want) {
		t.Fatalf("places: %+v", got.Places)
	}
	for i, r := range got.Spawn {
		if r.Outside != (i < 4) {
			t.Errorf("row %d Outside = %v", i, r.Outside)
		}
	}
}

func TestSpawnAlwaysAllowsPlacesOnlyAfterAcceptedDecision(t *testing.T) {
	for _, mode := range []string{"accepted", "rejected", "expired", "no outside rows"} {
		t.Run(mode, func(t *testing.T) {
			h := newHarness(t)
			h.a.o.Host = "devbox"
			c := permissionConnection(t, h)
			r, _ := testPermission(t, h, "rq_places", "ph-app-1")
			r.Method, r.GrantKey = proto.MethodAgentSpawn, ""
			r.Spawn = []chana.SpawnRow{
				{Kind: proto.AgentCodex, Preset: "exec", CWD: "/repo/sub", Repo: "/repo/.git"},
				{Kind: proto.AgentCodex, Preset: "exec", CWD: "/worktree", Repo: "/repo/.git"},
				{Kind: proto.AgentCodex, Preset: "exec", CWD: "/scratch"},
				{Kind: proto.AgentCodex, Preset: "exec", CWD: "/same", SameRepo: true},
				{Kind: proto.AgentCodex, Preset: "exec", CWD: "/allowed", Allowed: true},
			}
			initial := []view.SpawnPlace{{Host: "other", Repo: "/other/.git"}, {Host: "devbox", Repo: "/repo/.git"}}
			h.a.m.Settings.Subagents.Places = slices.Clone(initial)
			if mode == "rejected" {
				r.Decide = func(chana.Decision) bool { return false }
			}
			if mode == "expired" {
				// A click past the card's expiry: Decide takes it, as expired.
				var res chana.Resolution
				r.Decide = func(chana.Decision) bool {
					res = chana.Resolution{Decision: chana.Cancel, Reason: "expired"}
					return true
				}
				r.Resolution = func() chana.Resolution { return res }
			}
			if mode == "no outside rows" {
				for i := range r.Spawn {
					r.Spawn[i].SameRepo = true
				}
			}
			h.a.presentRequest(c, r)
			h.frame()
			h.a.do(view.Action{Kind: view.DoAllowAlways, Request: r.ID})
			want := slices.Clone(initial)
			if mode == "accepted" {
				want = append(want, view.SpawnPlace{Host: "devbox", Dir: "/scratch"})
			}
			if !slices.Equal(h.a.m.Settings.Subagents.Places, want) {
				t.Fatalf("places after click: %+v", h.a.m.Settings.Subagents.Places)
			}
			if (mode == "accepted" || mode == "no outside rows") && r.Resolution().Decision != chana.Allow {
				t.Fatalf("spawn decision was %v", r.Resolution().Decision)
			}
			published := connectionSpawner{app: h.a}.Settings()
			wantPublished := []chana.SpawnPlace{{Repo: "/repo/.git"}}
			if mode == "accepted" {
				wantPublished = append(wantPublished, chana.SpawnPlace{Dir: "/scratch"})
			}
			if !slices.Equal(published.Places, wantPublished) {
				t.Fatalf("published places before another frame: %+v", published.Places)
			}
			published.Places[0].Repo = "/mutated"
			if !slices.Equal(connectionSpawner{app: h.a}.Settings().Places, wantPublished) {
				t.Fatal("Settings exposed its owned places")
			}
			// Shell projects the active App's model on its next frame, as for
			// preferences edited in Settings. Verify this exact save path.
			store := &settingsRecorder{}
			shell := &Shell{app: h.a}
			shell.o.Settings = store
			shell.saveSettings()
			if store.sets != 1 || !slices.Equal(settingsFromDisk(store.value).Subagents.Places, want) {
				t.Fatal("Shell did not save the active model's places")
			}
			if mode == "rejected" {
				r.End(chana.EndReason("expired"))
			}
		})
	}
}

func TestSpawnPlacesSettingsProjectionAndRemoval(t *testing.T) {
	for _, places := range [][]view.SpawnPlace{nil, {}, {{Host: "devbox", Repo: "/r/.git"}, {Host: "other", Dir: "/scratch"}}} {
		s := defaultSettings()
		s.Subagents.Places = places
		v := settingsProjection(s)
		if !reflect.DeepEqual(settingsFromDisk(v).Subagents.Places, places) {
			t.Fatal("settings projection changed places or nil/empty")
		}
		for i, p := range places {
			if v.Subagents.Places[i] != (localsettings.SpawnPlace{Host: p.Host, Repo: p.Repo, Dir: p.Dir}) {
				t.Fatal("projection lost host or path")
			}
		}
	}
	h := newHarness(t)
	h.a.o.Host = "devbox"
	h.a.m.Settings.Subagents.Places = []view.SpawnPlace{{Host: "devbox", Repo: "/r/.git"}, {Host: "other", Dir: "/scratch"}}
	h.a.syncSettings()
	if got := (connectionSpawner{app: h.a}).Settings().Places; !slices.Equal(got, []chana.SpawnPlace{{Repo: "/r/.git"}}) {
		t.Fatalf("host filter: %+v", got)
	}
	h.a.m.Settings.Subagents.Places = nil
	h.a.syncSettings()
	if len((connectionSpawner{app: h.a}).Settings().Places) != 0 {
		t.Fatal("removed places remained published")
	}
}
