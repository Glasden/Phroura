package helper

import (
	"encoding/json"
	"io"
	"os"
	"path"
	"reflect"
	"regexp"
	"slices"
	"sort"
	"time"

	"phroura/internal/delegation"
	"phroura/internal/proto"
)

// A subscription owns this cache. Only pinned settled outcomes are reused; locks and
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
		caller, announced, _ := readChatDelegationCallers(root)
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
	pendingReviews := readChatPendingReviews(env, selected)
	out := proto.ChatDelegations{Rounds: []proto.ChatDelegation{}}
	for _, m := range selected {
		root, err := spawnDirectory(env, m.ID)
		if err != nil {
			continue
		}
		// The pre-filter root was closed. Attribution must come from the same
		// pinned round directory that supplies this row, including cache hits.
		caller, announced, reviewedBy := readChatDelegationCallers(root)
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
		row.ReviewedBy = reviewedBy
		if !proto.ValidDelegationName(reviewedBy) {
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
func readChatDelegationCallers(root *os.Root) (caller, announced delegation.Caller, reviewedBy string) {
	var receipt delegateReceipt
	if delegateReadJSON(root, delegateReceiptFile, &receipt) && receipt.Caller != nil {
		caller = *receipt.Caller
	}
	data, _ := spawnRead(root, proto.SpawnAnnouncedFile, 64<<10)
	var marker struct {
		delegation.Caller
		Review string `json:"review"`
	}
	if json.Unmarshal(data, &marker) == nil {
		announced = marker.Caller
		reviewedBy = marker.Review
	}
	return
}

const maxChatReviewFile = 256 << 10

var chatReviewID = regexp.MustCompile(`^rv_[0-9a-f]{16,64}$`)

type chatReviewDiskBlock struct {
	Name string `json:"name"`
	ID   string `json:"id"`
}

func readChatReviewJSON(root *os.Root, name string, limit int, value any) bool {
	data, err := spawnRead(root, name, int64(limit)+1)
	return err == nil && len(data) <= limit && json.Unmarshal(data, value) == nil
}

func readChatReviewNames(root *os.Root) []string {
	var launch struct {
		Registration string                `json:"registration"`
		Blocks       []chatReviewDiskBlock `json:"blocks"`
	}
	// review.json copies launch.json and adds the registration ID.
	if !readChatReviewJSON(root, "review.json", maxChatReviewFile+128, &launch) || !chatReviewID.MatchString(launch.Registration) {
		return nil
	}
	var names []string
	for _, block := range launch.Blocks {
		if proto.ValidDelegationName(block.Name) && proto.ValidSpawnID(block.ID) && !slices.Contains(names, block.Name) {
			names = append(names, block.Name)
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
	root, err := openCleanupRoot(base, "reviews")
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
	type registration struct {
		proto.SpawnMeta
		Blocks []chatReviewDiskBlock `json:"blocks"`
	}
	pending := make(map[string]proto.SpawnMeta)
	for _, entry := range entries {
		id := entry.Name()
		if !entry.IsDir() || !chatReviewID.MatchString(id) {
			continue
		}
		dir, err := openCleanupRoot(root, id)
		if err != nil {
			continue
		}
		if !chatReviewPending(dir) {
			dir.Close()
			continue
		}
		var reg registration
		ok := readChatReviewJSON(dir, "registration.json", maxChatReviewFile, &reg)
		stillPending := chatReviewPending(dir)
		dir.Close()
		if !ok || !stillPending || reg.ID != id || reg.Round < 1 ||
			reg.Round > 1 && !proto.ValidSpawnID(reg.Prev) || !proto.ValidDelegationName(reg.Name) ||
			len(reg.Blocks) < 1 || len(reg.Blocks) > 8 {
			continue
		}
		valid := true
		names := make(map[string]bool, len(reg.Blocks))
		for _, block := range reg.Blocks {
			if !proto.ValidSpawnID(block.ID) || !proto.ValidDelegationName(block.Name) || block.Name == reg.Name || names[block.Name] {
				valid = false
				break
			}
			names[block.Name] = true
		}
		if !valid {
			continue
		}
		for _, m := range selected {
			if !sameDelegationParent(m, reg.SpawnMeta) || m.ParentSocket == "" || !proto.ValidTmuxSessionID(m.Parent) ||
				!slices.Contains(reg.Blocks, chatReviewDiskBlock{Name: m.Name, ID: m.ID}) {
				continue
			}
			if old, ok := pending[m.ID]; !ok || delegationNewer(reg.SpawnMeta, old) {
				pending[m.ID] = reg.SpawnMeta
			}
		}
	}
	result := make(map[string]string, len(pending))
	for id, reg := range pending {
		result[id] = reg.Name
	}
	return result
}

func chatReviewPending(dir *os.Root) bool {
	_, launched := dir.Lstat("launched")
	_, void := dir.Lstat("void.json")
	return os.IsNotExist(launched) && os.IsNotExist(void)
}

// Read only the pieces of the CLI envelope needed to project counts. Finding
// text and gate details are never copied into the Chat snapshot.
type chatReviewDiskResult struct {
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

func (r *chatReviewDiskResult) project() *proto.ChatDelegationReview {
	if r == nil {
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
	for _, name := range []string{proto.SpawnMetaFile, proto.SpawnEventsFile, proto.SpawnExitFile, proto.SpawnResultFile, proto.SpawnBaseFile, proto.SpawnEndFile, proto.SpawnChecksFile, delegateReceiptFile, proto.SpawnAnnouncedFile, "brief.md", "result.json", "review.json", proto.SpawnRepliesDir} {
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
	row.Reviews = readChatReviewNames(root)
	var result struct {
		proto.DelegationEnvelope
		Review json.RawMessage `json:"review"`
	}
	if delegateReadJSON(root, "result.json", &result) {
		var review *chatReviewDiskResult
		if json.Unmarshal(result.Review, &review) == nil {
			row.Review = review.project()
		}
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

// Silence repeated normalized values, including a first empty snapshot.
func chatDelegationsChanged(current proto.ChatDelegations, previous *proto.ChatDelegations) *proto.ChatDelegations {
	if previous == nil && current.Empty() || previous != nil && reflect.DeepEqual(current, *previous) {
		return nil
	}
	return &current
}
