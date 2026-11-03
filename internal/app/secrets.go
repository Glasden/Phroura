package app

import (
	"cmp"
	"context"
	"slices"
	"time"

	"phroura/internal/ui/view"
)

const secretsTimeout = 10 * time.Second

func (a *App) loadSecrets() {
	c := a.current
	if c == nil || !a.live(c) || c.serveClient() == nil {
		a.m.Settings.Secrets = view.Secrets{State: view.SecretsFailed}
		return
	}
	serve := c.serveClient()
	a.secretsGeneration++
	generation := a.secretsGeneration
	a.m.Settings.Secrets.State = view.SecretsLoading
	a.worker(func() {
		ctx, cancel := context.WithTimeout(c.ctx, secretsTimeout)
		defer cancel()
		metadata, err := serve.SecretList(ctx)
		a.o.Platform.Post(func() {
			if !a.live(c) || generation != a.secretsGeneration {
				return
			}
			if err != nil {
				a.logf("secret list failed (%T)", err)
				a.m.Settings.Secrets.State = view.SecretsFailed
				return
			}
			var list []view.SavedSecret
			for _, m := range metadata {
				created, _ := time.Parse(time.RFC3339, m.CreatedAt)
				expires, _ := time.Parse(time.RFC3339, m.ExpiresAt)
				list = append(list, view.SavedSecret{Scope: m.Scope, Name: m.Name, Why: m.Why, Created: created, Expires: expires})
			}
			slices.SortFunc(list, func(a, b view.SavedSecret) int {
				return cmp.Or(cmp.Compare(a.Scope, b.Scope), cmp.Compare(a.Name, b.Name))
			})
			a.m.Settings.Secrets.State, a.m.Settings.Secrets.List = view.SecretsReady, list
		})
	})
}

func (a *App) deleteSecret(scope, name string) {
	c := a.current
	if c == nil || !a.live(c) || c.serveClient() == nil {
		a.m.Settings.Secrets = view.Secrets{State: view.SecretsFailed}
		return
	}
	serve := c.serveClient()
	// A list begun before deletion must not restore the deleted row.
	a.secretsGeneration++
	a.worker(func() {
		ctx, cancel := context.WithTimeout(c.ctx, secretsTimeout)
		defer cancel()
		_, err := serve.SecretDelete(ctx, scope, name)
		a.o.Platform.Post(func() {
			if !a.live(c) {
				return
			}
			a.m.Settings.Secrets.Deleting = ""
			if err != nil {
				a.logf("secret delete failed (%T)", err)
			}
			a.loadSecrets()
		})
	})
}
