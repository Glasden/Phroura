package helper

import (
	"encoding/json"
	"os"
	"path"
	"reflect"
	"slices"
	"sort"
	"time"

	"phroura/internal/delegation"
	"phroura/internal/proto"
)

// A subscription owns this cache. Only settled outcomes with end.json are reused; locks and
// the age-based unread bit are sampled even when every file is unchanged.
type chatDelegationsCache struct {
	rounds map[string]chatDelegationCached
}
type chatDelegationCached struct {
	row       proto.ChatDelegation
	files     map[string]os.FileInfo
	probe     spawnProbe
	settledAt time.Time
}

func chatDelegationFiles(root *os.Root, names map[string]os.FileInfo) map[string]os.FileInfo {
	out := make(map[string]os.FileInfo, len(names))
	for name := range names {
		var info os.FileInfo
		var err error
		if path.IsAbs(name) {
			info, err = os.Lstat(name)
		} else {
			info, err = root.Lstat(name)
		}
		if err == nil {
			out[name] = info
		} else {
			out[name] = nil
		}
	}
	return out
}
func chatDelegationFilesEqual(a, b map[string]os.FileInfo) bool {
	if len(a) != len(b) {
		return false
	}
	for name, x := range a {
		y := b[name]
		if x == nil || y == nil {
			if x != nil || y != nil {
				return false
			}
			continue
		}
		if !os.SameFile(x, y) || x.Mode() != y.Mode() || x.Size() != y.Size() || !x.ModTime().Equal(y.ModTime()) {
			return false
		}
	}
	return true
}

func readChatDelegations(env Env, conversation string, cache *chatDelegationsCache) proto.ChatDelegations {
	if !proto.ValidChatAgentID(conversation) {
		return proto.ChatDelegations{}.Normalized()
	}
	if cache.rounds == nil {
		cache.rounds = map[string]chatDelegationCached{}
	}
	var selected []proto.SpawnMeta
	seen := map[string]bool{}
	for _, m := range spawnMetas(env) {
		if m.Round < 1 {
			continue
		}
		root, err := spawnDirectory(env, m.ID)
		if err != nil {
			continue
		}
		caller, announced := readChatDelegationCallers(root)
		root.Close()
		if caller.Conversation == conversation || announced.Conversation == conversation {
			selected = append(selected, m)
		}
	}
	sort.Slice(selected, func(i, j int) bool {
		a, _ := time.Parse(time.RFC3339Nano, selected[i].Created)
		b, _ := time.Parse(time.RFC3339Nano, selected[j].Created)
		if !a.Equal(b) {
			return a.Before(b)
		}
		return selected[i].ID < selected[j].ID
	})
	if len(selected) > proto.MaxChatDelegations {
		selected = selected[len(selected)-proto.MaxChatDelegations:]
	}
	out := proto.ChatDelegations{Rounds: []proto.ChatDelegation{}}
	for _, m := range selected {
		root, err := spawnDirectory(env, m.ID)
		if err != nil {
			continue
		}
		// The pre-filter root was closed. Attribution must come from the same
		// pinned round directory that supplies this row, including cache hits.
		caller, announced := readChatDelegationCallers(root)
		if caller.Conversation != conversation && announced.Conversation != conversation {
			root.Close()
			continue
		}
		old := cache.rounds[m.ID]
		entry := old
		files := chatDelegationFiles(root, old.files)
		if old.files == nil || !delegationSettled(old.row.Verdict) || old.row.SettledAt == "" || !chatDelegationFilesEqual(old.files, files) {
			entry = readChatDelegation(env, root, m, old)
		}
		// Removal during a read must drop the row, not keep a cached ghost.
		dir, err := spawnPath(env, m.ID)
		metaInfo, statErr := root.Lstat(proto.SpawnMetaFile)
		pathInfo, pathErr := os.Lstat(path.Join(dir, proto.SpawnMetaFile))
		root.Close()
		if err != nil || statErr != nil || pathErr != nil || !os.SameFile(metaInfo, pathInfo) || entry.row.Verdict == "" {
			continue
		}
		seen[m.ID] = true
		cache.rounds[m.ID] = entry
		row := entry.row
		row.Task, row.Reported, row.CalledAt = "", "", ""
		if caller.Conversation == conversation {
			row.Task = caller.Task
			if at, err := time.Parse(time.RFC3339Nano, caller.At); err == nil {
				row.CalledAt = at.UTC().Format(time.RFC3339Nano)
			}
		}
		if announced.Conversation == conversation {
			row.Reported = announced.Task
		}
		settled := delegationSettled(row.Verdict)
		held := delegation.LeaseHeld(path.Join(dir, proto.SpawnMetaFile))
		row.Checking = settled && len(m.Checks) > 0 && row.CheckResults == nil && held
		row.Unread = settled && env.now().Sub(entry.settledAt) >= time.Minute && !delegation.Claimed(dir) && !held
		out.Rounds = append(out.Rounds, row)
	}
	for id := range cache.rounds {
		if !seen[id] {
			delete(cache.rounds, id)
		}
	}
	out = out.Normalized()
	// Apply the same token redaction as the printed envelope before
	// these new file-derived fields become visible over the protocol.
	tokens := outputTokens(env)
	if slices.ContainsFunc(tokens, func(token string) bool { return token != "" }) {
		data, err := json.Marshal(out)
		if err == nil {
			safe := redactCommandOutput(string(data), tokens...)
			if safe != string(data) {
				if json.Unmarshal([]byte(safe), &out) != nil {
					return proto.ChatDelegations{}.Normalized()
				}
				out = out.Normalized()
			}
		}
	}
	return out
}

// A failed decode may have populated fields before reporting its error. Only
// an entirely successful receipt read can contribute caller attribution.
func readChatDelegationCallers(root *os.Root) (caller, announced delegation.Caller) {
	var receipt delegateReceipt
	if delegateReadJSON(root, delegateReceiptFile, &receipt) && receipt.Caller != nil {
		caller = *receipt.Caller
	}
	data, _ := spawnRead(root, proto.SpawnAnnouncedFile, 64<<10)
	announced = delegation.ReadCaller(data)
	return
}

func readChatDelegation(env Env, root *os.Root, m proto.SpawnMeta, old chatDelegationCached) chatDelegationCached {
	names := map[string]os.FileInfo{}
	for _, name := range []string{proto.SpawnMetaFile, proto.SpawnEventsFile, proto.SpawnExitFile, proto.SpawnResultFile, proto.SpawnBaseFile, proto.SpawnEndFile, proto.SpawnChecksFile, delegateReceiptFile, proto.SpawnAnnouncedFile, "brief.md", "result.json", proto.SpawnRepliesDir} {
		names[name] = nil
	}
	before := chatDelegationFiles(root, names)
	events := spawnEvents(root)
	if m.Mode == proto.SpawnModeTUI {
		events = spawnAllEvents(root)
		fold := foldSpawnTurnEvents(events, true)
		if fold.Transcript != "" {
			names[fold.Transcript] = nil
		}
		if len(fold.Turns) > 0 && len(fold.Turns[0].ReplyE) <= 64 && spawnHexID(fold.Turns[0].ReplyE) {
			names[path.Join(proto.SpawnRepliesDir, fold.Turns[0].ReplyE+".md")] = nil
		}
		var end proto.FactsSnapshot
		if delegateReadJSON(root, proto.SpawnEndFile, &end) && len(end.Reply) <= 64 && spawnHexID(end.Reply) {
			names[path.Join(proto.SpawnRepliesDir, end.Reply+".md")] = nil
		}
		dependencies := chatDelegationFiles(root, names)
		for name, info := range dependencies {
			if _, known := before[name]; !known {
				before[name] = info
			}
		}
	}
	o, spawn := delegationOutcome(env, root, m, old.probe)
	checks := delegationChecks(root)
	row := proto.ChatDelegation{ID: m.ID, Name: m.Name, Round: m.Round, Kind: m.Kind, Preset: m.Preset, Model: m.Model, Effort: m.Effort, Mode: m.Mode, Session: m.Session, CWD: m.CWD, Writes: m.Writes, Checks: m.Checks, CheckResults: checks, Verdict: delegation.Verdict(o, checks, env.now()), StartedAt: m.Created}
	entry := chatDelegationCached{row: row, probe: spawn.Probe, settledAt: old.settledAt}
	if o.Exit == 6 {
		entry.row.Verdict = ""
		return entry
	}
	dir, _ := spawnPath(env, m.ID)
	if data, err := spawnRead(root, "brief.md", (64<<10)+1); err == nil && len(data) <= 64<<10 {
		row.Brief = string(data)
		row.BriefBytes = len(data)
		row.BriefPath = path.Join(dir, "brief.md")
	}
	for _, ev := range events {
		if ev.Via == proto.SpawnViaSpawn && ev.Event == proto.SpawnEventStarted {
			row.StartedAt = ev.At
			break
		}
	}
	if o.Reply != "" {
		status, summary := delegation.ParseClaim(o.Reply)
		row.Claim = &proto.ChatDelegationClaim{Status: status, Summary: summary}
		if m.Mode == proto.SpawnModeExec {
			row.ReplyPath = path.Join(dir, proto.SpawnResultFile)
		} else if spawn.ReplyE != "" {
			reply := path.Join(proto.SpawnRepliesDir, spawn.ReplyE+".md")
			names[reply] = nil
			row.ReplyPath = path.Join(dir, reply)
		}
	}
	var end proto.FactsSnapshot
	if delegationSettled(row.Verdict) {
		if entry.settledAt.IsZero() {
			entry.settledAt = env.now()
		}
		if delegateReadJSON(root, proto.SpawnEndFile, &end) {
			row.SettledAt = end.At
			if at, err := time.Parse(time.RFC3339Nano, end.At); err == nil {
				entry.settledAt = at
			}
		}
	}
	stop := env.now()
	if row.SettledAt != "" {
		if at, err := time.Parse(time.RFC3339Nano, row.SettledAt); err == nil {
			stop = at
		}
	}
	if at, err := time.Parse(time.RFC3339Nano, row.StartedAt); err == nil {
		row.Seconds = max(0, int(stop.Sub(at).Seconds()))
	}
	var result proto.DelegationEnvelope
	if delegateReadJSON(root, "result.json", &result) {
		row.GitError = result.Facts.GitError
		row.PresetChanged = result.Delegate.PresetChanged
		row.UserTurns = result.Facts.UserTurns
		if git := result.Facts.Git; git != nil {
			row.Changes = chatDelegationChanges(git)
			var base proto.FactsSnapshot
			if delegateReadJSON(root, proto.SpawnBaseFile, &base) {
				row.Changes.Root = base.Root
			}
		}
	}
	entry.row = row
	after := chatDelegationFiles(root, names)
	// New reply/transcript dependencies were discovered while folding. They are
	// statted now; any change among the original files prevents caching this read.
	originalAfter := map[string]os.FileInfo{}
	for name := range before {
		originalAfter[name] = after[name]
	}
	if chatDelegationFilesEqual(before, originalAfter) {
		entry.files = after
	}
	return entry
}

func chatDelegationChanges(git *proto.DelegationGit) *proto.ChatDelegationChanges {
	priority := make(map[string]int, len(git.OutsideWrites)+len(git.OthersWrites))
	for _, p := range git.OthersWrites {
		priority[p] = 1
	}
	for _, p := range git.OutsideWrites {
		priority[p] = 2
	}
	files := slices.Clone(git.Changed)
	sort.SliceStable(files, func(i, j int) bool {
		return priority[files[i].Path] > priority[files[j].Path]
	})
	listed := min(len(files), proto.MaxChatDelegationFiles)
	changes := &proto.ChatDelegationChanges{
		Files:        files[:listed],
		More:         len(files) - listed,
		SharedWith:   git.SharedWith[:min(len(git.SharedWith), proto.MaxChatDelegationSharedWith)],
		Commits:      git.Head.Commits,
		Rewritten:    git.Head.Rewritten,
		Shared:       git.Shared,
		Partial:      git.Partial,
		DirtyAtStart: len(git.DirtyAtStart),
	}
	var added, deleted int
	order := make(map[string]int, len(files))
	for i, f := range files {
		// Paths missing from changed sort after its entries.
		order[f.Path] = len(files) - i
		if f.Added != nil && *f.Added >= 0 {
			added += *f.Added
			changes.Added = &added
		}
		if f.Deleted != nil && *f.Deleted >= 0 {
			deleted += *f.Deleted
			changes.Deleted = &deleted
		}
	}
	changes.Outside, changes.OutsideMore = chatDelegationScope(git.OutsideWrites, order)
	changes.OthersWrites, changes.OthersMore = chatDelegationScope(git.OthersWrites, order)
	return changes
}

func chatDelegationScope(paths []string, order map[string]int) ([]string, int) {
	paths = slices.Clone(paths)
	sort.SliceStable(paths, func(i, j int) bool { return order[paths[i]] > order[paths[j]] })
	listed := min(len(paths), proto.MaxChatDelegationOutside)
	return paths[:listed], len(paths) - listed
}

// Silence repeated normalized values, including a first empty snapshot.
func chatDelegationsChanged(current proto.ChatDelegations, previous *proto.ChatDelegations) *proto.ChatDelegations {
	if previous == nil && current.Empty() || previous != nil && reflect.DeepEqual(current, *previous) {
		return nil
	}
	return &current
}
