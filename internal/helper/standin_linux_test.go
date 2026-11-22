package helper

import (
	"encoding/json"
	"net"
	"os"
	"os/exec"
	"path"
	"slices"
	"strconv"
	"strings"
	"sync/atomic"
	"testing"
	"time"
	"unicode/utf8"

	"phroura/internal/proto"
)

const (
	standinTestSocket  = "/tmp/standin-tmux.sock"
	standinTestCreated = "1793448000"
	standinTestParent  = "ph-parent-1"
	standinTestOther   = "ph-other-1"
	standinTestOffer   = "rq_00000000000000000000000000000001"
)

type standinFixture struct {
	env                                Env
	home, run, rows, clients, launches string
	now                                atomic.Int64
	server                             *servePeer
}

func newStandinFixture(t *testing.T) *standinFixture {
	t.Helper()
	env := testMethodEnv(t)
	home, _ := env.homeDir()
	f := &standinFixture{home: home, run: path.Join(home, proto.RunDir)}
	f.now.Store(time.Now().UnixNano())
	env.Now = func() time.Time { return time.Unix(0, f.now.Load()) }
	env.ProcRoot = writeProcTree(t, fakeProc{pid: 100, ppid: 1, comm: "sh"}, fakeProc{pid: 200, ppid: 100, comm: "claude"})
	f.rows, f.clients, f.launches = path.Join(home, "panes"), path.Join(home, "clients"), path.Join(home, "launches")
	writeTestFile(t, f.rows, f.pane(standinTestParent, "$1", "%1", "100")+"\n"+f.pane(standinTestOther, "$2", "%2", "101"))
	writeTestFile(t, f.clients, "")
	tool := path.Join(home, "tmux")
	script := `#!/bin/sh
case "$2" in
-V) echo 'tmux 3.4';;
list-panes)
` + snapshotCommand(f.rows) + `
;;
list-clients)
` + snapshotCommand(f.clients) + `
;;
has-session) echo "can't find session: test"; exit 1;;
show-options) if [ "$4" = default-shell ]; then echo /bin/sh; fi;;
new-session)
sep=$(printf '%s\n' "$@" | grep -o '|[0-9a-f]\{32\}\$p|' | head -n 1)
printf '$9%s1793448000%s911%s/tmp/standin-tmux.sock\n' "$sep" "$sep" "$sep"
echo launched >> ` + shellQuote(f.launches) + `
;;
send-keys|list-sessions|kill-session) exit 0;;
*) exit 1;;
esac
`
	if err := os.WriteFile(tool, []byte(script), 0700); err != nil {
		t.Fatal(err)
	}
	env.LookPath = func(name string) (string, error) {
		if name == "tmux" {
			return tool, nil
		}
		return "", exec.ErrNotFound
	}
	f.env = env
	f.server = newServePeer(t, env)
	f.server.hello(t)
	return f
}

func (f *standinFixture) pane(name, id, pane, pid string, spawn ...string) string {
	return paneRecord(append([]string{name, id, f.home, standinTestCreated, "1", "@0", "sh", "1", pane, pid, f.home, "sh", "1", standinTestSocket}, spawn...)...)
}

func standinTestPreset(level string) proto.PublishedPreset {
	return proto.PublishedPreset{Kind: proto.AgentCodex, Name: "impl", Mode: proto.SpawnModeExec, Level: level, Command: "printf test", Resume: "printf %s {id}", DelegateCommand: "printf delegate", DelegateResume: "printf 'resume %s' {id}"}
}

func (f *standinFixture) publish(t *testing.T, p proto.PresetsSetParams) bool {
	t.Helper()
	var result proto.PresetsSetResult
	if err := f.server.call(proto.MethodPresetsSet, p, &result); err != nil {
		t.Fatal(err)
	}
	return result.Changed
}

func acceptStandin(t *testing.T, server *servePeer, params proto.SpawnsAcceptParams) {
	t.Helper()
	var result proto.SpawnsAcceptResult
	if err := server.call(proto.MethodSpawnsAccept, params, &result); err != nil || !result.Listening {
		t.Fatalf("accept: %v, %v", result, err)
	}
}

func (f *standinFixture) connection(t *testing.T) (*proto.Conn, chan methodNotification) {
	t.Helper()
	nc, err := net.DialTimeout("unix", path.Join(f.run, phoneSocketName), time.Second)
	if err != nil {
		t.Fatal(err)
	}
	ch := make(chan methodNotification, 16)
	conn := proto.NewConn(nc, proto.ConnOptions{OnNotify: func(method string, data json.RawMessage) {
		ch <- methodNotification{method, data}
	}})
	t.Cleanup(func() { conn.Close() })
	go func() { _ = conn.Run() }()
	return conn, ch
}

func (f *standinFixture) authorize(t *testing.T, conn *proto.Conn, pane, via string) proto.HelloResult {
	t.Helper()
	token := (&cli{env: f.env}).publishedChannelToken(phoneTokenName)
	var result proto.HelloResult
	if err := conn.Call(f.server.ctx, proto.MethodHello, proto.HelloParams{
		Protocol: proto.Version, Token: token,
		Origin: proto.Origin{Via: via, Tmux: &proto.TmuxOrigin{Socket: standinTestSocket, Pane: pane}, Agent: &proto.AgentOrigin{Kind: proto.AgentCodex}},
	}, &result); err != nil {
		t.Fatal(err)
	}
	return result
}

func standinNotification[T any](t *testing.T, ch <-chan methodNotification, method string) T {
	t.Helper()
	timer := time.NewTimer(5 * time.Second)
	defer timer.Stop()
	for {
		select {
		case n := <-ch:
			if n.method == method {
				var result T
				if err := json.Unmarshal(n.raw, &result); err != nil {
					t.Fatal(err)
				}
				return result
			}
		case <-timer.C:
			t.Fatalf("missing %s", method)
			var zero T
			return zero
		}
	}
}

func (f *standinFixture) spawnParams(name string) proto.AgentSpawnParams {
	return proto.AgentSpawnParams{Children: []proto.AgentSpawnChild{{Kind: proto.AgentCodex, Preset: "impl", CWD: f.home, Name: name, Prompt: "private-prompt-sentinel"}}}
}

func (f *standinFixture) pending(t *testing.T, conn *proto.Conn, method string, params any) proto.SpawnsPendingParams {
	t.Helper()
	var pending proto.PendingResult
	if err := conn.Call(f.server.ctx, method, params, &pending); err != nil || !pending.Pending || !proto.ValidRequestID(pending.RequestID) {
		t.Fatalf("pending: %v, %v", pending, err)
	}
	card := standinNotification[proto.SpawnsPendingParams](t, f.server.notifications, proto.NotifySpawnsPending)
	if card.RequestID != pending.RequestID || card.Session != standinTestParent || card.Agent != proto.AgentClaude {
		t.Fatalf("unexpected card: request=%s, session=%s, agent=%s", card.RequestID, card.Session, card.Agent)
	}
	return card
}

func (f *standinFixture) answer(t *testing.T, card proto.SpawnsPendingParams, allow, trust, places bool) proto.SpawnsAnswerResult {
	t.Helper()
	var result proto.SpawnsAnswerResult
	if err := f.server.call(proto.MethodSpawnsAnswer, proto.SpawnsAnswerParams{RequestID: card.RequestID, Allow: allow, Trust: trust, AllowPlaces: places}, &result); err != nil {
		t.Fatal(err)
	}
	return result
}

func (f *standinFixture) ended(t *testing.T, card proto.SpawnsPendingParams, reason string) {
	t.Helper()
	ended := standinNotification[proto.SpawnsEndedParams](t, f.server.notifications, proto.NotifySpawnsEnded)
	if ended.RequestID != card.RequestID || ended.Reason != reason {
		t.Fatalf("ended %v, want %s for %s", ended, reason, card.RequestID)
	}
}

func (f *standinFixture) wait(conn *proto.Conn, id string, result any) error {
	return conn.Call(f.server.ctx, proto.MethodRequestWait, proto.RequestWaitParams{RequestID: id}, result)
}

func TestStandinSocketAndPresets(t *testing.T) {
	f := newStandinFixture(t)
	acceptStandin(t, f.server, proto.SpawnsAcceptParams{})
	for _, name := range []string{phoneSocketName, phoneTokenName} {
		info, err := os.Lstat(path.Join(f.run, name))
		if err != nil || info.Mode().Perm() != 0600 {
			t.Fatalf("unsafe %s: %v %v", name, info, err)
		}
	}
	bad, _ := f.connection(t)
	requireCode(t, bad.Call(f.server.ctx, proto.MethodAgentPresets, nil, nil), proto.CodeUnauthorized)
	bad, _ = f.connection(t)
	requireCode(t, bad.Call(f.server.ctx, proto.MethodHello, proto.HelloParams{Protocol: proto.Version, Token: "wrong"}, nil), proto.CodeUnauthorized)
	conn, _ := f.connection(t)
	hello := f.authorize(t, conn, "%1", proto.ViaCLI)
	want := []string{proto.MethodHello, proto.MethodAgentPresets, proto.MethodAgentSpawn, proto.MethodRequestWait, proto.MethodRequestCancel, proto.MethodAgentSpawnOffer}
	if !slices.Equal(hello.Methods, want) || hello.Session == nil || hello.Session.Name != standinTestParent || hello.Session.Visible || hello.Session.Tab != nil {
		t.Fatalf("hello %v, session %v", hello.Methods, hello.Session)
	}
	requireCode(t, conn.Call(f.server.ctx, proto.MethodPing, nil, nil), proto.CodeMethodNotFound)
	requireCode(t, conn.Call(f.server.ctx, proto.MethodAgentSpawnOffer, nil, nil), proto.CodeMethodNotFound)
	for _, method := range []string{proto.MethodAgentPresets, proto.MethodAgentSpawn} {
		err := requireCode(t, conn.Call(f.server.ctx, method, nil, nil), proto.CodeNotReady)
		if err.Message != "no presets published on this server; connect Phroura on the desktop once" {
			t.Errorf("unexpected message %q", err.Message)
		}
	}
	p := standinTestPreset("auto")
	config := proto.PresetsSetParams{Presets: []proto.PublishedPreset{p}}
	if !f.publish(t, config) || f.publish(t, config) {
		t.Fatal("incorrect changed status for first and repeated write")
	}
	f.publish(t, proto.PresetsSetParams{Off: true})
	err := requireCode(t, conn.Call(f.server.ctx, proto.MethodAgentPresets, nil, nil), proto.CodePolicyDenied)
	if err.Data["cause"] != proto.SpawnCauseOff {
		t.Fatalf("off cause %v", err.Data)
	}
	requireCode(t, conn.Call(f.server.ctx, proto.MethodAgentSpawn, nil, nil), proto.CodePolicyDenied)
	f.publish(t, proto.PresetsSetParams{Disabled: true})
	var view proto.AgentPresetsResult
	if err := conn.Call(f.server.ctx, proto.MethodAgentPresets, nil, &view); err != nil || len(view.Presets) != 0 {
		t.Fatalf("disabled presets: %v, %v", view, err)
	}
	err = requireCode(t, conn.Call(f.server.ctx, proto.MethodAgentSpawn, nil, nil), proto.CodePolicyDenied)
	if err.Message != "this method or preset is disabled" {
		t.Fatal(err.Message)
	}
	config.Visibility = map[string][]string{proto.AgentClaude: {"codex/another"}}
	f.publish(t, config)
	if err := conn.Call(f.server.ctx, proto.MethodAgentPresets, nil, &view); err != nil || len(view.Presets) != 0 {
		t.Fatalf("hidden presets: %v, %v", view, err)
	}
	requireCode(t, conn.Call(f.server.ctx, proto.MethodAgentSpawn, f.spawnParams("hidden"), nil), proto.CodeNotFound)
}

func TestStandinApprovalTrustPlacesAndFingerprint(t *testing.T) {
	f := newStandinFixture(t)
	preset := standinTestPreset("auto")
	preset.System = strings.Repeat("界", proto.SpawnCardTextBytes/3+10)
	preset.SystemPayload = preset.System
	f.publish(t, proto.PresetsSetParams{Presets: []proto.PublishedPreset{preset}})
	acceptStandin(t, f.server, proto.SpawnsAcceptParams{})
	conn, notices := f.connection(t)
	f.authorize(t, conn, "%1", proto.ViaCLI)
	params := f.spawnParams("auth")
	params.Children[0].Prompt = strings.Repeat("目", proto.SpawnCardTextBytes/3+1)
	params.Children[0].Round = 1
	params.Children[0].Writes = []string{"internal/auth/**"}
	params.Children[0].Checks = []string{"go test ./internal/auth"}
	card := f.pending(t, conn, proto.MethodAgentSpawn, params)
	n := standinNotification[proto.RequestPendingParams](t, notices, proto.NotifyRequestPending)
	if n.RequestID != card.RequestID || n.Method != proto.MethodAgentSpawn || n.Kind != proto.RequestConfirm {
		t.Fatal(n)
	}
	child := card.Children[0]
	if child.Run != preset.DelegateCommand || !child.Trustable || !child.Outside || child.RecentInput ||
		child.PromptBytes != len(params.Children[0].Prompt) || len(child.Prompt) >= child.PromptBytes ||
		!utf8.ValidString(child.Prompt) || !child.SystemCut || len(child.System) > proto.SpawnCardTextBytes ||
		!slices.Equal(child.Writes, params.Children[0].Writes) || !slices.Equal(child.Checks, params.Children[0].Checks) {
		t.Fatal("incorrect card details")
	}
	busy := requireCode(t, conn.Call(f.server.ctx, proto.MethodAgentSpawn, f.spawnParams("other"), nil), proto.CodeBusy)
	if busy.Data["requestId"] != card.RequestID {
		t.Fatal("busy response did not identify existing card")
	}
	out := f.answer(t, card, true, true, true)
	if len(out.Trusted) != 1 || out.Trusted[0].Fp != child.Fp || len(out.Places) != 1 || out.Places[0].Dir == nil || *out.Places[0].Dir != f.home {
		t.Fatal("answer did not apply trust and place")
	}
	f.ended(t, card, proto.SpawnEndedReasonAllowed)
	var result proto.AgentSpawnResult
	if err := f.wait(conn, card.RequestID, &result); err != nil || len(result.Children) != 1 || result.Children[0].ID == "" || result.Wait != proto.CoordinatorWaitOf(proto.AgentClaude) {
		t.Fatalf("wait: %v, %v", result, err)
	}
	requireCode(t, f.server.call(proto.MethodSpawnsAnswer, proto.SpawnsAnswerParams{RequestID: card.RequestID, Allow: true}, nil), proto.CodeNotFound)
	if err := conn.Call(f.server.ctx, proto.MethodAgentSpawn, f.spawnParams("trusted"), &result); err != nil || len(result.Children) != 1 || result.Children[0].Name != "trusted" || result.Children[0].ID == "" {
		t.Fatalf("trusted spawn: %v, %v", result, err)
	}
	preset.Command = "printf changed"
	f.publish(t, proto.PresetsSetParams{Presets: []proto.PublishedPreset{preset}})
	card = f.pending(t, conn, proto.MethodAgentSpawn, f.spawnParams("changed"))
	if !card.Children[0].Trustable || card.Children[0].Fp == child.Fp || card.Children[0].Outside {
		t.Fatal("changed execution fingerprint did not reintroduce confirmation")
	}
	out = f.answer(t, card, false, true, true)
	if len(out.Trusted) != 0 || len(out.Places) != 0 {
		t.Fatal("denial modified approval settings")
	}
	f.ended(t, card, proto.SpawnEndedReasonDenied)
	requireCode(t, f.wait(conn, card.RequestID, nil), proto.CodeDenied)

	log, err := os.ReadFile(path.Join(f.home, ".phroura/logs/serve.log"))
	if err != nil || strings.Contains(string(log), params.Children[0].Prompt) || strings.Contains(string(log), "private-prompt-sentinel") ||
		!strings.Contains(string(log), "decision=auto outcome=allowed") || !strings.Contains(string(log), "decision=confirmed outcome=denied") ||
		!strings.Contains(string(log), "prompt_bytes="+strconv.Itoa(child.PromptBytes)) {
		t.Fatal("missing or unsafe spawn log")
	}
}

func TestStandinPendingLifecycleAndIsolation(t *testing.T) {
	f := newStandinFixture(t)
	f.publish(t, proto.PresetsSetParams{Presets: []proto.PublishedPreset{standinTestPreset("confirm")}})
	acceptStandin(t, f.server, proto.SpawnsAcceptParams{})
	conn, _ := f.connection(t)
	f.authorize(t, conn, "%1", proto.ViaCLI)
	card := f.pending(t, conn, proto.MethodAgentSpawn, f.spawnParams("cancelled"))
	conn.Close()
	other, _ := f.connection(t)
	f.authorize(t, other, "%2", proto.ViaCLI)
	requireCode(t, f.wait(other, card.RequestID, nil), proto.CodeNotFound)
	requireCode(t, other.Call(f.server.ctx, proto.MethodRequestCancel, proto.RequestCancelParams{RequestID: card.RequestID}, nil), proto.CodeNotFound)
	conn, _ = f.connection(t)
	f.authorize(t, conn, "%1", proto.ViaCLI)
	if err := conn.Call(f.server.ctx, proto.MethodRequestCancel, proto.RequestCancelParams{}, nil); err != nil {
		t.Fatal(err)
	}
	f.ended(t, card, proto.SpawnEndedReasonCancelled)
	requireCode(t, f.wait(conn, card.RequestID, nil), proto.CodeCancelled)
	card = f.pending(t, conn, proto.MethodAgentSpawn, f.spawnParams("expires"))
	f.now.Add(int64(standinRequestTTL))
	requireCode(t, f.wait(conn, card.RequestID, nil), proto.CodeExpired)
	f.ended(t, card, proto.SpawnEndedReasonExpired)
	requireCode(t, f.server.call(proto.MethodSpawnsAnswer, proto.SpawnsAnswerParams{RequestID: card.RequestID}, nil), proto.CodeNotFound)
	card = f.pending(t, conn, proto.MethodAgentSpawn, f.spawnParams("stopped"))
	if err := f.server.call(proto.MethodSpawnsStop, nil, nil); err != nil {
		t.Fatal(err)
	}
	f.ended(t, card, proto.SpawnEndedReasonCancelled)
	for _, name := range []string{phoneSocketName, phoneTokenName} {
		if _, err := os.Lstat(path.Join(f.run, name)); !os.IsNotExist(err) {
			t.Fatalf("%s left after stop", name)
		}
	}
}

func TestStandinOffersAndClaims(t *testing.T) {
	f := newStandinFixture(t)
	preset := standinTestPreset("auto")
	f.publish(t, proto.PresetsSetParams{Presets: []proto.PublishedPreset{preset}})
	acceptStandin(t, f.server, proto.SpawnsAcceptParams{})
	peer, _ := f.connection(t)
	f.authorize(t, peer, "%1", proto.ViaOffer)
	requireCode(t, peer.Call(f.server.ctx, proto.MethodAgentPresets, nil, nil), proto.CodeMethodNotFound)
	requireCode(t, peer.Call(f.server.ctx, proto.MethodAgentSpawn, f.spawnParams("disallowed"), nil), proto.CodeMethodNotFound)
	offer := proto.AgentSpawnOfferParams{RequestID: standinTestOffer, Params: f.spawnParams("desktop-first"), Quiet: true}
	card := f.pending(t, peer, proto.MethodAgentSpawnOffer, offer)
	if !card.Offered || !card.Quiet || card.RequestID != offer.RequestID {
		t.Fatal("offer metadata missing")
	}
	requireCode(t, peer.Call(f.server.ctx, proto.MethodAgentSpawnOffer, offer, nil), proto.CodeInvalidParams)
	cli := &cli{env: f.env}
	if claimed, _, err := cli.claimSpawn(offer.RequestID, spawnClaimDesktop, true); err != nil || !claimed {
		t.Fatalf("desktop claim: %v, %v", claimed, err)
	}
	// Desktop can already have created a child with the name in the phone card.
	panes := f.pane(standinTestParent, "$1", "%1", "100")
	writeTestFile(t, f.rows, panes+f.pane("ph-desktop-child", "$4", "%4", "102", testSpawnID, "$1", "desktop-first", "impl"))
	f.answer(t, card, true, false, false)
	f.ended(t, card, proto.SpawnEndedReasonDesktop)
	requireCode(t, f.wait(peer, card.RequestID, nil), proto.CodeCancelled)
	if _, err := os.Stat(f.launches); !os.IsNotExist(err) {
		t.Fatal("phone started another child after desktop claim")
	}
	offer.RequestID = "rq_00000000000000000000000000000002"
	offer.Params = f.spawnParams("phone-first")
	card = f.pending(t, peer, proto.MethodAgentSpawnOffer, offer)
	f.answer(t, card, true, true, true)
	f.ended(t, card, proto.SpawnEndedReasonAllowed)
	direct, _ := f.connection(t)
	f.authorize(t, direct, "%1", proto.ViaCLI)
	var result proto.AgentSpawnResult
	if err := f.wait(direct, offer.RequestID, &result); err != nil || len(result.Children) != 1 || result.Children[0].ID == "" {
		t.Fatalf("phone result: %v, %v", result, err)
	}
	if claimed, existing, err := cli.claimSpawn(offer.RequestID, spawnClaimDesktop, false); err != nil || claimed || existing == nil || existing.By != spawnClaimPhone || !existing.Allow {
		t.Fatal("phone allow was not claimed")
	}
	offer.RequestID = "rq_00000000000000000000000000000003"
	offer.Params = f.spawnParams("auto-offer")
	result = proto.AgentSpawnResult{}
	if err := peer.Call(f.server.ctx, proto.MethodAgentSpawnOffer, offer, &result); err != nil || len(result.Children) != 1 || result.Children[0].ID == "" {
		t.Fatalf("auto offer: %v, %v", result, err)
	}
	if claimed, existing, err := cli.claimSpawn(offer.RequestID, spawnClaimDesktop, true); err != nil || claimed || existing == nil || existing.By != spawnClaimPhone || !existing.Allow {
		t.Fatal("auto offer did not claim")
	}
	offer.RequestID = "rq_00000000000000000000000000000004"
	offer.Params = f.spawnParams("withdrawn")
	f.publish(t, proto.PresetsSetParams{Presets: []proto.PublishedPreset{standinTestPreset("confirm")}})
	card = f.pending(t, peer, proto.MethodAgentSpawnOffer, offer)
	if claimed, _, err := cli.claimSpawn(offer.RequestID, spawnClaimDesktop, false); err != nil || !claimed {
		t.Fatal("desktop could not claim withdrawal")
	}
	if err := peer.Call(f.server.ctx, proto.MethodRequestCancel, proto.RequestCancelParams{RequestID: offer.RequestID}, nil); err != nil {
		t.Fatal(err)
	}
	f.ended(t, card, proto.SpawnEndedReasonDesktop)

	offer.RequestID = "rq_00000000000000000000000000000005"
	offer.Params = f.spawnParams("unsafe-claim")
	card = f.pending(t, peer, proto.MethodAgentSpawnOffer, offer)
	if err := os.Symlink(f.launches, path.Join(f.run, "claims", offer.RequestID)); err != nil {
		t.Fatal(err)
	}
	f.answer(t, card, false, false, false)
	f.ended(t, card, proto.SpawnEndedReasonFailed)
	requireCode(t, f.wait(direct, card.RequestID, nil), proto.CodeInternalError)
}

func TestStandinRecentInputAndRedaction(t *testing.T) {
	f := newStandinFixture(t)
	preset := standinTestPreset("auto")
	f.publish(t, proto.PresetsSetParams{Presets: []proto.PublishedPreset{preset}})
	fp := proto.SpawnExecFp(preset.Kind, preset.Mode, preset.Command, preset.Resume, preset.DelegateCommand, preset.DelegateResume, preset.SystemPayload)
	acceptStandin(t, f.server, proto.SpawnsAcceptParams{Trust: []proto.SpawnsTrust{{Kind: preset.Kind, Name: preset.Name, Fp: fp}}, Places: []proto.SpawnsPlace{{Dir: &f.home}}})
	conn, _ := f.connection(t)
	f.authorize(t, conn, "%1", proto.ViaCLI)

	token := (&cli{env: f.env}).publishedChannelToken(phoneTokenName)
	if token == "" {
		t.Fatal("test token unavailable")
	}
	previous := f.pane("ph-previous-1", "$3", "%3", "102", testSpawnID, "$1", "auth", "impl")
	writeTestFile(t, f.rows, f.pane(standinTestParent, "$1", "%1", "100")+previous+f.pane("ph-"+token, "$4", "%4", "103"))
	writeTestFile(t, path.Join(f.run, "chat", "102.input"), strconv.FormatInt(time.Now().Add(-time.Minute).UnixNano(), 10)+"\n")
	params := f.spawnParams("auth")
	params.Children[0].Round, params.Children[0].Resume, params.Children[0].Prev = 2, "conversation-1", testSpawnID
	withToken := f.spawnParams("token")
	withToken.Children[0].Prompt += token
	requireCode(t, conn.Call(f.server.ctx, proto.MethodAgentSpawn, withToken, nil), proto.CodeInvalidParams)
	card := f.pending(t, conn, proto.MethodAgentSpawn, params)
	child := card.Children[0]
	if !child.RecentInput || child.Trustable || child.Outside || child.Replaces != "ph-previous-1" || child.Run != "printf 'resume %s' conversation-1" {
		t.Fatal("resume floor or final command not represented")
	}
	if strings.Contains(standinJSON(card), token) || !slices.Contains(child.Others, "ph-[redacted]") {
		t.Fatal("token was not removed from card metadata")
	}
}

func TestStandinListenerReplacement(t *testing.T) {
	f := newStandinFixture(t)
	f.publish(t, proto.PresetsSetParams{Presets: []proto.PublishedPreset{standinTestPreset("confirm")}})
	acceptStandin(t, f.server, proto.SpawnsAcceptParams{})
	conn, _ := f.connection(t)
	f.authorize(t, conn, "%1", proto.ViaCLI)
	card := f.pending(t, conn, proto.MethodAgentSpawn, f.spawnParams("old-phone"))
	before, err := os.Lstat(path.Join(f.run, phoneSocketName))
	if err != nil {
		t.Fatal(err)
	}
	acceptStandin(t, f.server, proto.SpawnsAcceptParams{})
	same, err := os.Lstat(path.Join(f.run, phoneSocketName))
	if err != nil || !os.SameFile(before, same) {
		t.Fatal("repeated accept replaced own socket")
	}
	other := newServePeer(t, f.env)
	other.hello(t)
	acceptStandin(t, other, proto.SpawnsAcceptParams{})
	f.ended(t, card, proto.SpawnEndedReasonCancelled)
	state := standinNotification[proto.SpawnsStateParams](t, f.server.notifications, proto.NotifySpawnsState)
	if state.Listening || state.Reason != "replaced" {
		t.Fatal(state)
	}
	after, err := os.Lstat(path.Join(f.run, phoneSocketName))
	if err != nil || os.SameFile(before, after) {
		t.Fatal("new socket missing after old stand-in stopped")
	}
	conn, _ = f.connection(t)
	f.authorize(t, conn, "%1", proto.ViaCLI)
	other.conn.Close()
	deadline := time.Now().Add(time.Second)
	for time.Now().Before(deadline) {
		if _, err := os.Lstat(path.Join(f.run, phoneSocketName)); os.IsNotExist(err) {
			if _, err := os.Lstat(path.Join(f.run, phoneTokenName)); os.IsNotExist(err) {
				return
			}
		}
		time.Sleep(time.Millisecond * 10)
	}
	t.Fatal("serve disconnect did not remove the successor's socket and token")
}
