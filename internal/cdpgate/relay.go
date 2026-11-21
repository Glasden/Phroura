package cdpgate

import (
	"bufio"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"strings"
	"sync"
	"time"
)

func newReader(c net.Conn) *bufio.Reader { return bufio.NewReaderSize(c, 64<<10) }

// message is a DevTools protocol message in either direction.
type message struct {
	ID        *int64          `json:"id,omitempty"`
	Method    string          `json:"method,omitempty"`
	Params    json.RawMessage `json:"params,omitempty"`
	SessionID string          `json:"sessionId,omitempty"`
	Result    json.RawMessage `json:"result,omitempty"`
	Error     json.RawMessage `json:"error,omitempty"`
}

// call is a command sent to the browser whose response is awaited.
type call struct {
	clientID *int64 // nil: the gateway's own command
	// done sees a successful response before the client does.
	done func(m *message)
	wait chan *message // the gateway's own commands
}

// session is a DevTools session of one of the endpoint's tabs, or of a
// frame or worker under it.
type session struct {
	target string // the tab's target ID
	// The parameters the client last enabled these with, nil when off.
	network, fetch json.RawMessage
}

// relay is one client and the gateway's own connection to the browser for
// it. The browser keeps sessions per connection, so the client's session
// IDs are the browser's; only command IDs are renumbered, to leave room for
// the gateway's own.
type relay struct {
	e       *Endpoint
	client  *wsConn
	browser *wsConn

	mu       sync.Mutex
	nextID   int64
	pending  map[int64]*call
	sessions map[string]*session
	closing  bool
	// blocked are the network request IDs of requests to places the tab
	// may not reach (protocol §5.7, the page's requests).
	blocked map[string]bool
}

// maxBlocked bounds relay.blocked; past it the oldest are forgotten, and
// a forgotten request's later events are judged by their own URLs.
const maxBlocked = 4096

func newRelay(e *Endpoint) *relay {
	return &relay{e: e, pending: map[int64]*call{}, sessions: map[string]*session{}, blocked: map[string]bool{}}
}

func (r *relay) run() {
	done := make(chan struct{}, 2)
	go func() { r.fromClient(); done <- struct{}{} }()
	go func() { r.fromBrowser(); done <- struct{}{} }()
	<-done
	r.close()
	<-done
}

// close disconnects both sides; run returns soon after. The browser's
// first: it is local, while the client's goes over SSH and can stall.
func (r *relay) close() {
	r.mu.Lock()
	r.closing = true
	client, browser := r.client, r.browser
	r.mu.Unlock()
	if browser != nil {
		browser.Close()
	}
	if client != nil {
		client.Close()
	}
}

func (r *relay) toClient(m *message) {
	b, err := json.Marshal(m)
	if err != nil {
		return
	}
	if r.client.Write(b) != nil {
		r.close()
	}
}

func (r *relay) reply(m *message, result string) {
	r.toClient(&message{ID: m.ID, SessionID: m.SessionID, Result: json.RawMessage(result)})
}

// fail answers a command with an error; text must hold no token.
func (r *relay) fail(m *message, code int, text string) {
	e, _ := json.Marshal(map[string]any{"code": code, "message": text})
	r.toClient(&message{ID: m.ID, SessionID: m.SessionID, Error: e})
}

func (r *relay) refuse(m *message, text string) { r.fail(m, -32000, text) }

// send forwards a command to the browser under a new ID.
func (r *relay) send(m *message, k *call) error {
	select {
	case <-r.e.done:
		// A command read before the endpoint closed, as a navigation
		// waiting for its address, does not go out after (§5.3).
		return ErrClosed
	default:
	}
	r.mu.Lock()
	r.nextID++
	id := r.nextID
	r.pending[id] = k
	r.mu.Unlock()
	b, err := json.Marshal(&message{ID: &id, Method: m.Method, Params: m.Params, SessionID: m.SessionID})
	if err == nil {
		err = r.browser.Write(b)
	}
	if err != nil {
		r.mu.Lock()
		delete(r.pending, id)
		r.mu.Unlock()
		r.close()
	}
	return err
}

// ask sends the gateway's own command and waits for its response.
func (r *relay) ask(method, sessionID string, params any) (*message, error) {
	p, err := json.Marshal(params)
	if err != nil {
		return nil, err
	}
	k := &call{wait: make(chan *message, 1)}
	if err := r.send(&message{Method: method, SessionID: sessionID, Params: p}, k); err != nil {
		return nil, err
	}
	select {
	case m := <-k.wait:
		if m.Error != nil {
			return m, fmt.Errorf("%s failed", method)
		}
		return m, nil
	case <-time.After(callTimeout):
		return nil, fmt.Errorf("%s: no response", method)
	}
}

func (r *relay) fromClient() {
	for {
		b, err := r.client.Read()
		if err != nil {
			return
		}
		var m message
		if err := json.Unmarshal(b, &m); err != nil || m.ID == nil || m.Method == "" {
			continue
		}
		select {
		case <-r.e.done:
			// The endpoint is closed: no command goes through it any
			// more, while its connections close (Endpoint.Close).
			return
		default:
		}
		if m.SessionID == "" {
			r.browserCommand(&m, browserMethods[m.Method])
		} else {
			r.sessionCommand(&m)
		}
	}
}

// browserCommand handles a command without a session, or a browser-wide
// one sent in a session, by v.
func (r *relay) browserCommand(m *message, v verdict) {
	switch v {
	case forward:
		r.send(m, &call{clientID: m.ID})
	case local:
		r.reply(m, `{}`)
	case special:
		r.targetCommand(m)
	default:
		r.refuse(m, refusal(m.Method))
	}
}

func (r *relay) targetCommand(m *message) {
	var p struct {
		TargetID  string `json:"targetId"`
		SessionID string `json:"sessionId"`
		Flatten   bool   `json:"flatten"`
		URL       string `json:"url"`
	}
	json.Unmarshal(m.Params, &p)
	switch m.Method {
	case "Target.getTargets":
		r.send(m, &call{clientID: m.ID, done: func(res *message) {
			var v struct {
				TargetInfos []json.RawMessage `json:"targetInfos"`
			}
			if json.Unmarshal(res.Result, &v) != nil {
				res.Result = json.RawMessage(`{"targetInfos":[]}`)
				return
			}
			kept := []json.RawMessage{}
			for _, raw := range v.TargetInfos {
				if r.e.owns(targetIDOf(raw)) {
					kept = append(kept, raw)
				}
			}
			res.Result, _ = json.Marshal(map[string]any{"targetInfos": kept})
		}})
	case "Target.createTarget":
		if !r.e.reserve() {
			r.refuse(m, fmt.Sprintf("Phroura: at most %d tabs per session", MaxTabs))
			return
		}
		load := ""
		if p.URL != "" && p.URL != "about:blank" {
			if !schemeAllowed(p.URL) {
				r.e.made("")
				r.refuse(m, "Phroura: only http and https pages can be opened")
				return
			}
			ctx, cancel := context.WithTimeout(context.Background(), callTimeout)
			u, err := r.e.g.host.CheckURL(ctx, r.e, p.URL)
			cancel()
			if err != nil {
				r.e.made("")
				r.refuse(m, err.Error())
				return
			}
			load = u
		}
		go r.createTab(m, load)
	case "Target.attachToTarget", "Target.closeTarget", "Target.getTargetInfo":
		if p.TargetID == "" && m.Method == "Target.getTargetInfo" {
			r.send(m, &call{clientID: m.ID}) // the browser's own target
			return
		}
		if !r.e.owns(p.TargetID) {
			r.fail(m, -32602, "No target with given id found")
			return
		}
		switch m.Method {
		case "Target.attachToTarget":
			if !p.Flatten {
				r.refuse(m, "Phroura: only flattened sessions are available")
				return
			}
			target := p.TargetID
			r.send(m, &call{clientID: m.ID, done: func(res *message) {
				var v struct {
					SessionID string `json:"sessionId"`
				}
				json.Unmarshal(res.Result, &v)
				r.addSession(v.SessionID, target)
			}})
		case "Target.closeTarget":
			r.e.g.host.CloseTab(r.e, p.TargetID)
			r.e.Forget(p.TargetID)
			r.reply(m, `{"success":true}`)
		default:
			r.send(m, &call{clientID: m.ID})
		}
	case "Target.detachFromTarget":
		if r.sessionOf(p.SessionID) == nil {
			r.fail(m, -32602, "No session with given id")
			return
		}
		r.send(m, &call{clientID: m.ID})
	default:
		r.refuse(m, refusal(m.Method))
	}
}

// createTab has the terminal make a tab in place of Target.createTarget.
func (r *relay) createTab(m *message, load string) {
	ctx, cancel := context.WithTimeout(context.Background(), callTimeout)
	defer cancel()
	id, err := r.e.g.host.NewTab(ctx, r.e, load)
	if err != nil {
		r.e.made("")
		r.e.g.logf("cdpgate: %s: new tab: %v", r.e.owner, err)
		r.refuse(m, "Phroura: could not open a tab")
		return
	}
	r.e.made(id)
	res, _ := json.Marshal(map[string]any{"targetId": id})
	r.toClient(&message{ID: m.ID, SessionID: m.SessionID, Result: res})
}

func (r *relay) addSession(id, target string) {
	if id == "" {
		return
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	if r.sessions[id] == nil {
		r.sessions[id] = &session{target: target}
	}
}

func (r *relay) sessionOf(id string) *session {
	r.mu.Lock()
	defer r.mu.Unlock()
	return r.sessions[id]
}

func (r *relay) dropSession(id string) bool {
	r.mu.Lock()
	defer r.mu.Unlock()
	_, ok := r.sessions[id]
	delete(r.sessions, id)
	return ok
}

func (r *relay) sessionCommand(m *message) {
	s := r.sessionOf(m.SessionID)
	if s == nil {
		r.fail(m, -32001, "Session with given id not found.")
		return
	}
	if r.e.control(s.target) == User {
		r.refuse(m, "Phroura: the user has control of this tab; wait for it to be handed back")
		return
	}
	r.e.touch(s.target)
	v := sessionVerdict(m.Method)
	if _, browserWide := browserMethods[m.Method]; browserWide {
		if _, perTab := sessionMethods[m.Method]; !perTab {
			r.browserCommand(m, v)
			return
		}
	}
	switch v {
	case local:
		r.reply(m, `{}`)
	case special: // Page.navigate
		var p map[string]json.RawMessage
		var raw string
		if json.Unmarshal(m.Params, &p) != nil || json.Unmarshal(p["url"], &raw) != nil {
			r.fail(m, -32602, "Invalid parameters")
			return
		}
		if !schemeAllowed(raw) {
			r.refuse(m, "Phroura: only http and https pages can be opened")
			return
		}
		if raw != "about:blank" {
			ctx, cancel := context.WithTimeout(context.Background(), callTimeout)
			load, err := r.e.g.host.CheckURL(ctx, r.e, raw)
			cancel()
			if err != nil {
				r.refuse(m, err.Error())
				return
			}
			p["url"], _ = json.Marshal(load)
			m.Params, _ = json.Marshal(p)
		}
		r.send(m, &call{clientID: m.ID})
	case forward:
		if why := r.requestRefusal(m); why != "" {
			r.refuse(m, why)
			return
		}
		// Remember what to turn off for the user and on again after.
		r.mu.Lock()
		switch m.Method {
		case "Network.enable":
			s.network = orEmpty(m.Params)
		case "Network.disable":
			s.network = nil
		case "Fetch.enable":
			s.fetch = orEmpty(m.Params)
		case "Fetch.disable":
			s.fetch = nil
		}
		r.mu.Unlock()
		r.send(m, &call{clientID: m.ID})
	default:
		r.refuse(m, refusal(m.Method))
	}
}

func orEmpty(p json.RawMessage) json.RawMessage {
	if len(p) == 0 {
		return json.RawMessage(`{}`)
	}
	return p
}

// controlChanged runs when a tab changes hands.
func (r *relay) controlChanged(target string, who Control) {
	type item struct {
		id             string
		network, fetch json.RawMessage
	}
	var items []item
	r.mu.Lock()
	for id, s := range r.sessions {
		if s.target == target {
			items = append(items, item{id, s.network, s.fetch})
		}
	}
	r.mu.Unlock()
	for _, it := range items {
		if who == User {
			if it.fetch != nil {
				r.ask("Fetch.disable", it.id, struct{}{})
			}
			if it.network != nil {
				r.ask("Network.disable", it.id, struct{}{})
			}
			continue
		}
		if it.network != nil {
			r.ask("Network.enable", it.id, it.network)
		}
		if it.fetch != nil {
			r.ask("Fetch.enable", it.id, it.fetch)
		}
	}
}

func (r *relay) fromBrowser() {
	for {
		b, err := r.browser.Read()
		if err != nil {
			if !errors.Is(err, io.EOF) {
				r.mu.Lock()
				closing := r.closing
				r.mu.Unlock()
				if !closing {
					r.e.g.logf("cdpgate: %s: browser connection: %v", r.e.owner, err)
				}
			}
			return
		}
		var m message
		if err := json.Unmarshal(b, &m); err != nil {
			continue
		}
		if m.ID != nil {
			r.response(&m)
		} else if m.Method != "" {
			r.event(&m)
		}
	}
}

func (r *relay) response(m *message) {
	r.mu.Lock()
	k := r.pending[*m.ID]
	delete(r.pending, *m.ID)
	r.mu.Unlock()
	if k == nil {
		return
	}
	if k.wait != nil {
		k.wait <- m
		return
	}
	if k.done != nil && m.Error == nil {
		k.done(m)
	}
	m.ID = k.clientID
	r.toClient(m)
}

func (r *relay) event(m *message) {
	e := r.e
	if m.SessionID == "" {
		switch m.Method {
		case "Target.targetCreated", "Target.targetInfoChanged":
			var p struct {
				TargetInfo json.RawMessage `json:"targetInfo"`
			}
			json.Unmarshal(m.Params, &p)
			if e.owns(targetIDOf(p.TargetInfo)) {
				r.toClient(m)
			}
		case "Target.targetDestroyed", "Target.targetCrashed":
			var p struct {
				TargetID string `json:"targetId"`
			}
			json.Unmarshal(m.Params, &p)
			if e.owns(p.TargetID) {
				r.toClient(m)
			}
		case "Target.attachedToTarget":
			var p struct {
				SessionID  string          `json:"sessionId"`
				TargetInfo json.RawMessage `json:"targetInfo"`
			}
			json.Unmarshal(m.Params, &p)
			if id := targetIDOf(p.TargetInfo); e.owns(id) {
				r.addSession(p.SessionID, id)
				r.toClient(m)
			}
		case "Target.detachedFromTarget":
			var p struct {
				SessionID string `json:"sessionId"`
			}
			json.Unmarshal(m.Params, &p)
			if r.dropSession(p.SessionID) {
				r.toClient(m)
			}
		}
		return
	}
	s := r.sessionOf(m.SessionID)
	if s == nil {
		return
	}
	// Sessions of the tab's frames and workers come and go whoever drives.
	switch m.Method {
	case "Target.attachedToTarget":
		var p struct {
			SessionID          string `json:"sessionId"`
			WaitingForDebugger bool   `json:"waitingForDebugger"`
		}
		json.Unmarshal(m.Params, &p)
		r.addSession(p.SessionID, s.target)
		if e.control(s.target) == User && p.WaitingForDebugger {
			// The client is not told, so nobody else would let it run.
			go r.ask("Runtime.runIfWaitingForDebugger", p.SessionID, struct{}{})
		}
	case "Target.detachedFromTarget":
		var p struct {
			SessionID string `json:"sessionId"`
		}
		json.Unmarshal(m.Params, &p)
		r.dropSession(p.SessionID)
	}
	if e.control(s.target) == User {
		return
	}
	if !r.networkEvent(m) {
		return
	}
	r.toClient(m)
}

// requestRefusal is why a forwarded command may not reach a request the
// tab may not reach, "" when it may: bodies of such requests would read
// the user's own services past the page's CORS rules.
func (r *relay) requestRefusal(m *message) string {
	switch m.Method {
	case "Network.getResponseBody":
		var p struct {
			RequestID string `json:"requestId"`
		}
		json.Unmarshal(m.Params, &p)
		r.mu.Lock()
		blocked := r.blocked[p.RequestID]
		r.mu.Unlock()
		if blocked {
			return "Phroura: this request went to a place the tab may not reach"
		}
	case "Fetch.continueRequest":
		var p struct {
			URL string `json:"url"`
		}
		json.Unmarshal(m.Params, &p)
		if p.URL != "" && !r.e.g.host.Reachable(r.e, p.URL) {
			return "Phroura: the tab may not reach this URL"
		}
	}
	return ""
}

// networkEvent decides a Network or Fetch event of a tab: false keeps it
// from the client. A request to a place the tab may not reach (the user's
// own services, an unapproved local network host) still happens, as it
// would from any page; the client just does not see it or its body.
// Fetch pauses such a request for the client, so the gateway fails it.
func (r *relay) networkEvent(m *message) bool {
	if !strings.HasPrefix(m.Method, "Network.") && m.Method != "Fetch.requestPaused" {
		return true
	}
	var p struct {
		RequestID string `json:"requestId"`
		NetworkID string `json:"networkId"`
		URL       string `json:"url"`
		Request   *struct {
			URL string `json:"url"`
		} `json:"request"`
		Response *struct {
			URL string `json:"url"`
		} `json:"response"`
	}
	if json.Unmarshal(m.Params, &p) != nil {
		return false
	}
	var urls []string
	if p.URL != "" {
		urls = append(urls, p.URL)
	}
	if p.Request != nil {
		urls = append(urls, p.Request.URL)
	}
	if p.Response != nil {
		urls = append(urls, p.Response.URL)
	}
	reachable := true
	for _, u := range urls {
		if !r.e.g.host.Reachable(r.e, u) {
			reachable = false
		}
	}
	if m.Method == "Fetch.requestPaused" {
		if !reachable {
			go r.ask("Fetch.failRequest", m.SessionID, map[string]string{"requestId": p.RequestID, "errorReason": "BlockedByClient"})
			r.block(p.NetworkID)
		}
		return reachable
	}
	if !reachable {
		r.block(p.RequestID)
		return false
	}
	// Events that carry only the request ID follow its earlier verdict.
	r.mu.Lock()
	defer r.mu.Unlock()
	return !r.blocked[p.RequestID]
}

func (r *relay) block(requestID string) {
	if requestID == "" {
		return
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	if len(r.blocked) >= maxBlocked {
		for id := range r.blocked {
			delete(r.blocked, id)
			if len(r.blocked) < maxBlocked/2 {
				break
			}
		}
	}
	r.blocked[requestID] = true
}

func targetIDOf(info json.RawMessage) string {
	var t struct {
		TargetID string `json:"targetId"`
	}
	json.Unmarshal(info, &t)
	return t.TargetID
}
