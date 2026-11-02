package chana

import (
	"encoding/json"
	"sync"
	"time"

	"glaterm/internal/proto"
)

// Level is a channel A method's permission level (§5.3).
type Level string

const (
	Auto     Level = "auto"
	Confirm  Level = "confirm"
	Input    Level = "input"
	Disabled Level = "disabled"
)

// Situation contains the security facts established by a method's handler.
// Owned means a preview or tunnel belongs to the requesting session.
type Situation struct {
	Host  string
	Owned bool
}

type methodPolicy struct {
	level   Level
	display bool
}

// Every channel A method must declare a policy, including exempt control methods.
var methodPolicies = map[string]methodPolicy{
	proto.MethodHello: {}, proto.MethodPing: {}, proto.MethodRequestWait: {}, proto.MethodRequestCancel: {},
	proto.MethodSessionStatus: {Auto, false},
	proto.MethodPreviewOpen:   {Auto, true}, "preview.screenshot": {Auto, true},
	"file.open": {Auto, true}, "diff.open": {Auto, true}, "tunnel.open": {Auto, true},
	"tunnel.list": {Auto, false}, "tunnel.close": {Auto, false},
	"secret.request": {Input, false}, "file.pick": {Input, false}, "file.download": {Confirm, false},
	"clipboard.write": {Auto, true}, "notify": {Auto, true},
}

// EffectiveLevel applies defaults and mandatory floors. Unknown methods fail closed.
func EffectiveLevel(method string, situation Situation, setting Level) Level {
	p, ok := methodPolicies[method]
	if !ok {
		return Disabled
	}
	if p.level == "" {
		return ""
	}
	if setting == Disabled {
		return Disabled
	}
	if p.level == Input {
		return Input
	}
	if setting == "" {
		setting = p.level
		if method == "tunnel.close" && !situation.Owned {
			setting = Confirm
		}
	}
	if setting != Auto && setting != Confirm {
		return Disabled
	}
	floor := Auto
	switch method {
	case "file.download":
		floor = Confirm
	case proto.MethodPreviewOpen, "tunnel.open":
		if !proto.IsLoopbackHost(situation.Host) {
			floor = Confirm
		}
	case "preview.screenshot":
		if !situation.Owned && !proto.IsLoopbackHost(situation.Host) {
			floor = Confirm
		}
	}
	if floor == Confirm {
		return Confirm
	}
	return setting
}

type grant struct{ session, method, key string }

// Policy is process-local settings and grants, shared by successive connections.
// Its zero value uses protocol defaults. It does no I/O.
type Policy struct {
	mu       sync.Mutex
	revision uint64
	levels   map[string]Level
	grants   map[grant]bool
}

func (p *Policy) Level(method string, s Situation) Level {
	var setting Level
	if p != nil {
		p.mu.Lock()
		setting = p.levels[method]
		p.mu.Unlock()
	}
	return EffectiveLevel(method, s, setting)
}

func (p *Policy) SetLevel(method string, level Level) {
	p.mu.Lock()
	defer p.mu.Unlock()
	if p.levels == nil {
		p.levels = map[string]Level{}
	}
	p.levels[method] = level
}

func (p *Policy) allowed(session, method, key string) bool {
	if p == nil || session == "" || key == "" {
		return false
	}
	p.mu.Lock()
	defer p.mu.Unlock()
	return p.grants[grant{session, method, key}]
}

func (p *Policy) remember(session, method, key string) {
	if p == nil || session == "" || key == "" {
		return
	}
	p.mu.Lock()
	defer p.mu.Unlock()
	if p.grants == nil {
		p.grants = map[grant]bool{}
	}
	p.grants[grant{session, method, key}] = true
}

// InvalidateRoutes rejects permission resolutions taken before a route update.
func (p *Policy) InvalidateRoutes() {
	p.mu.Lock()
	p.revision++
	p.mu.Unlock()
}

func (p *Policy) routeRevision() uint64 {
	p.mu.Lock()
	defer p.mu.Unlock()
	return p.revision
}

// ReconcileSessions applies simultaneous renames and removals without allowing a
// replacement with the old name to inherit a grant. An empty destination removes it.
func (p *Policy) ReconcileSessions(changes map[string]string) {
	p.mu.Lock()
	defer p.mu.Unlock()
	p.revision++
	moved := map[grant]bool{}
	for g := range p.grants {
		if name, changed := changes[g.session]; changed {
			delete(p.grants, g)
			if name != "" {
				g.session = name
				moved[g] = true
			}
		}
	}
	for g := range moved {
		p.grants[g] = true
	}
}

func (p *Policy) RenameSession(old, name string) {
	if old != name {
		p.ReconcileSessions(map[string]string{old: name})
	}
}
func (p *Policy) ForgetSession(name string) { p.ReconcileSessions(map[string]string{name: ""}) }

// OriginKey uses tuples to avoid collisions between untrusted separators.
// A nil session yields the raw origin key, independent of permission routing.
func OriginKey(o proto.Origin, session *proto.SessionInfo) string {
	var tuple any
	switch {
	case session != nil && session.Name != "":
		tuple = []any{"session", session.Name}
	case o.Tmux != nil && o.Tmux.Pane != "" && o.Tmux.Socket != "":
		tuple = []any{"tmux", o.Tmux.Socket, o.Tmux.Pane}
	case o.Tab != nil && *o.Tab != "":
		tuple = []any{"tab", *o.Tab}
	case o.Agent != nil && o.Agent.PID > 0:
		tuple = []any{"agent", o.Agent.PID, o.Agent.CWD}
	default:
		tuple = []any{"origin", o.PID, o.CWD}
	}
	b, _ := json.Marshal(tuple)
	return string(b)
}

// rate allows 30 display actions in a rolling minute, per origin key.
func (a *Channel) rate(key, method string) error {
	a.requestsMu.Lock()
	defer a.requestsMu.Unlock()
	return a.rateLocked(key, method)
}

// rateLocked requires requestsMu.
func (a *Channel) rateLocked(key, method string) error {
	if !methodPolicies[method].display {
		return nil
	}
	now := time.Now()
	times := a.rates[key]
	i := 0
	for i < len(times) && !times[i].After(now.Add(-time.Minute)) {
		i++
	}
	times = times[i:]
	if len(times) >= 30 {
		retry := int(time.Until(times[0].Add(time.Minute)).Seconds()) + 1
		return proto.Errorf(proto.CodeRateLimited, "too many display requests").With("retryAfter", retry)
	}
	a.rates[key] = append(times, now)
	return nil
}
