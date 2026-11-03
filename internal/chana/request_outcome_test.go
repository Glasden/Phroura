package chana

import (
	"encoding/hex"
	"errors"
	"strings"
	"testing"

	"phroura/internal/proto"
)

func TestPreviewRejectsTokenCaseVariants(t *testing.T) {
	h, cards, host := permissionHarness(t, nil)
	c := h.helloed(t)
	for _, token := range []string{strings.ToUpper(testToken), strings.ToLower(testToken)} {
		encoded := ""
		for _, b := range []byte(token) {
			encoded += "%" + hex.EncodeToString([]byte{b})
		}
		for _, raw := range []string{
			"https://example.com/" + token, "https://example.com/?value=" + token,
			"https://example.com/#" + token, "https://user:" + token + "@example.com/",
			"https://example.com/" + encoded, "https://example.com/?value=" + encoded,
			"https://example.com/#" + encoded, "https://user:" + encoded + "@example.com/",
			// One byte encoded, twice encoded, and beside an escape that
			// fails url's decoders on the whole.
			"https://example.com/?v=%" + hex.EncodeToString([]byte{token[0]}) + token[1:],
			"https://example.com/?v=%25" + hex.EncodeToString([]byte{token[0]}) + token[1:],
			"https://example.com/%zz" + encoded, "https://example.com/?a=%zz&v=" + encoded,
		} {
			var pending proto.PendingResult
			err := call(t, c, proto.MethodPreviewOpen, proto.PreviewOpenParams{URL: raw}, &pending)
			e := wantCode(t, err, proto.CodeInvalidParams)
			if e.Message != "url contains protected channel data" || pending.Pending {
				t.Fatal("token variant was exposed or accepted")
			}
		}
	}
	select {
	case <-cards:
		t.Fatal("token variant created a card")
	default:
	}
	if calls, _ := host.snapshot(); len(calls) != 0 || h.d.count() != 0 {
		t.Fatal("token variant had side effects")
	}
	events, logs := h.rec.snapshot()
	for _, event := range events {
		if event.Preview != nil {
			t.Fatal("rejected token URL entered an event")
		}
	}
	for _, line := range logs {
		if strings.Contains(strings.ToLower(line), strings.ToLower(testToken)) {
			t.Fatal("token variant entered a log")
		}
	}
}

func TestPreviewRejectsTokenAfterLoadNormalization(t *testing.T) {
	h, cards, host := permissionHarness(t, func(a *Channel) { a.token = "channel-token" })
	c := h.dial(t)
	if _, err := hello(t, c, h.a.token, proto.Version); err != nil {
		t.Fatal(err)
	}
	// IDNA maps these fullwidth characters to the protected ASCII host text.
	raw := "https://ＣＨＡＮＮＥＬ－ＴＯＫＥＮ.example/path"
	_, err := preview(t, c, proto.PreviewOpenParams{URL: raw})
	if e := wantCode(t, err, proto.CodeInvalidParams); e.Message != "url contains protected channel data" {
		t.Fatal("normalization rejection echoed input")
	}
	select {
	case <-cards:
		t.Fatal("normalized token URL created a card")
	default:
	}
	if calls, _ := host.snapshot(); len(calls) != 0 || h.d.count() != 0 {
		t.Fatal("normalized token URL had side effects")
	}
	checkNoSecrets(t, h.rec, h.a.token)
}

// The URL of a page an agent or a card sees holds no token, encoded or not
// (invariant 3): the parts that hold it go, and all of it when even the
// host does, or when it does not parse.
func TestPageURLDropsToken(t *testing.T) {
	a := newChannel(Options{}, testToken)
	encoded := ""
	for _, b := range []byte(testToken) {
		encoded += "%" + hex.EncodeToString([]byte{b})
	}
	once := "%" + hex.EncodeToString([]byte{testToken[0]}) + testToken[1:]
	for raw, want := range map[string]string{
		"http://localhost:5173/admin?x=1#top":                 "http://localhost:5173/admin?x=1#top",
		"http://user:pw@localhost:5173/":                      "http://localhost:5173/",
		"http://localhost:5173/admin?v=" + testToken:          "http://localhost:5173/admin",
		"http://localhost:5173/admin?v=" + once:               "http://localhost:5173/admin",
		"http://localhost:5173/admin#%25" + once[1:]:          "http://localhost:5173/admin",
		"http://localhost:5173/a?q=%zz&v=" + encoded:          "http://localhost:5173/a",
		"http://localhost:5173/" + once + "/x":                "http://localhost:5173/",
		"http://localhost:5173/a/%zz" + encoded:               "",
		"http://" + strings.ToLower(testToken) + ".example/x": "",
	} {
		got := a.pageURL(raw)
		if got != want || strings.Contains(strings.ToLower(got), strings.ToLower(testToken)) {
			t.Errorf("pageURL(%q) = %q, want %q", raw, got, want)
		}
	}
}

func TestRequestOutcomeFirstResolutionWins(t *testing.T) {
	for _, winner := range []string{"cancelled", "expired"} {
		for _, cleanup := range []EndReason{EndConnectionLost, EndSessionClosed} {
			t.Run(winner+"/"+string(cleanup), func(t *testing.T) {
				h, cards, host := permissionHarness(t, nil)
				c := h.helloed(t)
				pending := pendingPreview(t, c, "https://example.com/")
				r := receiveCard(t, cards)
				if winner == "cancelled" {
					if err := call(t, c, proto.MethodRequestCancel, proto.RequestCancelParams{RequestID: pending.RequestID}, nil); err != nil {
						t.Fatal(err)
					}
				} else {
					// Drive the expiry timer's transition directly to make ordering deterministic.
					h.a.requestsMu.Lock()
					request := h.a.requests[pending.RequestID]
					h.a.requestsMu.Unlock()
					if !h.a.decide(request, Cancel, "expired", nil) {
						t.Fatal("expiry did not claim request")
					}
				}
				if got := r.End(cleanup); got.Reason != winner {
					t.Fatalf("cleanup replaced winner: %+v", got)
				}
				if cleanup == EndConnectionLost {
					h.a.Close()
				} else {
					h.a.ForgetSession("ph-test-1")
				}
				if r.Resolution().Reason != winner || r.End(cleanup).Reason != winner || r.Decide(Allow) {
					t.Fatal("terminal outcome changed")
				}
				if calls, _ := host.snapshot(); len(calls) != 0 || h.d.count() != 0 {
					t.Fatal("cleanup executed unapproved work")
				}
			})
		}
	}
}

func TestRequestOutcomeCleanupClaimsPending(t *testing.T) {
	for _, reason := range []EndReason{EndConnectionLost, EndSessionClosed} {
		t.Run(string(reason), func(t *testing.T) {
			h, cards, _ := permissionHarness(t, nil)
			c := h.helloed(t)
			p := pendingPreview(t, c, "https://example.com/")
			r := receiveCard(t, cards)
			if got := r.End(reason); got.Reason != string(reason) {
				t.Fatal("cleanup did not claim pending request")
			}
			if r.Decide(Deny) || r.Decide(Allow) {
				t.Fatal("cleanup was undone")
			}
			other := EndSessionClosed
			if reason == other {
				other = EndConnectionLost
			}
			if got := r.End(other); got.Reason != string(reason) {
				t.Fatal("second cleanup changed winner")
			}
			err := call(t, c, proto.MethodRequestWait, waitParams(p.RequestID, 0), nil)
			if reason == EndConnectionLost {
				if !errors.Is(err, proto.ErrClosed) {
					t.Fatalf("waiting transport did not close: %v", err)
				}
			} else {
				if e := wantCode(t, err, proto.CodeCancelled); e.Data["cause"] != "session_closed" {
					t.Fatal("missing session-closed cause")
				}
			}
		})
	}
}
