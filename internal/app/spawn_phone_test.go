package app

import (
	"context"
	"encoding/json"
	"reflect"
	"slices"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/egoist/mygo/ui"

	"phroura/internal/chana"
	"phroura/internal/proto"
	"phroura/internal/ui/view"
)

func findPublishedPreset(p proto.PresetsSetParams, kind, name string) *proto.PublishedPreset {
	for i := range p.Presets {
		if preset := &p.Presets[i]; preset.Kind == kind && preset.Name == name {
			return preset
		}
	}
	return nil
}

func TestSpawnPresetPublication(t *testing.T) {
	h := newHarness(t)
	c := permissionConnection(t, h)
	h.a.connections = []*connection{c}
	var mu sync.Mutex
	var sent []proto.PresetsSetParams
	gate := make(chan struct{})
	release := sync.OnceFunc(func() { close(gate) })
	t.Cleanup(release)
	published := func() []proto.PresetsSetParams {
		mu.Lock()
		defer mu.Unlock()
		return slices.Clone(sent)
	}
	f := &fakeServe{snapshot: appSpawnSnapshot()}
	f.extra = func(ctx context.Context, req *proto.Request) (any, error) {
		if req.Method != proto.MethodPresetsSet {
			return nil, proto.Errorf(proto.CodeMethodNotFound, "unknown method")
		}
		var p proto.PresetsSetParams
		if err := req.Decode(&p); err != nil {
			return nil, err
		}
		if err := p.Validate(); err != nil {
			return nil, err
		}
		mu.Lock()
		sent = append(sent, p)
		mu.Unlock()
		select {
		case <-gate:
		case <-ctx.Done():
			return nil, ctx.Err()
		}
		return proto.PresetsSetResult{Changed: true}, nil
	}
	h.a.o.ServeDial = f.dial
	h.a.m.ServerCard = &view.ServerCard{From: view.ServerChoice{Key: "older", Name: "older"}}
	subagents := &h.a.m.Settings.Subagents
	subagents.MaxRunning = 4
	subagents.Visibility = map[string][]string{proto.AgentClaude: {"codex/auto"}}
	subagents.Presets = []view.Preset{
		{Name: "auto", Kind: proto.AgentCodex, Mode: proto.SpawnModeExec, Command: "custom-auto", Level: "auto"},
		{Name: "confirm", Kind: proto.AgentCodex, Mode: proto.SpawnModeExec, Command: "custom-confirm", Level: "confirm"},
		{Name: "disabled", Kind: proto.AgentCodex, Mode: proto.SpawnModeExec, Command: "custom-disabled", Disabled: true},
	}
	h.a.startServe(c, "/helper")
	readyFileServe(t, h.p, c)
	h.a.syncSettings()
	if c.presetsBusy || len(published()) != 0 {
		t.Fatal("published before the server settings were chosen")
	}
	h.a.m.ServerCard = nil
	h.a.syncSettings()
	until(t, h.p.drain, func() bool { return len(published()) == 1 })
	p := published()[0]
	if p.Off || p.Disabled || p.ListDisabled || p.MaxRunning == nil || *p.MaxRunning != 4 || !reflect.DeepEqual(p.Visibility, subagents.Visibility) ||
		findPublishedPreset(p, proto.AgentCodex, "default").Level != "confirm" ||
		findPublishedPreset(p, proto.AgentCodex, "auto").Level != "auto" ||
		findPublishedPreset(p, proto.AgentCodex, "confirm").Level != "confirm" || findPublishedPreset(p, proto.AgentCodex, "disabled") != nil {
		t.Fatalf("published unexpected levels or settings: %+v", p)
	}
	// A settings edit runs on the UI thread while the first RPC cannot return.
	subagents.Presets[0].Command = "edited-preset"
	h.a.syncSettings()
	if len(published()) != 1 {
		t.Fatal("concurrent publication could overwrite the newer settings")
	}
	release()
	await := func(n int) proto.PresetsSetParams {
		t.Helper()
		until(t, h.p.drain, func() bool { return len(published()) == n && !c.presetsBusy })
		return published()[n-1]
	}
	if got := findPublishedPreset(await(2), proto.AgentCodex, "auto"); got.Command != "edited-preset" {
		t.Fatal("preset edit made during publication was lost")
	}
	h.a.agent(proto.AgentCodex).Command = "edited-agent"
	h.a.syncSettings()
	if got := findPublishedPreset(await(3), proto.AgentCodex, "default"); got.Command != "edited-agent" {
		t.Fatal("agent edit was not reflected in its compiled preset")
	}
	var method *view.Permission
	for i := range h.a.m.Settings.Permissions {
		p := &h.a.m.Settings.Permissions[i]
		if p.Method == proto.MethodAgentSpawn {
			method = p
			break
		}
	}
	if method == nil {
		t.Fatal("agent.spawn permission row is missing")
	}
	method.Level = view.LevelAuto
	h.a.syncSettings()
	p = await(4)
	if findPublishedPreset(p, proto.AgentCodex, "default").Level != "auto" || findPublishedPreset(p, proto.AgentCodex, "confirm").Level != "confirm" {
		t.Fatal("method level did not update inherited levels, or overrode a preset's level")
	}
	listMethod := slices.IndexFunc(h.a.m.Settings.Permissions, func(p view.Permission) bool { return p.Method == proto.MethodAgentPresets })
	if listMethod < 0 {
		t.Fatal("agent.presets permission row is missing")
	}
	for i, level := range []int{view.LevelConfirm, view.LevelAuto, view.LevelDisabled, view.LevelAuto} {
		h.a.m.Settings.Permissions[listMethod].Level = level
		h.a.syncSettings()
		want := p
		want.ListDisabled = level != view.LevelAuto
		if got := await(5 + i); !reflect.DeepEqual(got, want) {
			t.Fatalf("listing permission %v produced unexpected publication: %+v", level, got)
		}
	}
	subagents.Off = true
	h.a.syncSettings()
	if got := await(9); !got.Off || len(got.Presets) != 0 {
		t.Fatalf("off publication: %+v", got)
	}
	subagents.Off = false
	method.Level = view.LevelDisabled
	h.a.syncSettings()
	disabled := await(10)
	if !disabled.Disabled || disabled.Off || len(disabled.Presets) != 0 {
		t.Fatalf("disabled publication: %+v", disabled)
	}
	f.mu.Lock()
	server := f.servers[len(f.servers)-1]
	f.mu.Unlock()
	server.Close()
	if got := await(11); !reflect.DeepEqual(got, disabled) {
		t.Fatal("new serve did not receive unchanged settings")
	}
}

func TestSpawnPresetPublicationUnattendedAndPlaces(t *testing.T) {
	h := newHarness(t)
	c := permissionConnection(t, h)
	h.a.connections = []*connection{c}
	var mu sync.Mutex
	var sent []proto.PresetsSetParams
	published := func() []proto.PresetsSetParams {
		mu.Lock()
		defer mu.Unlock()
		return slices.Clone(sent)
	}
	f := &fakeServe{snapshot: appSpawnSnapshot()}
	f.extra = func(_ context.Context, req *proto.Request) (any, error) {
		if req.Method != proto.MethodPresetsSet {
			return nil, proto.Errorf(proto.CodeMethodNotFound, "unknown method")
		}
		var p proto.PresetsSetParams
		if err := req.Decode(&p); err != nil {
			return nil, err
		}
		if err := p.Validate(); err != nil {
			return nil, err
		}
		mu.Lock()
		sent = append(sent, p)
		mu.Unlock()
		return proto.PresetsSetResult{Changed: true}, nil
	}
	h.a.o.ServeDial = f.dial
	subagents := &h.a.m.Settings.Subagents
	subagents.Places = []view.SpawnPlace{
		{Host: h.a.o.Host, Repo: "/srv/repo/.git"}, {Host: "elsewhere", Dir: "/other"},
		{Host: h.a.o.Host, Dir: "relative"}, {Host: h.a.o.Host, Dir: "/srv/scratch"},
	}
	h.a.startServe(c, "/helper")
	readyFileServe(t, h.p, c)
	h.a.syncSettings()
	await := func(n int) proto.PresetsSetParams {
		t.Helper()
		until(t, h.p.drain, func() bool { return len(published()) == n && !c.presetsBusy })
		return published()[n-1]
	}
	p := await(1)
	if p.UnattendedOff || p.QuietRemindOff || len(p.Places) != 2 || p.Places[0].Repo == nil || *p.Places[0].Repo != "/srv/repo/.git" ||
		p.Places[1].Dir == nil || *p.Places[1].Dir != "/srv/scratch" {
		t.Fatalf("published unattended flag or places: %+v", p)
	}
	subagents.NoUnattended = true
	h.a.syncSettings()
	if got := await(2); !got.UnattendedOff || got.QuietRemindOff || len(got.Places) != 2 {
		t.Fatalf("turning unattended spawns off was not published: %+v", got)
	}
	subagents.NoQuietRemind = true
	h.a.syncSettings()
	if got := await(3); !got.QuietRemindOff || !got.UnattendedOff {
		t.Fatalf("turning the quiet reminder off was not published: %+v", got)
	}
	subagents.Places = append(subagents.Places, view.SpawnPlace{Host: h.a.o.Host, Dir: "/srv/new"})
	h.a.syncSettings()
	if got := await(4); len(got.Places) != 3 || *got.Places[2].Dir != "/srv/new" {
		t.Fatalf("a newly allowed place was not published: %+v", got.Places)
	}
}

func TestPublishedPlacesKeepsTheLatestWithinTheLimit(t *testing.T) {
	var places []chana.SpawnPlace
	for i := range maxPublishedPlaces + 2 {
		places = append(places, chana.SpawnPlace{Dir: "/d/" + strconv.Itoa(i)})
	}
	places = append(places, chana.SpawnPlace{Repo: "/r", Dir: "/both"}, chana.SpawnPlace{})
	got := publishedPlaces(places)
	if len(got) != maxPublishedPlaces || *got[0].Dir != "/d/2" || *got[len(got)-1].Dir != "/d/"+strconv.Itoa(maxPublishedPlaces+1) {
		t.Fatalf("published %d places from %v to %v", len(got), *got[0].Dir, *got[len(got)-1].Dir)
	}
	if publishedPlaces(nil) != nil {
		t.Fatal("no places should publish none")
	}
	// Long paths at the count limit could pass the file's 1 MiB: the latest
	// that fit a byte budget go, so the presets still publish.
	long := "/" + strings.Repeat("p", 4000)
	places = nil
	for i := range maxPublishedPlaces {
		places = append(places, chana.SpawnPlace{Dir: long + strconv.Itoa(i)})
	}
	got = publishedPlaces(places)
	total := 0
	for _, place := range got {
		total += len(*place.Dir)
	}
	if len(got) == 0 || total > maxPublishedPlaceBytes || *got[len(got)-1].Dir != long+strconv.Itoa(maxPublishedPlaces-1) {
		t.Fatalf("published %d places, %d bytes", len(got), total)
	}
	// Counted as encoded: "&" is written as six bytes.
	escaped := strings.Repeat("/"+strings.Repeat("&", 200), 15)
	places = nil
	for i := range 64 {
		places = append(places, chana.SpawnPlace{Dir: escaped + strconv.Itoa(i)})
	}
	got = publishedPlaces(places)
	if b, _ := json.Marshal(got); len(got) == 0 || len(b) > maxPublishedPlaceBytes+1 || *got[len(got)-1].Dir != escaped+"63" {
		t.Fatalf("published %d escaped places, %d bytes", len(got), len(b))
	}
	p := publishedPresets(chana.SpawnSettings{Places: places, Presets: []chana.SpawnPreset{
		{Kind: proto.AgentCodex, Name: "impl", Mode: proto.SpawnModeExec, Command: "run", Level: chana.Auto},
	}}, true, false, chana.Confirm, chana.Auto, nil)
	if _, valid := publishable(p); !valid {
		t.Fatal("long places made the presets unpublishable")
	}
}

// Published as disabled, settings keep the unattended (ADR-0097) and quiet
// reminder (ADR-0125) switches.
func TestDisabledPresetsKeepTheUnattendedSwitch(t *testing.T) {
	bad := proto.PresetsSetParams{UnattendedOff: true, QuietRemindOff: true, Presets: []proto.PublishedPreset{{Kind: "nope"}}}
	got, valid := publishable(bad)
	if valid || !got.Disabled || !got.UnattendedOff || !got.QuietRemindOff || len(got.Presets) != 0 {
		t.Fatalf("publishable() = %+v, %v", got, valid)
	}
}

func TestSpawnPresetPublicationOmitsProtectedPresets(t *testing.T) {
	settings := chana.SpawnSettings{Presets: []chana.SpawnPreset{
		{Kind: proto.AgentCodex, Name: "safe", Mode: proto.SpawnModeExec, Command: "run", Level: chana.Confirm,
			Description: "safe description", Resume: "restore {id}", DelegateCommand: "delegate", DelegateResume: "delegate restore {id}",
			System: "system", SystemPayload: "payload", Fp: "0123456789abcdef", Model: "codex-model", Effort: "high"},
		{Kind: proto.AgentCodex, Name: "protected", Mode: proto.SpawnModeExec, Command: "run", SystemPayload: "protected sentinel"},
	}}
	p := publishedPresets(settings, false, false, chana.Confirm, chana.Auto, func(p chana.SpawnPreset) bool { return strings.Contains(p.SystemPayload, "protected sentinel") })
	want := proto.PublishedPreset{
		Kind: proto.AgentCodex, Name: "safe", Mode: proto.SpawnModeExec, Command: "run", Level: "confirm",
		Description: "safe description", Resume: "restore {id}", DelegateCommand: "delegate", DelegateResume: "delegate restore {id}",
		System: "system", SystemPayload: "payload", PresetFp: "0123456789abcdef", Model: "codex-model", Effort: "high",
	}
	if len(p.Presets) != 1 || p.Presets[0] != want {
		t.Fatalf("compiled safe preset was not preserved: %+v", p)
	}
}

func TestSpawnLastInputUsesServeAndFallsBack(t *testing.T) {
	h := newHarness(t)
	c := permissionConnection(t, h)
	h.a.connections = []*connection{c}
	type reply struct {
		at  string
		err error
	}
	replies := make(chan reply, 1)
	lookups := make(chan proto.TmuxLastInputParams, 1)
	f := &fakeServe{snapshot: appSpawnSnapshot(), extra: func(ctx context.Context, req *proto.Request) (any, error) {
		if req.Method != proto.MethodTmuxLastInput {
			return nil, proto.Errorf(proto.CodeMethodNotFound, "unknown method")
		}
		var p proto.TmuxLastInputParams
		if err := req.Decode(&p); err != nil {
			return nil, err
		}
		lookups <- p
		select {
		case r := <-replies:
			return proto.TmuxLastInputResult{At: r.at}, r.err
		case <-ctx.Done():
			return nil, ctx.Err()
		}
	}}
	h.a.o.ServeDial = f.dial
	h.a.startServe(c, "/helper")
	readyFileServe(t, h.p, c)
	s := connectionSpawner{h.a, c}
	now := time.Now().Truncate(time.Second)
	session := f.snapshot.Sessions[0]
	identity := proto.TmuxLastInputParams{Session: session.Name, ID: session.ID, Created: session.Created}
	local := now.Add(-3 * time.Minute)
	h.a.inputAt = map[string]time.Time{session.Name: local}
	for _, tc := range []struct {
		reply reply
		want  time.Time
	}{
		{reply{at: now.Format(time.RFC3339)}, now},
		{reply{at: now.Add(-4 * time.Minute).Format(time.RFC3339)}, local},
		{reply{err: proto.Errorf(proto.CodeNotFound, "the old session is gone")}, local},
		{reply{at: "invalid timestamp"}, local},
	} {
		replies <- tc.reply
		got, _ := offUI(t, h, func() (time.Time, error) { return s.LastInputFor(t.Context(), identity), nil })
		if sent := <-lookups; sent != identity || !got.Equal(tc.want) {
			t.Fatalf("lookup identity %+v, time %v, want %+v, %v", sent, got, identity, tc.want)
		}
	}
}

func TestSpawnPhoneRelayRPCs(t *testing.T) {
	h := newHarness(t)
	c := permissionConnection(t, h)
	h.a.connections = []*connection{c}
	offers := make(chan proto.SpawnsOfferParams, 1)
	waiting := make(chan proto.SpawnsWaitParams, 1)
	claims := make(chan proto.SpawnsDecideParams, 1)
	finishWait := make(chan func(any, error), 1)
	f := &fakeServe{snapshot: appSpawnSnapshot(), extra: func(_ context.Context, req *proto.Request) (any, error) {
		switch req.Method {
		case proto.MethodSpawnsOffer:
			var p proto.SpawnsOfferParams
			if err := req.Decode(&p); err != nil {
				return nil, err
			}
			offers <- p
			return proto.SpawnsOfferResult{Outcome: proto.SpawnOutcomePending}, nil
		case proto.MethodSpawnsWait:
			var p proto.SpawnsWaitParams
			if err := req.Decode(&p); err != nil {
				return nil, err
			}
			finishWait <- req.Defer()
			waiting <- p
			return nil, nil
		case proto.MethodSpawnsDecide:
			var p proto.SpawnsDecideParams
			if err := req.Decode(&p); err != nil {
				return nil, err
			}
			claims <- p
			return proto.SpawnsDecideResult{Claimed: true}, nil
		default:
			return nil, proto.Errorf(proto.CodeMethodNotFound, "unknown method")
		}
	}}
	h.a.o.ServeDial = f.dial
	h.a.startServe(c, "/helper")
	readyFileServe(t, h.p, c)
	relay := h.a.channelOptions(c).SpawnPhone
	offer := proto.SpawnsOfferParams{RequestID: "rq_0123456789abcdef0123456789abcdef", Origin: proto.Origin{Via: proto.ViaCLI},
		Parent: &proto.SpawnParentRef{ID: "$3", Created: "1793448000"},
		Params: proto.AgentSpawnParams{Children: []proto.AgentSpawnChild{{Kind: proto.AgentCodex, Preset: "default", CWD: "/srv/project", Prompt: "test"}}}}
	for _, quiet := range []bool{false, true} {
		if quiet {
			h.a.noteInput("another-session")
		}
		result, err := offUI(t, h, func() (proto.SpawnsOfferResult, error) { return relay.SpawnsOffer(t.Context(), offer) })
		if err != nil || result.Outcome != proto.SpawnOutcomePending {
			t.Fatalf("offer reply %+v, %v", result, err)
		}
		if sent := <-offers; sent.RequestID != offer.RequestID || sent.Quiet != quiet || !reflect.DeepEqual(sent.Parent, offer.Parent) {
			t.Fatalf("forwarded offer %+v, want quiet=%t", sent, quiet)
		}
	}
	waitDone := make(chan error, 1)
	go func() {
		_, err := relay.SpawnsWait(t.Context(), proto.SpawnsWaitParams{RequestID: offer.RequestID})
		waitDone <- err
	}()
	until(t, h.p.drain, func() bool { return len(waiting) == 1 })
	if got := <-waiting; got.RequestID != offer.RequestID {
		t.Fatalf("wait took a different request ID: %+v", got)
	}
	result, err := offUI(t, h, func() (proto.SpawnsDecideResult, error) {
		return relay.SpawnsDecide(t.Context(), proto.SpawnsDecideParams{RequestID: offer.RequestID, Allow: true})
	})
	if err != nil || !result.Claimed || (<-claims) != (proto.SpawnsDecideParams{RequestID: offer.RequestID, Allow: true}) {
		t.Fatalf("claim while waiting: %+v, %v", result, err)
	}
	(<-finishWait)(proto.SpawnsOfferResult{Outcome: proto.SpawnOutcomeNone, Reason: proto.SpawnOfferReasonWithdrawn}, nil)
	until(t, h.p.drain, func() bool { return len(waitDone) == 1 })
	if err := <-waitDone; err != nil {
		t.Fatal(err)
	}
}

func TestSpawnPhoneLostClaimDoesNotRememberPlaces(t *testing.T) {
	h := newHarness(t)
	c := permissionConnection(t, h)
	r, finish := testPermission(t, h, "rq_phone", "ph-app-1")
	r.Method, r.GrantKey = proto.MethodAgentSpawn, ""
	r.Spawn = []chana.SpawnRow{{Kind: proto.AgentCodex, Preset: "default", CWD: "/scratch"}}
	var decided chana.Decision
	r.Decide = func(d chana.Decision) bool {
		decided = d
		return true
	}
	action := view.Action{Kind: view.DoAllowAlways, Request: r.ID}
	h.a.presentRequest(c, r)
	h.p.drain()
	h.a.permissionAction(action)
	card := h.a.permissionCards[r.ID]
	if decided != chana.Allow || card == nil || !slices.Equal(card.allowPlaces, []view.SpawnPlace{{Dir: "/scratch"}}) {
		t.Fatal("the click did not queue the location with the local approval")
	}
	if len(h.a.m.Settings.Subagents.Places) != 0 {
		t.Fatal("the location was added before arbitration finished")
	}
	finish(chana.Resolution{Decision: chana.Cancel, Reason: string(chana.EndPhoneHandled)})
	until(t, h.p.drain, func() bool { return h.a.permissionCards[r.ID] == nil })
	if len(h.a.m.Settings.Subagents.Places) != 0 || len(h.a.spawnSettings.Places) != 0 {
		t.Fatal("the location was saved after the phone won the claim")
	}
}

func TestSpawnPhoneOutcomeDoesNotTakeOver(t *testing.T) {
	h := newHarness(t)
	c := permissionConnection(t, h)
	h.a.m.Mounted = []string{"ph-app-1"}
	h.a.m.Shown = "ph-app-1"
	h.a.m.Right = view.RightPane{Tabs: []view.RightTab{{ID: "chosen", Kind: view.TabFile, Title: "User content"}}, Chosen: 0}
	h.a.m.Terminal = func(ctx *ui.Context, slot ui.Element, _ string) ui.Element {
		var terminal ui.Element
		slot.Children(func() { terminal = ui.Box(ctx).Fill().Label("phone relay terminal").Focusable() })
		return terminal
	}
	h.frame()
	h.frame()
	if !h.tt.Focused("phone relay terminal") {
		t.Fatal("terminal did not start focused")
	}
	shown, right, drawer := h.a.m.Shown, h.a.m.Right.Chosen, h.a.m.Drawer
	r, finish := testPermission(t, h, "rq_phone", "ph-app-1")
	r.Method = proto.MethodAgentSpawn
	r.Spawn = []chana.SpawnRow{{Kind: proto.AgentCodex, Preset: "default", Prompt: "private brief", Command: "private command"}}
	completed := make(chan struct{})
	r.Completed = completed
	var mu sync.Mutex
	var outcome chana.Resolution
	r.Resolution = func() chana.Resolution {
		mu.Lock()
		defer mu.Unlock()
		return outcome
	}
	setOutcome := func(r chana.Resolution) {
		mu.Lock()
		defer mu.Unlock()
		outcome = r
	}
	h.a.presentRequest(c, r)
	h.frame()
	handled := chana.Resolution{Decision: chana.Cancel, Reason: string(chana.EndPhoneHandled), Deferred: true}
	setOutcome(handled)
	finish(handled)
	until(t, h.frame, func() bool { return len(h.a.m.Activity) == 1 })
	if act := h.a.m.Activity[0]; act.Outcome != view.OutcomePhoneHandled || act.Request.Spawn[0].Prompt != "" {
		t.Fatal("provisional activity lost the phone status or retained private text")
	}
	setOutcome(chana.Resolution{Decision: chana.Allow, Reason: string(chana.EndPhoneAllowed)})
	close(completed)
	until(t, h.frame, func() bool { return h.a.m.Activity[0].Outcome == view.OutcomePhoneAllowed })
	if len(h.a.m.Pending) != 0 || len(h.a.m.Activity) != 1 {
		t.Fatalf("finished request has %d cards and %d activity rows", len(h.a.m.Pending), len(h.a.m.Activity))
	}
	if !h.tt.Focused("phone relay terminal") || h.a.m.Shown != shown || h.a.m.Right.Chosen != right || !reflect.DeepEqual(h.a.m.Drawer, drawer) {
		t.Fatalf("phone result changed focus, tabs or drawer (focus %t, shown %q, right %d, drawer %+v)",
			h.tt.Focused("phone relay terminal"), h.a.m.Shown, h.a.m.Right.Chosen, h.a.m.Drawer)
	}
}
