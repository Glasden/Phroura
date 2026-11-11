package app

import (
	"encoding/json"
	"slices"

	"phroura/internal/chana"
	"phroura/internal/proto"
	"phroura/internal/ui/view"
)

// browserSubject is the card of a browser.* request (protocol §5.5, §5.7).
func browserSubject(r chana.PendingRequest) view.Request {
	switch r.Method {
	case proto.MethodBrowserAttach:
		return view.Request{Kind: view.ReqConfirm, Confirm: &view.Confirm{Method: view.ConfirmBrowserAttach}}
	case proto.MethodBrowserNavigate:
		return view.Request{Kind: view.ReqConfirm, Confirm: &view.Confirm{Method: view.ConfirmBrowserHost, Target: r.Target}}
	}
	var p proto.BrowserHandoffParams
	_ = json.Unmarshal(r.Params, &p)
	h := &view.Handoff{Why: p.Why}
	if r.BrowserTab != nil {
		h.Host, h.Taken = r.BrowserTab.Host, r.BrowserTab.User
	}
	return view.Request{Kind: view.ReqHandoff, Handoff: h}
}

func isBrowserMethod(method string) bool {
	switch method {
	case proto.MethodBrowserAttach, proto.MethodBrowserHandoff, proto.MethodBrowserNavigate:
		return true
	}
	return false
}

func (a *App) pendingHandoff(id string) *view.Handoff {
	i := slices.IndexFunc(a.m.Pending, func(r view.Request) bool { return r.ID == id })
	if i < 0 {
		return nil
	}
	return a.m.Pending[i].Handoff
}

// handoffTab returns the tab of the handoff card id. UI thread.
func (a *App) handoffTab(id string) (*permissionCard, *previewTab) {
	card := a.permissionCards[id]
	if card == nil || card.request.BrowserTab == nil {
		return card, nil
	}
	tab := a.previewTab(card.request.BrowserTab.ID)
	if tab == nil || tab.browser == nil {
		return card, nil
	}
	return card, tab
}

// browserAction is the user's taking over an agent's web tab or handing it
// back, from the tab or from a handoff card (protocol §5.7). Taking over
// from the card shows the tab: the user's own click, not an agent's
// taking the focus (§5.6). UI thread.
func (a *App) browserAction(action view.Action) {
	tab := a.previewTab(action.Tab)
	if action.Request != "" {
		card, t := a.handoffTab(action.Request)
		if card == nil || !a.live(card.connection) {
			return
		}
		if t == nil {
			// Its tab is gone: the request ends as the tab closed.
			a.resolveCard(action.Request, card.connection, card.request.End(chana.EndTabClosed), true)
			return
		}
		tab = t
		if action.Kind == view.DoBrowserTakeOver {
			a.showBrowserTab(tab)
		}
	}
	if tab == nil || tab.browser == nil {
		return
	}
	a.browserControl(tab, action.Kind == view.DoBrowserTakeOver)
	a.syncHandoffCards(tab)
}

// syncHandoffCards shows on the handoff cards of tab who drives it. UI thread.
func (a *App) syncHandoffCards(tab *previewTab) {
	for id, card := range a.permissionCards {
		if card.request.BrowserTab != nil && card.request.BrowserTab.ID == tab.id {
			if h := a.pendingHandoff(id); h != nil && tab.browser != nil {
				h.Taken = tab.browser.user
			}
		}
	}
}

// showBrowserTab shows tab in its session's right island, as the user
// asked from a handoff card. UI thread.
func (a *App) showBrowserTab(tab *previewTab) {
	if owner := tab.owner; owner != unownedOwner && owner != a.m.Shown {
		a.openSession(owner)
		a.m.ForUser(owner)
	}
	right := a.rightPane(tab.owner)
	if i := slices.IndexFunc(right.Tabs, func(t view.RightTab) bool { return t.ID == tab.id }); i >= 0 {
		right.Chosen = i
		a.m.Panes.RightHidden = false
	}
}

// browserHandedBack answers the handoff cards of tab: the user handed it
// back (§5.5). Their cards close as the requests finish. UI thread.
func (a *App) browserHandedBack(tab *previewTab) {
	for _, card := range a.permissionCards {
		if card.request.BrowserTab != nil && card.request.BrowserTab.ID == tab.id && card.request.Submit != nil {
			card.request.Submit(chana.BrowserHandedBack{})
		}
	}
}

// endHandoffCards ends the handoff cards of a tab that closed (§5.5). UI
// thread.
func (a *App) endHandoffCards(tabID string) {
	for id, card := range a.permissionCards {
		if card.request.BrowserTab != nil && card.request.BrowserTab.ID == tabID {
			a.resolveCard(id, card.connection, card.request.End(chana.EndTabClosed), false)
		}
	}
}
