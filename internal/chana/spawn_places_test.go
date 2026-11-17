package chana

import (
	"strings"
	"testing"

	"phroura/internal/proto"
)

func TestSpawnAllowedPlaceFloors(t *testing.T) {
	for _, tc := range []struct {
		name   string
		preset Level
		method Level
		recent bool
		route  bool
		want   Level
	}{
		{"allowed", Auto, Auto, false, true, Auto},
		{"preset confirm", Confirm, Auto, false, true, Confirm},
		{"recent input", Auto, Auto, true, true, Confirm},
		{"method disabled", Auto, Disabled, false, true, Disabled},
		{"preset disabled", Disabled, Auto, false, true, Disabled},
		{"route invalid", Auto, Auto, false, false, Confirm},
	} {
		t.Run(tc.name, func(t *testing.T) {
			row := SpawnRow{Allowed: true, Level: tc.preset, RecentInput: tc.recent}
			if got := EffectiveLevel(proto.MethodAgentSpawn, Situation{Spawn: []SpawnRow{row}, SpawnRouteValid: tc.route}, tc.method); got != tc.want {
				t.Fatalf("got %s, want %s", got, tc.want)
			}
		})
	}
}

func TestSpawnPlaceExactMatch(t *testing.T) {
	for _, tc := range []struct {
		row   SpawnRow
		place SpawnPlace
		want  bool
	}{
		{SpawnRow{Repo: "/r/.git", CWD: "/r/sub"}, SpawnPlace{Repo: "/r/.git"}, true},
		{SpawnRow{Repo: "/r/.git", CWD: "/r/sub"}, SpawnPlace{Dir: "/r/sub"}, true},
		{SpawnRow{Repo: "/r/.git", CWD: "/r/sub"}, SpawnPlace{Dir: "/r"}, false},
		{SpawnRow{}, SpawnPlace{}, false},
		{SpawnRow{CWD: "/scratch"}, SpawnPlace{}, false},
		{SpawnRow{Repo: "/r/.git/other"}, SpawnPlace{Repo: "/r/.git"}, false},
		{SpawnRow{CWD: "/scratch"}, SpawnPlace{Dir: "/scratch"}, true},
		{SpawnRow{CWD: "/scratch/sub"}, SpawnPlace{Dir: "/scratch"}, false},
		{SpawnRow{CWD: "/scratch"}, SpawnPlace{Repo: "/scratch"}, false},
	} {
		if got := spawnPlaceAllowed(tc.row, []SpawnPlace{tc.place}); got != tc.want {
			t.Errorf("row %+v place %+v: %v", tc.row, tc.place, got)
		}
	}
}

func TestSpawnAllowedPlacesAndRemovalBeforeLaunch(t *testing.T) {
	for _, mode := range []string{"repo", "dir", "dir in a repository", "missing", "dir is no prefix", "removed", "card approved despite removal"} {
		t.Run(mode, func(t *testing.T) {
			wantsCard := mode == "missing" || mode == "dir is no prefix" || mode == "card approved despite removal"
			h, cards, f := spawnHarness(t, func(a *Channel, f *fakeSpawner) {
				a.opts.Policy.SetLevel(proto.MethodAgentSpawn, Auto)
				f.settings.Places = []SpawnPlace{{Repo: "/repo/.git"}}
				if mode == "dir" || mode == "dir in a repository" {
					f.settings.Places = []SpawnPlace{{Dir: "/srv/work"}}
				}
				if mode == "dir is no prefix" {
					f.settings.Places = []SpawnPlace{{Dir: "/srv"}}
				}
				if mode == "missing" {
					f.settings.Places = nil
				}
				if mode == "card approved despite removal" {
					f.presets[0].Level = Confirm
				}
				f.check = func(proto.AgentCheckCwdParams) (proto.AgentCheckCwdResult, error) {
					repo := "/repo/.git"
					if mode == "dir" {
						repo = ""
					}
					return proto.AgentCheckCwdResult{CWD: "/srv/work", Repo: repo}, nil
				}
				if mode == "removed" || mode == "card approved despite removal" {
					f.onSettings = func(n int, s *SpawnSettings) {
						if n >= 2 {
							s.Places = nil
						}
					}
				}
			})
			c := h.helloed(t)
			if wantsCard {
				var pending proto.PendingResult
				if err := call(t, c, proto.MethodAgentSpawn, spawnParams(1), &pending); err != nil {
					t.Fatal(err)
				}
				r := receiveCard(t, cards)
				if len(f.launches()) != 0 || r.Spawn[0].Allowed != (mode == "card approved despite removal") || r.Spawn[0].Repo != "/repo/.git" {
					t.Fatal("outside repository launched or lost its identity")
				}
				if !r.Decide(Allow) {
					t.Fatal("decision rejected")
				}
				waitSpawn(t, c, r.ID)
			} else if mode == "removed" {
				err := call(t, c, proto.MethodAgentSpawn, spawnParams(1), nil)
				e := wantCode(t, err, proto.CodePolicyDenied)
				if !strings.Contains(e.Message, "the permission level changed; ask again") || len(cards) != 0 || len(f.launches()) != 0 {
					t.Fatal("removed place still launched or got a replacement card")
				}
				return
			} else {
				var result proto.AgentSpawnResult
				if err := call(t, c, proto.MethodAgentSpawn, spawnParams(1), &result); err != nil {
					t.Fatal(err)
				}
				if len(cards) != 0 {
					t.Fatal("allowed place got a card")
				}
			}
			if len(f.launches()) != 1 {
				t.Fatal("request did not launch")
			}
		})
	}
}

func TestSpawnRejectsInvalidCheckedRepo(t *testing.T) {
	for i, repo := range []string{"relative", "/bad\x00repo", "/" + testToken} {
		t.Run([]string{"relative", "NUL", "protected data"}[i], func(t *testing.T) {
			h, cards, f := spawnHarness(t, func(_ *Channel, f *fakeSpawner) {
				f.check = func(proto.AgentCheckCwdParams) (proto.AgentCheckCwdResult, error) {
					return proto.AgentCheckCwdResult{CWD: "/srv/work", Repo: repo}, nil
				}
			})
			code := proto.CodeNotReady
			if strings.Contains(repo, testToken) {
				code = proto.CodeInvalidParams
			}
			wantCode(t, call(t, h.helloed(t), proto.MethodAgentSpawn, spawnParams(1), nil), code)
			if len(cards) != 0 || len(f.launches()) != 0 {
				t.Fatal("invalid repo reached card or launch")
			}
		})
	}
}
