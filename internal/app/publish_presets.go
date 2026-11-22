package app

import (
	"context"
	"reflect"
	"time"

	"phroura/internal/chana"
	"phroura/internal/chanb"
	"phroura/internal/proto"
)

func publishedPresets(settings chana.SpawnSettings, methodLevel, listLevel chana.Level, containsToken func(chana.SpawnPreset) bool) proto.PresetsSetParams {
	p := proto.PresetsSetParams{
		Off: settings.Off, Disabled: methodLevel == chana.Disabled,
		ListDisabled: listLevel != chana.Auto,
		Visibility:   settings.Visible, Presets: []proto.PublishedPreset{},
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

const (
	presetsRetryInitial = 2 * time.Second
	presetsRetryMax     = 60 * time.Second
)

func (a *App) syncPublishedPresets() {
	a.publishPresetsWithRetry(presetsRetryInitial)
}

// publishPresetsWithRetry serializes publication attempts and reads current
// settings on the UI thread, including after a wait or an in-flight edit.
func (a *App) publishPresetsWithRetry(retryDelay time.Duration) {
	c := a.current
	if c == nil || !a.live(c) || !c.launchReady || c.presetsBusy || a.m.ServerCard != nil {
		return
	}
	methodLevel := a.permissions.Level(proto.MethodAgentSpawn, chana.Situation{
		Spawn: []chana.SpawnRow{{SameRepo: true}}, SpawnRouteValid: true,
	})
	listLevel := a.permissions.Level(proto.MethodAgentPresets, chana.Situation{})
	if c.presetsSent != nil && c.presetsVersion == a.spawnSettingsVersion && c.presetsLevel == methodLevel &&
		c.presetsSent.ListDisabled == (listLevel != chana.Auto) {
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
	p := publishedPresets(a.spawnSettings, methodLevel, listLevel, containsToken)
	c.presetsVersion, c.presetsLevel = a.spawnSettingsVersion, methodLevel
	if c.presetsSent != nil && reflect.DeepEqual(*c.presetsSent, p) {
		return
	}
	if p.Validate() != nil {
		c.presetsSent = &p
		a.logf("spawn presets not published: invalid settings")
		return
	}
	c.presetsBusy = true
	epoch := c.launchEpoch
	a.worker(func() {
		ctx, cancel := context.WithTimeout(c.ctx, chanb.CallTimeout)
		_, err := serve.PresetsSet(ctx, p)
		cancel()
		if err != nil {
			a.logf("spawn presets publish failed (%s)", codeReason(err))
		}
		a.o.Platform.Post(func() {
			if !a.live(c) {
				return
			}
			if epoch == c.launchEpoch && err != nil {
				c.presetsSent = nil
				a.retryPresetPublication(c, retryDelay)
				return
			}
			if epoch == c.launchEpoch {
				c.presetsSent = &p
			}
			c.presetsBusy = false
			a.syncPublishedPresets()
		})
	})
}

// Keep the busy flag through the delay so settings syncs cannot start a
// second retry. Connection retirement cancels its context.
func (a *App) retryPresetPublication(c *connection, delay time.Duration) {
	a.worker(func() {
		timer := time.NewTimer(delay)
		defer timer.Stop()
		select {
		case <-timer.C:
		case <-c.ctx.Done():
			return
		}
		a.o.Platform.Post(func() {
			if a.live(c) {
				c.presetsBusy = false
				a.publishPresetsWithRetry(min(2*delay, presetsRetryMax))
			}
		})
	})
}
