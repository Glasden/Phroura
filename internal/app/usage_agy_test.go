package app

import (
	"testing"

	"phroura/internal/proto"
)

// TestUsageAgyStatusline: agy's status line keeps its limits too (ADR-0090 §4):
// the status bar shows them after Claude's and Codex's; the usage page shows
// them until asking agy answers for that folder, and says so in its heading.
func TestUsageAgyStatusline(t *testing.T) {
	told := proto.AgentUsage{Agent: proto.AgentAgy, Home: "/home/u/.gemini", At: "2026-11-24T09:00:00Z",
		Limits: []proto.UsageLimit{{Window: proto.UsageFiveHours, Used: 20, ResetsAt: "2026-11-24T12:00:00Z"}, {Window: proto.UsageSevenDays, Used: 8, ResetsAt: "2026-11-28T10:14:39Z"}}}
	entries := map[usageKey]proto.AgentUsage{}
	for _, u := range usageEntries() {
		entries[usageKey{u.Agent, u.Home}] = u
	}
	entries[usageKey{told.Agent, told.Home}] = told
	shown := usageView(entries, usageKey{}, "/home/u")
	if len(shown) != 3 || shown[2].Agent != proto.AgentAgy || len(shown[2].Limits) != 2 || shown[2].Limits[0].Used != 20 {
		t.Fatalf("status bar %+v", shown)
	}
	agyOf := func(probes map[string]*usageProbe) (sec struct {
		statusline bool
		accounts   int
		used       float64
	}) {
		for _, s := range usagePage(entries, probes, "/home/u", true).Sections {
			if s.Agent == proto.AgentAgy {
				sec.statusline, sec.accounts = s.Statusline, len(s.Accounts)
				if len(s.Accounts) > 0 {
					sec.used = s.Accounts[0].Limits[0].Used
				}
			}
		}
		return sec
	}
	if got := agyOf(nil); !got.statusline || got.accounts != 1 || got.used != 20 {
		t.Fatalf("before asking %+v", got)
	}
	if got := agyOf(map[string]*usageProbe{proto.AgentAgy: {usage: usageAgy()}}); got.accounts != 1 || got.used == 20 {
		t.Fatalf("once asked %+v", got)
	}
}
