package app

import (
	"context"
	"encoding/json"
	"reflect"
	"slices"
	"time"

	"phroura/internal/chana"
	"phroura/internal/chanb"
	"phroura/internal/proto"
)

func publishedPresets(settings chana.SpawnSettings, unattendedOff, quietRemindOff bool, methodLevel, listLevel chana.Level, containsToken func(chana.SpawnPreset) bool) proto.PresetsSetParams {
	p := proto.PresetsSetParams{
		Off: settings.Off, Disabled: methodLevel == chana.Disabled,
		ListDisabled: listLevel != chana.Auto, UnattendedOff: unattendedOff, QuietRemindOff: quietRemindOff,
		Visibility: settings.Visible, Presets: []proto.PublishedPreset{},
	}
	if settings.MaxRunning != 0 {
		p.MaxRunning = &settings.MaxRunning
	}
	if p.Off || p.Disabled {
		return p
	}
	p.Places = publishedPlaces(settings.Places)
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
	// maxPublishedPlaces is presets.set's limit on places (protocol §6.30).
	maxPublishedPlaces = 256
	// maxPublishedPlaceBytes keeps the places well inside the file's 1 MiB,
	// which they could pass at the count limit with long paths.
	maxPublishedPlaceBytes = 256 << 10
)

// publishedPlaces are this server's always-allowed places (ADR-0066) as
// presets.set carries them (ADR-0097). One the protocol would refuse is left
// out rather than making the whole copy unpublishable; past either limit the
// latest allowed are kept.
func publishedPlaces(places []chana.SpawnPlace) []proto.SpawnsPlace {
	var out []proto.SpawnsPlace
	total := 0
	for i := len(places) - 1; i >= 0 && len(out) < maxPublishedPlaces; i-- {
		place := places[i]
		var p proto.SpawnsPlace
		switch {
		case place.Repo != "" && place.Dir == "" && proto.ValidUsagePath(place.Repo):
			p.Repo = &place.Repo
		case place.Dir != "" && place.Repo == "" && proto.ValidUsagePath(place.Dir):
			p.Dir = &place.Dir
		default:
			continue
		}
		// Counted as encoded: JSON escapes some bytes six times over.
		b, err := json.Marshal(p)
		if total += len(b) + 1; err != nil || total > maxPublishedPlaceBytes {
			break
		}
		out = append(out, p)
	}
	slices.Reverse(out)
	return out
}

// publishable keeps settings the protocol rejects from leaving an older,
// looser copy on the server: they are published as listing and starting
// nothing.
func publishable(p proto.PresetsSetParams) (proto.PresetsSetParams, bool) {
	if p.Validate() == nil {
		return p, true
	}
	return disabledPresets(p), false
}

// disabledPresets lists and starts nothing, keeping p's switches.
func disabledPresets(p proto.PresetsSetParams) proto.PresetsSetParams {
	return proto.PresetsSetParams{
		Off: p.Off, Disabled: true, ListDisabled: true, UnattendedOff: p.UnattendedOff, QuietRemindOff: p.QuietRemindOff, Presets: []proto.PublishedPreset{},
	}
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
	p := publishedPresets(a.spawnSettings, a.appliedSubagents.NoUnattended, a.appliedSubagents.NoQuietRemind, methodLevel, listLevel, containsToken)
	c.presetsVersion, c.presetsLevel = a.spawnSettingsVersion, methodLevel
	if c.presetsSent != nil && reflect.DeepEqual(*c.presetsSent, p) {
		return
	}
	p, valid := publishable(p)
	if !valid {
		a.logf("spawn presets not published: invalid settings; publishing them as disabled")
	}
	if c.presetsRejected != nil && reflect.DeepEqual(*c.presetsRejected, p) {
		// Serve refused exactly these settings: leave nothing looser behind.
		p = disabledPresets(p)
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
				switch e, _ := proto.AsError(err); {
				case e != nil && (e.Code == proto.CodeMethodNotFound || e.Code == proto.CodeUnsupported):
					// An older serve: retrying cannot help, and it reads no copy.
					c.presetsSent = &p
					c.presetsBusy = false
					a.syncPublishedPresets() // settings edited meanwhile
					return
				case e != nil && e.Code == proto.CodeInvalidParams && !p.Disabled:
					c.presetsRejected = &p
				}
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
