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
	if p.File != "" {
		// presentRequest writes it from "~" once it knows the home.
		s.File = &view.SecretFile{Path: p.File}
	}
	for _, name := range p.Names {
		s.Names = append(s.Names, view.SecretName{Name: name})
	}
	return view.Request{Kind: view.ReqSecret, Secret: s}
}

// requestFile is the dotenv file a secret request writes into and the
// names it asks for; "" for one kept in the server's memory (ADR-0132).
func requestFile(r chana.PendingRequest) (string, []string) {
	var p proto.SecretRequestParams
	if json.Unmarshal(r.Params, &p) != nil {
		return "", nil
	}
	return p.File, p.Names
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
	if file, names := requestFile(r); file != "" {
		a.inspectRequestFile(c, r.ID, file, names)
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

// inspectRequestFile asks the server what the card's file holds: which of
// the names have a value to keep, what git would do with it, and whether
// it can be written at all (ADR-0132).
func (a *App) inspectRequestFile(c *connection, id, file string, names []string) {
	serve := c.serveClient()
	if serve == nil {
		return
	}
	a.worker(func() {
		ctx, cancel := context.WithTimeout(c.ctx, chanb.CallTimeout)
		defer cancel()
		r, err := serve.SecretEnvInspect(ctx, file, names)
		a.o.Platform.Post(func() {
			s := a.pendingSecret(id)
			if !a.live(c) || s == nil || s.File == nil {
				return
			}
			applyFileInspect(s, r, err)
		})
	})
}

// applyFileInspect puts what the server said of the card's file on it. The
// server's names and git state are untrusted: only names asked for count,
// and an unknown state is none. A file it could not read stays unread.
func applyFileInspect(s *view.Secret, r proto.SecretEnvInspectResult, err error) {
	f := s.File
	if err != nil {
		if pe, ok := proto.AsError(err); ok {
			switch pe.Code {
			case proto.CodeUnsupported:
				f.Read, f.Exists, f.Problem = true, true, view.SecretFileNotRegular
			case proto.CodeTooLarge:
				f.Read, f.Exists, f.Problem = true, true, view.SecretFileTooLarge
			}
		}
		return
	}
	f.Read, f.Exists, f.Problem = true, r.Exists, view.SecretFileFine
	switch r.Git {
	case proto.SecretEnvTracked:
		f.Git = view.SecretGitTracked
	case proto.SecretEnvUntracked:
		f.Git = view.SecretGitUntracked
	case proto.SecretEnvIgnored:
		f.Git = view.SecretGitIgnored
	default:
		f.Git = view.SecretGitNone
	}
	for i := range s.Names {
		n := &s.Names[i]
		in := r.Exists && slices.Contains(r.Present, n.Name)
		switch {
		case !in:
			n.Update = false
		case !n.InFile:
			// What was typed before the answer came replaces the value.
			n.Update = n.Value != ""
		}
		n.InFile = in
	}
}

// fileSubmission is what the card sends to write its file: each name's
// value, or that the value in the file is kept (ADR-0132). It returns
// false, with the card's error, when a value cannot go into an env line.
func fileSubmission(s *view.Secret, tx locales.Messages) (*chana.SecretSubmission, bool) {
	submission := &chana.SecretSubmission{}
	for _, n := range s.Names {
		keep := n.InFile && !n.Update
		if !keep && strings.ContainsAny(n.Value, "\r\n") {
			s.Error = tx.SecretFileBreak(n.Name)
			return nil, false
		}
		submission.Names = append(submission.Names, chana.SecretInput{Name: n.Name, Value: n.Value, Keep: keep})
	}
	return submission, true
}

func (a *App) saveRequestSecret(card *permissionCard) {
	s := a.pendingSecret(card.request.ID)
	if s == nil || s.Saving || card.request.Submit == nil {
		return
	}
	tx := locales.In(i18n.Locale())
	var submission *chana.SecretSubmission
	if s.File != nil {
		// No scope: the file is the place (ADR-0132).
		if s.File.Problem != view.SecretFileFine {
			return
		}
		var ok bool
		if submission, ok = fileSubmission(s, tx); !ok {
			return
		}
		card.secretScope = s.File.Path
	} else {
		owner := card.request.Session
		if card.request.CurrentSession != nil {
			owner = card.request.CurrentSession()
		}
		if !s.Global && (owner == nil || owner.Name == "") {
			s.Error = tx.SecretSessionRequired()
			return
		}
		submission = &chana.SecretSubmission{Global: s.Global, TTL: int(s.Expiry / time.Second)}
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
	}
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
				a.secretFailed(card, s, err)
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

// secretFailed says on the card why saving failed. A dotenv file's write
// fails with a code the card explains (ADR-0132): one that cannot be
// written turns saving off, and one whose kept value went is read again.
func (a *App) secretFailed(card *permissionCard, s *view.Secret, err error) {
	tx := locales.In(i18n.Locale())
	s.Error = tx.SecretStoreUnavailable()
	pe, ok := proto.AsError(err)
	if s.File == nil || !ok {
		return
	}
	switch pe.Code {
	case proto.CodeUnsupported:
		s.Error, s.File.Problem = "", view.SecretFileNotRegular
	case proto.CodeTooLarge:
		s.Error, s.File.Problem = "", view.SecretFileTooLarge
	case proto.CodeBusy:
		s.Error = tx.SecretFileBusy()
	case proto.CodeNotFound:
		s.Error = tx.SecretFileGone()
		if file, names := requestFile(card.request); file != "" {
			a.inspectRequestFile(card.connection, card.request.ID, file, names)
		}
	}
}

// storeRequestedSecrets runs only on a channel worker. Errors from the remote
// helper never reach a card, log or channel A, even if they echo private input.
func (a *App) storeRequestedSecrets(c *connection, ctx context.Context, owner *proto.SessionInfo, p proto.SecretRequestParams, in *chana.SecretSubmission) (proto.SecretRequestResult, error) {
	if p.File != "" {
		return a.storeRequestedFile(c, ctx, p, in)
	}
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

// storeRequestedFile merges the values into the request's dotenv file in
// one write, all or nothing (ADR-0132). It runs only on a channel worker;
// the error keeps only a code from channel B, never its text.
func (a *App) storeRequestedFile(c *connection, ctx context.Context, p proto.SecretRequestParams, in *chana.SecretSubmission) (proto.SecretRequestResult, error) {
	fail := func() (proto.SecretRequestResult, error) {
		return proto.SecretRequestResult{}, proto.Errorf(proto.CodeNotReady, "secret storage is unavailable")
	}
	serve := c.serveClient()
	if serve == nil || c.ctx.Err() != nil || len(in.Names) != len(p.Names) {
		return fail()
	}
	write := proto.SecretEnvWriteParams{Path: p.File, Set: []proto.SecretEnvEntry{}}
	result := proto.SecretRequestResult{File: p.File, Usage: "values are in " + p.File + " (mode 600); do not cat, echo, or print the file"}
	for i, n := range in.Names {
		if n.Name != p.Names[i] {
			return fail()
		}
		if n.Keep {
			write.Keep = append(write.Keep, n.Name)
		} else {
			write.Set = append(write.Set, proto.SecretEnvEntry{Name: n.Name, Value: n.Value})
		}
		result.Secrets = append(result.Secrets, proto.RequestedSecret{Name: n.Name, Path: p.File, Kept: n.Keep})
	}
	if write.Validate() != nil {
		return fail()
	}
	ctx, cancel := context.WithTimeout(ctx, chanb.CallTimeout)
	defer cancel()
	r, err := serve.SecretEnvWrite(ctx, write)
	if err != nil {
		return proto.SecretRequestResult{}, err
	}
	if r.Path != p.File {
		return fail()
	}
	return result, nil
}
