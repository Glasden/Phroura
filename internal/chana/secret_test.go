package chana

import (
	"context"
	"encoding/json"
	"errors"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"phroura/internal/proto"
)

func secretParams() proto.SecretRequestParams {
	return proto.SecretRequestParams{Names: []string{"KEY"}, Why: "test"}
}
func TestSecretInputRetryAndNoLeak(t *testing.T) {
	const sentinel = "FAKE_PRIVATE_SECRET_SENTINEL"
	var stores atomic.Int32
	h, cards, _ := permissionHarness(t, func(a *Channel) {
		a.opts.Policy.SetLevel(proto.MethodSecretRequest, Auto)
		a.opts.SecretStore = func(_ context.Context, owner *proto.SessionInfo, p proto.SecretRequestParams, in *SecretSubmission) (proto.SecretRequestResult, error) {
			if in.Names[0].Value != sentinel {
				t.Error("private input did not reach storage")
			}
			if stores.Add(1) == 1 {
				return proto.SecretRequestResult{}, errors.New(sentinel)
			}
			return proto.SecretRequestResult{Secrets: []proto.RequestedSecret{{Name: "KEY", Scope: "global", Path: "/dev/shm/phroura-1000/secrets/global/KEY", ExpiresAt: "2026-11-04T00:00:00Z"}}, Usage: "phroura secret run KEY -- <command>"}, nil
		}
	})
	c := h.helloed(t)
	var pending proto.PendingResult
	if err := call(t, c, proto.MethodSecretRequest, secretParams(), &pending); err != nil {
		t.Fatal(err)
	}
	r := receiveCard(t, cards)
	if r.Kind != proto.RequestInput || r.Expires.Sub(r.Arrived) != 30*time.Minute || r.Decide(AllowAlways) {
		t.Fatal("input floor bypassed")
	}
	complete := make(chan error, 1)
	input := &SecretSubmission{Names: []SecretInput{{Name: "KEY", Value: sentinel}}, Global: true, TTL: 60, Done: func(e error) { complete <- e }}
	if !r.Submit(input) {
		t.Fatal("submit refused")
	}
	err := <-complete
	wantCode(t, err, proto.CodeNotReady)
	if strings.Contains(err.Error(), sentinel) || input.Names[0].Value != "" {
		t.Fatal("failed submission retained or exposed value")
	}
	select {
	case <-r.Closed:
		t.Fatal("failure closed card")
	default:
	}
	var raw json.RawMessage
	if err := call(t, c, proto.MethodRequestWait, waitParams(r.ID, 0), &raw); err != nil || !strings.Contains(string(raw), `"pending":true`) {
		t.Fatal("failed submission finalized request")
	}
	input = &SecretSubmission{Names: []SecretInput{{Name: "KEY", Value: sentinel}}, Global: true, TTL: 60, Done: func(e error) { complete <- e }}
	if !r.Submit(input) {
		t.Fatal("retry refused")
	}
	if err := <-complete; err != nil {
		t.Fatal(err)
	}
	if err := call(t, c, proto.MethodRequestWait, waitParams(r.ID, 1), &raw); err != nil {
		t.Fatal(err)
	}
	if strings.Contains(string(raw), sentinel) || !strings.Contains(string(raw), r.ID) || input.Names[0].Value != "" {
		t.Fatal("unsafe result or retained input")
	}
	events, logs := h.rec.snapshot()
	b, _ := json.Marshal(events)
	if strings.Contains(string(b)+strings.Join(logs, ""), sentinel) {
		t.Fatal("value leaked into events or logs")
	}
	if len(h.a.opts.Policy.Grants()) != 0 {
		t.Fatal("input remembered authorization")
	}
}
func TestSecretDisabledCancelExpiryAndBusy(t *testing.T) {
	for _, mode := range []string{"disabled", "cancel", "expired"} {
		t.Run(mode, func(t *testing.T) {
			h, cards, _ := permissionHarness(t, func(a *Channel) {
				if mode == "expired" {
					a.inputTTL = 30 * time.Millisecond
				}
				if mode == "disabled" {
					a.opts.Policy.SetLevel(proto.MethodSecretRequest, Disabled)
				} else {
					a.opts.Policy.SetLevel(proto.MethodSecretRequest, Confirm)
				}
				a.opts.SecretStore = func(ctx context.Context, _ *proto.SessionInfo, _ proto.SecretRequestParams, in *SecretSubmission) (proto.SecretRequestResult, error) {
					<-ctx.Done()
					return proto.SecretRequestResult{}, ctx.Err()
				}
			})
			c := h.helloed(t)
			var pending proto.PendingResult
			err := call(t, c, proto.MethodSecretRequest, secretParams(), &pending)
			if mode == "disabled" {
				wantCode(t, err, proto.CodePolicyDenied)
				select {
				case <-cards:
					t.Fatal("disabled card")
				default:
				}
				return
			}
			if err != nil {
				t.Fatal(err)
			}
			r := receiveCard(t, cards)
			code := proto.CodeCancelled
			if mode == "expired" {
				code = proto.CodeExpired
			} else if !r.Decide(Cancel) {
				t.Fatal("cancel refused")
			}
			wantCode(t, call(t, c, proto.MethodRequestWait, waitParams(r.ID, 1), nil), code)
			select {
			case <-r.Closed:
			default:
				t.Fatal("card not closed")
			}
		})
	}
}
func TestSecretCapabilityAdvertisement(t *testing.T) {
	h, _, _ := permissionHarness(t, nil)
	c := h.dial(t)
	r, err := hello(t, c, testToken, proto.Version)
	if err != nil {
		t.Fatal(err)
	}
	for _, m := range r.Methods {
		if m == proto.MethodSecretRequest {
			t.Fatal("unsupported secret offered")
		}
	}
	wantCode(t, call(t, c, proto.MethodSecretRequest, secretParams(), nil), proto.CodeNotReady)
}

func TestSecretRunningEndDefersUntilStorageResult(t *testing.T) {
	for _, reason := range []string{"cancel UI", "cancel RPC", "expired", "session_closed", "cancel then session_closed"} {
		for _, succeed := range []bool{true, false} {
			label := "failure"
			if succeed {
				label = "success"
			}
			t.Run(reason+"/"+label, func(t *testing.T) {
				entered := make(chan context.Context, 1)
				release := make(chan struct{})
				h, cards, _ := permissionHarness(t, func(a *Channel) {
					if reason == "expired" {
						a.inputTTL = 250 * time.Millisecond
					}
					a.opts.SecretStore = func(ctx context.Context, _ *proto.SessionInfo, _ proto.SecretRequestParams, _ *SecretSubmission) (proto.SecretRequestResult, error) {
						entered <- ctx
						select {
						case <-release:
						case <-ctx.Done():
							return proto.SecretRequestResult{}, ctx.Err()
						}
						if !succeed {
							return proto.SecretRequestResult{}, errors.New("storage failed")
						}
						return proto.SecretRequestResult{Usage: "phroura secret run KEY -- <command>"}, nil
					}
				})
				c := h.helloed(t)
				type answer struct {
					result proto.SecretRequestResult
					err    error
				}
				answers := make(chan answer, 1)
				go func() {
					p := secretParams()
					p.Wait = 2
					var r proto.SecretRequestResult
					err := call(t, c, proto.MethodSecretRequest, p, &r)
					answers <- answer{r, err}
				}()
				r := receiveCard(t, cards)
				if !r.Submit(&SecretSubmission{Names: []SecretInput{{Name: "KEY", Value: "private-input"}}}) {
					t.Fatal("submit refused")
				}
				ctx := <-entered
				if _, deadline := ctx.Deadline(); deadline {
					t.Fatal("request expiry became storage deadline")
				}
				other := h.helloed(t)
				switch reason {
				case "cancel UI":
					if !r.Decide(Cancel) {
						t.Fatal("running card did not close")
					}
				case "cancel RPC":
					if err := call(t, other, proto.MethodRequestCancel, proto.RequestCancelParams{RequestID: r.ID}, nil); err != nil {
						t.Fatal(err)
					}
				case "expired":
				case "session_closed":
					h.a.ForgetSession(r.Session.Name)
				case "cancel then session_closed":
					r.Decide(Cancel)
					h.a.ForgetSession(r.Session.Name)
				}
				select {
				case <-r.Closed:
				case <-time.After(time.Second):
					t.Fatal("card did not close")
				}
				if !r.Resolution().Deferred {
					t.Fatal("running save was finalized prematurely")
				}
				if ctx.Err() != nil {
					t.Fatal("closing card interrupted storage")
				}
				select {
				case <-r.Completed:
					t.Fatal("result completed before storage")
				default:
				}
				if r.Decide(Cancel) || r.Decide(AllowAlways) {
					t.Fatal("deferred decision replaced")
				}
				if reason != "session_closed" && reason != "cancel then session_closed" {
					wantCode(t, call(t, other, proto.MethodSecretRequest, secretParams(), nil), proto.CodeBusy)
				}
				close(release)
				got := <-answers
				if succeed {
					if got.err != nil || got.result.RequestID != r.ID || r.Resolution().Reason != "" {
						t.Fatal("successful side effect reported as cancelled")
					}
				} else {
					code := proto.CodeCancelled
					if reason == "expired" {
						code = proto.CodeExpired
					}
					e := wantCode(t, got.err, code)
					if reason == "session_closed" && e.Data["cause"] != "session_closed" {
						t.Fatal("session close cause missing")
					}
					if reason == "cancel then session_closed" && e.Data["cause"] != nil {
						t.Fatal("later cleanup replaced first deferred reason")
					}
				}
				if r.Resolution().Deferred {
					t.Fatal("final result still provisional")
				}
				final := r.Resolution()
				if r.End(EndConnectionLost) != final {
					t.Fatal("cleanup rewrote final result")
				}
				select {
				case <-r.Completed:
				default:
					t.Fatal("completion not signalled")
				}
			})
		}
	}
}

// TestSecretFailureKeepsOnlyExplainedCodes: the card learns why a dotenv
// file was not written from a code alone (ADR-0132); everything else,
// and every message, is the fixed "unavailable".
func TestSecretFailureKeepsOnlyExplainedCodes(t *testing.T) {
	const sentinel = "FAKE_PRIVATE_VALUE_SENTINEL"
	for code, want := range map[int]int{
		proto.CodeNotFound: proto.CodeNotFound, proto.CodeUnsupported: proto.CodeUnsupported, proto.CodeTooLarge: proto.CodeTooLarge,
		proto.CodeBusy: proto.CodeBusy, proto.CodeInternalError: proto.CodeNotReady, proto.CodeInvalidParams: proto.CodeNotReady,
	} {
		err := secretFailure(proto.Errorf(code, "%s", sentinel).With("detail", sentinel))
		pe, ok := proto.AsError(err)
		if !ok || pe.Code != want || strings.Contains(err.Error(), sentinel) || pe.Data["detail"] != nil {
			t.Fatalf("code %d: %#v", code, err)
		}
	}
	if pe, ok := proto.AsError(secretFailure(errors.New(sentinel))); !ok || pe.Code != proto.CodeNotReady || strings.Contains(pe.Error(), sentinel) {
		t.Fatal("plain error")
	}
}
