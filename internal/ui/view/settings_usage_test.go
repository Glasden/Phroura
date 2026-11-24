package view

import (
	"slices"
	"testing"
	"time"

	"phroura/internal/ui/locales"
)

// usagePageSample is the usage group as on the developer's server: two
// Claude Code accounts, one near its 5 hours; Codex's two folders found one
// account with credits; agy's two groups, its 5 hours untouched.
func usagePageSample(now time.Time) UsagePage {
	week := 7 * 24 * time.Hour
	five := 5 * time.Hour
	return UsagePage{Sections: []UsageSection{
		{Agent: "claude", Source: UsageFromStatusline, Accounts: []AgentUsage{
			{Agent: "claude", Homes: []string{"~/.claude"}, At: now.Add(-20 * time.Second), Limits: []UsageLimit{
				{Window: five, Used: 86, ResetsAt: now.Add(72 * time.Minute)},
				{Window: week, Used: 41, ResetsAt: now.Add(4*24*time.Hour + 13*time.Hour + 14*time.Minute)},
			}},
			{Agent: "claude", Homes: []string{"~/.claude-profiles/work"}, At: now.Add(-3 * time.Hour), Limits: []UsageLimit{
				{Window: five, Used: 30, ResetsAt: now.Add(-time.Hour)},
				{Window: week, Used: 100, ResetsAt: now.Add(26 * time.Hour)},
			}},
		}},
		{Agent: "codex", Source: UsageFromRecords, Accounts: []AgentUsage{
			{Agent: "codex", Homes: []string{"~/.codex", "~/.codex-sub"}, At: now.Add(-3 * time.Minute), Limits: []UsageLimit{
				{Window: week, Used: 12.4, ResetsAt: now.Add(3*24*time.Hour + 20*time.Hour)},
			}, Credits: &UsageCredits{Balance: 9591.35}},
		}},
		{Agent: "agy", Source: UsageFromProbe, Statusline: true, Accounts: []AgentUsage{
			{Agent: "agy", Homes: []string{"~/.gemini"}, At: now.Add(-40 * time.Second),
				Groups: []UsageGroup{
					{Name: "Gemini Models", Limits: []UsageLimit{
						{Window: five, Used: 0, ResetsAt: now.Add(five)},
						{Window: week, Used: 8.1253, ResetsAt: now.Add(5*24*time.Hour + 23*time.Hour)},
					}},
					{Name: "Claude and GPT models", Limits: []UsageLimit{
						{Window: five, Used: 0, ResetsAt: now.Add(five)},
						{Window: week, Used: 0, ResetsAt: now.Add(week)},
					}},
				}, Credits: &UsageCredits{}},
		}},
	}}
}

func usageGroupModel(t testing.TB, l lang, now time.Time) *Model {
	m := settingsGroupModel(t, l, now, setUsage)
	m.Settings.StatusUsage = true
	m.UsagePage = usagePageSample(now)
	m.UsagePage.Sections[2].Accounts[0].Limits = m.UsagePage.Sections[2].Accounts[0].Groups[0].Limits
	return m
}

var usageScreens = []screen{
	{name: "settings-usage", w: 1440, h: 1400,
		model: usageGroupModel,
		want: func(tx locales.Messages) []string {
			return []string{tx.SettingsUsage(), tx.SettingsStatusUsage(), "Claude Code", "Codex", AgentInfoOf("agy").Name,
				tx.UsagePageFromStatusline(), tx.UsagePageFromRecords(), tx.UsagePageFromProbeStatusline(AgentInfoOf("agy").Name), tx.UsagePageRefresh(),
				"~/.claude-profiles/work", "~/.codex", "~/.codex-sub", "Gemini Models", "Claude and GPT models",
				tx.UsageCredits(), "9,591.35", "86%", "100%", tx.UsagePageUnused(), tx.UsagePageReset()}
		}},
	// Nothing to show yet: Claude Code's status line item off, no Codex
	// reply on the server, agy asked as the page opened.
	{name: "settings-usage-empty", w: 1440, h: 900,
		model: func(t testing.TB, l lang, now time.Time) *Model {
			m := settingsGroupModel(t, l, now, setUsage)
			m.UsagePage = UsagePage{Sections: []UsageSection{
				{Agent: "claude", Source: UsageFromStatusline},
				{Agent: "codex", Source: UsageFromRecords},
				{Agent: "agy", Source: UsageFromProbe, Statusline: true, Asking: true},
			}}
			return m
		},
		want: func(tx locales.Messages) []string {
			return []string{tx.UsagePageNoStatusline("Claude Code"), tx.UsagePageEnableStatusline(),
				tx.UsagePageNoRecords("Codex"), tx.UsagePageAsking(AgentInfoOf("agy").Name)}
		}},
}

func TestUsageAmount(t *testing.T) {
	for v, want := range map[float64]string{0: "0", 7: "7", 1234: "1,234", 9591.35: "9,591.35", 1234567.891: "1,234,567.89", .5: "0.5", 999.999: "1,000"} {
		if got := usageAmount(v); got != want {
			t.Errorf("amount of %v: %q, want %q", v, got, want)
		}
	}
}

func TestUsagePageDetail(t *testing.T) {
	tx := locales.In("en")
	now := time.Date(2026, 11, 12, 13, 46, 0, 0, time.UTC)
	for _, tc := range []struct {
		name string
		l    UsageLimit
		want string
	}{
		{"unused", UsageLimit{Window: 5 * time.Hour, ResetsAt: now.Add(5 * time.Hour)}, tx.UsagePageUnused()},
		{"reset", UsageLimit{Window: 5 * time.Hour, Used: 40, ResetsAt: now.Add(-time.Minute)}, tx.UsagePageReset()},
		{"spent", UsageLimit{Window: 5 * time.Hour, Used: 100, ResetsAt: now.Add(72 * time.Minute)},
			tx.UsagePageSpent(usageWhen("en", now.Add(72*time.Minute), now), usageLeft(tx, 72*time.Minute))},
		{"behind", UsageLimit{Window: 5 * time.Hour, Used: 10, ResetsAt: now.Add(4 * time.Hour)},
			tx.UsagePageResets(usageWhen("en", now.Add(4*time.Hour), now), usageLeft(tx, 4*time.Hour)) + " · " + tx.UsageTipBehind(20, 10)},
	} {
		if got := usageDetail(tx, "en", tc.l, usageOf(tc.l, now), now); got != tc.want {
			t.Errorf("%s: %q, want %q", tc.name, got, tc.want)
		}
	}
}

// Refresh asks agy again; "Turn it on" goes to Claude Code's tab where its
// status line item is; the status bar's segment opens the page (§9.21).
func TestUsagePageButtons(t *testing.T) {
	tx := locales.In("en")
	got := &[]Action{}
	tt, m, _ := run(t, func(now time.Time) *Model {
		m := usageGroupModel(t, "en", now)
		m.Do = func(a Action) { *got = append(*got, a) }
		return m
	})
	tt.Frame()
	if err := tt.Click(tx.UsagePageRefresh()); err != nil {
		t.Fatal(err)
	}
	tt.Frame()
	if !slices.Contains(*got, Action{Kind: DoUsageProbe, Agent: "agy"}) {
		t.Fatalf("did %v", *got)
	}

	m.UsagePage.Sections[0].Accounts = nil
	tt.Frame()
	if err := tt.Click(tx.UsagePageEnableStatusline()); err != nil {
		t.Fatal(err)
	}
	tt.Frame()
	if m.Settings.Group != setAgents || m.Settings.AgentOpen != "claude" || m.UsagePageOpen() {
		t.Fatalf("group %d, agent %q", m.Settings.Group, m.Settings.AgentOpen)
	}

	tt, m, _ = run(t, func(now time.Time) *Model {
		m := mainModel(t, "en", now, false)
		m.Usage = usageSample(now)
		return m
	})
	tt.Frame()
	if err := tt.Click(tx.UsageOpenPage("Codex")); err != nil {
		t.Fatal(err)
	}
	tt.Frame()
	if !m.UsagePageOpen() {
		t.Fatalf("page %v, group %d", m.Page, m.Settings.Group)
	}
}
