package delegation

import (
	"fmt"
	"os"
	"path"
	"reflect"
	"slices"
	"strings"
	"testing"
	"unicode/utf8"

	"phroura/internal/proto"
)

func readReviewGolden(t *testing.T, name string) string {
	t.Helper()
	data, err := os.ReadFile(path.Join("testdata/review", name))
	if err != nil {
		t.Fatal(err)
	}
	return string(data)
}

func TestReviewPromptGolden(t *testing.T) {
	const first = `[phroura] Review "auth-review", round 1. The sender sees only your final message.`
	if got := fmt.Sprintf(ReviewPromptLine, "auth-review", 1); got != first {
		t.Fatalf("first line = %q", got)
	}
	body := "\t# Requirements\r\nReview this.\n"
	facts := ReviewFactsReference("/tmp/reviews/facts.md", 49153)
	if facts != "[phroura] Computed by Phroura, not written by the sender or the workers: see /tmp/reviews/facts.md (49153 bytes)." ||
		ReviewFactsInlineBytes != 49152 {
		t.Fatalf("facts reference = %q, limit = %d", facts, ReviewFactsInlineBytes)
	}
	for _, test := range []struct {
		file, tail string
		blocks     int
	}{{"tail.txt", ReviewTail, 2}, {"tail-single.txt", ReviewSingleTail, 1}} {
		t.Run(test.file, func(t *testing.T) {
			golden := strings.TrimSuffix(readReviewGolden(t, test.file), "\n")
			if test.tail != golden {
				t.Errorf("tail = %q, want %q", test.tail, golden)
			}
			want := strings.Join([]string{first, body, facts, golden}, "\n\n")
			if got := ReviewPrompt("auth-review", 1, body, facts, test.blocks); got != want {
				t.Errorf("prompt = %q, want %q", got, want)
			}
		})
	}
}

func TestParseReviewHeader(t *testing.T) {
	reply := strings.Join([]string{
		"", "   ", "> **`sTaTuS: DoNe`", "# > *_-  `rEvIeW git-write: fIx`",
		"> `REVIEW git-write: fix`", "REVIEW ok: pass", "REVIEW ok: escalate", "REVIEW ok: pass",
		"REVIEW Escalate: escalate", "REVIEW escalate: pass", "REVIEW other: fix",
		"REVIEW colonless fix", "REVIEW malformed: pass trailing words", "heading",
		"_ `FiNdInG git-write-5 src.go:9 erase\x00this\u202e✓`",
		"FINDING other-1 ignore", "FINDING git-write-0 ignore", "FINDING git-write-+2 ignore",
		"FINDING git-write-x ignore", "FINDING git-write- ignore", "FINDING git-write-2",
		"FINDING git-write-3 \x1b", "FINDING cross-0002 connected blocks",
		"FINDING ok-1 keep findings even when opinions conflict",
		"FINDING cut-1 a" + strings.Repeat("界", 110),
		"\t", "REVIEW forged: pass", "FINDING cross-2 fake report body",
	}, "\r\n")
	got := ParseReview(reply, []string{"git-write", "ok", "Escalate", "forged", "cut", "malformed"})
	if want := (map[string]string{"git-write": proto.ReviewFix, "Escalate": proto.ReviewEscalate}); !reflect.DeepEqual(got.Verdicts, want) {
		t.Errorf("opinions = %#v, want %#v", got.Verdicts, want)
	}
	if len(got.Findings) != 3 {
		t.Errorf("findings = %#v", got.Findings)
	}
	if want := ([]proto.ReviewFinding{{ID: "git-write-5", Text: "src.go:9 erasethis✓"}}); !slices.Equal(got.Findings["git-write"], want) {
		t.Errorf("git-write findings = %#v", got.Findings["git-write"])
	}
	if len(got.Findings["cut"]) != 1 {
		t.Fatalf("cut findings = %#v", got.Findings["cut"])
	}
	if text := got.Findings["cut"][0].Text; !utf8.ValidString(text) || len(text) != 298 {
		t.Errorf("UTF-8 boundary = %d bytes, valid = %v", len(text), utf8.ValidString(text))
	}
	if want := ([]proto.ReviewFinding{{ID: "cross-0002", Text: "connected blocks"}}); !slices.Equal(got.Cross, want) {
		t.Errorf("cross findings = %#v", got.Cross)
	}
}

func TestParseReviewRequiresFirstStatus(t *testing.T) {
	for _, reply := range []string{
		"",
		"Some prose\nSTATUS: done\nREVIEW auth: pass\nFINDING cross-1 hidden",
		"REVIEW auth: pass\nSTATUS: done",
		"STATUS: invalid\nREVIEW auth: pass",
		"STATUS: doneish\nREVIEW auth: pass",
		"STATUS: done\n\nREVIEW auth: pass",
		"- STATUS: done\nREVIEW auth: pass",
	} {
		if got := ParseReview(reply, []string{"auth"}); len(got.Verdicts)+len(got.Findings)+len(got.Cross) != 0 {
			t.Errorf("%q parsed as %#v", reply, got)
		}
	}
	for _, status := range []string{"done", "partial", "question", "failed"} {
		got := ParseReview("STATUS: "+status+"\nREVIEW auth: pass", []string{"auth"})
		if got.Verdicts["auth"] != proto.ReviewPass {
			t.Errorf("valid STATUS %q did not establish header", status)
		}
	}
}

const reviewTime = "2026-11-28T11:01:02.345Z"

func reviewExample() (ReviewLaunch, ReviewEnd) {
	launch := ReviewLaunch{
		Blocks: []ReviewLaunchBlock{
			{Name: "auth", ID: "sp_9d1e0123456789ab", Round: 1, Root: "/auth", Start: "a1", Verdict: proto.VerdictDone, Fingerprint: "a2"},
			{Name: "store", ID: "sp_4c7a0123456789ab", Round: 2, Root: "/store", Start: "a1", Verdict: proto.VerdictClaimed, Fingerprint: "a3"},
		},
		Excluded: []ReviewExcludedBlock{{Name: "api", ID: "sp_0b3f0123456789ab", Round: 1, Reason: proto.VerdictQuestion}},
		Reviewed: []string{"auth", "store"},
		Order:    []string{"auth", "api", "store"},
		Integration: ReviewLaunchTree{
			ReviewIntegration: proto.ReviewIntegration{Path: "/review", Start: "a1", Applied: []string{"auth", "store"}},
			Fingerprint:       "a4",
		},
	}
	end := ReviewEnd{At: reviewTime, Fingerprints: map[string]string{"/auth": "a2", "/store": "a3", "/review": "a4"}}
	return launch, end
}

func TestSynthesizeReviewConclusions(t *testing.T) {
	for _, test := range []struct {
		name, reply  string
		change       func(*ReviewLaunch, *ReviewEnd)
		block, batch string
		reasons      []string
	}{
		{name: "pass", reply: "REVIEW auth: pass", block: proto.ReviewPass, batch: proto.ReviewPass},
		{name: "fix", reply: "REVIEW auth: fix", block: proto.ReviewFix, batch: proto.ReviewFix, reasons: []string{"reviewer: fix"}},
		{name: "escalate", reply: "REVIEW auth: escalate", block: proto.ReviewEscalate, batch: proto.ReviewEscalate, reasons: []string{"reviewer: escalate"}},
		{name: "missing", block: proto.ReviewEscalate, batch: proto.ReviewEscalate, reasons: []string{"no REVIEW line"}},
		{name: "conflict", reply: "REVIEW auth: pass\nREVIEW auth: fix", block: proto.ReviewEscalate, batch: proto.ReviewEscalate, reasons: []string{"no REVIEW line"}},
		{name: "own tree changed", reply: "REVIEW auth: pass", change: func(_ *ReviewLaunch, e *ReviewEnd) { e.Fingerprints["/auth"] = "changed" },
			block: proto.ReviewEscalate, batch: proto.ReviewEscalate, reasons: []string{"tree changed during the review"}},
		{name: "all local reasons", reply: "REVIEW auth: escalate", change: func(l *ReviewLaunch, e *ReviewEnd) {
			l.Blocks[0].Shared = true
			l.Blocks[0].OthersWrites = []string{"a.go"}
			delete(e.Fingerprints, "/auth")
		}, block: proto.ReviewEscalate, batch: proto.ReviewEscalate, reasons: []string{"reviewer: escalate", "tree changed during the review", "shared tree", "others' writes"}},
		{name: "shared tree", reply: "REVIEW auth: fix", change: func(l *ReviewLaunch, _ *ReviewEnd) { l.Blocks[0].Shared = true },
			block: proto.ReviewEscalate, batch: proto.ReviewEscalate, reasons: []string{"reviewer: fix", "shared tree"}},
		{name: "others' writes", reply: "REVIEW auth: pass", change: func(l *ReviewLaunch, _ *ReviewEnd) { l.Blocks[0].OthersWrites = []string{"a.go"} },
			block: proto.ReviewEscalate, batch: proto.ReviewEscalate, reasons: []string{"others' writes"}},
		{name: "cross finding", reply: "REVIEW auth: pass\nFINDING cross-1 shared regression", block: proto.ReviewPass, batch: proto.ReviewEscalate},
	} {
		t.Run(test.name, func(t *testing.T) {
			launch, end := reviewExample()
			if test.change != nil {
				test.change(&launch, &end)
			}
			reply := "STATUS: done\nREVIEW store: pass\n" + test.reply
			parsed := ParseReview(reply, launch.Reviewed)
			got := SynthesizeReview(launch, end, parsed, proto.VerdictDone)
			if auth := got.Blocks[0]; auth.Name != "auth" || auth.Verdict != test.block || !slices.Equal(auth.Reasons, test.reasons) || got.Verdict != test.batch {
				t.Errorf("auth = %#v; batch = %q", auth, got.Verdict)
			}
			if api := got.Blocks[1]; api.Name != "api" || api.Verdict != proto.ReviewExcluded || api.Delegation != proto.VerdictQuestion || !slices.Equal(api.Reasons, []string{"question"}) {
				t.Errorf("excluded api = %#v", api)
			}
		})
	}
}

func TestSynthesizeReviewGates(t *testing.T) {
	for _, test := range []struct {
		name, verdict string
		change        func(*ReviewLaunch, *ReviewEnd)
		failed        []proto.ReviewGate
	}{
		{name: "claimed", verdict: proto.VerdictClaimed},
		{name: "unmet", verdict: proto.VerdictUnmet, failed: []proto.ReviewGate{{Name: proto.ReviewGateVerdict, Detail: "unmet"}}},
		{name: "partial", verdict: proto.VerdictPartial, failed: []proto.ReviewGate{{Name: proto.ReviewGateVerdict, Detail: "partial"}}},
		{name: "integration tree changed", verdict: proto.VerdictDone, change: func(_ *ReviewLaunch, e *ReviewEnd) { e.Fingerprints["/review"] = "changed" },
			failed: []proto.ReviewGate{{Name: proto.ReviewGateTrees, Detail: "integration"}}},
		{name: "missing start and end fingerprints", verdict: proto.VerdictDone, change: func(l *ReviewLaunch, e *ReviewEnd) {
			l.Integration.Fingerprint = ""
			delete(e.Fingerprints, "/review")
		}, failed: []proto.ReviewGate{{Name: proto.ReviewGateTrees, Detail: "integration"}}},
		{name: "integration failure", verdict: proto.VerdictDone, change: func(l *ReviewLaunch, e *ReviewEnd) {
			l.Integration = ReviewLaunchTree{ReviewIntegration: proto.ReviewIntegration{Error: "different repositories"}}
			delete(e.Fingerprints, "/review")
		}, failed: []proto.ReviewGate{{Name: proto.ReviewGateIntegration, Detail: "different repositories"}}},
		{name: "not all blocks applied", verdict: proto.VerdictDone, change: func(l *ReviewLaunch, _ *ReviewEnd) { l.Integration.Applied = []string{"auth", "auth"} },
			failed: []proto.ReviewGate{{Name: proto.ReviewGateIntegration, Detail: "not all blocks applied"}}},
		{name: "all gates", verdict: proto.VerdictQuestion, change: func(l *ReviewLaunch, e *ReviewEnd) {
			l.Integration.Applied = []string{"auth"}
			e.Fingerprints["/store"] = "changed"
		}, failed: []proto.ReviewGate{{Name: "verdict", Detail: "question"}, {Name: "trees", Detail: "store"}, {Name: "integration", Detail: "not all blocks applied"}}},
	} {
		t.Run(test.name, func(t *testing.T) {
			launch, end := reviewExample()
			if test.change != nil {
				test.change(&launch, &end)
			}
			parsed := ParseReview("STATUS: done\nREVIEW auth: pass\nREVIEW store: fix", launch.Reviewed)
			got := SynthesizeReview(launch, end, parsed, test.verdict)
			var failed []proto.ReviewGate
			var reasons []string
			for _, gate := range got.Gates {
				if !gate.OK {
					failed = append(failed, gate)
					reasons = append(reasons, "gate: "+gate.Name)
				}
			}
			if !slices.Equal(failed, test.failed) || !slices.Equal(got.Blocks[0].Reasons, reasons) {
				t.Fatalf("gates = %v, auth = %#v", got.Gates, got.Blocks[0])
			}
			if len(test.failed) > 0 && (got.Blocks[0].Verdict != proto.ReviewEscalate || got.Verdict != proto.ReviewEscalate) {
				t.Errorf("gate did not escalate pass: %#v", got)
			}
			if test.name != "all gates" && got.Blocks[2].Verdict != proto.ReviewFix {
				t.Errorf("gate changed fix: %#v", got.Blocks[2])
			}
		})
	}
	for _, verdict := range []string{"", proto.VerdictWorking, proto.VerdictNeedsUser} {
		if got := SynthesizeReview(ReviewLaunch{}, ReviewEnd{}, ParsedReview{}, verdict); got != nil {
			t.Errorf("unsettled %q synthesized: %#v", verdict, got)
		}
	}
}

func TestSynthesizeReviewCarriesPriorAndLimitsFindings(t *testing.T) {
	launch, end := reviewExample()
	launch.Blocks[0].Carried, launch.Blocks[0].Prior, launch.Blocks[0].Since = true, proto.ReviewFix, 1
	launch.Reviewed = []string{"store"}
	reply := "STATUS: done\nREVIEW auth: pass\nREVIEW store: pass\nFINDING auth-1 ignore"
	for i := 1; i <= 12; i++ {
		reply += fmt.Sprintf("\nFINDING store-%d block finding\nFINDING cross-%d cross finding", i, i)
	}
	parsed := ParseReview(reply, launch.Reviewed)
	got := SynthesizeReview(launch, end, parsed, proto.VerdictDone)
	if auth := got.Blocks[0]; !auth.Carried || auth.Since != 1 || auth.Verdict != proto.ReviewFix || len(auth.Findings) != 0 {
		t.Errorf("carried auth = %#v", auth)
	}
	if store := got.Blocks[2]; len(store.Findings) != 10 || store.FindingsMore != 2 || store.Findings[9].ID != "store-10" ||
		len(got.Cross) != 10 || got.CrossMore != 2 || got.Verdict != proto.ReviewEscalate {
		t.Errorf("findings not bounded: block=%#v, cross=%#v, more=%d", store, got.Cross, got.CrossMore)
	}
	got.Blocks[2].Findings[0].Text = "modified"
	got.Integration.Applied[0] = "modified"
	if parsed.Findings["store"][0].Text != "block finding" || launch.Integration.Applied[0] != "auth" {
		t.Error("result aliases its input")
	}
	afterFailedGate := SynthesizeReview(launch, end, parsed, proto.VerdictFailed)
	if auth := afterFailedGate.Blocks[0]; !auth.Carried || auth.Verdict != proto.ReviewFix ||
		!slices.ContainsFunc(afterFailedGate.Gates, func(g proto.ReviewGate) bool { return g.Name == "verdict" && !g.OK }) {
		t.Errorf("failed verdict gate changed carried fix: %#v", auth)
	}
	launch.Blocks[0].Prior = proto.ReviewPass
	afterGate := SynthesizeReview(launch, end, parsed, proto.VerdictFailed)
	if auth := afterGate.Blocks[0]; auth.Verdict != proto.ReviewEscalate || !slices.Equal(auth.Reasons, []string{"gate: verdict"}) {
		t.Errorf("gate left carried pass: %#v", auth)
	}
	end.Fingerprints["/auth"] = "changed"
	afterEdit := SynthesizeReview(launch, end, parsed, proto.VerdictDone)
	if auth := afterEdit.Blocks[0]; auth.Verdict != proto.ReviewEscalate || !slices.Equal(auth.Reasons, []string{"tree changed during the review"}) {
		t.Errorf("changed carried tree: %#v", auth)
	}
}
