package view

import (
	"strings"
	"testing"
	"time"

	"phroura/internal/proto"
	"phroura/internal/ui/locales"
	"phroura/internal/ui/uitest"
)

func TestAgyStatuslineSettings(t *testing.T) {
	// Declared by the spec (ADR-0090 §4), not inferred from the setup target.
	if !agentReportsWindow(proto.AgentAgy) || !agentReportsWindow(proto.AgentClaude) || agentReportsWindow(proto.AgentCodex) {
		t.Fatal("window reporting not as the agents declare")
	}
	for _, locale := range []string{"en", "zh-Hans"} {
		t.Run(locale, func(t *testing.T) {
			tx := locales.In(locale)
			var got []Action
			tt, _, _ := run(t, func(now time.Time) *Model {
				m := agentsModel(t, lang(locale), now)
				m.Setup = firstSetup()
				m.Setup.Visible = false
				m.Settings.AgentOpen = proto.AgentAgy
				item := m.Setup.Statusline.Targets[0]
				item.Agent = proto.AgentAgy
				item.Directory = "/home/u/.gemini"
				item.Path = item.Directory + "/antigravity-cli/settings.json"
				spec, _ := proto.LookupAgent(proto.AgentAgy)
				item.Add = []SetupChange{{Op: proto.SetupOpWrap, Line: 1, Pointer: "/statusLine/command", Text: spec.Statusline.Prefix, Suffix: spec.Statusline.Suffix}}
				m.Setup.Statusline.Targets = []SetupTarget{item}
				required := m.Setup.Agent.Targets[0]
				required.Agent, required.Directory, required.Path = proto.AgentAgy, item.Directory, item.Directory+"/config/hooks.json"
				required.Add, required.Remove = nil, nil
				m.Setup.Agent.Targets = append(m.Setup.Agent.Targets, required)
				m.Do = func(a Action) { got = append(got, a) }
				return m
			})
			tt.SetLocale(locale)
			tt.SetSize(1440, 2400)
			tt.Frame()
			if _, ok := tt.Find(tx.SettingsAgyStatuslineTitle()); !ok {
				t.Fatalf("agy title missing: %q", tt.Texts())
			}
			if _, ok := tt.Find(tx.SettingsAgyStatuslineAbout()); !ok {
				t.Fatal("agy explanation missing")
			}
			uitest.Save(t, tt, "agy-statusline-"+locale)
			if err := tt.Click(tx.SetupButtonFor(tx.SetupAgentEnable(), tx.SettingsAgyStatuslineTitle())); err != nil {
				t.Fatal(err)
			}
			tt.Frame()
			if len(got) != 1 || got[0].Kind != DoSetupStatusline || got[0].Agent != proto.AgentAgy {
				t.Fatal("wrong setup action", got)
			}
		})
	}
}

// The empty default has no command of the user's to keep, and a changed
// entry is not Codex's notify line.
func TestAgyStatuslineEmptyPairAndKeep(t *testing.T) {
	tx := locales.In("zh-Hans")
	spec, _ := proto.LookupAgent(proto.AgentAgy)
	tt, _, _ := run(t, func(now time.Time) *Model {
		m := agentsModel(t, lang("zh-Hans"), now)
		m.Setup = firstSetup()
		m.Setup.Visible = false
		m.Settings.AgentOpen = proto.AgentAgy
		item := m.Setup.Statusline.Targets[0]
		item.Agent = proto.AgentAgy
		item.Directory = "/home/u/.gemini"
		item.Path = item.Directory + "/antigravity-cli/settings.json"
		item.Add = []SetupChange{
			{Op: proto.SetupOpWrap, Line: 4, Pointer: "/statusLine/type", Text: "command"},
			{Op: proto.SetupOpWrap, Line: 5, Pointer: "/statusLine/command", Text: spec.Statusline.Command},
		}
		m.Setup.Statusline.Targets = []SetupTarget{item}
		required := m.Setup.Agent.Targets[0]
		required.Agent, required.Directory, required.Path = proto.AgentAgy, item.Directory, item.Directory+"/config/hooks.json"
		required.Add = nil
		required.Remove = []SetupChange{{Op: proto.SetupOpKeep, Line: 2, Lines: 3, Pointer: "/phroura", Reason: proto.SetupKeepModified}}
		m.Setup.Agent.Targets = append(m.Setup.Agent.Targets, required)
		return m
	})
	tt.SetLocale("zh-Hans")
	tt.SetSize(1440, 2400)
	tt.Frame()
	viewChanges(t, tt, tx, tx.SettingsAgentEnable(AgentInfoOf(proto.AgentAgy).Name))
	viewChanges(t, tt, tx, tx.SettingsAgyStatuslineTitle())
	// A file whose undoing only keeps has nothing to unfold.
	if n := strings.Count(strings.Join(tt.Texts(), "\n"), tx.SetupButtonFor(tx.SetupView(), "")); n != 1 {
		t.Errorf("%d View buttons, want the status line's alone", n)
	}
	unfold(t, tt, tx, tx.SettingsAgyStatuslineTitle(), "/home/u/.gemini/antigravity-cli/settings.json")
	texts := strings.Join(tt.Texts(), "\n")
	if strings.Contains(texts, tx.SetupWrapOriginal()) {
		t.Fatal("an empty value drawn as the user's command")
	}
	if !strings.Contains(texts, spec.Statusline.Command) {
		t.Fatalf("the command to write is missing: %q", texts)
	}
	if strings.Contains(texts, tx.SetupKeepModified()) || !strings.Contains(texts, tx.SetupKeepChanged()) {
		t.Fatalf("wrong reason for a changed entry: %q", texts)
	}
	uitest.Save(t, tt, "agy-statusline-empty-zh-Hans")
}
