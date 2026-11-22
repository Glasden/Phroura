package view

import (
	"testing"
	"time"

	"phroura/internal/panes"
	"phroura/internal/ui/icons"
	"phroura/internal/ui/locales"
	"phroura/internal/ui/widget"
)

// serversModel is mainModel as the current one of three servers (ADR-0088,
// §9.13): build-sg connected behind it, a session there waiting for the
// user, and gpu-box connecting for the first time.
func serversModel(t testing.TB, l lang, now time.Time) *Model {
	m := mainModel(t, l, now, false)
	build := &Model{
		Host: Host{Alias: "build-sg", State: ConnConnected},
		Groups: []Group{{Project: "atlas-ml", Dir: "/srv/atlas-ml", Sessions: []widget.Session{
			{Name: "ph-ml-1", Icon: icons.Claude, State: widget.SessionWaiting,
				Title:  l.s("训练脚本换成混合精度", "Switch the training script to mixed precision"),
				Status: l.s("要我先用小批量试一次吗？", "Shall I try a small batch first?")},
			{Name: "ph-ml-2", Icon: icons.SquareTerminal, State: widget.SessionShell, Status: "nvidia-smi"},
		}}},
		Mounted:  []string{"ph-ml-2"},
		Shown:    "ph-ml-2",
		Settings: Settings{Agents: DefaultAgents(), Quick: DefaultQuick()},
	}
	gpu := &Model{Host: Host{Alias: "gpu-box", State: ConnConnecting}, Start: true,
		Settings: Settings{Agents: DefaultAgents(), Quick: DefaultQuick()}}
	m.Servers = []ServerSection{
		{Key: "dev-hk", Name: "dev-hk", Model: m, Current: true},
		{Key: "build-sg", Name: "build-sg", Model: build},
		{Key: "gpu-box", Name: "gpu-box", Model: gpu},
	}
	return m
}

// mixedModel is serversModel with dev-hk and build-sg sharing the window's
// tree (ADR-0089): a stack of both servers' tabs, the focus on dev-hk's, beside
// a grid of one session of each; the server's name before every title.
func mixedModel(t testing.TB, l lang, now time.Time) *Model {
	m := serversModel(t, l, now)
	build := m.Servers[1].Model
	build.Terminal = m.Terminal
	w := NewCenter()
	w.Add(m, "dev-hk")
	w.Add(build, "build-sg")
	w.Add(m.Servers[2].Model, "gpu-box")
	tree := panes.New([]string{MemberKey("dev-hk", "ph-atlas-1"), MemberKey("build-sg", "ph-ml-1"), MemberKey("dev-hk", "ph-atlas-2"),
		MemberKey("dev-hk", "ph-api-1"), MemberKey("build-sg", "ph-ml-2")}, MemberKey("dev-hk", "ph-atlas-1"))
	right, _ := tree.Split(MemberKey("dev-hk", "ph-api-1"), "s1", panes.Right)
	tree.Move(MemberKey("build-sg", "ph-ml-2"), right, 1)
	tree.SetView(right, panes.ViewGrid)
	tree.SetFocus("s1")
	w.tree = tree
	w.syncTabs()
	m.Panes.RightHidden = true
	return m
}

var serverScreens = []screen{
	{name: "main-servers-mixed", w: 1440, h: 900, model: mixedModel,
		want: func(tx locales.Messages) []string {
			return []string{"build-sg · ph-ml-2", "dev-hk · ph-atlas-2"}
		}},
	{name: "main-servers", w: 1440, h: 900, model: serversModel,
		want: func(tx locales.Messages) []string {
			return []string{tx.SidebarServers(), "build-sg", "ph-ml-2", "gpu-box", tx.ServerStateConnecting(), tx.ServerConnectingLine()}
		}},
	// build-sg folded over its waiting session; gpu-box could not be
	// reached.
	{name: "main-servers-folded", w: 1440, h: 900,
		model: func(t testing.TB, l lang, now time.Time) *Model {
			m := serversModel(t, l, now)
			m.Servers[1].Model.serverFolded = true
			m.Servers[2].Model.Host = Host{Alias: "gpu-box", State: ConnDisconnected, Problem: ProblemUnreachable}
			return m
		},
		want: func(tx locales.Messages) []string {
			return []string{"build-sg", tx.ServerStateUnreachable(), tx.ConnUnreachable("gpu-box")}
		}},
}

// TestOriginNamesServer checks a card's origin names its server first while
// the window has two or more (§9.3), and only then.
func TestOriginNamesServer(t *testing.T) {
	m := mainModel(t, "en", time.Now(), true)
	r := &m.Pending[0]
	if got := m.origin(r); got == "" || got[:len("dev-hk")] == "dev-hk" {
		t.Fatalf("one server's origin %q", got)
	}
	m.Servers = []ServerSection{{Key: "dev-hk", Name: "dev-hk", Model: m, Current: true}, {Key: "b", Name: "b", Model: &Model{}}}
	if got, want := m.origin(r), "dev-hk · "; len(got) < len(want) || got[:len(want)] != want {
		t.Fatalf("origin %q", got)
	}
}

// TestServerSections checks that what the user does in another server's
// section goes to that server (ADR-0088, §9.13): a session shown there makes
// it the current one, a session opened there too; only the current server's
// shown session is drawn chosen; the header's menu disconnects the server,
// and opens its settings with the page going along.
func TestServerSections(t *testing.T) {
	tx := locales.In("en")
	type sent struct {
		server string
		kind   ActionKind
	}
	var got []sent
	tt, m, _ := run(t, func(now time.Time) *Model {
		m := serversModel(t, "en", now)
		for _, s := range m.Servers {
			key := s.Key
			s.Model.Do = func(a Action) { got = append(got, sent{key, a.Kind}) }
		}
		return m
	})
	tt.Frame()
	build := m.Servers[1].Model
	if !build.behind || m.behind || build.selected("ph-ml-2") || !m.selected("ph-atlas-1") {
		t.Fatal("another server's shown session is drawn chosen")
	}
	if build.previewShows("anything") {
		t.Fatal("another server's right island counts as shown")
	}
	click := func(label string) {
		t.Helper()
		got = nil
		if err := tt.Click(label); err != nil {
			t.Fatal(err)
		}
		tt.Frame()
	}
	want := func(w ...sent) {
		t.Helper()
		if len(got) != len(w) {
			t.Fatalf("sent %v, want %v", got, w)
		}
		for i := range w {
			if got[i] != w[i] {
				t.Fatalf("sent %v, want %v", got, w)
			}
		}
	}
	click("ph-ml-2")
	want(sent{"build-sg", DoChooseServer})
	click("Switch the training script to mixed precision")
	want(sent{"build-sg", DoOpenSession})
	if build.Shown != "ph-ml-1" || m.Shown != "ph-atlas-1" {
		t.Fatalf("shown %q, current %q", build.Shown, m.Shown)
	}
	hoverText(t, tt, "build-sg")
	click(tx.ServerMore("build-sg"))
	click(tx.ServerMenuDisconnect())
	want(sent{"build-sg", DoDisconnectServer})
	hoverText(t, tt, "gpu-box")
	click(tx.ServerMore("gpu-box"))
	click(tx.ServerMenuSettings())
	want(sent{"gpu-box", DoChooseServer})
	if m.Page != PageSettings {
		t.Fatal("the settings page did not go along")
	}
}

// TestBehindDialogsAndNotices checks what another server shows over the
// window (ADR-0088): the files its session's closing asks about, and its
// toasts, while its passphrase waits for the user to show it instead of
// coming up over what they are doing (§9.13).
func TestBehindDialogsAndNotices(t *testing.T) {
	tx := locales.In("en")
	tt, m, _ := run(t, func(now time.Time) *Model {
		m := serversModel(t, "en", now)
		build := m.Servers[1].Model
		build.Unsaved = &Unsaved{Open: true, Names: []string{"train.py"}}
		build.Notices = []Notice{{Level: NoticeError, Text: NoticeRenameFailed}}
		gpu := m.Servers[2].Model
		gpu.Host.Passphrase = &PassphrasePrompt{}
		return m
	})
	tt.Frame()
	if !tt.HasText("train.py") {
		t.Fatal("another server's unsaved files are not asked about")
	}
	if !tt.HasText(tx.NoticeRenameFailed()) || len(m.Servers[1].Model.Notices) != 0 {
		t.Fatal("another server's toast did not show")
	}
	if tt.HasText(tx.PassphraseTitle()) || !tt.HasText(tx.ConnNeedPassphrase()) {
		t.Fatal("another server's passphrase came up over the window")
	}
}

// TestKeepServerForms checks "Copy from another server…" stays the
// server's it was opened on as the settings go to another (ADR-0086 §7).
func TestKeepServerForms(t *testing.T) {
	var asked, own Settings
	asked.serverMenu, asked.serverAsk, asked.serverCopy = true, true, ServerChoice{Key: "c", Name: "c"}
	got := asked
	got.KeepServerForms(own)
	if got.serverMenu || got.serverAsk || got.serverCopy != (ServerChoice{}) {
		t.Fatalf("the copy's question went along: %+v", got.serverCopy)
	}
}

// TestBehindHostKeyAskedOnce checks another server's unknown host key waits
// till the user shows it, and that opening its details from its section
// asks there and then, not again as it shows (ADR-0088).
func TestBehindHostKeyAskedOnce(t *testing.T) {
	tt, m, _ := run(t, func(now time.Time) *Model {
		m := serversModel(t, "en", now)
		gpu := m.Servers[2].Model
		gpu.Start = false
		gpu.Host = Host{Alias: "gpu-box", State: ConnDisconnected, Problem: ProblemHostKey,
			Detail: &ConnDetail{Target: "gpu-box", Key: &HostKeyDetail{Host: "gpu-box", KeyType: "ssh-ed25519", Fingerprint: "SHA256:x", Ask: true}}}
		return m
	})
	tt.Frame()
	gpu := m.Servers[2].Model
	if gpu.conn.details || !gpu.Host.Detail.Key.Ask {
		t.Fatal("another server's host key came up over the window")
	}
	gpu.conn.details = true // its section's "View details"
	tt.Frame()
	if gpu.Host.Detail.Key.Ask {
		t.Fatal("the details opened from the section left the question to ask again")
	}
}
