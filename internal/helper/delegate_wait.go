package helper

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"os"
	"path"
	"slices"
	"sort"
	"strconv"
	"strings"
	"time"

	"phroura/internal/delegation"
	"phroura/internal/proto"
	"phroura/internal/textsafe"
)

// Tests shorten wall-clock waits; timestamps and block ages still use Env.Now.
var delegatePollInterval = 500 * time.Millisecond
var delegateBatchWindow = 2 * time.Second

type delegateWaitOptions struct {
	names           []string
	explicit        bool
	timeout         *time.Duration
	noCheck, asJSON bool
	recheck         bool
	initial         []proto.DelegationEnvelope
	approvalWait    *int
}
type delegateObservation struct {
	meta    proto.SpawnMeta
	outcome delegation.Outcome
	spawn   spawnOutcome
	verdict string
	quiet   bool
}

func delegateReadJSON(root *os.Root, name string, value any) bool {
	// A 2000-path snapshot and 16 check tails can exceed spawnJSON's 64 KiB.
	b, err := spawnRead(root, name, (16<<20)+1)
	return err == nil && len(b) <= 16<<20 && json.Unmarshal(b, value) == nil
}
func delegateBasicEnvelope(m proto.SpawnMeta) proto.DelegationEnvelope {
	delivery := proto.DeliveryLaunched
	if m.Round > 1 {
		delivery = proto.DeliveryResumed
	}
	return proto.DelegationEnvelope{Name: m.Name, Round: m.Round, ID: m.ID, Delegate: proto.DelegationDelegate{Preset: m.Preset, Kind: m.Kind, Mode: m.Mode, Model: m.Model, Effort: m.Effort, CWD: m.CWD, Session: m.Session, Delivery: delivery}, Facts: proto.DelegationFacts{GitError: "missing base.json"}}
}
func (c *cli) observeDelegation(m proto.SpawnMeta, probe spawnProbe) (delegateObservation, bool) {
	root, err := spawnDirectory(c.env, m.ID)
	if err != nil {
		return delegateObservation{}, false
	}
	defer root.Close()
	o, r := delegationOutcome(c.env, root, m, probe)
	if o.Exit == 6 {
		return delegateObservation{}, false
	}
	return delegateObservation{meta: m, outcome: o, spawn: r, verdict: delegation.Verdict(o, delegationChecks(root), c.env.now())}, true
}

func delegateStoredChecks(root *os.Root) []proto.CheckResult {
	if checks := delegationChecks(root); checks != nil {
		return checks
	}
	var f proto.ChecksFile
	if delegateReadJSON(root, proto.SpawnChecksFile, &f) {
		return f.Results
	}
	return nil
}
func (c *cli) delegateRunChecks(root *os.Root, m proto.SpawnMeta, recheck bool) []proto.CheckResult {
	if stored := delegateStoredChecks(root); stored != nil && !recheck {
		return stored
	}
	dir, err := spawnPath(c.env, m.ID)
	if err != nil {
		return nil
	}
	// The global RunChecks lock serializes commands; the round directory lock
	// also covers the cache read and publication, so concurrent waiters run once.
	unlock, err := delegateCheckLock(context.Background(), root)
	if err != nil {
		c.stderr.printf("phroura: cannot lock checks here; checks were not run\n")
		return nil
	}
	defer unlock()
	if stored := delegateStoredChecks(root); stored != nil && !recheck {
		return stored
	}
	home, err := c.env.homeDir()
	if err != nil {
		return nil
	}
	checks := delegation.RunChecks(context.Background(), m.CWD, m.Checks, delegation.CheckOptions{Timeout: 5 * time.Minute, LockPath: path.Join(home, proto.SpawnDir)})
	data, _ := json.Marshal(proto.ChecksFile{At: c.env.now().UTC().Format(time.RFC3339Nano), Results: checks})
	if recheck {
		err = delegation.Replace(root, proto.SpawnChecksFile, data)
	} else {
		_, err = delegation.WriteOnce(dir, proto.SpawnChecksFile, data)
	}
	if err != nil {
		c.stderr.printf("phroura: cannot save check results here; another wait may run them again\n")
	}
	if !recheck {
		if stored := delegateStoredChecks(root); stored != nil {
			return stored
		}
	}
	return checks
}

func (c *cli) delegateEnvelope(obs delegateObservation, runChecks, noCheck, full, recheck bool) (proto.DelegationEnvelope, string) {
	m := obs.meta
	env := delegateBasicEnvelope(m)
	env.Delegate.PresetChanged = c.delegatePresetChanges(m)
	root, err := spawnDirectory(c.env, m.ID)
	if err != nil {
		env.Verdict = proto.VerdictCrashed
		env.Facts.GitError = "round not found"
		env.Next = delegation.Next(env)
		return env, ""
	}
	defer root.Close()
	now := c.env.now()
	events := spawnEvents(root)
	if m.Mode == proto.SpawnModeTUI {
		events = spawnAllEvents(root)
		env.Facts.UserTurns = max(0, len(foldSpawnTurns(events).Turns)-1)
	}
	var base proto.FactsSnapshot
	hasBase := delegateReadJSON(root, proto.SpawnBaseFile, &base)
	end, hasEnd := readDelegationEnd(root)
	if !hasEnd {
		at := obs.spawn.SettledAt
		if at.IsZero() {
			at = now
		}
		end = delegationGit(c.env).Snapshot(context.Background(), m.CWD, at)
		if delegationSettled(obs.verdict) {
			end.Late = true
			delegationEndReply(&end, m, obs.outcome, obs.spawn)
			if dir, err := spawnPath(c.env, m.ID); err == nil {
				data, _ := json.Marshal(end)
				_, _ = delegation.WriteOnce(dir, proto.SpawnEndFile, data)
				if published, ok := readDelegationEnd(root); ok {
					end = published
					hasEnd = true
				}
			}
		}
	}
	if hasEnd {
		// The immutable winner supplies both the facts and the reply even
		// when another waiter or serve published while we took the snapshot.
		if o, r, ok := delegationOutcomeFromEnd(root, m, events, end); ok {
			obs.outcome, obs.spawn = o, r
		}
	}
	reply := obs.outcome.Reply
	env.Claim.Status, env.Claim.Summary = delegation.ParseClaim(reply)
	env.Claim.ReplyBytes = len(reply)
	env.Claim.ReplyTruncated = obs.spawn.ReplyTruncated
	if full {
		env.Claim.Reply = reply
	}
	review, isReview := c.reviewRound(m)
	if !noCheck || isReview {
		env.Facts.Checks = delegateStoredChecks(root)
	}
	env.Verdict = delegation.Verdict(obs.outcome, env.Facts.Checks, now)
	env.Facts.StartedAt = m.Created
	for _, ev := range events {
		if ev.Via == proto.SpawnViaSpawn && ev.Event == proto.SpawnEventStarted {
			env.Facts.StartedAt = ev.At
			break
		}
	}
	env.Facts.Interim = !delegationSettled(env.Verdict) || obs.spawn.Background
	env.Facts.Subagents = obs.spawn.Subagents
	if delegationSettled(env.Verdict) {
		env.Facts.SettledAt = end.At
	}
	if hasBase {
		git, err := delegationGit(c.env).Compare(context.Background(), base, end, m.CWD, m.Writes)
		if err != nil {
			env.Facts.GitError = err.Error()
		} else {
			env.Facts.Git, env.Facts.GitError = git, ""
			if callerRoot, err := delegationGit(c.env).Toplevel(context.Background(), c.env.getwd()); err == nil {
				git.Shared = callerRoot == base.Root
			}
			delegation.AttributeWrites(git, base.Root, m.CWD, m.Writes, sharedDelegations(c.env, m, base, end))
		}
	}
	stop := now
	if env.Facts.SettledAt != "" {
		if at, err := time.Parse(time.RFC3339Nano, env.Facts.SettledAt); err == nil {
			stop = at
		}
	}
	if at, err := time.Parse(time.RFC3339Nano, env.Facts.StartedAt); err == nil {
		env.Facts.Seconds = max(0, int(stop.Sub(at).Seconds()))
	}
	var reviewEnd delegation.ReviewEnd
	if isReview && delegationSettled(env.Verdict) {
		dir, _ := spawnPath(c.env, m.ID)
		reviewEnd = c.reviewEnd(dir, review, runChecks)
	}
	if runChecks && !noCheck && delegation.NeedsChecks(obs.outcome) {
		if isReview && review.Integration.Error == "" {
			m.CWD = review.Integration.Path
		}
		env.Facts.Checks = c.delegateRunChecks(root, m, recheck)
		env.Verdict = delegation.Verdict(obs.outcome, env.Facts.Checks, now)
	}
	env.Next = delegation.Next(env)
	if isReview && delegationSettled(env.Verdict) {
		parsed := delegation.ParseReview(c.redactDelegateBrief(reply), review.Reviewed)
		env.Review = delegation.SynthesizeReview(review.ReviewLaunch, reviewEnd, parsed, env.Verdict)
		env.Next = delegation.ReviewNext(env.Name, *env.Review)
	}
	return env, reply
}

func (c *cli) claimDelegationQuiet(m proto.SpawnMeta, dir, event string, probe spawnProbe) (bool, error) {
	return delegation.ClaimQuiet(dir, event, func() bool {
		// Checks or git for another result may have delayed this batch. A
		// stale observer cannot replace the marker for a newer quiet period.
		root, err := spawnDirectory(c.env, m.ID)
		if err != nil {
			return false
		}
		defer root.Close()
		o, r := delegationOutcome(c.env, root, m, probe)
		if r.QuietEvent != event || delegation.Verdict(o, nil, c.env.now()) != proto.VerdictWorking {
			return false
		}
		presets, _ := c.readPublishedPresets()
		return !presets.QuietRemindOff
	})
}

func (c *cli) printDelegationResults(results []proto.DelegationEnvelope, working []string, next []string, asJSON bool, failed ...reviewLaunchFailure) {
	c.printDelegationBatch(results, working, next, asJSON, nil, failed)
}

func (c *cli) printDelegationBatch(results []proto.DelegationEnvelope, working []string, next []string, asJSON bool, pending *proto.PendingResult, failed []reviewLaunchFailure) {
	if pending != nil && len(results)+len(failed) == 0 {
		if asJSON {
			raw, _ := json.Marshal(pending)
			c.printRaw(raw)
		} else {
			fmt.Fprintf(c.stdout, "pending %s\nnext: phroura wait %s\n", pending.RequestID, pending.RequestID)
		}
		return
	}
	if results == nil {
		results = []proto.DelegationEnvelope{}
	}
	if working == nil {
		working = []string{}
	}
	if len(failed) > 0 {
		results = slices.Clone(results)
		for _, failure := range failed {
			for _, block := range failure.blocks {
				if !slices.ContainsFunc(results, func(env proto.DelegationEnvelope) bool { return env.ID == block.ID }) {
					results = append(results, block)
				}
			}
		}
	}
	if next == nil {
		for _, env := range results {
			next = append(next, env.Next...)
		}
	}
	for _, failure := range failed {
		next = append(next, failure.next())
	}
	if pending != nil {
		next = append(next, "phroura wait "+pending.RequestID)
	}
	next = delegation.UniqueNext(next)
	if asJSON {
		for _, failure := range failed {
			results = append(results, proto.DelegationEnvelope{Name: failure.name, Round: failure.round, Verdict: proto.VerdictCrashed,
				Facts: proto.DelegationFacts{GitError: failure.reason}, Next: []string{failure.next()}})
		}
		b, _ := json.Marshal(struct {
			proto.DelegationResults
			*proto.PendingResult
		}{DelegationResults: proto.DelegationResults{Results: results, StillWorking: working, Next: next}, PendingResult: pending})
		c.printRaw(b)
		return
	}
	for _, env := range results {
		fmt.Fprint(c.stdout, c.formatDelegationResult(env))
	}
	for _, failure := range failed {
		status := "not started"
		if failure.unconfirmed {
			status = "launch unconfirmed"
		}
		fmt.Fprintf(c.stdout, "review %s: %s (%s)\n", failure.name, status, textsafe.Line(failure.reason, 600))
	}
	if pending != nil {
		fmt.Fprintf(c.stdout, "pending %s\n", pending.RequestID)
	}
	fmt.Fprint(c.stdout, delegation.FormatTail(working, next))
}

func (c *cli) waitDelegations(opts delegateWaitOptions) int {
	owned := map[string]bool{}
	for _, name := range opts.names {
		owned[name] = true
	}
	probes := map[string]spawnProbe{}
	rechecked := map[string]bool{}
	leases := map[string]*delegation.Lease{}
	defer func() {
		for _, lease := range leases {
			lease.Release()
		}
	}()
	start := time.Now()
	var firstReady time.Time
	if len(opts.initial) > 0 {
		firstReady = start
	}
	var failures []reviewLaunchFailure
	for {
		current := delegationCurrent(c.env)
		records := reviewRecords(c.env)
		for name := range owned {
			if _, ok := current[name]; !ok && !slices.ContainsFunc(records, func(r reviewRecord) bool {
				return r.Name == name && (r.pending || reviewStarting(r, current) || r.launchMissing())
			}) && !slices.ContainsFunc(failures, func(f reviewLaunchFailure) bool {
				return f.name == name
			}) {
				return c.delegationFailure("delegation not found: "+name, "phroura show")
			}
		}
		var observations []delegateObservation
		byID := map[string]delegateObservation{}
		for _, name := range delegationNames(current) {
			m := current[name]
			dir, err := spawnPath(c.env, m.ID)
			if err != nil {
				continue
			}
			if owned[name] && leases[m.ID] == nil {
				if lease, ok := delegation.TryLease(path.Join(dir, proto.SpawnMetaFile)); ok {
					leases[m.ID] = lease
				}
			}
			obs, ok := c.observeDelegation(m, probes[m.ID])
			if !ok {
				if owned[name] {
					return c.delegationFailure("delegation round not found: "+name, "phroura show")
				}
				continue
			}
			probes[m.ID] = obs.spawn.Probe
			observations = append(observations, obs)
			byID[m.ID] = obs
		}
		reviews := c.advanceReviews(records, current, byID, opts, start, rechecked)
		failures = append(failures, reviews.failed...)
		if len(reviews.started) > 0 {
			for _, name := range reviews.started {
				owned[name] = true
			}
			// A reviewer can settle immediately. Read its meta and lease it
			// before choosing the first result, including with --timeout 0.
			if reviews.pending == nil {
				continue
			}
		}
		skipResult := func(m proto.SpawnMeta) bool {
			return reviews.working[m.Name] || reviews.held[m.ID] != "" && !explicitlyNamed(opts, m.Name)
		}
		working := delegationNamesForSet(reviews.working)
		ready := len(failures) > 0
		for i, obs := range observations {
			m := obs.meta
			if skipResult(m) {
				continue
			}
			dir, _ := spawnPath(c.env, m.ID)
			if !delegationSettled(obs.verdict) {
				working = append(working, m.Name)
			}
			if owned[m.Name] && obs.verdict == proto.VerdictWorking && obs.spawn.QuietEvent != "" &&
				delegation.QuietMark(dir) != obs.spawn.QuietEvent {
				presets, _ := c.readPublishedPresets()
				observations[i].quiet = !presets.QuietRemindOff
				ready = ready || observations[i].quiet
			}
			if obs.verdict == proto.VerdictNeedsUser && owned[m.Name] && !obs.outcome.Blocked.IsZero() {
				if delegation.NeedsUserMark(dir) != obs.outcome.Blocked.UTC().Format(time.RFC3339Nano) {
					ready = true
				}
			} else if delegationSettled(obs.verdict) {
				if explicitlyNamed(opts, m.Name) {
					ready = true
				} else if !delegation.Claimed(dir) && (owned[m.Name] || !delegation.LeaseHeld(path.Join(dir, proto.SpawnMetaFile))) {
					ready = true
				}
			}
		}
		sort.Strings(working)
		if ready && firstReady.IsZero() {
			firstReady = time.Now()
		}
		expired := opts.timeout != nil && time.Since(start) >= *opts.timeout
		if reviews.pending != nil {
			expired = true
		}
		if !firstReady.IsZero() && (time.Since(firstReady) >= delegateBatchWindow || expired) || len(working) == 0 && firstReady.IsZero() || expired {
			type preparedResult struct {
				env         proto.DelegationEnvelope
				observation delegateObservation
				dir         string
				needsUser   bool
			}
			var prepared []preparedResult
			// Prepare the entire batch first. No result is announced while another
			// member may still be collecting facts or running checks.
			for _, obs := range observations {
				m := obs.meta
				if skipResult(m) {
					continue
				}
				dir, _ := spawnPath(c.env, m.ID)
				needsUser := obs.verdict == proto.VerdictNeedsUser && owned[m.Name] && !obs.outcome.Blocked.IsZero()
				notification := needsUser || obs.quiet
				if !notification && !delegationSettled(obs.verdict) {
					continue
				}
				if !notification && delegation.Claimed(dir) && !explicitlyNamed(opts, m.Name) {
					continue
				}
				// Avoid slow work for an incidental result already assigned to another
				// waiter. Delivery still probes again after all preparation completes.
				if !owned[m.Name] && delegation.LeaseHeld(path.Join(dir, proto.SpawnMetaFile)) {
					continue
				}
				recheck := opts.recheck && explicitlyNamed(opts, m.Name) && !rechecked[m.ID] && delegation.NeedsChecks(obs.outcome)
				env, reply := c.delegateEnvelope(obs, !notification, opts.noCheck, false, recheck)
				if notification && env.Verdict != obs.verdict {
					continue
				}
				if !opts.asJSON && env.Review == nil && delegation.InlineReply(m.Writes, env.Verdict) {
					env.Claim.Reply = reply
				}
				if recheck {
					rechecked[m.ID] = true
				}
				prepared = append(prepared, preparedResult{env: env, observation: obs, dir: dir, needsUser: needsUser})
			}
			results := append([]proto.DelegationEnvelope{}, opts.initial...)
			quietResults := 0
			// This phase contains only short lease/claim operations immediately before
			// output. Incidental results must probe leases again after all slow work.
			for _, item := range prepared {
				obs, dir := item.observation, item.dir
				if obs.quiet {
					ok, err := c.claimDelegationQuiet(obs.meta, dir, obs.spawn.QuietEvent, obs.spawn.Probe)
					if err != nil && ok {
						c.stderr.printf("phroura: cannot mark this quiet period as read here; another wait may report it again\n")
					}
					if ok {
						item.env.Quiet = true
						results = append(results, item.env)
						quietResults++
					}
					continue
				}
				if item.needsUser {
					ok, err := delegation.ClaimNeedsUser(dir, obs.outcome.Blocked.UTC().Format(time.RFC3339Nano))
					if err != nil {
						c.stderr.printf("phroura: cannot mark this user block as read here; another wait may report it again\n")
					}
					if ok {
						results = append(results, item.env)
					}
					continue
				}
				if !owned[obs.meta.Name] {
					lease, ok := delegation.TryLease(path.Join(dir, proto.SpawnMetaFile))
					if !ok {
						continue
					}
					lease.Release()
				}
				claimed, err := delegation.Claim(dir, c.delegationCaller())
				if err != nil {
					c.stderr.printf("phroura: cannot mark results as read here; another wait may report it again\n")
				}
				if !claimed && err == nil && !explicitlyNamed(opts, obs.meta.Name) {
					continue
				}
				c.saveDelegateResult(item.env)
				results = append(results, item.env)
			}
			sort.SliceStable(results, func(i, j int) bool {
				a, b := results[i].Facts.SettledAt, results[j].Facts.SettledAt
				ta, ea := time.Parse(time.RFC3339Nano, a)
				tb, eb := time.Parse(time.RFC3339Nano, b)
				if ea == nil && eb == nil {
					if !ta.Equal(tb) {
						return ta.Before(tb)
					}
				} else if a != b {
					return a < b
				}
				return results[i].Name < results[j].Name
			})
			if reviews.pending != nil {
				c.printDelegationBatch(results, working, nil, opts.asJSON, reviews.pending, failures)
				return proto.ExitPending
			}
			if len(results)+len(failures) > 0 {
				c.printDelegationResults(results, working, nil, opts.asJSON, failures...)
				if len(results) == 0 {
					code := proto.ExitDenied
					for _, failure := range failures {
						switch failure.exitCode() {
						case proto.ExitOK:
							return proto.ExitOK
						case proto.ExitError:
							code = proto.ExitError
						}
					}
					return code
				}
				if quietResults == len(results) && len(failures) == 0 {
					return 5
				}
				return 0
			}
			if len(working) == 0 {
				// Nothing to wait for; like every other output, it ends with next.
				c.printDelegationResults(nil, working, []string{"phroura show"}, opts.asJSON)
				return 0
			}
			if expired {
				names := opts.names
				if len(names) == 0 {
					names = working
				}
				next := []string{"phroura await " + strings.Join(names, " ")}
				c.printDelegationResults(nil, working, next, opts.asJSON)
				return 5
			}
			firstReady = time.Time{}
		}
		pause := delegatePollInterval
		if opts.timeout != nil {
			pause = min(pause, max(0, *opts.timeout-time.Since(start)))
		}
		if !firstReady.IsZero() {
			pause = min(pause, max(0, delegateBatchWindow-time.Since(firstReady)))
		}
		time.Sleep(pause)
	}
}

func (c *cli) showDelegation(args []string) int {
	defer c.captureSensitiveOutput()()
	const usage = usageShow
	f, err := parseArgs(args, flagSpec{"json": false, "turn": true})
	if err != nil {
		return c.usageError(err.Error(), usage)
	}
	if f.help {
		fmt.Fprint(c.stdout, usage+showHelp+delegationExitHelp)
		return 0
	}
	if len(f.args) > 1 {
		return c.usageError("provide at most one delegation name", usage)
	}
	turn := 1
	if v, ok := f.values["turn"]; ok {
		turn, err = strconv.Atoi(v)
		if err != nil || turn < 1 || len(f.args) != 1 {
			return c.usageError("--turn requires a name and positive turn", usage)
		}
	}
	current := delegationCurrent(c.env)
	records := reviewRecords(c.env)
	observed := map[string]delegateObservation{}
	if len(f.args) == 0 || len(records) > 0 {
		for _, m := range current {
			if obs, ok := c.observeDelegation(m, spawnProbe{}); ok {
				observed[m.ID] = obs
			}
		}
	}
	pending, held := reviewPendingRoster(records, current, observed)
	if len(f.args) == 0 {
		roster := struct {
			proto.DelegationRoster
			Pending []pendingReviewRow `json:"pending"`
		}{DelegationRoster: proto.DelegationRoster{Delegations: []proto.DelegationEnvelope{}}, Pending: pending}
		for _, name := range delegationNames(current) {
			m := current[name]
			obs, ok := observed[m.ID]
			if !ok {
				continue
			}
			env, _ := c.delegateEnvelope(obs, false, false, false, false)
			roster.Delegations = append(roster.Delegations, env)
			if !f.bools["json"] {
				dir, _ := spawnPath(c.env, m.ID)
				unread := ""
				if delegationSettled(env.Verdict) && !delegation.Claimed(dir) {
					unread = " unread"
				}
				verdict := env.Verdict
				if env.Review != nil {
					verdict = "review " + env.Review.Verdict
				}
				if review := held[m.ID]; review != "" {
					unread += " held for review " + review
				}
				fmt.Fprintf(c.stdout, "%s round %d %s %s/%s %s%s\n", name, m.Round, verdict, textsafe.Line(m.Kind, 64), textsafe.Line(m.Preset, 32), textsafe.Line(m.Session, 256), unread)
			}
		}
		if f.bools["json"] {
			b, _ := json.Marshal(roster)
			c.printRaw(b)
		} else {
			next := "phroura presets"
			if names := delegationNames(current); len(names) > 0 {
				next = "phroura show " + names[0]
			}
			var working []string
			for _, row := range pending {
				c.printPendingReview(row)
				working = append(working, row.Name)
			}
			if len(working) > 0 {
				next = "phroura await"
				for _, obs := range observed {
					if !delegationSettled(obs.verdict) && !slices.Contains(working, obs.meta.Name) {
						working = append(working, obs.meta.Name)
					}
				}
				sort.Strings(working)
			}
			if len(working) > 0 {
				fmt.Fprint(c.stdout, delegation.FormatTail(working, []string{next}))
			} else {
				fmt.Fprintln(c.stdout, "next: "+next)
			}
		}
		return 0
	}
	name := f.args[0]
	if !proto.ValidDelegationName(name) {
		return c.usageError("invalid delegation name", usage)
	}
	m, ok := current[name]
	if !ok {
		for _, row := range pending {
			if row.Name == name && turn == 1 {
				if f.bools["json"] {
					raw, _ := json.Marshal(row)
					c.printRaw(raw)
				} else {
					c.printPendingReview(row)
					fmt.Fprintln(c.stdout, "next: phroura await "+name)
				}
				return 0
			}
		}
		return c.delegationFailure("delegation not found", "phroura show")
	}
	obs, ok := c.observeDelegation(m, spawnProbe{})
	if !ok {
		return c.delegationFailure("delegation round not found", "phroura show")
	}
	if turn != 1 {
		if m.Mode == proto.SpawnModeExec {
			return c.usageError("exec has only turn 1", usage)
		}
		root, err := spawnDirectory(c.env, m.ID)
		if err != nil {
			return c.delegationFailure("delegation round not found", "phroura show")
		}
		r := spawnEvaluateTurn(c.env, root, m, spawnProbe{}, turn)
		root.Close()
		if spawnJoinCode(&r) == 6 {
			return c.delegationFailure("turn not found", "phroura show "+name)
		}
		if f.bools["json"] {
			b, _ := json.Marshal(r.SpawnJoinResult)
			c.printRaw(b)
		} else {
			io.WriteString(c.stdout, r.Reply)
		}
		return 0
	}
	env, reply := c.delegateEnvelope(obs, false, false, f.bools["json"], false)
	if f.bools["json"] {
		b, _ := json.Marshal(env)
		c.printRaw(b)
	} else {
		fmt.Fprint(c.stdout, c.formatDelegationResult(env))
		fmt.Fprintln(c.stdout)
		io.WriteString(c.stdout, reply)
		if !strings.HasSuffix(reply, "\n") {
			fmt.Fprintln(c.stdout)
		}
		fmt.Fprint(c.stdout, delegation.FormatTail(nil, env.Next))
	}
	return 0
}
