package app

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"net/url"
	"time"

	"glaterm/internal/chana"
	"glaterm/internal/proto"
	"glaterm/internal/textsafe/urltext"
	"glaterm/internal/ui/view"
	"glaterm/internal/ui/widget"
)

type previewResult struct {
	warnings []string
	err      error
}

type previewLoad struct {
	url      string
	done     chan previewResult
	stop     func()
	finished bool
}

type previewTab struct {
	id, owner string
	page      Page
	model     *view.Preview
	load      *previewLoad
	// For an unassigned tab (§9.11.7): the agent that opened it, its
	// directory, as the call said, and when.
	agent, dir string
	at         time.Time
}

func previewTitle(raw string) string {
	if u, err := urltext.Parse(raw); err == nil {
		return u.Host
	}
	return ""
}

// activityURL is a URL as the activity stream keeps it: scheme, host and
// path, without the query, fragment and userinfo, which may carry a token
// (docs/DESIGN.md §3.2 rule 6).
func activityURL(raw string) string {
	if u, err := urltext.Parse(raw); err == nil {
		return u.Activity()
	}
	return ""
}

func errorReason(err error) string {
	var pe *proto.Error
	if errors.As(err, &pe) {
		return pe.Reason()
	}
	return "error"
}

// rightPane returns the owner's pane without selecting it. Only UI callers
// access these panes; AfterFrame saves the view's own selection changes.
func (a *App) rightPane(owner string) *view.RightPane {
	if owner == a.rightSession {
		return &a.m.Right
	}
	if a.rights[owner] == nil {
		a.rights[owner] = &view.RightPane{Chosen: -1}
	}
	return a.rights[owner]
}

func (a *App) ShowPreview(ctx context.Context, p chana.Preview) ([]string, error) {
	done := make(chan previewResult, 1)
	a.o.Platform.Post(func() {
		if ctx.Err() != nil {
			return
		}
		if a.shutdown || a.ctx.Err() != nil {
			done <- previewResult{err: context.Canceled}
			return
		}
		a.AfterFrame()
		// Channel A can create the same localhost tunnel before a port click.
		if u, err := url.Parse(p.AgentURL); err == nil && u.Hostname() == "localhost" && a.current != nil && a.live(a.current) {
			a.portForwarded(a.current, p.Remote, p.Local)
		}
		defer a.syncPortPreviews()
		// Content for no session the window can tell waits in the
		// Unassigned tab (protocol §5.6 rule 1, DESIGN §9.11.7).
		owner := unownedOwner
		if p.Session != nil {
			owner = p.Session.Name
		}
		right := a.rightPane(owner)
		var tab *previewTab
		for _, t := range right.Tabs {
			// Only an agent's tab the user has not pinned is reused: the
			// others are the user's, and agent content opens beside them
			// (protocol §5.6 rule 3, docs/DESIGN.md §3.2 rule 4).
			if t.Preview != nil && t.Agent && !t.Pinned && t.Preview.URL == p.URL {
				tab = a.pages[t.ID]
				break
			}
		}
		if tab == nil {
			var err error
			tab, err = a.newPreview(owner, p, true)
			if err != nil {
				done <- previewResult{err: err}
				return
			}
		}
		a.previewIDs[p.ID] = tab.id
		if owner != a.m.Shown && owner != unownedOwner {
			// Content for a session not in front: its row says so until
			// the user shows it (protocol §5.6 rule 1, DESIGN §9.2).
			a.editSession(owner, func(s *widget.Session) { s.Unread++ })
		}
		for i := range right.Tabs {
			if right.Tabs[i].ID == tab.id {
				right.Tabs[i].Title = p.Title
				if p.Title == "" {
					right.Tabs[i].Title = previewTitle(p.AgentURL)
				}
			}
		}
		if owner == unownedOwner {
			a.syncUnowned()
		}
		if old := tab.load; old != nil {
			a.finishLoad(old, previewResult{warnings: []string{"superseded by a newer preview"}})
		}
		if !p.Reload && tab.page.URL() == p.URL {
			tab.model.State, tab.model.Failure = view.PreviewLoaded, ""
			done <- previewResult{}
			return
		}
		load := a.beginLoad(tab, p.URL, done)
		if err := tab.page.LoadURL(p.URL); err != nil {
			a.loaded(tab, load.url, err)
		}
	})
	select {
	case r := <-done:
		return r.warnings, r.err
	case <-ctx.Done():
		return nil, ctx.Err()
	case <-a.ctx.Done():
		return nil, context.Canceled
	}
}

// newPreview creates a page and its tab on the UI thread. Only agent tabs
// participate in the agent limit and its background-tab eviction policy.
func (a *App) newPreview(owner string, p chana.Preview, agent bool) (*previewTab, error) {
	right := a.rightPane(owner)
	page, err := a.o.Platform.NewPage()
	if err != nil {
		return nil, proto.Errorf(proto.CodeNotReady, "the preview page is unavailable")
	}
	if agent {
		count, oldest := 0, -1
		for i, t := range right.Tabs {
			if t.Agent {
				count++
				if oldest < 0 && !t.Pinned && i != right.Chosen {
					oldest = i
				}
			}
		}
		if count >= 5 {
			if oldest < 0 {
				page.Destroy()
				return nil, proto.Errorf(proto.CodeNotReady, "all preview tabs are pinned or selected")
			}
			a.destroyPage(right.Tabs[oldest].ID)
		}
	}
	id := a.nextTab("p", &a.nextPreview)
	model := &view.Preview{URL: p.URL, Remote: p.Remote, Local: p.Local, State: view.PreviewLoading, Page: page.View}
	tab := &previewTab{id: id, owner: owner, page: page, model: model, dir: p.Origin.CWD, at: a.now()}
	if p.Origin.Agent != nil {
		tab.agent = p.Origin.Agent.Kind
	}
	a.pages[id] = tab
	title := p.Title
	if title == "" {
		title = previewTitle(p.URL)
	}
	right.Tabs = append(right.Tabs, view.RightTab{ID: id, Kind: view.TabPreview, Agent: agent, Title: title, Preview: model})
	page.OnLoad(func(failedURL string, err error) { a.loaded(tab, failedURL, err) })
	return tab, nil
}

func (a *App) beginLoad(tab *previewTab, raw string, done chan previewResult) *previewLoad {
	if tab.load != nil {
		a.finishLoad(tab.load, previewResult{warnings: []string{"superseded by a newer preview"}})
	}
	load := &previewLoad{url: raw, done: done}
	tab.load = load
	tab.model.State, tab.model.Failure = view.PreviewLoading, ""
	load.stop = a.after(15*time.Second, func() {
		if !a.shutdown && a.pages[tab.id] == tab && tab.load == load && !load.finished {
			tab.model.State = view.PreviewSlow
		}
	})
	return load
}

func (a *App) finishLoad(load *previewLoad, r previewResult) {
	if load.finished {
		return
	}
	load.finished = true
	if load.stop != nil {
		load.stop()
	}
	if load.done != nil {
		load.done <- r
	}
}

func (a *App) loaded(tab *previewTab, failedURL string, err error) {
	if a.shutdown || a.pages[tab.id] != tab {
		return
	}
	load := tab.load
	a.pageState(tab)
	if load == nil || load.finished {
		return
	}
	if err != nil && failedURL != load.url && failedURL != tab.page.URL() {
		a.logf("ignored a stale preview load failure")
		return
	}
	// Success events also cover redirects, so only failures are URL-filtered.
	if err == nil {
		tab.model.State, tab.model.Failure = view.PreviewLoaded, ""
		a.finishLoad(load, previewResult{})
		return
	}
	detail := err.Error() // platform-provided description, never put in logs
	// WebView2 reports a page the server answered with an HTTP error as a
	// failed navigation, and shows it (AGENTS.md pitfalls): such a page
	// counts as shown. Probe only the original tunnel URL, never the
	// untrusted current page URL; httpStatus uses no proxy and follows
	// redirects only on the tunnel's origin.
	probe := a.probe
	go func() {
		status, answered := probe(a.ctx, load.url)
		a.o.Platform.Post(func() {
			if a.shutdown || a.pages[tab.id] != tab || tab.load != load || load.finished {
				return
			}
			if answered && status >= 400 {
				tab.model.State, tab.model.Failure = view.PreviewLoaded, ""
				a.finishLoad(load, previewResult{warnings: []string{fmt.Sprintf("the server answered HTTP %d", status)}})
			} else {
				tab.model.State, tab.model.Failure = view.PreviewFailed, detail
				a.finishLoad(load, previewResult{err: proto.Errorf(proto.CodeLoadFailed, "page failed to load").With("detail", detail)})
			}
		})
	}()
}

// httpStatus returns the status the server answers raw with, following
// redirects as the web view does while they stay on raw's origin, the
// tunnel's; a redirect elsewhere is not followed, and a redirect loop is no
// answer.
func httpStatus(ctx context.Context, raw string) (int, bool) {
	ctx, cancel := context.WithTimeout(ctx, 3*time.Second)
	defer cancel()
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, raw, nil)
	if err != nil {
		return 0, false
	}
	origin := req.URL.Scheme + "://" + req.URL.Host
	transport := &http.Transport{Proxy: nil, DisableKeepAlives: true}
	defer transport.CloseIdleConnections()
	client := &http.Client{Transport: transport, CheckRedirect: func(next *http.Request, via []*http.Request) error {
		if next.URL.Scheme+"://"+next.URL.Host != origin {
			return http.ErrUseLastResponse
		}
		if len(via) >= 10 {
			return errors.New("too many redirects")
		}
		return nil
	}}
	resp, err := client.Do(req)
	if err != nil {
		return 0, false
	}
	_ = resp.Body.Close()
	return resp.StatusCode, true
}

func (a *App) destroyPage(id string) {
	tab := a.pages[id]
	if tab == nil {
		return
	}
	delete(a.pages, id)
	defer a.syncPortPreviews()
	if tab.load != nil {
		a.finishLoad(tab.load, previewResult{err: context.Canceled})
	}
	tab.page.Destroy()
	right := a.rightPane(tab.owner)
	for i, t := range right.Tabs {
		if t.ID != id {
			continue
		}
		right.Tabs = append(right.Tabs[:i:i], right.Tabs[i+1:]...)
		switch {
		case i < right.Chosen:
			right.Chosen--
		case i == right.Chosen:
			right.Chosen = min(i, len(right.Tabs)-1)
		}
		break
	}
	if tab.owner == unownedOwner {
		a.syncUnowned()
	}
}

func (a *App) pageAction(action view.Action) {
	tab := a.pages[action.Tab]
	if tab == nil {
		return
	}
	switch action.Kind {
	case view.DoPreviewOpenBrowser:
		// What the address bar shows: the host shown is the host the
		// browser visits (docs/DESIGN.md §3.2 rule 7).
		raw := tab.model.URL
		if tab.model.Current != "" {
			raw = tab.model.Current
		}
		a.o.Platform.OpenExternal(raw)
	case view.DoPreviewReload:
		// After a failed load the page's own URL is the platform's (an
		// error page, or none): Retry loads the preview's URL again.
		// Otherwise Reload keeps where the user navigated to.
		failed := tab.model.State == view.PreviewFailed
		a.beginLoad(tab, tab.model.URL, nil)
		if failed {
			if err := tab.page.LoadURL(tab.model.URL); err != nil {
				a.loaded(tab, tab.model.URL, err)
			}
		} else {
			tab.page.Reload()
		}
	case view.DoPreviewBack:
		tab.page.GoBack()
	case view.DoPreviewForward:
		tab.page.GoForward()
	}
	a.pageState(tab)
}

// pageState copies what the toolbar shows of the page: whether it can go
// back and forward, and where it is, an http or https URL, parsed. Pages
// and the links the user clicks navigate on their own, and the address bar
// follows them (docs/DESIGN.md §3.2 rule 7).
func (a *App) pageState(tab *previewTab) {
	tab.model.CanBack, tab.model.CanForward = tab.page.CanGoBack(), tab.page.CanGoForward()
	if u, err := urltext.Parse(tab.page.URL()); err == nil && (u.Scheme == "http" || u.Scheme == "https") {
		tab.model.Current = u.String()
	}
}
