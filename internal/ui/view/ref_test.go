package view

import (
	"slices"
	"testing"
	"time"

	"github.com/egoist/mygo/ui"

	"phroura/internal/panes"
	"phroura/internal/ui/icons"
	"phroura/internal/ui/locales"
	"phroura/internal/ui/theme"
	"phroura/internal/ui/uitest"
	"phroura/internal/ui/widget"
)

// The reference screens (docs/DESIGN.md §12 level 2, §13): the main window
// in each of the drawer's states, the settings page, the request cards and
// the empty window, in both modes and every language. With PHROURA_SHOTS
// set they are written there; docs/screens holds them as the baseline.

// screen is a reference screen: its model, built on the first frame, when
// the tester's clock is known.
type screen struct {
	name  string
	w, h  int
	model func(t testing.TB, l lang, now time.Time) *Model
	// draw replaces the window, for a sheet of components.
	draw func(c *ui.Context, tok *theme.Tokens, m *Model)
	// want is text the screen must show, in the screen's language.
	want func(tx locales.Messages) []string
	// act does what the screen shows being done, as a drag under way, once it
	// is up. The window of e2e_test.go shows the screen without it.
	act func(tt *ui.Tester)
}

var screens = []screen{
	// A wide screenshot in its tab, small, and over the whole window
	// (§9.11.4), a request waiting behind it.
	{name: "image-tab", w: 1440, h: 900, model: wideImageModel,
		want: func(tx locales.Messages) []string {
			return []string{"dashboard.png", tx.ImageFit(), tx.ImageActual()}
		}},
	{name: "image-zoom", w: 1440, h: 900,
		model: func(t testing.TB, l lang, now time.Time) *Model {
			m := wideImageModel(t, l, now)
			m.Pending = []Request{tunnelRequest(l, now)}
			m.ZoomImage("image-wide")
			return m
		},
		want: func(tx locales.Messages) []string {
			return []string{"dashboard.png", tx.ImageFit(), tx.ImageActual(), tx.ImageCopy(), tx.FileDownload(), tx.ImageZoomHint(), tx.DrawerPending(1)}
		}},
	{name: "main-peek", w: 1440, h: 900,
		model: func(t testing.TB, l lang, now time.Time) *Model { return mainModel(t, l, now, true) },
		want: func(tx locales.Messages) []string {
			return []string{tx.CardConfirmTitle(), tx.CardAllow(), tx.CardLater()}
		}},
	// With the agents' usage in the status bar (§9.21).
	{name: "main-bar", w: 1440, h: 900,
		model: func(t testing.TB, l lang, now time.Time) *Model {
			m := mainModel(t, l, now, false)
			m.Right.Chosen = 1
			m.Usage = usageSample(now)
			return m
		},
		want: func(tx locales.Messages) []string {
			return []string{tx.DiffBase("main"), tx.ActivityAllowed(tx.ConfirmTunnel()), tx.UsageWindowHours(5), "41%", "12%"}
		}},
	// The tunnel panel open from the status bar (§9.11.6, ADR-0094): the
	// user's tunnel, an agent's about to close on another local port, the
	// user's to a host outside loopback, then the ports listening on the
	// server without a tunnel.
	{name: "main-ports", w: 1440, h: 900,
		model: func(t testing.TB, l lang, now time.Time) *Model {
			m := tunnelsModel(t, l, now)
			m.tunnels.open = true
			return m
		},
		want: func(tx locales.Messages) []string {
			return []string{tx.TunnelsTitle(), tx.TunnelSourceAgent(), tx.PortsTitle(), ":24678", "storybook · /home/dev/atlas-web", tx.TunnelNew()}
		}},
	// The same panel with the New tunnel form under the tunnels, saying
	// why the last one failed.
	{name: "main-tunnels", w: 1440, h: 900,
		model: func(t testing.TB, l lang, now time.Time) *Model {
			m := tunnelsModel(t, l, now)
			m.tunnels.open = true
			m.tunnels.form, m.tunnels.host, m.tunnels.port, m.tunnels.tried = true, "localhost", "9000", true
			m.TunnelForm.Error = TunnelFailed
			return m
		},
		want: func(tx locales.Messages) []string {
			return []string{tx.TunnelsTitle(), "10.0.3.12:9000", tx.TunnelSourceAgent(), tx.TunnelNewTitle(), tx.TunnelFailed()}
		}},
	{name: "main-expanded", w: 1440, h: 900,
		model: func(t testing.TB, l lang, now time.Time) *Model {
			m := mainModel(t, l, now, true)
			m.Drawer.Expanded = true
			return m
		},
		want: func(tx locales.Messages) []string {
			return []string{tx.DrawerTitle(), tx.ActivityShow(), tx.CardAllow()}
		}},
	{name: "main-full", w: 1440, h: 900,
		model: func(t testing.TB, l lang, now time.Time) *Model {
			m := mainModel(t, l, now, true)
			m.Right.Chosen = -1
			return m
		},
		want: func(tx locales.Messages) []string {
			return []string{tx.DrawerTitle(), tx.ActivityShow(), tx.CardAllow()}
		}},
	{name: "main-docked", w: 1440, h: 900,
		model: func(t testing.TB, l lang, now time.Time) *Model {
			m := mainModel(t, l, now, true)
			m.Panes.RightHidden = true
			return m
		},
		want: func(tx locales.Messages) []string { return []string{tx.CardConfirmTitle(), tx.CardAllow()} }},
	// An agent opened a preview behind the tab shown, and behind the island
	// hidden: the bars offer to open it (§3.2 rules 4 and 5).
	{name: "main-bar-new", w: 1440, h: 900,
		model: func(t testing.TB, l lang, now time.Time) *Model {
			m := mainModel(t, l, now, false)
			m.Right.Chosen = 1
			m.Activity = append(m.Activity, newPreviewEntry())
			return m
		},
		want: func(tx locales.Messages) []string {
			return []string{tx.DrawerNewPreview("Search · tags"), tx.DrawerOpenNew()}
		}},
	{name: "main-docked-new", w: 1440, h: 900,
		model: func(t testing.TB, l lang, now time.Time) *Model {
			m := mainModel(t, l, now, false)
			m.Panes.RightHidden = true
			m.Activity = append(m.Activity, newPreviewEntry())
			return m
		},
		want: func(tx locales.Messages) []string {
			return []string{tx.DrawerNewPreview("Search · tags"), tx.DrawerOpenNew()}
		}},
	// The command palette (§9.9): all it offers, then narrowed by what was
	// typed, with the runes that matched in bold.
	{name: "main-palette", w: 1440, h: 900,
		model: func(t testing.TB, l lang, now time.Time) *Model {
			m := mainModel(t, l, now, false)
			m.palette.open = true
			return m
		},
		want: func(tx locales.Messages) []string {
			return []string{tx.PaletteGroupCommands(), tx.SidebarAddProject(), tx.PaletteHint(), tx.ShortcutSearch()}
		}},
	{name: "main-palette-typed", w: 1440, h: 900,
		model: func(t testing.TB, l lang, now time.Time) *Model {
			m := mainModel(t, l, now, false)
			m.palette.open, m.palette.wasOpen = true, true
			m.palette.query = locales.In(string(l)).SettingsEnvironment()
			return m
		},
		want: func(tx locales.Messages) []string { return []string{tx.PaletteGroupSettings(), tx.PaletteHint()} }},
	// The terminal's search bar, at the third of twelve matches (§9.12).
	{name: "main-search", w: 1440, h: 900,
		model: func(t testing.TB, l lang, now time.Time) *Model {
			m := mainModel(t, l, now, false)
			m.Search = TermSearch{Open: true, Session: m.Shown, Text: "error", Searched: "error", Total: 12, Selected: 3}
			return m
		},
		want: func(tx locales.Messages) []string { return []string{"3/12"} }},
	// A paste upload's progress over the floating card, with a second file
	// going and another paste behind it (§9.12).
	{name: "main-upload", w: 1440, h: 900,
		model: func(t testing.TB, l lang, now time.Time) *Model {
			m := mainModel(t, l, now, true)
			m.Panes.RightHidden = true
			m.Upload = &UploadCard{Session: m.Shown, Queued: 1, Files: []PickedFile{
				{Name: "design-notes.pdf", Size: 400 << 10, Done: 400 << 10},
				{Name: "screenshot-2026-11-04.png", Size: 900 << 10, Done: 360 << 10},
			}}
			return m
		},
		want: func(tx locales.Messages) []string {
			return []string{tx.UploadTitle(), tx.UploadFileOf(2, 2), tx.UploadQueued(1), tx.CardAllow()}
		}},
	// Files dragged over the terminal (§9.12): it holds them from the
	// terminal's own handling, a frame at a time as a drag goes on.
	{name: "main-drop", w: 1440, h: 900,
		model: func(t testing.TB, l lang, now time.Time) *Model {
			m := mainModel(t, l, now, false)
			draw := m.Terminal
			m.Terminal = func(c *ui.Context, slot ui.Element, session string) ui.Element {
				*ui.Local(slot, "dropping", func() bool { return true }) = true
				return draw(c, slot, session)
			}
			return m
		},
		want: func(tx locales.Messages) []string { return []string{tx.UploadDrop()} }},
	// Pane groups (§2.3): two columns beside the right island, the left with
	// the focus and a second tab.
	{name: "panes-columns", w: 1920, h: 1080,
		model: func(t testing.TB, l lang, now time.Time) *Model {
			return stacksModel(t, l, now, false, func() *panes.Layout {
				p := panes.New([]string{"ph-atlas-1", "ph-atlas-2", "ph-api-1"}, "ph-atlas-1")
				p.Split("ph-api-1", "s1", panes.Right)
				p.SetFocus("s1")
				return p
			})
		},
		want: func(tx locales.Messages) []string {
			return []string{"ph-atlas-2", tx.PaneViewGrid()}
		}},
	// Four of them, right island hidden, the bottom left one with the focus.
	{name: "panes-grid", w: 1440, h: 900,
		model: func(t testing.TB, l lang, now time.Time) *Model {
			return stacksModel(t, l, now, true, func() *panes.Layout {
				p := panes.New([]string{"ph-atlas-1", "ph-api-1", "ph-api-3", "ph-infra-1"}, "ph-atlas-1")
				p.Split("ph-api-1", "s1", panes.Right)
				p.Split("ph-api-3", "s1", panes.Bottom)
				p.Split("ph-infra-1", "s2", panes.Bottom)
				p.SetFocus(p.StackOf("ph-api-3").ID)
				return p
			})
		},
		want: func(tx locales.Messages) []string {
			return []string{"atlas-api"}
		}},
	// Too many tabs for their titles: icons and status dots, the titles for
	// tooltips and labels (§2.3).
	{name: "panes-narrow", w: 1440, h: 900,
		model: func(t testing.TB, l lang, now time.Time) *Model {
			m := stacksModel(t, l, now, true, func() *panes.Layout {
				p := panes.New([]string{"ph-atlas-1", "ph-atlas-2", "ph-api-1", "ph-api-2", "ph-api-3", "ph-infra-1"}, "ph-api-1")
				p.Split("ph-infra-1", "s1", panes.Right)
				p.SetFocus("s1")
				return p
			})
			m.Pending = []Request{tunnelRequest(l, now)}
			return m
		},
		want: func(tx locales.Messages) []string { return []string{"ph-atlas-2", tx.PaneViewGrid()} }},
	// A stack's grid beside a stack in its tabs (ADR-0017): a title line for each
	// cell, the selected one's standing out, and the last row sharing its width.
	{name: "panes-side-by-side", w: 1920, h: 1080,
		model: func(t testing.TB, l lang, now time.Time) *Model {
			return stacksModel(t, l, now, true, func() *panes.Layout {
				p := panes.New([]string{"ph-atlas-1", "ph-atlas-2", "ph-api-1", "ph-api-2", "ph-infra-1", "ph-api-3"}, "ph-api-1")
				p.Split("ph-api-3", "s1", panes.Right)
				p.Root.Ratio = .68
				p.SetFocus("s1")
				p.SetView("s1", panes.ViewGrid)
				return p
			})
		},
		want: func(tx locales.Messages) []string { return []string{"ph-atlas-2", tx.PaneViewGrid()} }},
	// A stack's overview beside a stack in its tabs (ADR-0017): every state a
	// card can say, the selected member's outline, and the tabs as icons.
	{name: "panes-overview", w: 1600, h: 900,
		model: func(t testing.TB, l lang, now time.Time) *Model {
			m := stacksModel(t, l, now, true, func() *panes.Layout {
				p := panes.New([]string{"ph-atlas-1", "ph-api-1", "ph-api-2", "ph-api-3", "ph-infra-1", "ph-atlas-2", "ph-infra-2"}, "ph-api-3")
				p.Split("ph-atlas-2", "s1", panes.Right)
				p.SetFocus("s1")
				p.SetView("s1", panes.ViewOverview)
				return p
			})
			for _, g := range m.Groups {
				for i := range g.Sessions {
					s := &g.Sessions[i]
					switch s.Name {
					case "ph-atlas-1":
						s.State, s.Updated, s.Status = widget.SessionIdle, true, "Claude Code"
					case "ph-api-2":
						s.Unread, s.Status = 0, "Claude Code"
					case "ph-api-3":
						s.Status = "Codex"
					}
				}
			}
			m.Ended = map[string]bool{"ph-infra-2": true}
			return m
		},
		want: func(tx locales.Messages) []string {
			return []string{tx.SessionWordReplied(), tx.SessionWordNeedsYou(), tx.SessionWordIdle(), tx.SessionWordRunning(), tx.SessionWordError(), tx.SessionWordEnded()}
		}},
	// A tab dragged out of its bar, over the bottom edge of the other stack:
	// the part it would take shows, and mygo's copy of it follows the pointer
	// (§9.12). Two columns leave no room for a third, so no zone there.
	{name: "panes-drag", w: 1440, h: 900,
		model: func(t testing.TB, l lang, now time.Time) *Model {
			return stacksModel(t, l, now, true, func() *panes.Layout {
				p := panes.New([]string{"ph-atlas-1", "ph-atlas-2", "ph-api-1"}, "ph-atlas-1")
				p.Split("ph-api-1", "s1", panes.Right)
				p.SetFocus("s1")
				return p
			})
		},
		act: func(tt *ui.Tester) {
			// The first stack's first tab; its title is on a row of the left
			// column too, which comes first.
			x, y := float32(330), float32(62)
			tt.Move(x, y)
			tt.Press(x, y)
			tt.Move(x+10, y)
			tt.Move(x+10, y+160)
			tt.Move(1138, 780)
			tt.Move(1139, 781)
		},
		want: func(tx locales.Messages) []string {
			return []string{tx.PaneDropBottom(), tx.PaneDropJoin()}
		}},
	{name: "main-empty", w: 1440, h: 900,
		model: func(t testing.TB, l lang, now time.Time) *Model {
			m := mainModel(t, l, now, false)
			m.Mounted, m.Shown, m.Branch, m.Right.Tabs, m.Activity, m.Ports = nil, "", "", nil, nil, nil
			for i := range m.Groups {
				for j := range m.Groups[i].Sessions {
					m.Groups[i].Sessions[j].Unread = 0
				}
			}
			return m
		},
		want: func(tx locales.Messages) []string {
			return []string{tx.EmptyNoTabTitle(), tx.EmptyNoTabDesc(), tx.EmptyRightTitle()}
		}},
	// The connection dropped: the terminal keeps its content under the
	// offline banner, the sessions dim (§9.12, §9.10).
	{name: "main-offline", w: 1440, h: 900,
		model: func(t testing.TB, l lang, now time.Time) *Model {
			m := mainModel(t, l, now, false)
			m.Host.State, m.Host.Latency = ConnDisconnected, 0
			for i := range m.Groups {
				for j := range m.Groups[i].Sessions {
					m.Groups[i].Sessions[j].Offline = true
				}
			}
			return m
		},
		want: func(tx locales.Messages) []string {
			return []string{tx.TerminalOffline(), tx.ConnDisconnected(), tx.ConnReconnect()}
		}},
	// The connection dropped and a retry waits: the attempt, the seconds
	// to it and Retry now in the status bar (§9.10, ADR-0005).
	{name: "main-reconnecting", w: 1440, h: 900,
		model: func(t testing.TB, l lang, now time.Time) *Model {
			m := mainModel(t, l, now, false)
			m.Host.State, m.Host.Latency = ConnReconnecting, 0
			m.Host.Attempt, m.Host.RetryIn = 3, 8*time.Second
			for i := range m.Groups {
				for j := range m.Groups[i].Sessions {
					m.Groups[i].Sessions[j].Offline = true
				}
			}
			return m
		},
		want: func(tx locales.Messages) []string {
			return []string{tx.TerminalOffline(), tx.ConnReconnecting(3, 8), tx.ConnRetryNow()}
		}},
	// What can go wrong short of the connection: channel A refused, the
	// shown session's tmux session gone, a preview that did not load, and
	// an agent's preview that could not open (§9.10, §9.11.2, §9.12).
	{name: "main-trouble", w: 1440, h: 900,
		model: func(t testing.TB, l lang, now time.Time) *Model {
			m := mainModel(t, l, now, false)
			m.ChannelA = ChanAUnavailable
			m.Ended = map[string]bool{"ph-atlas-1": true}
			p := m.Right.Tabs[0].Preview
			p.State, p.Failure = PreviewFailed, "ERR_CONNECTION_REFUSED"
			m.Activity = append(m.Activity, Activity{Time: at(14, 12), Session: "ph-atlas-1", Kind: ActPreview,
				Title: "Admin", Detail: "http://localhost:5174/admin", Error: "port_not_listening"})
			return m
		},
		want: func(tx locales.Messages) []string {
			return []string{tx.ConnChannelAUnavailable(), tx.TerminalSessionEnded(), tx.TerminalReopen(),
				tx.PreviewLoadFailed(), tx.PreviewRetry(), tx.ActivityPreviewFailed(tx.ErrorPortNotListening())}
		}},
	// The server refused the shown session one more channel: nothing ended
	// (§9.12).
	{name: "main-no-slot", w: 1440, h: 900,
		model: func(t testing.TB, l lang, now time.Time) *Model {
			m := mainModel(t, l, now, false)
			m.NoSlot = map[string]bool{"ph-atlas-1": true}
			return m
		},
		want: func(tx locales.Messages) []string {
			return []string{tx.TerminalNoSlot(), tx.TerminalNoSlotRetry()}
		}},
	// A page loading for more than 15 seconds (§9.11.2).
	{name: "main-slow", w: 1440, h: 900,
		model: func(t testing.TB, l lang, now time.Time) *Model {
			m := mainModel(t, l, now, false)
			m.Right.Tabs[0].Preview.State = PreviewSlow
			return m
		},
		want: func(tx locales.Messages) []string { return []string{tx.PreviewSlow()} }},
	// The tab bar's + open (§9.13): the shown session's project, its path,
	// and the cards.
	{name: "sessions-new", w: 1440, h: 900,
		model: func(t testing.TB, l lang, now time.Time) *Model {
			m := mainModel(t, l, now, false)
			toggleNew(m, newFromTabBar)
			return m
		},
		want: func(tx locales.Messages) []string {
			return []string{tx.NewSessionProject(), tx.NewSessionOtherDir(), tx.NewSessionRun(), tx.NewSessionShell(),
				"atlas-web", "/home/dev/atlas-web", "Claude Code", "Codex"}
		}},
	// Closing a session asks first (§9.13).
	{name: "sessions-close", w: 1440, h: 900,
		model: func(t testing.TB, l lang, now time.Time) *Model {
			m := mainModel(t, l, now, false)
			askClose(m, "ph-api-3")
			return m
		},
		want: func(tx locales.Messages) []string {
			return []string{tx.SessionCloseTitle("ph-api-3"), tx.SessionCloseBody(), tx.SessionMenuClose(), tx.DialogCancel()}
		}},
	// Renaming to a name another session has.
	{name: "sessions-rename", w: 1440, h: 900,
		model: func(t testing.TB, l lang, now time.Time) *Model {
			m := mainModel(t, l, now, false)
			askRename(m, "ph-api-3")
			m.forms.rename = "ph-api-1"
			return m
		},
		want: func(tx locales.Messages) []string {
			return []string{tx.SessionRenameTitle(), tx.SessionNameTaken(), tx.SessionRenameAction()}
		}},
	// No tmux on the server (§9.13, ADR-0032): one plain shell on top, a
	// line saying what that means, and no way to make another; the projects
	// below it.
	{name: "main-notmux", w: 1440, h: 900,
		model: func(t testing.TB, l lang, now time.Time) *Model {
			m := mainModel(t, l, now, false)
			m.NoTmux = true
			m.Groups = []Group{{Other: true, Collapsed: true, Sessions: []widget.Session{
				{Name: "shell", Icon: icons.SquareTerminal, State: widget.SessionShell, Status: "bash"},
			}}, {Project: "atlas-web", Dir: "/home/dev/atlas-web", Pinned: true}, {Project: "atlas-api", Dir: "/home/dev/atlas-api"}}
			m.Mounted, m.Shown = []string{"shell"}, "shell"
			return m
		},
		want: func(tx locales.Messages) []string { return []string{tx.SidebarNoTmux()} }},
	// A project's history open (§9.13), and a project that has only
	// history: no session runs in it since the server restarted.
	{name: "sidebar-history", w: 1440, h: 900,
		model: func(t testing.TB, l lang, now time.Time) *Model {
			m := mainModel(t, l, now, false)
			m.history = map[string]bool{"/home/dev/atlas-web": true}
			m.Groups = append(m.Groups, Group{Project: "atlas-docs", Dir: "/home/dev/atlas-docs", History: []Conversation{
				{Agent: AgentClaude, Mark: icons.Claude, ID: "5e6f7a8b-0000-4c1d-9e2f-3a4b5c6d7e8f",
					Title: l.s("迁移指南补上回滚步骤", "Add rollback steps to the migration guide"), Updated: at(16, 30).AddDate(0, 0, -2)},
			}})
			return m
		},
		want: func(tx locales.Messages) []string {
			return []string{tx.SidebarHistory(3), tx.SidebarHistory(1), tx.SidebarHistoryUntitled(), tx.SessionResume(), "atlas-docs"}
		}},
	// The projects the user keeps (ADR-0032): one pinned, one collapsed over
	// a session waiting, one with nothing in it yet, and Other collapsed.
	{name: "sidebar-projects", w: 1440, h: 900,
		model: func(t testing.TB, l lang, now time.Time) *Model {
			m := mainModel(t, l, now, false)
			projectsModel(l, m)
			return m
		},
		want: func(tx locales.Messages) []string {
			return []string{tx.SidebarProjects(), tx.GroupExpand("atlas-api"), tx.SidebarOtherCount(2), "atlas-docs"}
		}},
	// Other open: the sessions that started in no project's folder.
	{name: "sidebar-other", w: 1440, h: 900,
		model: func(t testing.TB, l lang, now time.Time) *Model {
			m := mainModel(t, l, now, false)
			projectsModel(l, m)
			m.Groups[len(m.Groups)-1].Collapsed = false
			return m
		},
		want: func(tx locales.Messages) []string { return []string{tx.SidebarOtherCount(2), "scratch"} }},
	// The add-project popover (ADR-0032): the folders of Other's sessions,
	// then those of recent agent conversations.
	{name: "sidebar-add-project", w: 1440, h: 900,
		model: func(t testing.TB, l lang, now time.Time) *Model {
			m := mainModel(t, l, now, false)
			projectsModel(l, m)
			m.forms.project.addOpen[addFromSidebar] = true
			return m
		},
		want: func(tx locales.Messages) []string {
			return []string{tx.ProjectsWithSessions(), tx.ProjectsRecent(), tx.ProjectsChooseFolder(), tx.ProjectsSessionCount(1)}
		}},
	// No project and no session yet: what the column is for.
	{name: "sidebar-no-projects", w: 1440, h: 900,
		model: func(t testing.TB, l lang, now time.Time) *Model {
			m := mainModel(t, l, now, false)
			m.Groups = nil
			return m
		},
		want: func(tx locales.Messages) []string { return []string{tx.ProjectsEmptyTitle(), tx.SidebarAddProject()} }},
	// What agents opened for no session the window could tell (§9.11.7).
	{name: "right-unowned", w: 1440, h: 900,
		model: func(t testing.TB, l lang, now time.Time) *Model {
			m := mainModel(t, l, now, false)
			m.Unowned = unownedItems()
			m.Right.Inbox = true
			return m
		},
		want: func(tx locales.Messages) []string {
			return []string{tx.TabUnowned(2), tx.UnownedTitle(), tx.UnownedClearAll(), "Storybook"}
		}},
	// The start page (§9.14): before the window ever connected, and as
	// connecting to the last host failed, its row and the status bar
	// telling so.
	{name: "start", w: 1440, h: 900,
		model: startModel,
		want: func(tx locales.Messages) []string {
			return []string{tx.StartTitle(), tx.HostsRecent(), tx.HostsFromConfig(), tx.ConnIdle(), "ora1", "ubuntu@127.0.0.1:2201"}
		}},
	{name: "start-failed", w: 1440, h: 900,
		model: func(t testing.TB, l lang, now time.Time) *Model {
			m := startModel(t, l, now)
			m.Host = Host{Alias: "ora1", State: ConnDisconnected, Problem: ProblemAuth, Detail: authDetail(now)}
			return m
		},
		want: func(tx locales.Messages) []string {
			return []string{tx.HostsFailed(), tx.ConnAuthFailed(), tx.ConnDetails()}
		}},
	// Details of that failure, opened from the status bar (§9.10).
	{name: "start-details", w: 1440, h: 900,
		model: func(t testing.TB, l lang, now time.Time) *Model {
			m := startModel(t, l, now)
			m.Host = Host{Alias: "ora1", State: ConnDisconnected, Problem: ProblemAuth, Detail: authDetail(now)}
			m.conn.details = true
			return m
		},
		want: func(tx locales.Messages) []string {
			return []string{tx.ConnDetailHost(), tx.ConnDetailAddress(), tx.ConnDetailTechnical(), tx.ConnDetailClose(),
				"ubuntu@127.0.0.1:2201"}
		}},
	// The first connection to a server whose key known_hosts lacks: the
	// dialog asking to trust it opens by itself (ADR-0012).
	{name: "start-hostkey", w: 1440, h: 900,
		model: func(t testing.TB, l lang, now time.Time) *Model {
			m := startModel(t, l, now)
			m.Host = Host{Alias: "build-arm", State: ConnDisconnected, Problem: ProblemHostKey, Detail: &ConnDetail{
				Target: "build-arm", Address: "ci@10.8.0.12:2200", At: now,
				Key: &HostKeyDetail{Host: "[10.8.0.12]:2200", KeyType: "ssh-ed25519",
					Fingerprint: "SHA256:uNiVztksCsDhcc0u9e8BujQXVUpKZIDTMczCvj3tD2s",
					File:        `C:\Users\dev\.ssh\known_hosts`, Ask: true}}}
			return m
		},
		want: func(tx locales.Messages) []string {
			return []string{tx.HostKeyTrustTitle("build-arm"), tx.HostKeyTrust(), tx.HostKeyFingerprint(), tx.ConnHostKeyUnknown(),
				"SHA256:uNiVztksCsDhcc0u9e8BujQXVUpKZIDTMczCvj3tD2s"}
		}},
	// A changed key: no way to accept it, only how to fix it (ADR-0012).
	{name: "start-hostkey-changed", w: 1440, h: 900,
		model: func(t testing.TB, l lang, now time.Time) *Model {
			m := startModel(t, l, now)
			m.Host = Host{Alias: "dev-hk", State: ConnDisconnected, Problem: ProblemHostKeyChanged, Detail: &ConnDetail{
				Target: "dev-hk", Address: "root@203.0.113.6", At: now,
				Message: `ssh: HOST KEY MISMATCH for 203.0.113.6: the server presented ssh-ed25519 SHA256:p6Q4dHdvVwX8yVKsXCeVz5GVZaxBp1s9QSrvqYaZ0gU, which differs from the key in C:\Users\dev\.ssh\known_hosts line 7; this may be a man-in-the-middle attack.`,
				Key: &HostKeyDetail{Changed: true, Host: "203.0.113.6", KeyType: "ssh-ed25519",
					Fingerprint: "SHA256:p6Q4dHdvVwX8yVKsXCeVz5GVZaxBp1s9QSrvqYaZ0gU",
					File:        `C:\Users\dev\.ssh\known_hosts`, Line: 7}}}
			m.conn.details = true
			return m
		},
		want: func(tx locales.Messages) []string {
			return []string{tx.HostKeyChangedTitle("dev-hk"), tx.HostKeyKnownAt(), tx.ConnDetailClose()}
		}},
	// An encrypted key the server accepted, after an incorrect passphrase.
	// The path is longer than the row: its middle gives way to the name.
	{name: "start-passphrase", w: 1440, h: 900,
		model: func(t testing.TB, l lang, now time.Time) *Model {
			m := startModel(t, l, now)
			m.Host = Host{Alias: "ora1", State: ConnConnecting, Passphrase: &PassphrasePrompt{
				File: `C:\Users\dev\Documents\ssh-keys\work\id_ed25519_build`, Target: "ubuntu@127.0.0.1:2201", Retry: true}}
			return m
		},
		want: func(tx locales.Messages) []string {
			return []string{tx.PassphraseTitle(), tx.PassphraseWrong(), tx.PassphraseUnlock(), tx.ConnNeedPassphrase()}
		}},
	// The title bar's host switcher open over the connected window.
	{name: "switcher", w: 1440, h: 900,
		model: func(t testing.TB, l lang, now time.Time) *Model {
			m := mainModel(t, l, now, false)
			m.Host.Alias = "ora1"
			m.Hosts = fixtureHosts(now)
			m.switcher.open = true
			return m
		},
		want: func(tx locales.Messages) []string {
			return []string{tx.HostsConnected(), "ora1-direct", "build-arm"}
		}},
	{name: "settings-appearance", w: 1440, h: 900,
		model: settingsModel,
		want: func(tx locales.Messages) []string {
			return []string{tx.SettingsAppearance(), tx.SettingsColorMode(), tx.SettingsMonoFont(),
				tx.SettingsReset(), tx.SettingsUISampleButton(), tx.SettingsAllFonts()}
		}},
	// Just connected to a server not set up: the first setup card heads
	// the stream filling the right island (§9.13).
	{name: "main-setup", w: 1440, h: 900,
		model: setupModel,
		want: func(tx locales.Messages) []string {
			return []string{tx.SetupTitle(), tx.SetupGoSettings(), tx.SetupPathMissing(), tx.SetupTmuxLeft(3),
				tx.SetupDirOff(), tx.SetupDirApprove(), tx.SetupDirConflict(), tx.SetupDismiss()}
		}},
	// The server's Environment (§11.3, ADR-0105): what writing PATH and tmux
	// would do on a server not set up yet, and its helper.
	{name: "settings-environment", w: 1440, h: 1300,
		model: environmentModel,
		want: func(tx locales.Messages) []string {
			return []string{tx.SettingsEnvironment(), tx.SettingsEnvConfig(), tx.SetupPathTitle(), tx.SetupWhereInsert(213, 3), tx.SetupPathAdd(),
				tx.SetupTmuxTitle(), tx.SetupWhereInsert(69, 8), tx.SetupTmuxWrite(), tx.SetupRecheck(), tx.AboutHelper(), tx.AboutRedeploy()}
		}},
	// The same once set up: what undoing would delete.
	{name: "settings-environment-done", w: 1440, h: 900,
		model: environmentDoneModel,
		want: func(tx locales.Messages) []string {
			return []string{tx.SettingsEnvironment(), tx.SetupPathAdded(), tx.SetupWhereDeleteLines(213, 215), tx.SetupUndo(),
				tx.SetupTmuxDone(), tx.SetupTmuxUndoRunning()}
		}},
	// The agents' settings (§11.4, ADR-0105): the project row's shortcuts,
	// then a row for each agent with its command and its setup in a word.
	{name: "settings-agents", w: 1440, h: 900,
		model: agentListModel,
		want: func(tx locales.Messages) []string {
			return []string{tx.SettingsAgents(), tx.SettingsQuickTitle(), tx.SettingsQuickEmpty(), tx.SettingsAgentList(),
				"Claude Code", "command claude", "Codex", "command codex --yolo", "pi", tx.SettingsAgentOpenFor("Claude Code")}
		}},
	// An agent's page (ADR-0105): its setup on the server, the changes folded
	// behind View changes, and what starts and resumes it (ADR-0006).
	{name: "settings-agent", w: 1440, h: 1400,
		model: agentsModel,
		want: func(tx locales.Messages) []string {
			return []string{tx.SettingsBackTo(tx.SettingsAgents()), tx.SettingsAgentIntegration(), tx.SettingsAgentEnable("Claude Code"),
				tx.SetupAgentEnable(), tx.SettingsViewChanges(), "~/.claude-work", tx.SettingsStatuslineTitle(), tx.SettingsAgentLaunch()}
		}},
	// Claude Code enabled, its status line not wrapped yet (ADR-0037):
	// Phroura's text around the user's command, which is never shown.
	{name: "settings-agent-statusline", w: 1440, h: 1500,
		model: func(t testing.TB, l lang, now time.Time) *Model {
			m := agentsModel(t, l, now)
			m.Setup.Agent = doneSetup().Agent
			return m
		},
		act: unfoldIn(locales.Messages.SettingsStatuslineTitle, "~/.claude/settings.json"),
		want: func(tx locales.Messages) []string {
			return []string{tx.SettingsStatuslineTitle(), tx.SetupWhereWrap(88), tx.SetupWrapOriginal(), tx.SetupDirOff()}
		}},
	// Under it, Phroura's plugin for Claude Code (ADR-0038): the two members
	// of settings.json it adds, the plugin's files being Phroura's own. The
	// other files stay folded to their heads (ADR-0064).
	{name: "settings-agent-plugin", w: 1440, h: 2000,
		model: func(t testing.TB, l lang, now time.Time) *Model {
			m := agentsModel(t, l, now)
			m.Setup.Agent = doneSetup().Agent
			m.Setup.Statusline = doneSetup().Statusline
			return m
		},
		act: unfoldIn(locales.Messages.SettingsPluginTitle, "~/.claude/settings.json"),
		want: func(tx locales.Messages) []string {
			return []string{tx.SettingsPluginTitle(), tx.SettingsPluginAbout(), tx.SetupButtonFor(tx.SetupAgentEnable(), tx.SettingsPluginTitle()),
				tx.SetupAtLine(94), "/enabledPlugins/phroura@phroura", tx.SetupButtonFor(tx.SetupHide(), tx.SettingsPluginTitle()+" · ~/.claude/settings.json")}
		}},
	// The Chat group (§11.6): what the context ring's full circle stands for,
	// shown on a sample; the levels of the cards at their defaults, shown on one
	// (ADR-0060).
	{name: "settings-chat", w: 1440, h: 1300,
		model: func(t testing.TB, l lang, now time.Time) *Model {
			m := settingsModel(t, l, now)
			m.Settings.Group = setChat
			m.Settings.ChatRing = ChatRingCompact
			m.Settings.ChatChanges, m.Settings.ChatImages = true, true
			return chatCardsAt(m, ChatCardsLine, ChatCardsCompact)
		},
		want: func(tx locales.Messages) []string {
			return []string{tx.SettingsChat(), tx.SettingsChatOpenTitle(), tx.SettingsChatOpen(), tx.SettingsChatCards(),
				tx.SettingsChatChanges(), tx.SettingsChatImages(), tx.SettingsChatAgentCards(), tx.SettingsChatDelegationCards(),
				tx.SettingsChatCardsSample(), tx.SettingsChatCardsSampleAgent(), tx.ChatDelegationChanged(2)}
		}},
	// The info bar's group (§11.8, ADR-0104): the bar's halves as the user moved
	// them, the tray of the rest, the preview, and the context ring's full circle.
	{name: "settings-bar", w: 1440, h: 1300,
		model: func(t testing.TB, l lang, now time.Time) *Model {
			m := settingsModel(t, l, now)
			m.Settings.Group = setBar
			m.Settings.ChatRing = ChatRingCompact
			m.Settings.ChatBar = ChatBar{Left: []string{ChatBarTurn, ChatBarState}, Right: []string{ChatBarCost, ChatBarCache, ChatBarRing}}
			return m
		},
		want: func(tx locales.Messages) []string {
			return []string{tx.SettingsBar(), tx.SettingsBarAbout(), tx.SettingsReset(), tx.SettingsBarLeft(), tx.SettingsBarRight(),
				tx.SettingsBarItemTurn(), tx.SettingsBarItemSpeed(), tx.SettingsQuickPreview(), tx.ChatBarTurn("19"), tx.ChatBarCache("91%"),
				tx.SettingsContextRing(), tx.SettingsContextRingWhole(), tx.SettingsContextRingCompactNote(), tx.SettingsContextRingPlugin()}
		}},
	// Codex's page: enabled, its hooks waiting for approval, one of them left
	// alone by undoing (§11.4).
	{name: "settings-agent-codex", w: 1440, h: 900,
		model: func(t testing.TB, l lang, now time.Time) *Model {
			m := agentsModel(t, l, now)
			m.Settings.AgentOpen = AgentCodex
			return m
		},
		want: func(tx locales.Messages) []string {
			return []string{tx.SettingsAgentEnable("Codex"), tx.SetupApproveCodex(), tx.SetupUndo(), tx.SetupRecheck()}
		}},
	// The status bar's states of the helper (§9.10), at the window's
	// default width and its narrowest.
	{name: "statusbar", w: 1440, h: 400,
		model: func(t testing.TB, l lang, now time.Time) *Model { return mainModel(t, l, now, false) },
		draw:  statusSheet,
		want: func(tx locales.Messages) []string {
			return []string{tx.HelperDeploying("0.3.0", "amd64"), tx.HelperFailed(), tx.HelperRetry(),
				tx.HelperUnsupported("Linux riscv64"), "helper 0.3.0"}
		}},
	{name: "cards", w: 1176, h: 1560,
		model: func(t testing.TB, l lang, now time.Time) *Model {
			m := mainModel(t, l, now, false)
			m.Pending = cardRequests(l, now)
			return m
		},
		draw: cardSheet,
		want: func(tx locales.Messages) []string {
			return []string{tx.ConfirmTunnel(), tx.ConfirmDownloadOpen(), tx.ConfirmFileOpen(), tx.CardSecretHead(), tx.CardPickTitle(),
				tx.CardExpired(), tx.CardOwner(), tx.SecretRetry(), tx.CardEveryTime(), tx.SecretFile(), tx.SecretInFile()}
		}},
}

// unfoldIn clicks View on the head of the file at path in the block item
// names (ADR-0064), in whichever language the screen is in.
func unfoldIn(item func(locales.Messages) string, path string) func(tt *ui.Tester) {
	return func(tt *ui.Tester) {
		for _, env := range uitest.Envs {
			tx := locales.In(env.Locale)
			// The block's changes first (ADR-0105), then the file's.
			if tt.Click(tx.SetupButtonFor(tx.SettingsViewChanges(), item(tx))) != nil {
				continue
			}
			tt.Frame()
			if tt.Click(tx.SetupButtonFor(tx.SetupView(), item(tx)+" · "+path)) == nil {
				// Off the button, to show it at rest.
				tt.Move(1300, 700)
				tt.Advance(2 * time.Second)
				tt.Frame()
				return
			}
		}
	}
}

// cardSheet lays the model's requests out in three columns, on the
// drawer's background, as the stream shows them.
func cardSheet(c *ui.Context, t *theme.Tokens, m *Model) {
	ui.Row(c).Fill().Background(t.Drawer.Background).Padding(24).Gap(16).AlignItems(ui.Start).Children(func() {
		for col := range 3 {
			ui.Column(c.Key(col)).Width(t.Card.Width).Shrink(0).Gap(16).Children(func() {
				for i := col; i < len(m.Pending); i += 3 {
					requestCard(c, t, m, &m.Pending[i], cardStream)
				}
			})
		}
	})
}

// statusSheet stacks status bars of the model with the helper in each of
// its states, on the window's background: the last two at the window's
// minimum width, where the warnings must shrink, not push the bar wider.
func statusSheet(c *ui.Context, t *theme.Tokens, m *Model) {
	variants := []func(m *Model){
		func(m *Model) {},
		func(m *Model) {
			m.Helper = Helper{State: HelperDeploying, Version: "0.3.0", Arch: "amd64", Progress: .4}
		},
		func(m *Model) { m.Helper = Helper{State: HelperFailed} },
		func(m *Model) { m.Helper = Helper{State: HelperUnsupported, Arch: "Linux riscv64"} },
		func(m *Model) { m.Helper = Helper{State: HelperFailed}; m.ChannelA = ChanAUnavailable },
		func(m *Model) {
			m.Helper = Helper{State: HelperDeploying, Version: "0.3.0", Arch: "arm64", Progress: .85}
		},
	}
	ui.Column(c).Fill().Background(t.Color.Base).Padding(16).Gap(12).Children(func() {
		for i, apply := range variants {
			v := *m
			apply(&v)
			col := ui.Column(c.Key(i)).Shrink(0).Border(1, t.Color.Border)
			if i >= 4 {
				col.Width(960)
			}
			col.Children(func() { statusBar(c, t, &v) })
		}
	})
}

func TestReferenceScreens(t *testing.T) {
	runScreens(t, referenceScreens())
}

// referenceScreens are the screens of docs/screens: those TestReferenceScreens
// draws, and the window of e2e_test.go shows and lists.
func referenceScreens() []screen {
	return slices.Concat(screens, settingsScreens, usageScreens, spendScreens, subagentScreens, chatScreens, chatPopScreens, chatShellScreens, chatPanelScreens, chatCardScreens, chatAgentScreens, chatSubScreens, agentsScreens, swarmScreens, chatDelegationScreens, chatReviewScreens, coordinatorScreens, chatCardLevelScreens, gitReference(), turnScreens, serverScreens, statsScreens)
}

// runScreens renders screens in every environment, checks the text each
// must show and saves them (uitest.Save).
func runScreens(t *testing.T, screens []screen) {
	for _, sc := range screens {
		for _, env := range uitest.Envs {
			t.Run(sc.name+"/"+env.String(), func(t *testing.T) {
				var m *Model
				tt := uitest.New(t, env, sc.w, sc.h, func(c *ui.Context, tok *theme.Tokens) {
					if m == nil {
						m = sc.model(t, lang(env.Locale), c.Now())
					}
					if sc.draw != nil {
						sc.draw(c, tok, m)
						return
					}
					Window(c, m)
				})
				tt.Frame()
				if sc.act != nil {
					sc.act(tt)
				}
				for _, s := range sc.want(locales.In(env.Locale)) {
					if !tt.HasText(s) {
						t.Errorf("no %q in %q", s, tt.Texts())
					}
				}
				uitest.Save(t, tt, sc.name+"-"+env.String())
			})
		}
	}
}
