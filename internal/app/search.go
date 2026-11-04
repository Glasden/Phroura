package app

import (
	"context"
	"slices"
	"time"

	"github.com/egoist/mygo/plugins/terminal"
	"github.com/egoist/mygo/ui"

	"phroura/internal/chanb"
	"phroura/internal/proto"
	"phroura/internal/ui/view"
)

// searchMode is what searches the terminal (ADR-0013): tmux's copy-mode, over
// channel B, or the plugin, which sees the screen it shows.
type searchMode uint8

const (
	searchNone searchMode = iota
	searchTmux
	searchPlugin
)

// terminalSearch is the search going on, UI thread.
type terminalSearch struct {
	mode       searchMode
	tab        *terminalTab
	generation uint64 // answers from before it are stale
	timer      func() // stops the find waiting for typing to pause
	text       string
	findSent   bool // a find was dispatched and may have entered copy-mode
}

// leftSearch is a pane a connection left in copy-mode as it went: the next
// connection to that host takes it out (§9.12).
type leftSearch struct{ host, session string }

// searchCall is one tmux.search call, in the order the user did them.
type searchCall struct {
	tab        *terminalTab
	connection *connection
	serve      *chanb.Client
	generation uint64
	params     proto.TmuxSearchParams
}

// Modifier-only events have no named key in mygo. Control combinations
// belong to copying, pasting and window/terminal shortcuts during a search.
func searchEndingKey(mods ui.Modifiers, key ui.Key) bool {
	return key != ui.KeyUnknown && mods&ui.Ctrl == 0
}

func (a *App) terminalSearchKey(tab *terminalTab, mods ui.Modifiers, key ui.Key) bool {
	if a.shutdown || tab.connection == nil || !a.live(tab.connection) || a.tabName(tab) != a.m.Search.Session || a.search.mode != searchTmux || a.search.tab != tab || !a.m.Search.Open || !searchEndingKey(mods, key) {
		return false
	}
	a.m.Search.Open = false
	a.stopSearch(true)
	// Outside a frame: the view has yet to see the bar go.
	a.o.Platform.Post(func() {})
	return true
}

func (a *App) terminalSearchStatus(tab *terminalTab, s terminal.SearchStatus) {
	if !a.shutdown && tab.connection != nil && a.live(tab.connection) && a.search.mode == searchPlugin && a.search.tab == tab && a.tabName(tab) == a.m.Search.Session {
		a.m.Search.Searched, a.m.Search.Total, a.m.Search.Selected = s.Text, s.Total, s.Selected
	}
}

func (a *App) cancelSearchTimer() {
	if a.search.timer != nil {
		a.search.timer()
		a.search.timer = nil
	}
}

// stopSearch invalidates even an in-flight result. Its end request keeps
// its place after the running call, before a newly opened search's find.
func (a *App) stopSearch(end bool) {
	a.cancelSearchTimer()
	if a.search.mode == searchTmux && end && a.search.findSent {
		a.queueSearch(proto.TmuxSearchEnd, "")
	} else if !end {
		a.searchQueue = nil
	} else {
		a.discardQueuedFinds()
	}
	if a.search.mode == searchPlugin && a.search.tab != nil && a.search.tab.term != nil {
		a.searchEnd(a.search.tab.term)
	}
	generation := a.search.generation + 1
	a.search = terminalSearch{generation: generation}
	a.m.Search.Screen, a.m.Search.Searched, a.m.Search.Total, a.m.Search.Selected = false, "", 0, 0
}

// A second clear/close can arrive before the first end was dispatched.
// Keep that end: otherwise copy-mode would outlive its search bar.
func (a *App) discardQueuedFinds() {
	a.searchQueue = slices.DeleteFunc(a.searchQueue, func(call searchCall) bool { return call.params.Action != proto.TmuxSearchEnd })
}

// leaveSearch ends the search as its connection goes: there is nothing to
// send an end on, so the next connection does it.
func (a *App) leaveSearch() {
	if a.search.mode == searchTmux && a.search.findSent {
		if name := a.tabName(a.search.tab); name != "" {
			a.leftBehind(name)
		}
	}
	// The bar closed just before the connection went: its end is still queued.
	for _, call := range a.searchQueue {
		if call.params.Action == proto.TmuxSearchEnd {
			a.leftBehind(a.callSession(call))
		}
	}
	a.m.Search.Open = false
	a.stopSearch(false)
}

// leftBehind notes a pane an end did not reach.
func (a *App) leftBehind(session string) {
	a.searchLeft = leftSearch{host: a.m.Host.Alias, session: session}
}

// callSession is the session a call goes to as it goes: its tab's name, which
// a rename since it was queued changed.
func (a *App) callSession(call searchCall) string {
	if name := a.tabName(call.tab); name != "" {
		return name
	}
	return call.params.Session
}

// endLeftSearch takes the pane leaveSearch left out of copy-mode, as c's
// channel B is ready: its keys would look stuck otherwise.
func (a *App) endLeftSearch(c *connection) {
	left := a.searchLeft
	serve := c.serveClient()
	if left.session == "" || left.host != a.m.Host.Alias || serve == nil {
		return
	}
	a.searchLeft = leftSearch{}
	a.worker(func() {
		ctx, cancel := context.WithTimeout(c.ctx, chanb.CallTimeout)
		defer cancel()
		// Best effort: the session may be gone since.
		if _, err := serve.TmuxSearch(ctx, proto.TmuxSearchParams{Session: left.session, Action: proto.TmuxSearchEnd}); err != nil {
			a.logf("ending a search left behind failed (%T)", err)
		}
	})
}

func (a *App) searchAction(action view.Action) {
	if a.shutdown || action.Session != a.m.Search.Session {
		return
	}
	// Before the tab is looked up: it may be gone, and its pane still has to
	// leave copy-mode.
	if action.Kind == view.DoSearchEnd {
		a.stopSearch(true)
		return
	}
	tab := a.terminals[action.Session]
	if tab == nil || tab.term == nil {
		return
	}
	mode := searchPlugin
	if c := a.current; !a.plainShell && c != nil && a.live(c) && !c.noTmuxSearch && c.serveClient() != nil {
		mode = searchTmux
	}
	if a.search.tab != tab || a.search.mode == searchNone || (action.Kind == view.DoSearchText && a.search.mode != mode) {
		// The view normally ends the old search before switching tabs.
		if a.search.tab != nil {
			a.stopSearch(true)
		}
		a.search.tab, a.search.mode = tab, mode
	}
	if action.Kind == view.DoSearchText {
		a.m.Search.Screen = a.search.mode == searchPlugin && !a.plainShell
		a.cancelSearchTimer()
		a.search.generation++
		a.search.text = action.Name
		if action.Name == "" {
			if a.search.mode == searchTmux {
				if a.search.findSent {
					a.queueSearch(proto.TmuxSearchEnd, "")
				} else {
					a.discardQueuedFinds()
				}
				a.search.findSent = false
			} else {
				a.searchEnd(tab.term)
			}
			a.m.Search.Searched, a.m.Search.Total, a.m.Search.Selected = "", 0, 0
			return
		}
		if a.search.mode == searchPlugin {
			a.searchText(tab.term, action.Name)
			return
		}
		generation := a.search.generation
		a.search.timer = a.after(120*time.Millisecond, func() {
			if !a.shutdown && a.search.tab == tab && a.search.generation == generation && a.search.timer != nil {
				a.search.timer = nil
				a.queueSearch(proto.TmuxSearchFind, a.search.text)
			}
		})
		return
	}
	if a.search.text == "" {
		return
	}
	if a.search.mode == searchPlugin {
		if action.Kind == view.DoSearchNext {
			a.searchNext(tab.term)
		} else {
			a.searchPrevious(tab.term)
		}
		return
	}
	if a.search.timer != nil {
		a.cancelSearchTimer()
		a.queueSearch(proto.TmuxSearchFind, a.search.text)
	}
	op := proto.TmuxSearchNext
	if action.Kind == view.DoSearchPrevious {
		op = proto.TmuxSearchPrevious
	}
	a.queueSearch(op, "")
}

func (a *App) queueSearch(op, text string) {
	c := a.current
	session := a.tabName(a.search.tab)
	if c == nil || !a.live(c) || session == "" {
		return
	}
	serve := c.serveClient()
	if serve == nil {
		switch op {
		case proto.TmuxSearchFind:
			a.fallbackSearch()
		case proto.TmuxSearchEnd:
			a.leftBehind(session)
		}
		return
	}
	call := searchCall{tab: a.search.tab, connection: c, serve: serve, generation: a.search.generation,
		params: proto.TmuxSearchParams{Session: session, Action: op, Text: text}}
	if op == proto.TmuxSearchEnd {
		a.searchQueue = nil
	}
	n := len(a.searchQueue)
	if op == proto.TmuxSearchFind && n > 0 && a.searchQueue[n-1].params.Action == proto.TmuxSearchFind {
		a.searchQueue[n-1] = call
	} else {
		a.searchQueue = append(a.searchQueue, call)
	}
	a.runSearch()
}

func (a *App) runSearch() {
	if a.shutdown || a.searchBusy || len(a.searchQueue) == 0 {
		return
	}
	call := a.searchQueue[0]
	a.searchQueue = a.searchQueue[1:]
	call.params.Session = a.callSession(call)
	if !a.live(call.connection) {
		if call.params.Action == proto.TmuxSearchEnd {
			a.leftBehind(call.params.Session)
		}
		a.runSearch()
		return
	}
	a.searchBusy = true
	if call.params.Action == proto.TmuxSearchFind && a.search.tab == call.tab {
		a.search.findSent = true
	}
	a.worker(func() {
		ctx, cancel := context.WithTimeout(call.connection.ctx, chanb.CallTimeout)
		defer cancel()
		result, err := call.serve.TmuxSearch(ctx, call.params)
		a.o.Platform.Post(func() {
			a.searchBusy = false
			a.searchResult(call, result, err)
			a.runSearch()
		})
	})
}

func (a *App) fallbackSearch() {
	a.cancelSearchTimer()
	a.searchQueue = nil
	// An earlier find may have left the pane in copy-mode, which the plugin's
	// search would then not see, nor end.
	if a.search.findSent {
		a.queueSearch(proto.TmuxSearchEnd, "")
	}
	a.search.mode, a.search.findSent = searchPlugin, false
	a.search.generation++
	a.m.Search.Screen = true
	if tab := a.search.tab; tab != nil && tab.term != nil {
		a.searchText(tab.term, a.search.text)
	}
}

func (a *App) searchResult(call searchCall, result proto.TmuxSearchResult, err error) {
	op := call.params.Action
	if op == proto.TmuxSearchEnd {
		// Serve may be starting again, or the connection going: the next Ready
		// tries again. A session gone, or a tmux with no search, has no pane to
		// take out.
		if err != nil && !a.shutdown {
			if e, known := proto.AsError(err); !known || (e.Code != proto.CodeNotFound && e.Code != proto.CodeUnsupported) {
				a.leftBehind(call.params.Session)
				a.logf("ending a search failed (%T)", err)
			}
		}
		return
	}
	if a.shutdown || !a.live(call.connection) || a.search.mode != searchTmux || a.search.tab != call.tab || a.search.generation != call.generation || a.tabName(call.tab) != a.m.Search.Session {
		return
	}
	if err != nil {
		e, known := proto.AsError(err)
		if known && e.Code == proto.CodeNotFound {
			a.m.Search.Open = false
			a.stopSearch(false)
		} else if op == proto.TmuxSearchFind {
			// A tmux too old stays so: asking it again at each key would only
			// flicker. Anything else may pass, and the next text tries again.
			if known && e.Code == proto.CodeUnsupported {
				call.connection.noTmuxSearch = true
				a.search.findSent = false
			}
			a.fallbackSearch()
		} else {
			a.logf("terminal search failed (%T)", err)
		}
		return
	}
	if op != proto.TmuxSearchFind && !result.Active {
		a.m.Search.Open = false
		a.stopSearch(false)
		return
	}
	if op == proto.TmuxSearchFind {
		a.m.Search.Searched = call.params.Text
	}
	a.m.Search.Total, a.m.Search.Selected = result.Total, result.Selected
	if op == proto.TmuxSearchFind && !result.Found {
		a.m.Search.Total, a.m.Search.Selected = 0, 0
	}
}
