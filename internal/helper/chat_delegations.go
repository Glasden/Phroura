package helper

import (
	"encoding/json"
	"io"
	"os"
	"path"
	"reflect"
	"slices"
	"sort"
	"time"

	"phroura/internal/delegation"
	"phroura/internal/proto"
)

// A subscription owns this cache. Only pinned settled outcomes are reused; locks and
// the age-based unread bit are sampled even when every file is unchanged.
type chatDelegationsCache struct {
	rounds   map[string]chatDelegationCached
	readable bool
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
	cache.readable = false
	if !proto.ValidChatAgentID(conversation) {
		return proto.ChatDelegations{}.Normalized()
	}
	if cache.rounds == nil {
		cache.rounds = map[string]chatDelegationCached{}
	}
	selected, complete := selectChatDelegations(env, conversation)
	seen := map[string]bool{}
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
	pendingReviews := readChatPendingReviews(env, selected)
	out := proto.ChatDelegations{Rounds: []proto.ChatDelegation{}}
	for _, m := range selected {
		root, err := spawnDirectory(env, m.ID)
		if err != nil {
			continue
		}
		// The pre-filter root was closed. Attribution must come from the same
		// pinned round directory that supplies this row, including cache hits.
		caller, announced, _ := readChatDelegationCallers(root)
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
		row.ReviewedBy = announced.Review
		if row.ReviewedBy == "" {
			row.ReviewedBy = pendingReviews[m.ID]
		}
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
	readable := !out.Empty() || complete && len(selected) == 0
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
	cache.readable = readable
	return out
}

// A successful scan with no matching rounds can clear a resumed Chat. An
// unreadable directory or round must not turn into an authoritative clear.
func selectChatDelegations(env Env, conversation string) ([]proto.SpawnMeta, bool) {
	base, err := spawnBase(env, false)
	if err != nil {
		return nil, false
	}
	defer base.Close()
	f, err := base.Open(".")
	if err != nil {
		return nil, false
	}
	entries, err := f.ReadDir(-1)
	f.Close()
	complete := err == nil
	var selected []proto.SpawnMeta
	for _, entry := range entries {
		id := entry.Name()
		if !proto.ValidSpawnID(id) {
			continue
		}
		dir, err := openCleanupRoot(base, id)
		if err != nil {
			complete = complete && os.IsNotExist(err)
			continue
		}
		var meta proto.SpawnMeta
		if !spawnJSON(dir, proto.SpawnMetaFile, &meta) || meta.ID != id {
			_, err := dir.Lstat(proto.SpawnMetaFile)
			complete = complete && os.IsNotExist(err)
		} else if meta.Round > 0 && !proto.ValidDelegationName(meta.Name) {
			complete = false
		} else if meta.Round > 0 {
			caller, announced, readable := readChatDelegationCallers(dir)
			complete = complete && readable
			if caller.Conversation == conversation || announced.Conversation == conversation {
				selected = append(selected, meta)
			}
		}
		dir.Close()
	}
	return selected, complete
}

// A failed decode may have populated fields before reporting its error. Only
// an entirely successful receipt read can contribute caller attribution.
func readChatDelegationCallers(root *os.Root) (caller, announced delegation.Caller, readable bool) {
	readable = true
	var receipt delegateReceipt
	if delegateReadJSON(root, delegateReceiptFile, &receipt) {
		if receipt.Caller != nil {
			caller = *receipt.Caller
		}
	} else {
		_, err := root.Lstat(delegateReceiptFile)
		readable = os.IsNotExist(err)
	}
	const maxAnnounced = 64 << 10
	data, err := spawnRead(root, proto.SpawnAnnouncedFile, maxAnnounced+1)
	if err == nil && len(data) <= maxAnnounced {
		announced = delegation.ReadCaller(data)
	} else {
		readable = readable && os.IsNotExist(err)
	}
	return
}

// The shared readers open directories by path. Compare that path to the
// directory Chat already pinned before accepting review data from it.
func chatReviewDirectoryMatches(root *os.Root) bool {
	opened, err := root.Stat(".")
	current, pathErr := os.Lstat(root.Name())
	return err == nil && pathErr == nil && os.SameFile(opened, current)
}

func readChatReviewNames(root *os.Root) []string {
	if !chatReviewDirectoryMatches(root) {
		return nil
	}
	round, ok := delegation.ReadReviewRound(root.Name())
	if !ok || !chatReviewDirectoryMatches(root) {
		return nil
	}
	names := make([]string, 0, len(round.Blocks))
	if len(round.Order) == 0 {
		for _, block := range round.Blocks {
			names = append(names, block.Name)
		}
		return names
	}
	for _, name := range round.Order {
		if slices.ContainsFunc(round.Blocks, func(block delegation.ReviewLaunchBlock) bool { return block.Name == name }) {
			names = append(names, name)
		}
	}
	return names
}

func readChatPendingReviews(env Env, selected []proto.SpawnMeta) map[string]string {
	if len(selected) == 0 {
		return nil
	}
	base, err := spawnBase(env, false)
	if err != nil {
		return nil
	}
	defer base.Close()
	root, err := openCleanupRoot(base, delegation.ReviewRegistrationsDir)
	if err != nil {
		return nil
	}
	defer root.Close()
	f, err := root.Open(".")
	if err != nil {
		return nil
	}
	defer f.Close()
	const limit = 1024
	entries, err := f.ReadDir(limit + 1)
	if err != nil && err != io.EOF || len(entries) > limit {
		return nil
	}
	selectedByID := make(map[string]proto.SpawnMeta, len(selected))
	for _, m := range selected {
		selectedByID[m.ID] = m
	}
	pending := make(map[string]proto.SpawnMeta)
	for _, entry := range entries {
		id := entry.Name()
		if !entry.IsDir() || !delegation.ValidReviewID(id) {
			continue
		}
		dir, err := openCleanupRoot(root, id)
		if err != nil {
			continue
		}
		if !chatReviewDirectoryMatches(dir) {
			dir.Close()
			continue
		}
		reg, ok := delegation.PendingReview(dir.Name())
		matches := ok && chatReviewDirectoryMatches(dir)
		dir.Close()
		if !matches {
			continue
		}
		identity := proto.SpawnMeta{ID: reg.ID, Name: reg.Name, Round: reg.Round, Created: reg.Created,
			ParentSocket: reg.ParentSocket, Parent: reg.Parent, ServerPid: reg.ServerPid, ServerStart: reg.ServerStart}
		for _, block := range reg.Blocks {
			m, selected := selectedByID[block.ID]
			if !selected || m.Name != block.Name || !sameDelegationParent(m, identity) {
				continue
			}
			if old, ok := pending[m.ID]; !ok || delegationNewer(identity, old) {
				pending[m.ID] = identity
			}
		}
	}
	result := make(map[string]string, len(pending))
	for id, reg := range pending {
		result[id] = reg.Name
	}
	return result
}

// Read only the pieces of the result envelope needed for Chat. Finding text
// and gate details never enter the snapshot.
func projectChatReview(raw json.RawMessage) *proto.ChatDelegationReview {
	var r *struct {
		Verdict string `json:"verdict"`
		Blocks  []struct {
			Name         string            `json:"name"`
			Verdict      string            `json:"verdict"`
			Findings     []json.RawMessage `json:"findings"`
			FindingsMore int               `json:"findingsMore"`
		} `json:"blocks"`
		Cross       []json.RawMessage                      `json:"cross"`
		CrossMore   int                                    `json:"crossMore"`
		Integration *proto.ChatDelegationReviewIntegration `json:"integration"`
		Gates       []struct {
			Name string `json:"name"`
			OK   *bool  `json:"ok"`
		} `json:"gates"`
	}
	if json.Unmarshal(raw, &r) != nil || r == nil {
		return nil
	}
	count := func(items []json.RawMessage, more int) int {
		const maxInt = int(^uint(0) >> 1)
		return len(items) + min(max(more, 0), maxInt-len(items))
	}
	out := &proto.ChatDelegationReview{Verdict: r.Verdict, Cross: count(r.Cross, r.CrossMore), Integration: r.Integration}
	for _, b := range r.Blocks {
		out.Blocks = append(out.Blocks, proto.ChatDelegationReviewBlock{Name: b.Name, Verdict: b.Verdict, Findings: count(b.Findings, b.FindingsMore)})
	}
	for _, g := range r.Gates {
		if g.OK != nil {
			out.Gates = append(out.Gates, proto.ChatDelegationReviewGate{Name: g.Name, OK: *g.OK})
		}
	}
	return out
}

func readChatDelegation(env Env, root *os.Root, m proto.SpawnMeta, old chatDelegationCached) chatDelegationCached {
	names := map[string]os.FileInfo{}
	for _, name := range []string{proto.SpawnMetaFile, proto.SpawnEventsFile, proto.SpawnExitFile, proto.SpawnResultFile, proto.SpawnBaseFile, proto.SpawnEndFile, proto.SpawnChecksFile, delegateReceiptFile, proto.SpawnAnnouncedFile, "brief.md", "result.json", delegation.ReviewRoundFile, proto.SpawnRepliesDir} {
		names[name] = nil
	}
	before := chatDelegationFiles(root, names)
	end, hasEnd := readDelegationEnd(root)
	var events []proto.SpawnEvent
	if m.Mode == proto.SpawnModeTUI {
		events = spawnAllEvents(root)
		if end.Reply != "" {
			name := path.Join(proto.SpawnRepliesDir, end.Reply+".md")
			names[name] = nil
			before[name], _ = root.Lstat(name)
		}
	} else {
		events = spawnEvents(root)
	}
	o, spawn := delegationOutcomeWithEvents(env, root, m, old.probe, events)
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
	if delegationSettled(row.Verdict) {
		switch {
		case hasEnd:
			row.SettledAt = end.At
			if at, err := time.Parse(time.RFC3339Nano, end.At); err == nil {
				entry.settledAt = at
			}
		case !spawn.SettledAt.IsZero():
			entry.settledAt = spawn.SettledAt
			row.SettledAt = spawn.SettledAt.UTC().Format(time.RFC3339Nano)
		}
		if entry.settledAt.IsZero() {
			entry.settledAt = env.now()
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
	if before[delegation.ReviewRoundFile] != nil {
		row.Reviews = readChatReviewNames(root)
	}
	var result struct {
		proto.DelegationEnvelope
		Review json.RawMessage `json:"review"`
	}
	if delegateReadJSON(root, "result.json", &result) {
		row.Review = projectChatReview(result.Review)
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
	if !hasEnd || m.Mode == proto.SpawnModeTUI && !spawn.PinnedEnd {
		return entry
	}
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

// A resume has no previous value. Its first readable snapshot can be empty.
func chatDelegationsChanged(current proto.ChatDelegations, previous *proto.ChatDelegations) *proto.ChatDelegations {
	if previous != nil && reflect.DeepEqual(current, *previous) {
		return nil
	}
	return &current
}
