package app

import "phroura/internal/textsafe"

// appPlatform is the window's Platform as one of its servers' Apps sees it
// (ADR-0088): what the App says of the window as a whole, its title and its
// icon, the Shell takes in with the other Apps'; a notification names the
// server; the rest goes through as it is.
type appPlatform struct {
	Platform
	s *Shell
	a *App // set as New returns, before the App starts
}

// current reports whether the App is the window's current server's.
func (p *appPlatform) current() bool {
	return !p.s.shutdown && p.a != nil && p.s.app == p.a
}

// Behind reports that the window shows another server (ADR-0088 §2): this
// one's sessions show in no pane, whatever its own layout says.
func (p *appPlatform) Behind() bool { return p.s.hosted[p.a] != nil && !p.current() }

// Focused reports that the window has the keyboard and shows this server:
// another server's sessions are out of the user's sight (ADR-0088 §2).
func (p *appPlatform) Focused() bool { return p.current() && p.Platform.Focused() }

func (p *appPlatform) SetTitle(title string) {
	h := p.s.hosted[p.a]
	if h == nil {
		return
	}
	h.title = title
	if p.current() {
		p.Platform.SetTitle(title)
	}
}

func (p *appPlatform) SetIcon(state IconState) {
	if h := p.s.hosted[p.a]; h != nil {
		h.icon = state
		p.s.syncIcon()
	}
}

// Notify names the server after the session while the window has two or
// more (DESIGN §9.6); the click shows the server first.
func (p *appPlatform) Notify(n Notification) {
	if p.s.hosted[p.a] == nil {
		return
	}
	if len(p.s.apps) > 1 {
		n.Title += " · " + textsafe.Line(p.a.o.Host, 64)
	}
	click, a := n.OnClick, p.a
	n.OnClick = func() {
		p.s.makeCurrent(a)
		if click != nil {
			click()
		}
	}
	p.Platform.Notify(n)
}
