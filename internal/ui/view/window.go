package view

import (
	"strconv"
	"strings"
	"time"

	"github.com/egoist/mygo/ui"

	"phroura/internal/proto"
	"phroura/internal/textsafe"
	"phroura/internal/ui/icons"
	"phroura/internal/ui/locales"
	"phroura/internal/ui/theme"
	"phroura/internal/ui/widget"
)

// Window builds the window's content (§2.1): the title bar, the page and
// the status bar, on Base. Call it inside widget.Frame.
func Window(c *ui.Context, m *Model) {
	t := theme.Of(c)
	// The whole window, the interface's zoom, as a browser zooms a page (ADR-0026),
	// as far as it holds its content at its least size: a frame zooming anew builds
	// again at the new size before it shows. The terminals and the Chat take it back
	// out of theirs (ADR-0029).
	w, h := c.Size()
	w, h = w*c.Zoom(), h*c.Zoom()
	m.zoomMost = max(1, min(w/t.Layout.MinWindow.W, h/t.Layout.MinWindow.H))
	c.SetZoom(float32(m.zoomShown()) / 100)
	// What has the keyboard says so as it builds, for the zoom keys at the end.
	m.zoomFocus = ZoomUI
	m.win().built = m
	markBehind(m)
	showNotices(c, m, noticeScope(m))
	behindNotices(c, m)
	m.syncPaneGeometry(c, t)
	// A tab chosen past the last is none: kept as -1, lest the first tab an
	// agent opens make it a tab, changing the layout (§3.2 rule 4).
	if m.Right.Chosen >= len(m.Right.Tabs) {
		m.Right.Chosen = -1
	}
	m.noteViewed()
	for _, om := range m.win().models {
		syncSearch(c, om, m.Page)
	}
	m.holdKeyboard(c)
	m.RightFocused, m.RightHovered = false, false // the right island sets them
	// The wheel with Ctrl held where no terminal or Chat takes it (ADR-0029).
	root := ui.Column(c).Fill().Background(t.Color.Base).HandleInput(m.zoomGesture(ZoomUI))
	// Whether the keyboard has been in the window: until then a server's own
	// doing is the window opening, which gives it to the focus cell; from
	// then on it leaves the keyboard where it is (quietly). A popover is not
	// within the root, but the keyboard was there before it opened. Only with
	// a cell open: the start page's field has it as the window comes up, and
	// the frame the window's tree comes back in still finds it there.
	if root.FocusWithin() && len(m.win().visible()) > 0 || m.win().dialogOpen() || m.win().searching() {
		m.win().kbEver = true
	}
	root.Children(func() {
		titleBar(c, t, m)
		captureMount(c, t, m)
		browserMounts(c, t, m)
		behindMounts(c, t, m)
		// Opaque: a page mounted for a screenshot lies under it.
		ui.Row(c.Key(m.Page)).Grow(1).Shrink(1).MinHeight(0).AlignItems(ui.Stretch).Background(t.Color.Base).Children(func() {
			if m.Page == PageSettings {
				settingsPage(c, t, m)
				return
			}
			// The right island is the current server's: each server's its own
			// elements, lest one's state go to another's. The center is the
			// window's, which its servers share (ADR-0089).
			panes := widget.ThreePaneIn(c, &m.Panes, m.Host.Alias,
				func(slot ui.Element) { sidebar(c, t, m, slot) },
				func(slot ui.Element) {
					slot.Draw(func(p *ui.Painter, _ ui.Rect) {
						if m.win().scale != p.Scale() {
							m.win().scale = p.Scale()
							p.AnimationFrame()
						}
					})
					center(c, t, m, slot)
				},
				func(slot ui.Element) { right(c, t, m, slot) })
			if panes.Changed() {
				// A drag ended, or a double click reset a width (§2.2).
				m.do(Action{Kind: DoLayoutChanged})
			}
		})
		statusBar(c, t, m)
	})
	sessionDialogs(c, t, m)
	connDialogsView(c, t, m)
	commandPalette(c, t, m)
	imageZoom(c, t, m)
	historyZoom(c, t, m)
	tableZoom(c, t, m)
	windowShortcuts(c, m)
	closeDialog(c, m)
	fileLeaveDialog(c, m, &m.Right, "")
	// The center's docs are every server's (ADR-0108 §1).
	for _, om := range m.win().models {
		fileLeaveDialog(c, om, &om.Docs, "-docs-"+om.server)
	}
	openAsk(c, t, m, root)
	unsavedDialog(c, m)
	mdLinkDialog(c, m)
	behindDialogs(c, t, m)
	m.noteAbout()
}

// closeDialog asks what closing the window does while m.Closing is set
// (§9.19): it closes, or goes to the tray, the main action, which keeps the
// connection. "Don't ask again" makes the choice the setting; Cancel, Escape
// and a click on the backdrop leave everything as it was.
func closeDialog(c *ui.Context, m *Model) {
	tx := locales.In(c.Locale())
	f := &m.forms
	widget.Dialog(c, &m.Closing, tx.CloseWindowTitle(), func() ui.Element {
		widget.DialogText(c, tx.CloseWindowBody())
		ui.Checkbox(c, &f.closeRemember, tx.CloseWindowRemember())
		var cancel, quit, tray ui.Element
		widget.DialogActions(c, func() {
			cancel = widget.Button(c, widget.Secondary, tx.DialogCancel())
			quit = widget.Button(c, widget.Secondary, tx.CloseWindowQuit())
			tray = widget.Button(c, widget.Primary, tx.CloseWindowTray())
		})
		choose := func(action int, kind ActionKind) {
			if f.closeRemember {
				m.Settings.CloseAction = action
			}
			m.Closing = false
			m.do(Action{Kind: kind})
		}
		switch {
		case cancel.Clicked():
			m.Closing = false
		case quit.Clicked():
			choose(CloseQuit, DoCloseWindow)
		case tray.Clicked():
			choose(CloseToTray, DoHideToTray)
		}
		return tray
	})
	if !m.Closing {
		f.closeRemember = false
	}
}

// titleBar builds the title bar (§2.1): the left column's toggle and where
// the window is on the left, the command entry in the middle, the right
// island's toggle on the right, and room for the system's window buttons.
func titleBar(c *ui.Context, t *theme.Tokens, m *Model) {
	tx := locales.In(c.Locale())
	l := t.Layout
	// The window's title bar is hidden (§2.1): this one moves the window
	// where nothing interactive lies, and maximizes it on a double click.
	ui.Row(c).Height(l.TitleBar).Shrink(0).AlignItems(ui.Center).DragWindow().Children(func() {
		ui.Row(c).Grow(1).Shrink(1).MinWidth(0).Gap(theme.Space(2)).Padding(0, 0, 0, theme.Space(2.5)).
			AlignItems(ui.Center).Children(func() {
			if m.Page == PageSettings {
				// In line with the settings navigation's text.
				ui.Row(c).Padding(0, 0, 0, theme.Space(2)).Children(func() {
					crumbs(c, t, "Phroura", tx.SettingsTitle())
				})
				return
			}
			if widget.IconButton(c, icons.PanelLeft, tx.TitleToggleSidebar()).Clicked() {
				m.Panes.LeftHidden = !m.Panes.LeftHidden
			}
			hostButton(c, t, m)
		})
		commandEntry(c, t, m)
		ui.Row(c).Padding(0, theme.Space(1.5)).AlignItems(ui.Center).Children(func() {
			if m.Page == PageMain {
				b := widget.IconButton(c, icons.PanelRight, tx.TitleToggleRight())
				if !m.Panes.RightHidden {
					b.Background(t.Color.StateActive).TextColor(t.Color.Text)
				}
				if b.Clicked() {
					m.Panes.RightHidden = !m.Panes.RightHidden
				}
			}
		})
		// The system draws its window buttons here.
		ui.Box(c).Size(3*l.WindowButton, l.TitleBar).Shrink(0)
	})
}

// hostButton shows the server and the shown session's project, "dev-hk ·
// atlas-web": where the window is. It opens the host list (§2.1, §9.14).
func hostButton(c *ui.Context, t *theme.Tokens, m *Model) {
	tx := locales.In(c.Locale())
	project := m.placeOf(m.Shown)
	label := textsafe.Line(m.Host.Alias, 64)
	if label == "" {
		label = tx.ConnIdle()
	}
	if project != "" {
		label += " · " + textsafe.Line(project, 64)
	}
	b := ui.ButtonBase(c).Height(t.Height.Control).Radius(t.Radius.Md).Padding(0, theme.Space(2)).
		Gap(theme.Space(1.5)).AlignItems(ui.Center).MinWidth(0).Shrink(1).
		Label(tx.TitleSwitchHost(label))
	if b.Hovered() {
		b.Background(t.Color.StateHover)
	}
	if b.Clicked() {
		m.switcher.open = !m.switcher.open
	}
	if m.switcher.open {
		b.Background(t.Color.StateActive)
	}
	b.Children(func() {
		dot(c, 6, connColor(t, m.Host.State))
		text(c, label, t.Type.Label, t.Color.TextSecondary).FontWeight(t.Type.Body.Weight).
			MaxLines(1).Shrink(1).MinWidth(0)
		icon(c, icons.ChevronDown, t.Icon.Small, t.Color.TextMuted)
	})
	hostSwitcher(c, t, m, b)
}

// crumbs shows a path of names, the last one the page's.
func crumbs(c *ui.Context, t *theme.Tokens, names ...string) {
	ui.Row(c).Gap(theme.Space(1.5)).AlignItems(ui.Center).Children(func() {
		for i, n := range names {
			if i > 0 {
				icon(c, icons.ChevronRight, t.Icon.Small, t.Color.TextMuted)
			}
			col := t.Color.TextMuted
			if i == len(names)-1 {
				col = t.Color.Text
			}
			text(c, n, t.Type.Label, col)
		}
	})
}

// commandEntry is the command palette's entry in the middle of the title
// bar (§9.9).
func commandEntry(c *ui.Context, t *theme.Tokens, m *Model) {
	tx := locales.In(c.Locale())
	e := t.Layout.CommandEntry
	b := ui.ButtonBase(c).Attach(ui.AnchorCenter, ui.AnchorCenter).Size(e.Width, e.Height).
		Radius(t.Radius.Md).Background(t.Color.Raised).Border(1, t.Color.Hairline).
		Padding(0, theme.Space(2), 0, theme.Space(3)).Gap(theme.Space(2)).AlignItems(ui.Center).
		Label(tx.PaletteOpen()).TextColor(t.Color.TextMuted)
	if b.Hovered() {
		b.Border(1, t.Color.Border)
	}
	if b.Clicked() {
		togglePalette(m)
	}
	b.Children(func() {
		icons.Icon(c, icons.Search, t.Icon.Small)
		text(c, tx.PalettePlaceholder(), t.Type.Label, t.Color.TextMuted).FontWeight(t.Type.Body.Weight).Grow(1)
		kbd(c, t, m.Settings.ShortcutFor(ShortcutPalette).String())
	})
}

// kbd builds a shortcut hint.
func kbd(c *ui.Context, t *theme.Tokens, keys string) ui.Element {
	k := t.Kbd
	return ui.Box(c).Shrink(0).Padding(0, theme.Space(1.25)).Radius(k.Radius).Border(1, k.Border).Children(func() {
		mono(c, t, keys, t.Type.Caption, k.Text).FontSize(t.Type.Caption.Size - 1).LineHeight(1.6)
	})
}

// connColor is the dot of a connection's state.
func connColor(t *theme.Tokens, s ConnState) ui.Color {
	switch s {
	case ConnConnecting, ConnReconnecting:
		return t.Color.Warning
	case ConnDisconnected:
		return t.Color.Danger
	case ConnIdle:
		return t.Color.TextMuted
	}
	return t.Color.Success
}

// statusBar builds the status bar (§2.1): the connection, the tunnel
// button, the compact activity bar while the right island is hidden, and the agents'
// usage (§9.21), the helper's version opening About (§11.2) and the
// terminal's size at the right.
func statusBar(c *ui.Context, t *theme.Tokens, m *Model) {
	tx := locales.In(c.Locale())
	ui.Row(c).Height(t.Layout.StatusBar).Shrink(0).Padding(0, theme.Space(3.5)).Gap(theme.Space(3.5)).
		AlignItems(ui.Center).Children(func() {
		connStatus(c, t, m)
		if m.Page == PageSettings {
			grow(c)
			if m.Settings.File != "" {
				text(c, tx.SettingsSavedAt(m.Settings.File), t.Type.Caption, t.Color.TextMuted)
			}
			return
		}
		// Connected, the tunnel panel is there to open a tunnel or preview a
		// port by hand even before any tunnel; down, while tunnels remain.
		if len(m.Tunnels) > 0 || m.Host.State == ConnConnected && m.Host.Alias != "" {
			rule(c, t, 12)
			tunnelsButton(c, t, m)
		}
		if m.Panes.RightHidden {
			rule(c, t, 12)
			compactBar(c, t, m)
		}
		grow(c)
		statusUsage(c, t, m)
		statusUpdate(c, t, m)
		if m.Helper.State == HelperReady && m.Helper.Version != "" {
			aboutEntry(c, t, m)
		}
		// Short and exact: the warnings at the left give way instead.
		if w := m.Watched(); w != "" && !m.noTerminal(w) && m.TermSize.Cols > 0 {
			mono(c, t, strconv.Itoa(m.TermSize.Cols)+"×"+strconv.Itoa(m.TermSize.Rows), t.Type.Caption, t.Color.TextMuted).Shrink(0)
		}
	})
}

// connStatus is the connection's state at the left of the status bar
// (§9.10).
func connStatus(c *ui.Context, t *theme.Tokens, m *Model) {
	tx := locales.In(c.Locale())
	alias := textsafe.Line(m.Host.Alias, 64)
	var s string
	switch m.Host.State {
	case ConnConnecting, ConnReconnecting:
		switch {
		case m.Host.Passphrase != nil:
			s = tx.ConnNeedPassphrase()
		case m.Host.State == ConnConnecting:
			s = tx.ConnConnecting(alias)
		default:
			s = tx.ConnReconnecting(max(m.Host.Attempt, 1), int(m.Host.RetryIn/time.Second))
		}
	case ConnDisconnected:
		s = problemText(tx, m.Host.Problem, alias)
	case ConnIdle:
		s = tx.ConnIdle()
	default:
		if ms := m.Host.Latency.Milliseconds(); m.Host.Latency > 0 {
			s = tx.StatusConnected(alias, int(max(ms, 1)))
		} else {
			s = tx.StatusConnectedPlain(alias)
		}
	}
	ui.Row(c).Gap(theme.Space(1.5)).AlignItems(ui.Center).Shrink(0).Children(func() {
		switch m.Host.State {
		case ConnConnecting, ConnReconnecting:
			// A spinner while it tries; a dot once it settles (§9.10).
			widget.Spinner(c, t.Icon.Small, connColor(t, m.Host.State), time.Time{}, false)
		default:
			dot(c, 6, connColor(t, m.Host.State))
		}
		text(c, s, t.Type.Caption, t.Color.TextMuted)
		// Retry now while a retry waits; reconnect once it stopped. Before
		// the window ever connected, the start page's host rows do that.
		label := ""
		switch {
		case m.Host.State == ConnReconnecting:
			label = tx.ConnRetryNow()
		case m.Host.State == ConnDisconnected && !m.Start:
			label = tx.ConnReconnect()
		}
		if m.Host.State == ConnDisconnected && m.Host.Detail != nil &&
			widget.Button(c, widget.Ghost, tx.ConnDetails(), widget.Compact()).Shrink(0).Clicked() {
			m.conn.details = true
		}
		if label != "" && widget.Button(c, widget.Ghost, label, widget.Compact()).Shrink(0).Clicked() {
			m.do(Action{Kind: DoRetryConnection})
		}
	})
	// A connection without channel A works, but agents cannot reach the
	// terminal: a Warning dot and a sentence (§9.10).
	if m.Host.State == ConnConnected && m.ChannelA == ChanAUnavailable {
		rule(c, t, 12)
		ui.Row(c).Gap(theme.Space(1.5)).AlignItems(ui.Center).Shrink(1).MinWidth(0).Children(func() {
			dot(c, 6, t.Color.Warning)
			text(c, tx.ConnChannelAUnavailable(), t.Type.Caption, t.Color.TextMuted).Shrink(1).MinWidth(0)
		})
	}
	if m.Host.State == ConnConnected {
		helperStatus(c, t, m)
	}
}

// helperStatus is the helper's state after the connection's (§9.10): the
// upload while this build's helper is deployed; a Warning dot and a
// sentence when no helper can run on the server, with a Retry button when
// trying again may help. A helper that runs shows its version at the
// right of the bar instead.
func helperStatus(c *ui.Context, t *theme.Tokens, m *Model) {
	tx := locales.In(c.Locale())
	h := m.Helper
	switch h.State {
	case HelperDeploying:
		rule(c, t, 12)
		ui.Row(c).Gap(theme.Space(1.5)).AlignItems(ui.Center).Shrink(1).MinWidth(0).Children(func() {
			icon(c, icons.Upload, t.Icon.Small, t.Color.TextMuted)
			text(c, tx.HelperDeploying(textsafe.Line(h.Version, 32), textsafe.Line(h.Arch, 16)), t.Type.Caption, t.Color.TextMuted).
				Shrink(1).MinWidth(0)
			widget.Progress(c, 64, h.Progress)
		})
	case HelperUnsupported, HelperFailed:
		rule(c, t, 12)
		ui.Row(c).Gap(theme.Space(1.5)).AlignItems(ui.Center).Shrink(1).MinWidth(0).Children(func() {
			dot(c, 6, t.Color.Warning)
			s := tx.HelperFailed()
			if h.State == HelperUnsupported {
				// What uname said: the server's words.
				s = tx.HelperUnsupported(textsafe.Line(h.Arch, 32))
			}
			text(c, s, t.Type.Caption, t.Color.TextMuted).Shrink(1).MinWidth(0)
			if h.State == HelperFailed && widget.Button(c, widget.Ghost, tx.HelperRetry(), widget.Compact()).Shrink(0).Clicked() {
				m.do(Action{Kind: DoRedeployHelper})
			}
		})
	}
}

// problemText says why the connection is down (§9.10).
func problemText(tx locales.Messages, p ConnProblem, alias string) string {
	switch p {
	case ProblemUnreachable:
		return tx.ConnUnreachable(alias)
	case ProblemHostKey:
		return tx.ConnHostKeyUnknown()
	case ProblemHostKeyChanged:
		return tx.ConnHostKeyChanged()
	case ProblemAuth:
		return tx.ConnAuthFailed()
	case ProblemNoIdentity:
		return tx.ConnNoIdentity()
	case ProblemPassphrase:
		return tx.ConnPassphraseMissing()
	case ProblemPassphraseWrong:
		return tx.ConnPassphraseWrong()
	case ProblemFailed:
		return tx.ConnFailed(alias)
	}
	return tx.ConnDisconnected()
}

// showNotices shows the app's notices as toasts and clears them. A notice
// shown again while its toast is up shows that toast anew instead of
// stacking another; a download's notices share one toast by their Key,
// "saved" taking the place of "downloading". scope comes first in the
// toasts' IDs: another server's (ADR-0088).
func showNotices(c *ui.Context, m *Model, scope string) {
	if len(m.Notices) == 0 {
		return
	}
	tx := locales.In(c.Locale())
	for _, n := range m.Notices {
		ts := ui.Toast{ID: scope + "notice-" + strconv.Itoa(int(n.Text)), Title: noticeText(tx, n), Type: widget.ToastInfo}
		switch n.Level {
		case NoticeError:
			ts.Type = widget.ToastError
		case NoticeSuccess:
			ts.Type = widget.ToastSuccess
		case NoticeWarning:
			ts.Type = widget.ToastWarning
		}
		if n.Text == NoticeAgent {
			// Under the agent's name, its words quoted (§3.2 rule 7).
			ts.Title = agentName(tx, m.SessionTitle(n.Session))
			ts.Description = agentNotice(tx, n)
			ts.ID = scope + "agent-" + strconv.Itoa(int(n.Text)) + "-" + n.Key
			ts.Timeout = 6 * time.Second
			c.AddToast(ts)
			continue
		}
		if n.Key != "" {
			ts.ID = scope + "download-" + n.Key
		}
		switch n.Text {
		case NoticeDownloading:
			// It stays until the download's end takes its place.
			ts.Timeout = -1
		case NoticeDownloaded:
			local := n.Arg
			ts.Timeout = 8 * time.Second
			ts.Action = tx.NoticeShowInFolder()
			ts.OnAction = func() { m.do(Action{Kind: DoRevealDownload, Path: local}) }
		case NoticeZoom:
			// A glance as it changes: each press takes the place of the last.
			ts.Timeout = 1500 * time.Millisecond
		}
		if ts.Title != "" {
			c.AddToast(ts)
		}
	}
	m.Notices = nil
}

// agentName is who an agent's toast is from: its session, by what its row
// calls it, or an agent of no known session. Session names and titles are
// untrusted server text.
func agentName(tx locales.Messages, session string) string {
	if s := textsafe.Line(session, 48); s != "" {
		return s
	}
	return tx.NoticeUnknownAgent()
}

// agentNoticeLines is how many lines of an agent's notification a toast
// shows (§3.2 rule 7: six in a place of many lines).
const agentNoticeLines = 6

// agentNotice is what an agent's toast says under its name: the
// notification quoted, its title on a line of its own, then how many more
// merged into it.
func agentNotice(tx locales.Messages, n Notice) string {
	said := textsafe.Block(n.Arg, proto.MaxNotifyBody)
	if title := textsafe.Line(n.Title, proto.MaxNotifyTitle); title != "" {
		said = title + "\n" + said
	}
	if lines := strings.Split(said, "\n"); len(lines) > agentNoticeLines {
		said = strings.Join(lines[:agentNoticeLines], "\n") + "…"
	}
	said = tx.SessionQuote(said)
	if n.More > 0 {
		said += "\n" + tx.NotifyMore(n.More)
	}
	return said
}

// localPath shows a path on this machine elided in its middle, as
// MiddlePath does a server's.
func localPath(p string, limit int) string {
	return strings.ReplaceAll(textsafe.MiddlePath(strings.ReplaceAll(p, `\`, "/"), limit), "/", `\`)
}

// noticeText is what a notice says; a file's name and a local path in it
// are shown as untrusted text, on one line (§3.2 rule 7).
func noticeText(tx locales.Messages, notice Notice) string {
	switch n := notice.Text; n {
	case NoticeDownloading:
		return tx.NoticeDownloading(textsafe.Line(notice.Arg, 64))
	case NoticeDownloaded:
		return tx.NoticeDownloaded(localPath(notice.Arg, 64))
	case NoticeDownloadFailed:
		return tx.NoticeDownloadFailed(textsafe.Line(notice.Arg, 64))
	case NoticeTunnelUnavailable:
		return tx.TunnelUnavailable()
	case NoticeTunnelFailed:
		return tx.TunnelFailed()
	case NoticePickDest:
		return tx.PickErrorDest()
	case NoticeZoom:
		switch notice.Area {
		case ZoomTerminal:
			return tx.NoticeZoomTerminal(notice.Count)
		case ZoomChat:
			return tx.NoticeZoomChat(notice.Count)
		}
		return tx.NoticeZoom(notice.Count)
	case NoticeUploadFailed:
		return tx.NoticeUploadFailed(textsafe.Line(notice.Arg, 64))
	case NoticeUploadFolder:
		return tx.NoticeUploadFolder()
	case NoticeUploadRead:
		return tx.NoticeUploadRead()
	case NoticeUploadOffline:
		return tx.NoticeUploadOffline()
	case NoticeUploadPath:
		return tx.NoticeUploadPath()
	case NoticeUploadNoImage:
		return tx.NoticeUploadNoImage()
	case NoticeImageCopied:
		return tx.NoticeImageCopied()
	case NoticeImageCopyFailed:
		return tx.NoticeImageCopyFailed()
	case NoticeCommitCopyFailed:
		return tx.NoticeCommitCopyFailed()
	case NoticeChatAttachMost:
		return tx.NoticeChatAttachMost(notice.Count)
	case NoticeNewCommand:
		return tx.NoticeNewCommand()
	case NoticeNewUnavailable:
		return tx.NoticeNewUnavailable()
	case NoticeNewFailed:
		return tx.NoticeNewFailed()
	case NoticeResumeInvalid:
		return tx.NoticeResumeInvalid()
	case NoticeResumeCommand:
		return tx.NoticeResumeCommand()
	case NoticeCloseUnavailable:
		return tx.NoticeCloseUnavailable()
	case NoticeCloseFailed:
		return tx.NoticeCloseFailed()
	case NoticeRenameUnavailable:
		return tx.NoticeRenameUnavailable()
	case NoticeRenameName:
		return tx.NoticeRenameName()
	case NoticeRenameFailed:
		return tx.NoticeRenameFailed()
	case NoticeHistoryFailed:
		return tx.NoticeHistoryFailed()
	case NoticeClipboard:
		// What the user copied: the agent's label quoted, never the text.
		if label := textsafe.Line(notice.Arg, proto.MaxClipboardLabel); label != "" {
			return tx.NoticeCopiedLabel(tx.SessionQuote(label), notice.Count)
		}
		return tx.NoticeCopied(notice.Count)
	case NoticeWorktreeCreated:
		return tx.NoticeWorktreeCreated(textsafe.Line(notice.Arg, 64))
	case NoticeWorktreeRemoved:
		return tx.NoticeWorktreeRemoved(textsafe.Line(notice.Arg, 64))
	case NoticeWorktreeFailed:
		return tx.NoticeWorktreeFailed()
	case NoticeWorktreeDirty:
		return tx.NoticeWorktreeDirty()
	case NoticeWorktreeUnmerged:
		return tx.NoticeWorktreeUnmerged()
	case NoticeWorktreeBusy:
		return tx.NoticeWorktreeBusy()
	case NoticeWorktreeChanged:
		return tx.NoticeWorktreeChanged()
	case NoticeWorktreeInUse:
		return tx.NoticeWorktreeInUse()
	case NoticeWorktreeRemovedBranchKept:
		return tx.NoticeWorktreeRemovedBranchKept(textsafe.Line(notice.Arg, 64))
	case NoticeWorktreeRemovedBranchUncertain:
		return tx.NoticeWorktreeRemovedBranchUncertain(textsafe.Line(notice.Arg, 64))
	case NoticeWorktreeRemovedWarning:
		return tx.NoticeWorktreeRemovedWarning()
	case NoticeCoordinatorSystem:
		return tx.NoticeCoordinatorSystem()
	case NoticeSaveFailed:
		return tx.NoticeSaveFailed(textsafe.Line(notice.Arg, 64))
	case NoticeWorktreeCreatedNotIgnored:
		return tx.NoticeWorktreeCreatedNotIgnored(textsafe.Line(notice.Arg, 64))
	}
	return ""
}
