package app

import (
	"cmp"
	"context"
	"crypto/rand"
	"encoding/hex"
	"errors"
	"net"
	"net/url"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"

	"phroura/internal/cdpgate"
	"phroura/internal/chana"
	"phroura/internal/proto"
	"phroura/internal/tunnel"
	"phroura/internal/ui/view"
	"phroura/internal/ui/widget"
)

// connBrowser is browser control on one SSH connection (ADR-0035, protocol
// §5.7): channel A's chana.Browser and the gateway's cdpgate.Host. Its
// endpoints share the connection's one remote forward. Its methods run on
// channel A's and the gateway's goroutines; what touches the right pane
// posts to the UI thread.
type connBrowser struct {
	a  *App
	c  *connection
	gw *cdpgate.Gateway

	fwdMu   sync.Mutex // held while asking sshd for the forward
	forward net.Listener

	mu        sync.Mutex
	port      int // the forward's port on the server, 0 before it
	endpoints map[sessionIdentity]*browserEndpoint
	byEP      map[*cdpgate.Endpoint]*browserEndpoint
	closed    bool
}

// browserEndpoint is a session's endpoint and what the terminal keeps of
// it. Its tabs live in the right pane; tabs here is what channel A's
// goroutines may read of them.
type browserEndpoint struct {
	b      *connBrowser
	ep     *cdpgate.Endpoint
	id     sessionIdentity
	result proto.BrowserAttachResult

	mu     sync.Mutex
	caller chana.BrowserCaller
	hosts  map[string]bool // local network hosts the user allowed once
	tabs   map[string]browserTabInfo
}

// browserTabInfo is an agent tab as browser.handoff's card shows it.
type browserTabInfo struct {
	tab, host string
	user      bool
}

// browserTab is what makes a preview tab an agent's browser tab. UI thread.
type browserTab struct {
	b      *connBrowser
	e      *browserEndpoint // nil once its endpoint ended: the user's then
	target string           // its CDP target, "" while it is being made
	marker string           // the address it was made at, to find its target
	user   bool             // the user drives it (§5.7)
}

func newConnBrowser(a *App, c *connection) *connBrowser {
	b := &connBrowser{a: a, c: c, endpoints: map[sessionIdentity]*browserEndpoint{}, byEP: map[*cdpgate.Endpoint]*browserEndpoint{}}
	b.gw = cdpgate.New(b, a.o.Logf)
	return b
}

func (b *connBrowser) channel() *chana.Channel {
	b.c.mu.Lock()
	defer b.c.mu.Unlock()
	return b.c.channel
}

// State is the switch's (§5.3): the setting, and whether WebView2 was
// started with a debugging port for it.
func (b *connBrowser) State() chana.BrowserState {
	switch {
	case !b.a.browserOn.Load():
		return chana.BrowserOff
	case b.a.o.BrowserPort == 0:
		return chana.BrowserRestart
	}
	return chana.BrowserOn
}

// identity is the caller's session identity on the snapshot (§5.3).
func (b *connBrowser) identity(c chana.BrowserCaller) (sessionIdentity, string, bool) {
	if c.Session == nil {
		return sessionIdentity{}, "", false
	}
	id, socket, ok := b.a.permissionSessionIdentity(c.Session.Name)
	return id, socket, ok && c.SessionIdentity == (chana.SessionIdentity{Socket: socket, ID: id.ID, Created: id.Created})
}

func (b *connBrowser) live(id sessionIdentity) *browserEndpoint {
	b.mu.Lock()
	defer b.mu.Unlock()
	e := b.endpoints[id]
	if e == nil {
		return nil
	}
	select {
	case <-e.ep.Done():
		return nil
	default:
	}
	return e
}

func (b *connBrowser) Endpoint(c chana.BrowserCaller) (proto.BrowserAttachResult, bool) {
	id, _, ok := b.identity(c)
	if !ok {
		return proto.BrowserAttachResult{}, false
	}
	e := b.live(id)
	if e == nil {
		return proto.BrowserAttachResult{}, false
	}
	e.mu.Lock()
	e.caller = c
	e.mu.Unlock()
	r := e.result
	r.Created = false
	return r, true
}

func (b *connBrowser) Attach(ctx context.Context, c chana.BrowserCaller) (proto.BrowserAttachResult, error) {
	id, socket, ok := b.identity(c)
	if !ok {
		return proto.BrowserAttachResult{}, proto.Errorf(proto.CodePolicyDenied, "browser control needs the caller's Phroura session (unresolved)").With("cause", proto.SpawnCauseUnresolved)
	}
	if r, ok := b.Endpoint(c); ok {
		return r, nil
	}
	port, err := b.ensureForward()
	if err != nil {
		return proto.BrowserAttachResult{}, err
	}
	ep, err := b.gw.NewEndpoint(c.Session.Name)
	if err != nil {
		return proto.BrowserAttachResult{}, proto.ErrClosed
	}
	e := &browserEndpoint{b: b, ep: ep, id: id, caller: c, hosts: map[string]bool{}, tabs: map[string]browserTabInfo{},
		result: proto.BrowserAttachResult{
			CDPURL:  "ws://" + net.JoinHostPort("127.0.0.1", strconv.Itoa(port)) + ep.Path(),
			Session: proto.BrowserSessionName(socket, id.ID, id.Created),
			Created: true,
		}}
	b.mu.Lock()
	// The switch again, under the lock closeEndpoints lists them by: turned
	// off while the forward was being set up, no endpoint outlives it
	// (§5.3).
	if b.closed || !b.a.browserOn.Load() {
		b.mu.Unlock()
		ep.Close()
		return proto.BrowserAttachResult{}, proto.ErrClosed
	}
	if old := b.endpoints[id]; old != nil {
		old.ep.Close()
	}
	b.endpoints[id] = e
	b.byEP[ep] = e
	b.mu.Unlock()
	go func() {
		<-ep.Done()
		b.mu.Lock()
		if b.endpoints[id] == e {
			delete(b.endpoints, id)
		}
		delete(b.byEP, ep)
		b.mu.Unlock()
		b.a.o.Platform.Post(func() { b.a.browserEndpointEnded(e) })
	}()
	return e.result, nil
}

// ensureForward asks sshd once a connection for the forward the endpoints
// share, bound to the server's loopback (§5.7).
func (b *connBrowser) ensureForward() (int, error) {
	b.fwdMu.Lock()
	defer b.fwdMu.Unlock()
	b.mu.Lock()
	port, closed := b.port, b.closed
	b.mu.Unlock()
	if closed || b.c.ctx.Err() != nil {
		return 0, proto.ErrClosed
	}
	if port != 0 {
		return port, nil
	}
	l, port, err := tunnel.RemoteLoopback(b.c.client)
	if err != nil {
		if b.c.ctx.Err() != nil {
			return 0, proto.ErrClosed
		}
		b.a.logf("browser control: the server refused the remote forward (%T)", err)
		return 0, proto.Errorf(proto.CodeUnsupported, "%s", proto.BrowserNoForwardMessage)
	}
	b.mu.Lock()
	if b.closed {
		b.mu.Unlock()
		l.Close()
		return 0, proto.ErrClosed
	}
	b.forward, b.port = l, port
	b.mu.Unlock()
	go b.gw.Serve(l)
	return port, nil
}

// close ends browser control on the connection: its endpoints end, which
// gives their tabs to the user, and so does the forward.
func (b *connBrowser) close() {
	b.mu.Lock()
	b.closed = true
	l := b.forward
	b.mu.Unlock()
	b.gw.Close()
	if l != nil {
		l.Close()
	}
}

// closeEndpoints ends every endpoint, the connection staying: browser
// control was turned off (§5.3).
func (b *connBrowser) closeEndpoints() {
	b.mu.Lock()
	eps := make([]*browserEndpoint, 0, len(b.endpoints))
	for _, e := range b.endpoints {
		eps = append(eps, e)
	}
	b.mu.Unlock()
	for _, e := range eps {
		e.ep.Close()
	}
}

// retain ends the endpoints of sessions the snapshot no longer has (§5.5).
func (b *connBrowser) retain(snap proto.TmuxSnapshot) {
	alive := map[sessionIdentity]bool{}
	for _, s := range snap.Sessions {
		alive[sessionIdentity{s.ID, s.Created}] = true
	}
	b.mu.Lock()
	var gone []*browserEndpoint
	for id, e := range b.endpoints {
		if !alive[id] {
			gone = append(gone, e)
		}
	}
	b.mu.Unlock()
	for _, e := range gone {
		e.ep.Close()
	}
}

func (b *connBrowser) endpointOf(ep *cdpgate.Endpoint) *browserEndpoint {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.byEP[ep]
}

func (b *connBrowser) HandoffTab(c chana.BrowserCaller) (chana.BrowserTab, bool) {
	id, _, ok := b.identity(c)
	if !ok {
		return chana.BrowserTab{}, false
	}
	e := b.live(id)
	if e == nil {
		return chana.BrowserTab{}, false
	}
	last := e.ep.LastTab()
	e.mu.Lock()
	defer e.mu.Unlock()
	info, ok := e.tabs[last]
	if !ok || info.tab == "" {
		return chana.BrowserTab{}, false
	}
	return chana.BrowserTab{ID: info.tab, Host: info.host, User: info.user}, true
}

// Allowed and Allow are the hosts the user allowed once for this endpoint
// (chana.BrowserHosts).
func (e *browserEndpoint) Allowed(host string) bool {
	e.mu.Lock()
	defer e.mu.Unlock()
	return e.hosts[host]
}

func (e *browserEndpoint) Allow(host string) {
	e.mu.Lock()
	defer e.mu.Unlock()
	e.hosts[host] = true
}

func (e *browserEndpoint) callerOf() chana.BrowserCaller {
	e.mu.Lock()
	defer e.mu.Unlock()
	return e.caller
}

func (e *browserEndpoint) setTab(target string, info browserTabInfo) {
	e.mu.Lock()
	defer e.mu.Unlock()
	if info.tab == "" {
		delete(e.tabs, target)
		return
	}
	e.tabs[target] = info
}

// Upstream is WebView2's DevTools port (cdpgate.Host). WebView2 starts its
// browser process with the first web view and ends it with the last, so
// with no page open nothing listens there: a blank page that never shows
// starts it, and the port is asked again until ctx ends.
func (b *connBrowser) Upstream(ctx context.Context) (string, error) {
	port := b.a.o.BrowserPort
	if port == 0 {
		return "", errors.New("browser control: no debugging port")
	}
	up, err := cdpgate.BrowserURL(ctx, port)
	if err == nil {
		return up, nil
	}
	b.a.o.Platform.Post(b.a.keepBrowser)
	for wait := 100 * time.Millisecond; ; wait = min(2*wait, time.Second) {
		select {
		case <-ctx.Done():
			return "", err
		case <-time.After(wait):
		}
		if up, err = cdpgate.BrowserURL(ctx, port); err == nil {
			return up, nil
		}
	}
}

// NewTab makes an agent tab in the session's right pane without showing it
// (§5.6), finds its target by the address it first loads (S19), then loads
// load (cdpgate.Host).
func (b *connBrowser) NewTab(ctx context.Context, ep *cdpgate.Endpoint, load string) (string, error) {
	e := b.endpointOf(ep)
	if e == nil {
		return "", cdpgate.ErrClosed
	}
	var random [12]byte
	rand.Read(random[:])
	marker := "about:blank#phroura-" + hex.EncodeToString(random[:])
	made := make(chan error, 1)
	var tab *previewTab
	b.a.o.Platform.Post(func() {
		var err error
		tab, err = b.a.newBrowserTab(e, marker)
		made <- err
	})
	select {
	case err := <-made:
		if err != nil {
			return "", err
		}
	case <-ctx.Done():
		return "", ctx.Err()
	}
	upstream, err := b.Upstream(ctx)
	target := ""
	if err == nil {
		target, err = cdpgate.FindTarget(ctx, upstream, marker)
	}
	b.a.o.Platform.Post(func() { b.a.browserTabFound(tab, target, load) })
	if err != nil {
		return "", err
	}
	return target, nil
}

// CloseTab closes a tab the client closed (cdpgate.Host).
func (b *connBrowser) CloseTab(ep *cdpgate.Endpoint, target string) {
	b.a.o.Platform.Post(func() {
		if tab := b.a.browserTabOf(ep, target); tab != nil {
			b.a.destroyAgentBrowserTab(tab)
		}
	})
}

func (a *App) destroyAgentBrowserTab(tab *previewTab) {
	right := a.rightPane(tab.owner)
	chosen := right.Chosen >= 0 && right.Chosen < len(right.Tabs) && right.Tabs[right.Chosen].ID == tab.id
	a.destroyRightTab(tab.id)
	// A browser client closing its own tab must not select the session's stats.
	if chosen && right.Chosen >= 0 && right.Tabs[right.Chosen].Kind == view.TabStats {
		right.Chosen = -1
	}
}

// CheckURL is §5.7's address rules for a command's URL (cdpgate.Host).
func (b *connBrowser) CheckURL(ctx context.Context, ep *cdpgate.Endpoint, raw string) (string, error) {
	e, ch := b.endpointOf(ep), b.channel()
	if e == nil || ch == nil {
		return "", errors.New("Phroura: the browser is not available")
	}
	caller := e.callerOf()
	load, tun, err := ch.BrowserLoad(ctx, caller, e, raw)
	if err != nil {
		return "", err
	}
	if tun != nil && caller.Session != nil {
		name := caller.Session.Name
		b.c.tunnels.Tag(tun.ID, tunnel.Agent, name)
		b.a.o.Platform.Post(func() {
			if b.a.live(b.c) {
				b.a.watchTunnels(b.c)
				b.a.syncTunnels(b.c)
			}
		})
	}
	return load, nil
}

// Reachable is §5.7's rule for what the tabs reach outside commands
// (cdpgate.Host).
func (b *connBrowser) Reachable(ep *cdpgate.Endpoint, raw string) bool {
	e, ch := b.endpointOf(ep), b.channel()
	if e == nil || ch == nil {
		return false
	}
	return ch.BrowserReachable(e.callerOf(), e, raw, b.tunnelPort)
}

// tunnelPort reports whether port is the local port of one of the
// connection's tunnels.
func (b *connBrowser) tunnelPort(port int) bool {
	if b.c.tunnels == nil {
		return false
	}
	for _, t := range b.c.tunnels.List() {
		if t.LocalPort == port {
			return true
		}
	}
	return false
}

// keepBrowser opens the blank page that keeps WebView2's browser process
// running while browser control has endpoints, unless a page is already
// open for it. It never shows and goes nowhere. UI thread.
func (a *App) keepBrowser() {
	if a.browserKeeper != nil || a.shutdown || !a.browserOn.Load() {
		return
	}
	page, err := a.o.Platform.NewPage()
	if err != nil {
		a.logf("browser control: no page to start the browser with")
		return
	}
	page.OnNavigate(func(string) bool { return false })
	if err := page.LoadURL("about:blank"); err != nil {
		page.Destroy()
		return
	}
	a.browserKeeper = page
}

// dropBrowserKeeper closes keepBrowser's page once no endpoint is left on
// the connection. UI thread.
func (a *App) dropBrowserKeeper() {
	if a.browserKeeper == nil {
		return
	}
	if c := a.current; c != nil && c.browser != nil && c.browser.endpointCount() > 0 && a.browserOn.Load() {
		return
	}
	a.browserKeeper.Destroy()
	a.browserKeeper = nil
}

func (b *connBrowser) endpointCount() int {
	b.mu.Lock()
	defer b.mu.Unlock()
	return len(b.endpoints)
}

// noHosts is the hosts of a tab whose endpoint ended: none beyond grants.
type noHosts struct{}

func (noHosts) Allowed(string) bool { return false }
func (noHosts) Allow(string)        {}

// newBrowserTab makes an agent's browser tab for e in its session's right
// pane, unselected, loading marker. UI thread.
func (a *App) newBrowserTab(e *browserEndpoint, marker string) (*previewTab, error) {
	if a.shutdown || !a.live(e.b.c) {
		return nil, cdpgate.ErrClosed
	}
	caller := e.callerOf()
	owner := unownedOwner
	if caller.Session != nil {
		owner = caller.Session.Name
	}
	tab, err := a.newPreview(owner, chana.Preview{URL: "about:blank", Origin: caller.Origin}, true)
	if err != nil {
		return nil, err
	}
	tab.browser = &browserTab{b: e.b, e: e, marker: marker}
	tab.model.Browser = &view.BrowserTab{Live: true}
	tab.model.State = view.PreviewLoaded
	tab.page.OnNavigate(func(raw string) bool { return a.browserNavigates(tab, raw) })
	if err := tab.page.LoadURL(marker); err != nil {
		a.destroyRightTab(tab.id)
		return nil, err
	}
	if !a.inFront(owner) && owner != unownedOwner {
		a.editSession(owner, func(s *widget.Session) { s.Unread++ })
	}
	a.syncBrowserMounts()
	return tab, nil
}

// browserTabFound records the target of a tab NewTab made and loads its
// first page, or closes it when its target was not found. UI thread.
func (a *App) browserTabFound(tab *previewTab, target, load string) {
	if tab == nil || a.previewTab(tab.id) != tab || tab.browser == nil {
		return
	}
	if target == "" {
		a.destroyAgentBrowserTab(tab)
		return
	}
	tab.browser.target = target
	a.syncBrowserTab(tab)
	if load != "" && load != "about:blank" {
		tab.model.URL = load
		tab.address = previewTitle(load)
		a.syncPreviewTitle(tab)
		if err := tab.page.LoadURL(load); err != nil {
			a.loaded(tab, load, err)
		}
	}
}

// browserTabOf returns ep's tab with target. UI thread.
func (a *App) browserTabOf(ep *cdpgate.Endpoint, target string) *previewTab {
	for _, t := range a.rightTabs {
		if tab, ok := t.(*previewTab); ok && tab.browser != nil && tab.browser.e != nil && tab.browser.e.ep == ep && tab.browser.target == target {
			return tab
		}
	}
	return nil
}

// browserNavigates decides a navigation of an agent tab LoadURL did not
// start, whoever started it (§5.7): http and https only, to where the tab
// may reach without asking. A local network host not yet allowed raises
// the card, once at a time. UI thread; it must not block.
func (a *App) browserNavigates(tab *previewTab, raw string) bool {
	bt := tab.browser
	if bt == nil {
		return false
	}
	if raw == "about:blank" || raw == bt.marker {
		return true
	}
	u, err := url.Parse(raw)
	if err != nil || (strings.ToLower(u.Scheme) != "http" && strings.ToLower(u.Scheme) != "https") {
		return false
	}
	ch := bt.b.channel()
	if ch == nil {
		return false
	}
	var hosts chana.BrowserHosts = noHosts{}
	caller := chana.BrowserCaller{}
	e := bt.e
	if e != nil {
		select {
		case <-e.ep.Done():
			e = nil
		default:
			hosts, caller = e, e.callerOf()
		}
	}
	if ch.BrowserReachable(caller, hosts, raw, bt.b.tunnelPort) {
		return true
	}
	host := strings.TrimSuffix(strings.ToLower(u.Hostname()), ".")
	if e != nil && proto.IsLocalNetworkHost(host) {
		a.worker(func() {
			// Busy: the session's card already waits; no second one.
			_, _ = ch.AskBrowserHost(caller, host, func() { e.Allow(host) })
		})
	}
	a.logf("browser control: a tab's navigation was cancelled (%s)", hostKind(host))
	return false
}

// hostKind says what kind of address a cancelled navigation went to, for
// the log, which keeps no address (DESIGN §3.2 rule 6).
func hostKind(host string) string {
	switch {
	case proto.IsLoopbackHost(host):
		return "loopback"
	case proto.IsLocalNetworkHost(host):
		return "local network"
	}
	return "other"
}

// syncBrowserTab tells the tab's endpoint what browser.handoff's card
// shows of it, and its model who drives it. UI thread.
func (a *App) syncBrowserTab(tab *previewTab) {
	bt := tab.browser
	if bt == nil {
		return
	}
	tab.model.Browser = &view.BrowserTab{Live: bt.e != nil, User: bt.user || bt.e == nil}
	if bt.e != nil && bt.target != "" {
		bt.e.setTab(bt.target, browserTabInfo{tab: tab.id, host: previewTitle(tab.page.URL()), user: bt.user})
	}
	a.syncBrowserMounts()
}

// browserControl hands tab to the user or back to the agent (§5.7). UI
// thread; the gateway's own work runs in a worker.
func (a *App) browserControl(tab *previewTab, user bool) {
	bt := tab.browser
	if bt == nil || bt.user == user && bt.e != nil {
		return
	}
	bt.user = user
	a.syncBrowserTab(tab)
	if bt.e == nil || bt.target == "" {
		return
	}
	ep, target, who := bt.e.ep, bt.target, cdpgate.Agent
	if user {
		who = cdpgate.User
	}
	a.worker(func() { _ = ep.SetControl(target, who) })
	if !user {
		a.browserHandedBack(tab)
	}
}

// browserEndpointEnded gives an ended endpoint's tabs to the user (§5.7).
// UI thread.
func (a *App) browserEndpointEnded(e *browserEndpoint) {
	for _, t := range a.rightTabs {
		if tab, ok := t.(*previewTab); ok && tab.browser != nil && tab.browser.e == e {
			tab.browser.e = nil
			tab.browser.user = true
			a.syncBrowserTab(tab)
		}
	}
	a.dropBrowserKeeper()
}

// releaseBrowser is a browser tab's part of closing it. The gateway
// forgets the tab a moment later, once the browser said the target is
// gone, so that the clients learn it (§5.7). UI thread.
func (a *App) releaseBrowser(tab *previewTab) {
	bt := tab.browser
	if bt == nil {
		return
	}
	a.endHandoffCards(tab.id)
	if e := bt.e; e != nil && bt.target != "" {
		target := bt.target
		e.setTab(target, browserTabInfo{})
		time.AfterFunc(2*time.Second, func() { e.ep.Forget(target) })
	}
	bt.e = nil
	a.syncBrowserMounts()
}

// syncBrowserState follows the setting: turned off, every endpoint ends and
// every browser.* card with them (§5.3). UI thread.
func (a *App) syncBrowserState() {
	on := a.m.Settings.BrowserControl
	a.m.Settings.BrowserControlRunning = a.o.BrowserPort != 0
	if a.browserOn.Swap(on) == on || on {
		return
	}
	if c := a.current; c != nil && c.browser != nil {
		// At once, without waiting for the connections they close
		// (cdpgate's Endpoint.Close).
		c.browser.closeEndpoints()
		if ch := c.browser.channel(); ch != nil {
			ch.EndBrowserRequests()
		}
	}
	a.dropBrowserKeeper()
	for id, card := range a.permissionCards {
		if isBrowserMethod(card.request.Method) {
			a.resolveCard(id, card.connection, card.request.End(chana.EndBrowserOff), false)
		}
	}
}

// syncBrowserMounts lays out the agent-driven tabs that do not show, under
// what shows, for the agent's clicks and screenshots to work (S19). UI
// thread.
func (a *App) syncBrowserMounts() {
	var tabs []*previewTab
	for _, t := range a.rightTabs {
		if tab, ok := t.(*previewTab); ok && tab.browser != nil && tab.browser.e != nil && !tab.browser.user {
			tabs = append(tabs, tab)
		}
	}
	// In the order they were made, lest the mounts trade places.
	slices.SortFunc(tabs, func(x, y *previewTab) int { return cmp.Compare(x.order, y.order) })
	a.m.Mounts = a.m.Mounts[:0]
	for _, tab := range tabs {
		a.m.Mounts = append(a.m.Mounts, view.Mount{Tab: tab.id, Page: tab.page.View})
	}
}
