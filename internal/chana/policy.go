package chana

import (
	"cmp"
	"encoding/json"
	"maps"
	"slices"
	"sync"
	"time"

	"phroura/internal/localsettings"
	"phroura/internal/proto"
	"phroura/internal/spawnrules"
)

// Level is a channel A method's permission level (§5.3).
type Level = spawnrules.Level

const (
	Auto     = spawnrules.Auto
	Confirm  = spawnrules.Confirm
	Input    = spawnrules.Input
	Disabled = spawnrules.Disabled
)

// Situation contains the security facts established by a method's handler.
// Owned means a preview or tunnel belongs to the requesting session.
type Situation struct {
	Size  int64 // stat result for a download confirmation
	Host  string
	Owned bool
	// Tunnel is the tunnel tunnel.close would close: its card shows it.
	Tunnel          *proto.TunnelEntry
	Spawn           []SpawnRow
	SpawnRouteValid bool
	SpawnParentCWD  string
	SpawnCaller     string
	spawnOffer      *proto.SpawnsOfferParams
	// BrowserTab is the tab browser.handoff is about.
	BrowserTab *BrowserTab
}

type methodPolicy struct {
	level   Level
	display bool
}

// Every channel A method must declare a policy, including exempt control methods.
var methodPolicies = map[string]methodPolicy{
	proto.MethodHello: {}, proto.MethodPing: {}, proto.MethodRequestWait: {}, proto.MethodRequestCancel: {},
	proto.MethodSessionStatus: {Auto, false}, proto.MethodAgentModel: {Auto, false}, proto.MethodAgentContext: {Auto, false},
	proto.MethodAgentSpawn: {spawnrules.DefaultLevel, false}, proto.MethodAgentPresets: {Auto, false},
	proto.MethodPreviewOpen: {Auto, true}, "preview.screenshot": {Auto, true},
	"file.open": {Auto, true}, "diff.open": {Auto, true}, "tunnel.open": {Auto, true},
	"tunnel.list": {Auto, false}, "tunnel.close": {Auto, false},
	"secret.request": {Input, false}, "file.pick": {Input, false}, "file.download": {Confirm, false},
	"clipboard.write": {Input, false}, "notify": {Auto, true},
	proto.MethodBrowserAttach: {Confirm, false}, proto.MethodBrowserHandoff: {Input, false},
	// Not a method agents call: the request a local network host raises (§5.7).
	proto.MethodBrowserNavigate: {Confirm, false},
}

// MethodSetting describes a permission row and its mandatory floors (§5.3).
type MethodSetting struct {
	Method        string
	Default       Level
	Input         bool
	AlwaysConfirm bool
	ConfirmCase   bool
}

// Configurable returns a fresh method table in protocol §5.5 order.
func Configurable() []MethodSetting {
	return []MethodSetting{
		{Method: "preview.open", Default: Auto, ConfirmCase: true},
		{Method: "preview.screenshot", Default: Auto, ConfirmCase: true},
		{Method: "file.open", Default: Auto},
		{Method: "diff.open", Default: Auto},
		{Method: "tunnel.open", Default: Auto, ConfirmCase: true},
		{Method: "tunnel.list", Default: Auto},
		{Method: "tunnel.close", Default: Auto},
		{Method: "secret.request", Default: Input, Input: true},
		{Method: "file.pick", Default: Input, Input: true},
		{Method: "file.download", Default: Confirm, AlwaysConfirm: true},
		{Method: "clipboard.write", Default: Input, Input: true},
		{Method: "notify", Default: Auto},
		{Method: "session.status", Default: Auto},
		{Method: proto.MethodAgentModel, Default: Auto},
		{Method: proto.MethodAgentContext, Default: Auto},
		{Method: proto.MethodAgentSpawn, Default: spawnrules.DefaultLevel, ConfirmCase: true},
		{Method: proto.MethodAgentPresets, Default: Auto},
		{Method: proto.MethodBrowserAttach, Default: Confirm, AlwaysConfirm: true},
		{Method: proto.MethodBrowserHandoff, Default: Input, Input: true},
	}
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
	if method == proto.MethodAgentSpawn {
		return spawnrules.EffectiveLevel(situation.Spawn, situation.SpawnRouteValid, setting)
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
	case "file.download", proto.MethodBrowserAttach, proto.MethodBrowserNavigate:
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

// Grant is one "always allow in this session" (protocol §5.3).
type Grant struct{ Session, Method, Key string }

// Policy is process-local settings and grants, shared by successive connections.
// Its zero value uses protocol defaults. It does no I/O.
type Policy struct {
	mu            sync.Mutex
	revision      uint64
	grantsVersion uint64
	levels        map[string]Level
	grants        map[grant]bool
	alwaysAllowed map[localsettings.AlwaysAllowed]bool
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

// SetLevels atomically replaces overrides; omitted methods use their defaults.
func (p *Policy) SetLevels(levels map[string]Level) {
	p.mu.Lock()
	defer p.mu.Unlock()
	p.levels = maps.Clone(levels)
}

// SetAlwaysAllowed replaces the persistent grants for subsequent decisions.
func (p *Policy) SetAlwaysAllowed(grants []localsettings.AlwaysAllowed) {
	next := make(map[localsettings.AlwaysAllowed]bool, len(grants))
	for _, g := range grants {
		if g.Valid() {
			next[g] = true
		}
	}
	p.mu.Lock()
	p.alwaysAllowed = next
	p.mu.Unlock()
}

func (p *Policy) rememberAlwaysAllowed(g localsettings.AlwaysAllowed) {
	p.mu.Lock()
	defer p.mu.Unlock()
	if p.alwaysAllowed == nil {
		p.alwaysAllowed = map[localsettings.AlwaysAllowed]bool{}
	}
	p.alwaysAllowed[g] = true
}

// Publish runs f, which publishes settings a spawn depends on, under the lock
// the last check before a spawn holds: settings take effect before that check
// or after its reservation, never between them (ADR-0018).
func (p *Policy) Publish(f func()) {
	p.mu.Lock()
	defer p.mu.Unlock()
	f()
}

// Grants returns a sorted copy of the process-local authorization memory.
func (p *Policy) Grants() []Grant {
	if p == nil {
		return nil
	}
	p.mu.Lock()
	defer p.mu.Unlock()
	var grants []Grant
	for g := range p.grants {
		grants = append(grants, Grant{g.session, g.method, g.key})
	}
	slices.SortFunc(grants, func(a, b Grant) int {
		return cmp.Or(cmp.Compare(a.Session, b.Session), cmp.Compare(a.Method, b.Method), cmp.Compare(a.Key, b.Key))
	})
	return grants
}

// Revoke removes one grant and reports whether it existed.
func (p *Policy) Revoke(g Grant) bool {
	if p == nil {
		return false
	}
	p.mu.Lock()
	defer p.mu.Unlock()
	key := grant{g.Session, g.Method, g.Key}
	if !p.grants[key] {
		return false
	}
	delete(p.grants, key)
	p.grantsVersion++
	return true
}

// GrantsVersion changes only when the authorization set changes.
func (p *Policy) GrantsVersion() uint64 {
	if p == nil {
		return 0
	}
	p.mu.Lock()
	defer p.mu.Unlock()
	return p.grantsVersion
}

func (p *Policy) grantAllowedLocked(level Level, sshAlias string, route grantSession, method, key string) bool {
	session := sessionName(route.currentLocked(p))
	if level != Confirm || session == "" || key == "" {
		return false
	}
	return p.grants[grant{session, method, key}] ||
		route.identity.valid() && p.alwaysAllowed[localsettings.AlwaysAllowed{Host: sshAlias, Method: method, Key: key}]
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
	g := grant{session, method, key}
	if !p.grants[g] {
		p.grants[g] = true
		p.grantsVersion++
	}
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
			if name == "" {
				continue
			}
			g.session = name
		}
		moved[g] = true
	}
	if !maps.Equal(p.grants, moved) {
		p.grants = moved
		p.grantsVersion++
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
