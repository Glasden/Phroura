package view

import (
	"testing"
	"time"

	"phroura/internal/proto"
	"phroura/internal/ui/locales"
)

// coordinatorMainModel is the main window with a coordinator session (ADR-0130) in
// the left column, the new-session popover open on the tab bar's + with the
// coordinator card after Claude Code's.
func coordinatorMainModel(t testing.TB, l lang, now time.Time) *Model {
	m := mainModel(t, l, now, false)
	m.Host.State = ConnConnected
	m.CoordinatorSynced = true
	m.SessionRoles = map[string]string{m.Groups[0].Sessions[0].Name: proto.RoleCoordinator}
	m.forms.newOpen[newFromTabBar] = true
	m.forms.form.dir = m.Groups[0].Dir
	return m
}

// coordinatorSettingsModel is the Sub-agents group with the coordinator's text, the
// default, in its section.
func coordinatorSettingsModel(t testing.TB, l lang, now time.Time) *Model {
	m := subagentsModel(t, l, now)
	m.Settings.CoordinatorSystem, m.Settings.CoordinatorDefault = proto.DefaultCoordinatorSystem, true
	return m
}

var coordinatorScreens = []screen{
	// ADR-0130: the coordinator card after Claude Code's, the coordinator
	// session's mark in its row.
	{name: "main-new-coordinator", w: 1440, h: 900, model: coordinatorMainModel,
		want: func(tx locales.Messages) []string {
			return []string{tx.SidebarNewSession(), tx.NewSessionCoordinator()}
		}},
	// The Sub-agents group with the coordinator's text at its end.
	{name: "settings-subagents-coordinator", w: 1440, h: 1500, model: coordinatorSettingsModel,
		want: func(tx locales.Messages) []string {
			return []string{tx.SettingsCoordinator(), tx.SettingsCoordinatorScope(), tx.SettingsCoordinatorIsDefault(), tx.SettingsCoordinatorSave()}
		}},
}
