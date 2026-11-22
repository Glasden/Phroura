package helper

import (
	"encoding/json"
	"errors"
	"io"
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
	standinTestSocket      = "/tmp/standin-tmux.sock"
	standinTestCreatedUnix = "1793448000"
	standinTestCreated     = "2026-10-31T12:00:00Z"
	standinTestParent      = "ph-parent-1"
	standinTestOther       = "ph-other-1"
	standinTestOffer       = "rq_00000000000000000000000000000001"
)

type standinFixture struct {
	env                                          Env
	home, run, rows, clients, sessions, launches string
	now                                          atomic.Int64
	server                                       *servePeer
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
	f.sessions = path.Join(home, "sessions")
	writeTestFile(t, f.rows, f.pane(standinTestParent, "$1", "%1", "100")+"\n"+f.pane(standinTestOther, "$2", "%2", "101"))
	writeTestFile(t, f.clients, "")
	writeTestFile(t, f.sessions, "")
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
list-sessions)
` + snapshotCommand(f.sessions) + `
;;
has-session) echo "can't find session: test"; exit 1;;
show-options) if [ "$4" = default-shell ]; then echo /bin/sh; fi;;
new-session)
sep=$(printf '%s\n' "$@" | grep -o '|[0-9a-f]\{32\}\$p|' | head -n 1)
printf '$9%s1793448000%s911%s/tmp/standin-tmux.sock\n' "$sep" "$sep" "$sep"
echo launched >> ` + shellQuote(f.launches) + `
;;
send-keys|kill-session) exit 0;;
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
	return paneRecord(append([]string{name, id, f.home, standinTestCreatedUnix, "1", "@0", "sh", "1", pane, pid, f.home, "sh", "1", standinTestSocket}, spawn...)...)
}

func standinTestParentRef() *proto.SpawnParentRef {
	return &proto.SpawnParentRef{ID: "$1", Created: standinTestCreated}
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
	return f.standinConnection(t, phoneSocketName)
}

func (f *standinFixture) standinConnection(t *testing.T, socketName string) (*proto.Conn, chan methodNotification) {
	t.Helper()
	nc, err := net.DialTimeout("unix", path.Join(f.run, socketName), time.Second)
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

func (f *standinFixture) answer(t *testing.T, card proto.SpawnsPendingParams, allow, places bool) proto.SpawnsAnswerResult {
	t.Helper()
	var result proto.SpawnsAnswerResult
	if err := f.server.call(proto.MethodSpawnsAnswer, proto.SpawnsAnswerParams{RequestID: card.RequestID, Allow: allow, AllowPlaces: places}, &result); err != nil {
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

func (f *standinFixture) localStandin(t *testing.T) *standin {
	t.Helper()
	s := &serveState{cli: &cli{env: f.env}, tmux: tmuxRunner{env: f.env}}
	if _, err := s.spawnsAccept(f.server.ctx, &proto.Request{}, proto.SpawnsAcceptParams{}); err != nil {
		t.Fatal(err)
	}
	// No reply is sent, leaving the accept loop paused for direct method tests.
	t.Cleanup(func() {
		s.stopStandin(nil, "")
		s.workers.Wait()
	})
	return s.standin
}

func requireStandinDisconnected(t *testing.T, conn *proto.Conn) {
	t.Helper()
	select {
	case <-conn.Done():
	case <-time.After(time.Second):
		t.Fatal("phone connection remained open")
	}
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

func TestStandinApprovalPlacesAndPublishedLevel(t *testing.T) {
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
	if child.Run != preset.DelegateCommand || !child.Outside || child.RecentInput ||
		child.PromptBytes != len(params.Children[0].Prompt) || len(child.Prompt) >= child.PromptBytes ||
		!utf8.ValidString(child.Prompt) || !child.SystemCut || len(child.System) > proto.SpawnCardTextBytes ||
		!slices.Equal(child.Writes, params.Children[0].Writes) || !slices.Equal(child.Checks, params.Children[0].Checks) {
		t.Fatal("incorrect card details")
	}
	// Phones from before ADR-0097 fail to read a card without it.
	if child.Fp != proto.SpawnExecFp(preset.Kind, preset.Mode, preset.Command, preset.Resume, preset.DelegateCommand, preset.DelegateResume, preset.SystemPayload) {
		t.Fatal("the card lacks the execution fingerprint older phones read")
	}
	busy := requireCode(t, conn.Call(f.server.ctx, proto.MethodAgentSpawn, f.spawnParams("other"), nil), proto.CodeBusy)
	if busy.Data["requestId"] != card.RequestID {
		t.Fatal("busy response did not identify existing card")
	}
	out := f.answer(t, card, true, true)
	if len(out.Places) != 1 || out.Places[0].Dir == nil || *out.Places[0].Dir != f.home {
		t.Fatal("answer did not apply the place")
	}
	f.ended(t, card, proto.SpawnEndedReasonAllowed)
	var result proto.AgentSpawnResult
	if err := f.wait(conn, card.RequestID, &result); err != nil || len(result.Children) != 1 || result.Children[0].ID == "" || result.Wait != proto.CoordinatorWaitOf(proto.AgentClaude) {
		t.Fatalf("wait: %v, %v", result, err)
	}
	requireCode(t, f.server.call(proto.MethodSpawnsAnswer, proto.SpawnsAnswerParams{RequestID: card.RequestID, Allow: true}, nil), proto.CodeNotFound)
	// The published auto level needs no pinning on the phone (ADR-0097).
	if err := conn.Call(f.server.ctx, proto.MethodAgentSpawn, f.spawnParams("allowed"), &result); err != nil || len(result.Children) != 1 || result.Children[0].Name != "allowed" || result.Children[0].ID == "" {
		t.Fatalf("auto spawn: %v, %v", result, err)
	}
	preset.Command = "printf changed"
	f.publish(t, proto.PresetsSetParams{Presets: []proto.PublishedPreset{preset}})
	if err := conn.Call(f.server.ctx, proto.MethodAgentSpawn, f.spawnParams("changed"), &result); err != nil || len(result.Children) != 1 || result.Children[0].Name != "changed" {
		t.Fatalf("changed auto preset did not start at once: %v, %v", result, err)
	}
	preset.Level = "confirm"
	f.publish(t, proto.PresetsSetParams{Presets: []proto.PublishedPreset{preset}})
	card = f.pending(t, conn, proto.MethodAgentSpawn, f.spawnParams("careful"))
	if card.Children[0].Level != "confirm" || card.Children[0].Outside {
		t.Fatal("published confirm level did not bring up a card")
	}
	out = f.answer(t, card, false, true)
	if len(out.Places) != 0 {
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
	requireStandinDisconnected(t, conn)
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
	offer := proto.AgentSpawnOfferParams{RequestID: standinTestOffer, Parent: standinTestParentRef(), Params: f.spawnParams("desktop-first"), Quiet: true}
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
	f.answer(t, card, true, false)
	f.ended(t, card, proto.SpawnEndedReasonDesktop)
	requireCode(t, f.wait(peer, card.RequestID, nil), proto.CodeCancelled)
	if _, err := os.Stat(f.launches); !os.IsNotExist(err) {
		t.Fatal("phone started another child after desktop claim")
	}
	offer.RequestID = "rq_00000000000000000000000000000002"
	offer.Params = f.spawnParams("phone-first")
	card = f.pending(t, peer, proto.MethodAgentSpawnOffer, offer)
	f.answer(t, card, true, true)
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
	f.answer(t, card, false, false)
	f.ended(t, card, proto.SpawnEndedReasonFailed)
	requireCode(t, f.wait(direct, card.RequestID, nil), proto.CodeInternalError)
}

func TestStandinRecentInputAndRedaction(t *testing.T) {
	f := newStandinFixture(t)
	preset := standinTestPreset("auto")
	f.publish(t, proto.PresetsSetParams{Presets: []proto.PublishedPreset{preset}})
	acceptStandin(t, f.server, proto.SpawnsAcceptParams{Places: []proto.SpawnsPlace{{Dir: &f.home}}})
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
	if !child.RecentInput || child.Outside || child.Replaces != "ph-previous-1" || child.Run != "printf 'resume %s' conversation-1" {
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
	requireStandinDisconnected(t, conn)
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

func TestStandinClosedSessionRetainsRequestID(t *testing.T) {
	f := newStandinFixture(t)
	f.publish(t, proto.PresetsSetParams{Presets: []proto.PublishedPreset{standinTestPreset("confirm")}})
	acceptStandin(t, f.server, proto.SpawnsAcceptParams{})
	conn, _ := f.connection(t)
	f.authorize(t, conn, "%1", proto.ViaOffer)
	offer := proto.AgentSpawnOfferParams{RequestID: standinTestOffer, Parent: standinTestParentRef(), Params: f.spawnParams("first-card")}
	card := f.pending(t, conn, proto.MethodAgentSpawnOffer, offer)
	writeTestFile(t, f.rows, f.pane(standinTestOther, "$2", "%2", "101"))
	f.ended(t, card, proto.SpawnEndedReasonSessionClosed)
	newParent := strings.Replace(f.pane(standinTestParent, "$1", "%1", "100"), standinTestCreatedUnix, "1793448001", 1)
	writeTestFile(t, f.rows, newParent)
	offer.Parent.Created = "2026-10-31T12:00:01Z"
	offer.Params = f.spawnParams("second-card")
	f.now.Add(int64(standinRequestTTL - time.Second))
	requireCode(t, conn.Call(f.server.ctx, proto.MethodAgentSpawnOffer, offer, nil), proto.CodeInvalidParams)
	requireCode(t, f.server.call(proto.MethodSpawnsAnswer, proto.SpawnsAnswerParams{RequestID: card.RequestID, Allow: true}, nil), proto.CodeNotFound)
	if f.launchCount(t) != 0 {
		t.Fatal("late approval started a child")
	}
	// The serve remembers the ID for two request lifetimes, across stand-ins.
	f.now.Add(int64(standinRequestTTL))
	requireCode(t, conn.Call(f.server.ctx, proto.MethodAgentSpawnOffer, offer, nil), proto.CodeInvalidParams)
	f.now.Add(int64(time.Second))
	f.pending(t, conn, proto.MethodAgentSpawnOffer, offer)
}

func TestStandinStopCancelsClaimedBatch(t *testing.T) {
	f := newStandinFixture(t)
	file := proto.PresetsSetParams{Presets: []proto.PublishedPreset{standinTestPreset("confirm")}}
	f.publish(t, file)
	st := f.localStandin(t)
	enteringLaunch := make(chan struct{})
	var launches int
	st.serve.cli.env.LookPath = func(name string) (string, error) {
		if name == "tmux" {
			launches++ // Only launchSpawn resolves tmux through the CLI environment.
			if launches == 1 {
				close(enteringLaunch)
				<-st.ctx.Done()
			}
		}
		return f.env.LookPath(name)
	}
	origin := proto.Origin{Via: proto.ViaOffer, Tmux: &proto.TmuxOrigin{Socket: standinTestSocket, Pane: "%1"}}
	children := append(f.spawnParams("first").Children, f.spawnParams("second").Children...)
	batch, source, err := st.prepareSpawn(f.server.ctx, origin, standinTestParentRef(), children, file, nil)
	if err != nil {
		t.Fatal(err)
	}
	r := &standinRequest{id: standinTestOffer, source: source, offered: true, batch: batch}
	type outcome struct {
		result any
		err    error
		reason string
	}
	done := make(chan outcome, 1)
	go func() {
		result, err, reason := st.runBatch(r, false, time.Time{})
		done <- outcome{result, err, reason}
	}()
	select {
	case <-enteringLaunch:
	case result := <-done:
		t.Fatalf("batch finished before launching: %+v", result)
	case <-time.After(3 * time.Second):
		t.Fatal("launch did not start")
	}
	if claim, err := st.serve.cli.standinClaim(r.id); err != nil || claim == nil || claim.By != spawnClaimPhone || !claim.Allow {
		t.Fatalf("request was not claimed by the phone: %+v, %v", claim, err)
	}
	if _, err := st.serve.spawnsStop(f.server.ctx, nil, proto.SpawnsStopParams{}); err != nil {
		t.Fatal(err)
	}
	select {
	case result := <-done:
		out, ok := result.result.(proto.AgentSpawnResult)
		if result.err != nil || result.reason != proto.SpawnEndedReasonFailed || !ok || len(out.Children) != 2 {
			t.Fatalf("cancelled batch: %+v", result)
		}
		for _, child := range out.Children {
			if child.ID != "" || child.Error == nil {
				t.Fatalf("cancelled launch: %+v", child)
			}
		}
	case <-time.After(time.Second):
		t.Fatal("cancelled batch did not return")
	}
	if launches != 1 || f.launchCount(t) != 0 {
		t.Fatalf("launch entered %d times after one reservation batch", launches)
	}
	if err := st.serve.standinSpawns.PrepareNames(batch.parent, batch.rows, 0); err != nil {
		t.Fatalf("failed launches retained reservations: %v", err)
	}
}

func TestStandinOfferRequiresSameParent(t *testing.T) {
	f := newStandinFixture(t)
	f.publish(t, proto.PresetsSetParams{Presets: []proto.PublishedPreset{standinTestPreset("confirm")}})
	acceptStandin(t, f.server, proto.SpawnsAcceptParams{})
	conn, _ := f.connection(t)
	f.authorize(t, conn, "%1", proto.ViaOffer)
	offer := proto.AgentSpawnOfferParams{RequestID: standinTestOffer, Params: f.spawnParams("parent-check")}
	for _, ref := range []*proto.SpawnParentRef{
		nil,
		{ID: "$1", Created: "2026-10-31T12:00:01Z"},
		{ID: "$2", Created: standinTestCreated},
	} {
		offer.Parent = ref
		err := requireCode(t, conn.Call(f.server.ctx, proto.MethodAgentSpawnOffer, offer, nil), proto.CodePolicyDenied)
		if err.Data["cause"] != proto.SpawnCauseUnresolved {
			t.Fatalf("parent %+v: %v", ref, err.Data)
		}
	}
	offer.Parent = standinTestParentRef()
	f.pending(t, conn, proto.MethodAgentSpawnOffer, offer)
}

func TestStandinConfirmedBatchRejectsChangedPreset(t *testing.T) {
	f := newStandinFixture(t)
	preset := standinTestPreset("confirm")
	second := preset
	second.Name = "audit"
	file := proto.PresetsSetParams{Presets: []proto.PublishedPreset{preset, second}}
	f.publish(t, file)
	acceptStandin(t, f.server, proto.SpawnsAcceptParams{})
	conn, _ := f.connection(t)
	f.authorize(t, conn, "%1", proto.ViaCLI)
	params := f.spawnParams("first")
	other := f.spawnParams("second").Children[0]
	other.Preset = second.Name
	params.Children = append(params.Children, other)
	card := f.pending(t, conn, proto.MethodAgentSpawn, params)
	file.Presets[1].Command = "printf changed"
	f.publish(t, file)
	f.answer(t, card, true, false)
	f.ended(t, card, proto.SpawnEndedReasonFailed)
	err := requireCode(t, f.wait(conn, card.RequestID, nil), proto.CodePolicyDenied)
	if err.Message != "the preset changed after the card was shown; ask again" || f.launchCount(t) != 0 {
		t.Fatalf("stale approval did not fail the entire batch: %v", err)
	}
}

func TestStandinListDisabledDoesNotDisableSpawn(t *testing.T) {
	f := newStandinFixture(t)
	f.publish(t, proto.PresetsSetParams{ListDisabled: true, Presets: []proto.PublishedPreset{standinTestPreset("confirm")}})
	acceptStandin(t, f.server, proto.SpawnsAcceptParams{})
	conn, _ := f.connection(t)
	f.authorize(t, conn, "%1", proto.ViaCLI)
	err := requireCode(t, conn.Call(f.server.ctx, proto.MethodAgentPresets, nil, nil), proto.CodePolicyDenied)
	if err.Message != "this method or preset is disabled" {
		t.Fatal(err.Message)
	}
	f.pending(t, conn, proto.MethodAgentSpawn, f.spawnParams("still-enabled"))
}

func TestStandinRequestAndPresetReadLimits(t *testing.T) {
	f := newStandinFixture(t)
	f.publish(t, proto.PresetsSetParams{Presets: []proto.PublishedPreset{standinTestPreset("confirm")}})
	st := f.localStandin(t)
	peer := standinPeer{standin: st, origin: proto.Origin{PID: maxStandinPresetReads + 1}}
	now := f.env.now()
	for i := range maxStandinRequests {
		id := relayTestID(i)
		r := &standinRequest{id: id, finishedAt: now, done: make(chan struct{})}
		close(r.done)
		st.requests[id] = r
	}
	for i := range maxStandinPresetReads {
		source := newStandinSource(proto.TmuxSnapshot{}, nil, proto.Origin{PID: i})
		st.presetReads[source] = []time.Time{now}
	}
	request := &proto.Request{Method: proto.MethodAgentSpawnOffer}
	offer := proto.AgentSpawnOfferParams{RequestID: relayTestID(0), Parent: standinTestParentRef(), Params: f.spawnParams("at-capacity")}
	request.Params, _ = json.Marshal(offer)
	_, err := peer.agentSpawn(f.server.ctx, request)
	requireCode(t, err, proto.CodeInvalidParams)
	offer.RequestID = relayTestID(maxStandinRequests)
	request.Params, _ = json.Marshal(offer)
	_, err = peer.agentSpawn(f.server.ctx, request)
	requireCode(t, err, proto.CodeBusy)
	_, err = peer.agentPresets(f.server.ctx, &proto.Request{})
	requireCode(t, err, proto.CodeRateLimited)
	known := standinPeer{standin: st, origin: proto.Origin{PID: 1}}
	if _, err := known.agentPresets(f.server.ctx, &proto.Request{}); err != nil {
		t.Fatalf("existing source rejected at table capacity: %v", err)
	}
	f.now.Add(int64(time.Minute))
	if _, err := peer.agentPresets(f.server.ctx, &proto.Request{}); err != nil || len(st.presetReads) != 1 {
		t.Fatalf("expired preset sources were not reclaimed: %d, %v", len(st.presetReads), err)
	}
	f.now.Add(int64(standinRequestTTL - time.Minute))
	st.mu.Lock()
	spaceErr := st.checkRequestSpaceLocked(offer.RequestID)
	st.mu.Unlock()
	if spaceErr != nil || len(st.requests) != 0 {
		t.Fatalf("expired requests were not reclaimed: %d, %v", len(st.requests), spaceErr)
	}
}

func TestStandinPhoneSocketConnectionLimit(t *testing.T) {
	f := newStandinFixture(t)
	acceptStandin(t, f.server, proto.SpawnsAcceptParams{})
	addr := path.Join(f.run, phoneSocketName)
	for range maxStandinConns {
		conn, err := net.DialTimeout("unix", addr, time.Second)
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { conn.Close() })
	}
	extra, err := net.DialTimeout("unix", addr, time.Second)
	if err != nil {
		t.Fatal(err)
	}
	defer extra.Close()
	if err := extra.SetReadDeadline(time.Now().Add(time.Second)); err != nil {
		t.Fatal(err)
	}
	var data [1]byte
	if _, err := extra.Read(data[:]); !errors.Is(err, io.EOF) {
		t.Fatalf("connection beyond the limit was not immediately closed: %v", err)
	}
}
