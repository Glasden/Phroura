package helper

import (
	"os"
	"strings"
	"testing"
	"time"

	"phroura/internal/proto"
)

// These tests join the two halves of ADR-0093 that are tested separately
// elsewhere: the CLI and the desktop serve as clients, and the phone's
// serve as the stand-in behind phone.sock.

func (f *standinFixture) cliEnv(pane string) Env {
	env := f.env
	vars := map[string]string{"HOME": f.home, "TMUX": standinTestSocket + ",1,0", "TMUX_PANE": pane}
	env.Getenv = func(k string) string { return vars[k] }
	env.Getwd = func() (string, error) { return f.home, nil }
	return env
}

func (f *standinFixture) launchCount(t *testing.T) int {
	t.Helper()
	data, err := os.ReadFile(f.launches)
	if os.IsNotExist(err) {
		return 0
	}
	if err != nil {
		t.Fatal(err)
	}
	return strings.Count(string(data), "launched")
}

type cliOutcome struct {
	code        int
	out, stderr string
}

func runCLIAsync(t *testing.T, env Env, args ...string) <-chan cliOutcome {
	done := make(chan cliOutcome, 1)
	go func() {
		code, out, stderr := runCLI(t, env, args...)
		done <- cliOutcome{code, out, stderr}
	}()
	return done
}

func awaitCLI(t *testing.T, done <-chan cliOutcome) cliOutcome {
	t.Helper()
	select {
	case r := <-done:
		return r
	case <-time.After(10 * time.Second):
		t.Fatal("the CLI did not return")
		return cliOutcome{}
	}
}

func TestStandinCLIEndToEnd(t *testing.T) {
	f := newStandinFixture(t)
	confirm := standinTestPreset("confirm")
	auto := standinTestPreset("auto")
	auto.Name = "review"
	f.publish(t, proto.PresetsSetParams{Presets: []proto.PublishedPreset{confirm, auto}})
	fp := proto.SpawnExecFp(auto.Kind, auto.Mode, auto.Command, auto.Resume, auto.DelegateCommand, auto.DelegateResume, auto.SystemPayload)
	// The fixture's home is not a repository: allow it as a place, as the
	// phone would after "always allow" on an earlier card.
	acceptStandin(t, f.server, proto.SpawnsAcceptParams{
		Trust:  []proto.SpawnsTrust{{Kind: auto.Kind, Name: auto.Name, Fp: fp}},
		Places: []proto.SpawnsPlace{{Dir: &f.home}},
	})
	env := f.cliEnv("%1")
	token := (&cli{env: f.env}).publishedChannelToken(phoneTokenName)
	noToken := func(r cliOutcome) {
		t.Helper()
		if token == "" || strings.Contains(r.out, token) || strings.Contains(r.stderr, token) {
			t.Fatal("the CLI's output holds the phone token")
		}
	}

	// No desktop socket: presets come from the phone's serve.
	code, out, stderr := runCLI(t, env, "presets", "--json")
	noToken(cliOutcome{code, out, stderr})
	if code != 0 || !strings.Contains(out, `"name":"impl"`) || !strings.Contains(out, `"name":"review"`) {
		t.Fatalf("presets = %d %q %q", code, out, stderr)
	}

	// The pinned auto preset starts without a card.
	r := awaitCLI(t, runCLIAsync(t, env, "spawn", "codex", "--preset", "review", "--cwd", f.home, "--name", "quick", "--prompt", "look"))
	noToken(r)
	if r.code != 0 || !strings.Contains(r.out, "quick") || f.launchCount(t) != 1 {
		t.Fatalf("auto spawn = %d %q %q, launches %d", r.code, r.out, r.stderr, f.launchCount(t))
	}

	// A confirm preset waits for the phone's answer.
	done := runCLIAsync(t, env, "spawn", "codex", "--preset", "impl", "--cwd", f.home, "--name", "careful", "--prompt", "private-prompt-sentinel", "--wait", "30")
	card := standinNotification[proto.SpawnsPendingParams](t, f.server.notifications, proto.NotifySpawnsPending)
	if card.Session != standinTestParent || card.Offered || len(card.Children) != 1 || card.Children[0].Name != "careful" {
		t.Fatalf("card %+v", card)
	}
	if f.launchCount(t) != 1 {
		t.Fatal("a confirm preset started before the answer")
	}
	f.answer(t, card, true, false, false)
	f.ended(t, card, proto.SpawnEndedReasonAllowed)
	r = awaitCLI(t, done)
	noToken(r)
	if r.code != 0 || !strings.Contains(r.out, "careful") || !strings.Contains(r.stderr, "on the phone") || f.launchCount(t) != 2 {
		t.Fatalf("confirmed spawn = %d %q %q, launches %d", r.code, r.out, r.stderr, f.launchCount(t))
	}

	// A denial reaches the CLI as the user's no.
	done = runCLIAsync(t, env, "spawn", "codex", "--preset", "impl", "--cwd", f.home, "--name", "refused", "--prompt", "work", "--wait", "30")
	card = standinNotification[proto.SpawnsPendingParams](t, f.server.notifications, proto.NotifySpawnsPending)
	f.answer(t, card, false, false, false)
	r = awaitCLI(t, done)
	if r.code != proto.ExitDenied || f.launchCount(t) != 2 {
		t.Fatalf("denied spawn = %d %q %q", r.code, r.out, r.stderr)
	}
}

func TestStandinDesktopOfferEndToEnd(t *testing.T) {
	f := newStandinFixture(t)
	f.publish(t, proto.PresetsSetParams{Presets: []proto.PublishedPreset{standinTestPreset("confirm")}})
	acceptStandin(t, f.server, proto.SpawnsAcceptParams{})
	desktop := newServePeer(t, f.env)
	desktop.hello(t)
	origin := proto.Origin{Via: proto.ViaCLI, Tmux: &proto.TmuxOrigin{Socket: standinTestSocket, Pane: "%1"}}
	offer := func(id, name string) proto.SpawnsPendingParams {
		t.Helper()
		var result proto.SpawnsOfferResult
		if err := desktop.call(proto.MethodSpawnsOffer, proto.SpawnsOfferParams{RequestID: id, Origin: origin, Parent: standinTestParentRef(), Params: f.spawnParams(name)}, &result); err != nil || result.Outcome != proto.SpawnOutcomePending {
			t.Fatalf("offer: %+v, %v", result, err)
		}
		card := standinNotification[proto.SpawnsPendingParams](t, f.server.notifications, proto.NotifySpawnsPending)
		if card.RequestID != id || !card.Offered {
			t.Fatalf("offered card %+v", card)
		}
		return card
	}
	wait := func(id string) <-chan proto.SpawnsOfferResult {
		ch := make(chan proto.SpawnsOfferResult, 1)
		go func() {
			var result proto.SpawnsOfferResult
			if err := desktop.call(proto.MethodSpawnsWait, proto.SpawnsWaitParams{RequestID: id}, &result); err != nil {
				result.Reason = err.Error()
			}
			ch <- result
		}()
		return ch
	}
	waited := func(ch <-chan proto.SpawnsOfferResult) proto.SpawnsOfferResult {
		t.Helper()
		select {
		case r := <-ch:
			return r
		case <-time.After(10 * time.Second):
			t.Fatal("spawns.wait did not return")
			return proto.SpawnsOfferResult{}
		}
	}
	decide := func(id string, allow bool) proto.SpawnsDecideResult {
		t.Helper()
		var result proto.SpawnsDecideResult
		if err := desktop.call(proto.MethodSpawnsDecide, proto.SpawnsDecideParams{RequestID: id, Allow: allow}, &result); err != nil {
			t.Fatal(err)
		}
		return result
	}

	t.Run("phone answers first", func(t *testing.T) {
		const id = "rq_00000000000000000000000000000011"
		card := offer(id, "first")
		ch := wait(id)
		f.answer(t, card, true, false, false)
		f.ended(t, card, proto.SpawnEndedReasonAllowed)
		r := waited(ch)
		if r.Outcome != proto.SpawnOutcomeAllowed || r.Result == nil || len(r.Result.Children) != 1 || r.Result.Children[0].ID == "" {
			t.Fatalf("relayed outcome %+v", r)
		}
		late := decide(id, true)
		if late.Claimed || late.By != spawnClaimPhone || late.Allow == nil || !*late.Allow {
			t.Fatalf("late desktop decision %+v", late)
		}
		if f.launchCount(t) != 1 {
			t.Fatal("expected exactly one launch")
		}
	})

	t.Run("desktop decides first", func(t *testing.T) {
		const id = "rq_00000000000000000000000000000012"
		card := offer(id, "second")
		ch := wait(id)
		if got := decide(id, true); !got.Claimed {
			t.Fatalf("desktop claim %+v", got)
		}
		f.ended(t, card, proto.SpawnEndedReasonDesktop)
		r := waited(ch)
		if r.Outcome == proto.SpawnOutcomeAllowed {
			t.Fatalf("phone reported a launch after the desktop claimed: %+v", r)
		}
		requireCode(t, f.server.call(proto.MethodSpawnsAnswer, proto.SpawnsAnswerParams{RequestID: id, Allow: true}, nil), proto.CodeNotFound)
		if f.launchCount(t) != 1 {
			t.Fatal("the phone launched a card the desktop had claimed")
		}
	})

	t.Run("desktop claim without cancel", func(t *testing.T) {
		const id = "rq_00000000000000000000000000000013"
		card := offer(id, "third")
		// The desktop's claim lands, but its request.cancel never does.
		if claimed, _, err := (&cli{env: f.env}).claimSpawn(id, spawnClaimDesktop, false); err != nil || !claimed {
			t.Fatalf("claim: %v %v", claimed, err)
		}
		f.ended(t, card, proto.SpawnEndedReasonDesktop)
		if f.launchCount(t) != 1 {
			t.Fatal("unexpected launch")
		}
	})

	t.Run("CLI cancels the offered card on the phone", func(t *testing.T) {
		const id = "rq_00000000000000000000000000000014"
		card := offer(id, "cli-cancel")
		ch := wait(id)
		conn, _ := f.connection(t)
		f.authorize(t, conn, "%1", proto.ViaCLI)
		if err := conn.Call(f.server.ctx, proto.MethodRequestCancel, proto.RequestCancelParams{RequestID: id}, nil); err != nil {
			t.Fatal(err)
		}
		f.ended(t, card, proto.SpawnEndedReasonCancelled)
		if result := waited(ch); result.Outcome != proto.SpawnOutcomeDenied {
			t.Fatalf("cancelled offer result %+v", result)
		}
		decision := decide(id, true)
		if decision.Claimed || decision.By != spawnClaimPhone || decision.Allow == nil || *decision.Allow || f.launchCount(t) != 1 {
			t.Fatalf("desktop decision after phone cancellation %+v", decision)
		}
	})
}
