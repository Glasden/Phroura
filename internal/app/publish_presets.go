package app

import (
	"context"
	"reflect"

	"phroura/internal/chana"
	"phroura/internal/chanb"
	"phroura/internal/proto"
)

func publishedPresets(settings chana.SpawnSettings, methodLevel chana.Level, containsToken func(chana.SpawnPreset) bool) proto.PresetsSetParams {
	p := proto.PresetsSetParams{
		Off: settings.Off, Disabled: methodLevel == chana.Disabled,
		Visibility: settings.Visible, Presets: []proto.PublishedPreset{},
	}
	if settings.MaxRunning != 0 {
		p.MaxRunning = &settings.MaxRunning
	}
	if p.Off || p.Disabled {
		return p
	}
	for _, preset := range settings.Presets {
		level := chana.EffectiveLevel(proto.MethodAgentSpawn, chana.Situation{
			Spawn: []chana.SpawnRow{{Level: preset.Level, SameRepo: true}}, SpawnRouteValid: true,
		}, methodLevel)
		if level == chana.Disabled || containsToken != nil && containsToken(preset) {
			continue
		}
		p.Presets = append(p.Presets, proto.PublishedPreset{
			Kind: preset.Kind, Name: preset.Name, Mode: preset.Mode, Level: string(level), Description: preset.Description,
			Command: preset.Command, Resume: preset.Resume, DelegateCommand: preset.DelegateCommand, DelegateResume: preset.DelegateResume,
			System: preset.System, SystemPayload: preset.SystemPayload, PresetFp: preset.Fp, Model: preset.Model, Effort: preset.Effort,
		})
	}
	return p
}

// syncPublishedPresets serializes publications on the UI thread so a late
// reply to an older write cannot leave outdated settings on the server.
func (a *App) syncPublishedPresets() {
	c := a.current
	if c == nil || !a.live(c) || !c.launchReady || c.presetsBusy || a.m.ServerCard != nil {
		return
	}
	methodLevel := a.permissions.Level(proto.MethodAgentSpawn, chana.Situation{
		Spawn: []chana.SpawnRow{{SameRepo: true}}, SpawnRouteValid: true,
	})
	if c.presetsSent != nil && c.presetsVersion == a.spawnSettingsVersion && c.presetsLevel == methodLevel {
		return
	}
	c.mu.Lock()
	channel, starting := c.channel, c.channelStarting
	c.mu.Unlock()
	if starting {
		return
	}
	serve := c.serveClient()
	if serve == nil {
		return
	}
	var containsToken func(chana.SpawnPreset) bool
	if channel != nil {
		containsToken = channel.SpawnPresetContainsToken
	}
	p := publishedPresets(a.spawnSettings, methodLevel, containsToken)
	c.presetsVersion, c.presetsLevel = a.spawnSettingsVersion, methodLevel
	if c.presetsSent != nil && reflect.DeepEqual(*c.presetsSent, p) {
		return
	}
	c.presetsSent = &p
	if p.Validate() != nil {
		a.logf("spawn presets not published: invalid settings")
		return
	}
	c.presetsBusy = true
	a.worker(func() {
		ctx, cancel := context.WithTimeout(c.ctx, chanb.CallTimeout)
		_, err := serve.PresetsSet(ctx, p)
		cancel()
		if err != nil {
			a.logf("spawn presets publish failed (%s)", codeReason(err))
		}
		a.o.Platform.Post(func() {
			if a.live(c) {
				c.presetsBusy = false
				a.syncPublishedPresets()
			}
		})
	})
}
