package helper

import (
	"os"
	"path"
	"strings"
	"testing"

	"phroura/internal/proto"
)

// A late spawns.answer on the same serve cannot reach a new card that
// reuses the ID after the phone accepted again.
func TestStandinRequestIDsSurviveReaccept(t *testing.T) {
	f := newStandinFixture(t)
	f.publish(t, proto.PresetsSetParams{Presets: []proto.PublishedPreset{standinTestPreset("confirm")}})
	acceptStandin(t, f.server, proto.SpawnsAcceptParams{})
	conn, _ := f.connection(t)
	f.authorize(t, conn, "%1", proto.ViaOffer)
	offer := proto.AgentSpawnOfferParams{RequestID: standinTestOffer, Parent: standinTestParentRef(), Params: f.spawnParams("first")}
	card := f.pending(t, conn, proto.MethodAgentSpawnOffer, offer)
	if err := f.server.call(proto.MethodSpawnsStop, proto.SpawnsStopParams{}, nil); err != nil {
		t.Fatal(err)
	}
	f.ended(t, card, proto.SpawnEndedReasonCancelled)
	acceptStandin(t, f.server, proto.SpawnsAcceptParams{})
	again, _ := f.connection(t)
	f.authorize(t, again, "%1", proto.ViaOffer)
	offer.Params = f.spawnParams("second")
	requireCode(t, again.Call(f.server.ctx, proto.MethodAgentSpawnOffer, offer, nil), proto.CodeInvalidParams)
	requireCode(t, f.server.call(proto.MethodSpawnsAnswer, proto.SpawnsAnswerParams{RequestID: standinTestOffer, Allow: true}, nil), proto.CodeNotFound)
	if f.launchCount(t) != 0 {
		t.Fatal("a reused request ID launched")
	}
}

func TestStandinOffAnswersBeforeOfferChecks(t *testing.T) {
	f := newStandinFixture(t)
	f.publish(t, proto.PresetsSetParams{Off: true})
	acceptStandin(t, f.server, proto.SpawnsAcceptParams{})
	conn, _ := f.connection(t)
	f.authorize(t, conn, "%1", proto.ViaOffer)
	// No parent: the master switch still answers first.
	err := requireCode(t, conn.Call(f.server.ctx, proto.MethodAgentSpawnOffer, proto.AgentSpawnOfferParams{RequestID: standinTestOffer, Params: f.spawnParams("x")}, nil), proto.CodePolicyDenied)
	if err.Data["cause"] != proto.SpawnCauseOff {
		t.Fatalf("cause %v", err.Data)
	}
}

// Whoever approved it, the server does not put a channel token into a child.
func TestLaunchSpawnRefusesChannelTokens(t *testing.T) {
	f := newStandinFixture(t)
	st := f.localStandin(t)
	token := st.serve.cli.publishedChannelToken(phoneTokenName)
	if token == "" {
		t.Fatal("no phone token")
	}
	_, err := st.serve.launchSpawn(f.server.ctx, proto.AgentLaunchParams{Prompt: "use " + token})
	if e, ok := proto.AsError(err); !ok || e.Code != proto.CodeInvalidParams || e.Message != "spawn parameters contain protected channel data" {
		t.Fatalf("launch: %v", err)
	}
}

// A card that is being launched when the phone stops still ends on the phone.
func TestStandinStopEndsCardBeingLaunched(t *testing.T) {
	f := newStandinFixture(t)
	f.publish(t, proto.PresetsSetParams{Presets: []proto.PublishedPreset{standinTestPreset("confirm")}})
	acceptStandin(t, f.server, proto.SpawnsAcceptParams{})
	conn, _ := f.connection(t)
	f.authorize(t, conn, "%1", proto.ViaCLI)
	card := f.pending(t, conn, proto.MethodAgentSpawn, f.spawnParams("slow"))
	tool := path.Join(f.home, "tmux")
	script, err := os.ReadFile(tool)
	if err != nil {
		t.Fatal(err)
	}
	// new-session now hangs until the launch is cancelled.
	slow := strings.Replace(string(script), "new-session)\n", "new-session)\nexec sleep 30\n", 1)
	if slow == string(script) {
		t.Fatal("fixture changed")
	}
	if err := os.WriteFile(tool+".new", []byte(slow), 0700); err != nil {
		t.Fatal(err)
	}
	if err := os.Rename(tool+".new", tool); err != nil {
		t.Fatal(err)
	}
	f.answer(t, card, true, false, false)
	if err := f.server.call(proto.MethodSpawnsStop, proto.SpawnsStopParams{}, nil); err != nil {
		t.Fatal(err)
	}
	ended := standinNotification[proto.SpawnsEndedParams](t, f.server.notifications, proto.NotifySpawnsEnded)
	if ended.RequestID != card.RequestID || ended.Reason == proto.SpawnEndedReasonAllowed {
		t.Fatalf("ended %+v", ended)
	}
	if f.launchCount(t) != 0 {
		t.Fatal("launched after stop")
	}
}
