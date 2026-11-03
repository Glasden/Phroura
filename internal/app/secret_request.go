package app

import (
	"context"
	"encoding/json"
	"path"
	"slices"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"

	"github.com/egoist/mygo/i18n"
	"phroura/internal/chana"
	"phroura/internal/chanb"
	"phroura/internal/proto"
	"phroura/internal/ui/locales"
	"phroura/internal/ui/view"
)

func secretSubject(r chana.PendingRequest) view.Request {
	var p proto.SecretRequestParams
	_ = json.Unmarshal(r.Params, &p)
	// Only offer a shorter supported TTL; never silently lengthen retention.
	ttl := time.Minute
	for _, d := range []time.Duration{time.Hour, 24 * time.Hour, 7 * 24 * time.Hour} {
		if d <= time.Duration(p.Lifetime())*time.Second {
			ttl = d
		}
	}
	s := &view.Secret{Why: p.Why, Global: p.Scope == "global", Expiry: ttl, Multiline: p.Multiline}
	for _, name := range p.Names {
		s.Names = append(s.Names, view.SecretName{Name: name})
	}
	return view.Request{Kind: view.ReqSecret, Secret: s}
}

func (a *App) pendingSecret(id string) *view.Secret {
	i := slices.IndexFunc(a.m.Pending, func(r view.Request) bool { return r.ID == id })
	if i < 0 {
		return nil
	}
	return a.m.Pending[i].Secret
}
func clearSecret(s *view.Secret) {
	if s == nil {
		return
	}
	for i := range s.Names {
		s.Names[i].Value = ""
		s.Names[i].RevealUntil = time.Time{}
	}
}
func (a *App) loadRequestSecrets(c *connection, r chana.PendingRequest) {
	serve := c.serveClient()
	if serve == nil {
		return
	}
	a.worker(func() {
		ctx, cancel := context.WithTimeout(c.ctx, chanb.CallTimeout)
		defer cancel()
		metadata, err := serve.SecretList(ctx)
		a.o.Platform.Post(func() {
			s := a.pendingSecret(r.ID)
			if !a.live(c) || s == nil || err != nil {
				return
			}
			owner := r.Session
			if r.CurrentSession != nil {
				owner = r.CurrentSession()
			}
			scope := "global"
			if !s.Global {
				scope = ""
				if owner != nil {
					scope = owner.Name
				}
			}
			for _, m := range metadata {
				expiry, e := time.Parse(time.RFC3339, m.ExpiresAt)
				if e != nil || !expiry.After(a.now()) {
					continue
				}
				created, _ := time.Parse(time.RFC3339, m.CreatedAt)
				s.Saved = append(s.Saved, view.SavedSecret{Scope: m.Scope, Name: m.Name, Why: m.Why, Created: created, Expires: expiry})
				if m.Scope != scope {
					continue
				}
				for i := range s.Names {
					if s.Names[i].Name == m.Name {
						if s.Names[i].Value != "" {
							s.Names[i].Update = true
						}
						s.Names[i].Saved = created
						s.Names[i].SavedScope = scope
					}
				}
			}
		})
	})
}
func (a *App) saveRequestSecret(card *permissionCard) {
	s := a.pendingSecret(card.request.ID)
	if s == nil || s.Saving || card.request.Submit == nil {
		return
	}
	tx := locales.In(i18n.Locale())
	owner := card.request.Session
	if card.request.CurrentSession != nil {
		owner = card.request.CurrentSession()
	}
	if !s.Global && (owner == nil || owner.Name == "") {
		s.Error = tx.SecretSessionRequired()
		return
	}
	submission := &chana.SecretSubmission{Global: s.Global, TTL: int(s.Expiry / time.Second)}
	if submission.TTL == 0 {
		submission.TTL = int(view.SecretExpiryDefault / time.Second)
	}
	scope := "global"
	if !s.Global {
		scope = owner.Name
	}
	for _, n := range s.Names {
		if !n.Saved.IsZero() && !n.Update && n.SavedScope != scope {
			s.Error = tx.SecretScopeChanged()
			return
		}
	}
	for _, n := range s.Names {
		submission.Names = append(submission.Names, chana.SecretInput{Name: n.Name, Value: n.Value, Keep: !n.Saved.IsZero() && !n.Update})
	}
	card.secretScope = scope
	s.Saving = true
	s.Error = ""
	submission.Done = func(err error) {
		a.o.Platform.Post(func() {
			current := a.pendingSecret(card.request.ID)
			if !a.live(card.connection) || current != s {
				return
			}
			s.Saving = false
			if err != nil {
				s.Error = locales.In(i18n.Locale()).SecretStoreUnavailable()
				return
			}
			clearSecret(s)
		})
	}
	if !card.request.Submit(submission) {
		for i := range submission.Names {
			submission.Names[i].Value = ""
		}
		submission.Done = nil
		s.Saving = false
		s.Error = tx.SecretStoreUnavailable()
	}
}

// storeRequestedSecrets runs only on a channel worker. Errors from the remote
// helper never reach a card, log or channel A, even if they echo private input.
func (a *App) storeRequestedSecrets(c *connection, ctx context.Context, owner *proto.SessionInfo, p proto.SecretRequestParams, in *chana.SecretSubmission) (proto.SecretRequestResult, error) {
	fail := func() (proto.SecretRequestResult, error) {
		return proto.SecretRequestResult{}, proto.Errorf(proto.CodeNotReady, "secret storage is unavailable")
	}
	serve := c.serveClient()
	if serve == nil || c.ctx.Err() != nil || len(in.Names) != len(p.Names) || in.TTL < 60 || in.TTL > proto.MaxRequestSecretTTL {
		return fail()
	}
	scope := "global"
	if !in.Global {
		if owner == nil || owner.Name == "" || !c.routesReady.Load() {
			return fail()
		}
		scope = owner.Name
	}
	// Preserve the raw reason in the card, but meet channel B's metadata rule.
	why := strings.Map(func(r rune) rune {
		if unicode.IsControl(r) || unicode.Is(unicode.Cf, r) || r == utf8.RuneError {
			return ' '
		}
		return r
	}, p.Why)
	// Validate the whole batch before writing any value.
	for i, n := range in.Names {
		if n.Name != p.Names[i] {
			return fail()
		}
		check := proto.SecretStoreParams{Scope: scope, Name: n.Name, Value: n.Value, Why: why, TTL: in.TTL}
		if check.Validate() != nil {
			return fail()
		}
	}
	ctx, cancel := context.WithTimeout(ctx, time.Duration(len(in.Names)+1)*chanb.CallTimeout)
	defer cancel()
	metadata, err := serve.SecretList(ctx)
	if err != nil {
		return fail()
	}
	hello, ready := serve.Hello()
	if !ready {
		return fail()
	}
	// Roll back only values newly created by this attempt. An overwritten
	// value cannot be restored, so deleting it would cause further data loss.
	existing := map[string]bool{}
	for _, m := range metadata {
		expiry, e := time.Parse(time.RFC3339, m.ExpiresAt)
		if m.Scope == scope && e == nil && expiry.After(a.now()) {
			existing[m.Name] = true
		}
	}
	var created []string
	committed := false
	defer func() {
		if committed || len(created) == 0 || c.ctx.Err() != nil {
			return
		}
		rollbackCtx, rollbackCancel := context.WithTimeout(c.ctx, chanb.CallTimeout)
		defer rollbackCancel()
		for _, name := range created {
			if c.ctx.Err() != nil {
				return
			}
			_, _ = serve.SecretDelete(rollbackCtx, scope, name)
		}
	}()
	result := proto.SecretRequestResult{Usage: "phroura secret run " + strings.Join(p.Names, " ") + " -- <command>"}
	for _, n := range in.Names {
		select {
		case <-ctx.Done():
			return fail()
		default:
		}
		saved := proto.RequestedSecret{Name: n.Name, Scope: scope}
		if n.Keep {
			found := false
			for _, m := range metadata {
				expiry, e := time.Parse(time.RFC3339, m.ExpiresAt)
				if m.Scope == scope && m.Name == n.Name && e == nil && expiry.After(a.now()) {
					saved.Path = path.Join(hello.ShmDir, "secrets", proto.SecretScopeDir(scope), n.Name)
					saved.ExpiresAt = m.ExpiresAt
					found = true
					break
				}
			}
			if !found {
				return fail()
			}
		} else {
			r, e := serve.SecretStore(ctx, proto.SecretStoreParams{Scope: scope, Name: n.Name, Value: n.Value, Why: why, TTL: in.TTL})
			if e != nil {
				return fail()
			}
			if !existing[n.Name] {
				created = append(created, n.Name)
			}
			expectedPath := path.Join(hello.ShmDir, "secrets", proto.SecretScopeDir(scope), n.Name)
			expiry, e := time.Parse(time.RFC3339, r.ExpiresAt)
			if r.Path != expectedPath || e != nil || !expiry.After(a.now()) {
				return fail()
			}
			saved.Path = expectedPath
			saved.ExpiresAt = r.ExpiresAt
		}
		result.Secrets = append(result.Secrets, saved)
	}
	committed = true
	return result, nil
}
