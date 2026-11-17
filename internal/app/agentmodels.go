package app

import (
	"context"
	"time"

	"phroura/internal/proto"
	"phroura/internal/ui/view"
)

// agentModelsTimeout bounds agent.models: agy lists its models over the network
// for up to 15 seconds (protocol §6.27).
const agentModelsTimeout = 20 * time.Second

// agentModels reads kind's models on the server for the preset editor
// (ADR-0073): once a connection, again when refresh is set. A failed refresh
// keeps the models read before it. Before serve is Ready it does nothing, and
// the editor asks again then. UI thread.
func (a *App) agentModels(kind string, refresh bool) {
	if spec, ok := proto.LookupAgent(kind); !ok || !spec.ModelCatalog {
		return
	}
	cur, asked := a.m.AgentModels[kind]
	if cur.Loading || asked && !refresh {
		return
	}
	c := a.current
	if c == nil || !a.live(c) || !c.modelsReady {
		return
	}
	serve := c.serveClient()
	if serve == nil {
		return
	}
	if a.m.AgentModels == nil {
		a.m.AgentModels = map[string]view.AgentModelCatalog{}
	}
	a.m.AgentModels[kind] = view.AgentModelCatalog{Loading: true, Models: cur.Models}
	epoch := a.modelsEpoch
	a.worker(func() {
		ctx, cancel := context.WithTimeout(c.ctx, agentModelsTimeout)
		res, err := serve.AgentModels(ctx, kind)
		cancel()
		valid := err == nil && res.Valid()
		switch {
		case err != nil:
			a.logf("agent models of %s failed (%s)", kind, codeReason(err))
		case !valid:
			a.logf("agent models of %s: invalid result", kind)
		}
		a.o.Platform.Post(func() {
			if !a.live(c) || epoch != a.modelsEpoch {
				return
			}
			next := view.AgentModelCatalog{Loaded: true, Failed: !valid, Models: cur.Models}
			if valid {
				next.Models = res.Models
			}
			a.m.AgentModels[kind] = next
			a.AfterFrame()
		})
	})
}

// resetAgentModels forgets the models read from the server before: a serve
// that says hello may be another server's, or have other agents. UI thread.
func (a *App) resetAgentModels() {
	a.modelsEpoch++
	a.m.AgentModels = nil
}
