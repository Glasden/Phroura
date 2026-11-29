package chana

import (
	"context"
	"strings"
	"time"

	"phroura/internal/proto"
)

// SecretSubmission exists only between the UI and the storage worker, never on
// channel A. Done receives only a fixed, value-free error and may enqueue UI work.
type SecretSubmission struct {
	Names  []SecretInput
	Global bool
	TTL    int
	Done   func(error)
}
type SecretInput struct {
	Name, Value string
	Keep        bool
}

func (s *session) secretRequest(ctx context.Context, req *proto.Request) (any, string, error) {
	var p proto.SecretRequestParams
	if err := req.Decode(&p); err != nil {
		return nil, "", proto.Errorf(proto.CodeInvalidParams, "invalid secret request parameters")
	}
	if err := p.Validate(); err != nil {
		return nil, "", err
	}
	if s.a.opts.SecretStore == nil {
		return nil, "", proto.Errorf(proto.CodeNotReady, "secret storage is unavailable")
	}
	result, err := s.authorize(ctx, req, Situation{}, p.Wait, strings.Join(p.Names, ", "), "",
		func(ctx context.Context, owner *proto.SessionInfo, input any) (any, error) {
			submission, ok := input.(*SecretSubmission)
			if !ok || submission == nil {
				return nil, proto.Errorf(proto.CodeInvalidParams, "invalid secret submission")
			}
			return s.a.opts.SecretStore(ctx, owner, p, submission)
		})
	return result, "", err
}

// secretFailure is what the card learns of a failed submission: a code it
// explains, with a fixed message, for a dotenv file that could not be
// written (ADR-0132); for anything else, that storage was unavailable.
func secretFailure(err error) error {
	if pe, ok := proto.AsError(err); ok {
		switch pe.Code {
		case proto.CodeNotFound, proto.CodeUnsupported, proto.CodeTooLarge, proto.CodeBusy:
			return proto.Errorf(pe.Code, "secret env file was not written")
		}
	}
	return proto.Errorf(proto.CodeNotReady, "secret storage is unavailable")
}

// Secret input stays open across retryable failures. Closing a running card
// defers its final outcome until storage finishes; it does not interrupt I/O.
func (a *Channel) submitSecret(r *pendingRequest, input any) bool {
	submission, ok := input.(*SecretSubmission)
	if !ok || submission == nil {
		return false
	}
	a.requestsMu.Lock()
	if r.running || r.finished || a.requestCtx.Err() != nil || !time.Now().Before(r.info.Expires) {
		a.requestsMu.Unlock()
		return false
	}
	r.running = true
	runCtx, cancel := context.WithCancel(a.requestCtx)
	r.inputCancel = cancel
	owner := copySession(r.info.Session)
	a.requestWG.Add(1)
	a.requestsMu.Unlock()
	go func() {
		defer a.requestWG.Done()
		defer cancel()
		var result any
		var err error
		func() {
			defer func() {
				if recover() != nil {
					err = proto.Errorf(proto.CodeNotReady, "secret storage is unavailable")
				}
			}()
			result, err = r.run(runCtx, owner, submission)
		}()
		for i := range submission.Names {
			submission.Names[i].Value = ""
		}
		if err != nil {
			err = secretFailure(err)
		}
		a.requestsMu.Lock()
		if !r.finished {
			// Losing the SSH connection is the only cleanup that interrupts storage.
			if a.requestCtx.Err() != nil {
				a.endPendingLocked(r, EndConnectionLost)
			} else {
				value, ok := result.(proto.SecretRequestResult)
				if err == nil && !ok {
					err = proto.Errorf(proto.CodeNotReady, "secret storage is unavailable")
				}
				if err == nil {
					value.RequestID = r.info.ID
					r.resolution = Resolution{Decision: Allow}
					r.closeCardLocked()
					r.expiry.Stop()
					delete(a.busy, r.key)
					a.finishRequest(r, value, nil)
				} else {
					if r.deferred == nil && !time.Now().Before(r.info.Expires) {
						deferSecretEndLocked(r, Resolution{Decision: Cancel, Reason: "expired"})
					}
					if r.deferred != nil {
						r.resolution = *r.deferred
						delete(a.busy, r.key)
						a.finishRequest(r, nil, resolutionError(r.resolution))
					}
				}
			}
		}
		r.running = false
		a.requestsMu.Unlock()
		if submission.Done != nil {
			submission.Done(err)
			submission.Done = nil
		}
	}()
	return true
}
