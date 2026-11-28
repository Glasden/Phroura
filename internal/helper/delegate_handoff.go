package helper

import (
	"crypto/sha256"
	"encoding/json"
	"fmt"
	"io"
	"os"
	"time"

	"phroura/internal/delegation"
	"phroura/internal/proto"
)

const (
	delegateHandoffDir = "delegate-handoffs"
	// delegateHandoffMaxAge is how long a record is kept, and used: cleanup removes
	// older ones when it next runs.
	delegateHandoffMaxAge   = 24 * time.Hour
	maxDelegateHandoffBytes = 8 * proto.MaxSpawnParamsBytes // room for JSON escaping
)

type delegateHandoffParent struct {
	ParentSocket string `json:"parentSocket"`
	Parent       string `json:"parent"`
	ServerPid    int    `json:"serverPid"`
	ServerStart  string `json:"serverStart,omitempty"`
}

type delegateHandoffBrief struct {
	Body   string `json:"body"`
	Round  int    `json:"round"`
	Kind   string `json:"kind"`
	Preset string `json:"preset"`
	CWD    string `json:"cwd"`
}

type delegateReviewHandoff struct {
	Registration *delegation.ReviewRegistration `json:"registration,omitempty"`
	ID           string                         `json:"id,omitempty"`
}

type delegateHandoff struct {
	delegateHandoffParent
	RequestID string                          `json:"requestId"`
	Caller    delegation.Caller               `json:"caller"`
	Briefs    map[string]delegateHandoffBrief `json:"briefs"`
	Review    *delegateReviewHandoff          `json:"review,omitempty"`
}

func delegateHandoffParentOf(e Env) delegateHandoffParent {
	caller := spawnCaller(e)
	return delegateHandoffParent{caller.socket, caller.id, caller.server, spawnServerStart(e, caller.server)}
}

func openDelegateHandoffs(e Env, create bool) (*os.Root, error) {
	base, err := spawnBase(e, create)
	if err != nil {
		return nil, err
	}
	defer base.Close()
	if create {
		if err := base.Mkdir(delegateHandoffDir, 0700); err != nil && !os.IsExist(err) {
			return nil, err
		}
	}
	return openCleanupRoot(base, delegateHandoffDir)
}

func delegateHandoffFilename(id string, parent delegateHandoffParent) string {
	return delegateHandoffPrefix(parent) + id + ".json"
}

func delegateHandoffPrefix(parent delegateHandoffParent) string {
	// Start time is checked on read. The CLI may be unable to obtain it in a
	// sandbox, so use the portion of the parent identity available in both.
	key := fmt.Sprintf("%q %q %d", parent.ParentSocket, parent.Parent, parent.ServerPid)
	return fmt.Sprintf("%x.", sha256.Sum256([]byte(key)))
}

func (c *cli) saveDelegateHandoff(id string, children []proto.AgentSpawnChild, bodies []string, reviews ...delegateReviewHandoff) {
	parent := delegateHandoffParentOf(c.env)
	if parent.ParentSocket == "" || !delegateRequestID(id) || len(children) != len(bodies) {
		return
	}
	handoff := delegateHandoff{
		delegateHandoffParent: parent,
		RequestID:             id,
		Caller:                c.delegationCallerSafe(c.delegationCaller()),
		Briefs:                make(map[string]delegateHandoffBrief, len(children)),
	}
	if len(reviews) > 0 && (reviews[0].Registration != nil || reviews[0].ID != "") {
		review, err := redactReviewRecord(c, reviews[0])
		if err != nil {
			return
		}
		handoff.Review = &review
	}
	for i, child := range children {
		handoff.Briefs[child.Name] = delegateHandoffBrief{
			Body: c.redactDelegateBrief(bodies[i]), Round: child.Round, Kind: child.Kind, Preset: child.Preset, CWD: child.CWD,
		}
	}
	data, err := json.Marshal(handoff)
	if err != nil || len(data) >= maxDelegateHandoffBytes {
		return
	}
	root, err := openDelegateHandoffs(c.env, true)
	if err != nil {
		return
	}
	defer root.Close()
	_ = spawnAtomic(root, delegateHandoffFilename(id, parent), append(data, '\n'))
}

// findDelegateHandoff finds the record the pending delegate or send of request id
// left for these children: of this parent, at most a day old, naming each child
// with its round (ADR-0077). A wait without an ID takes none: its result does not
// say which request it was, and another request of the same name and round, one
// the user turned down, may have left a record.
func findDelegateHandoff(root *os.Root, id string, parent delegateHandoffParent, children []proto.SpawnedChild, metas map[string]proto.SpawnMeta, oldest time.Time) (record delegateHandoff, filename string, info os.FileInfo) {
	candidate, name, file := loadDelegateHandoff(root, id, parent, oldest)
	if file == nil || len(candidate.Briefs) != len(children) {
		return
	}
	for _, child := range children {
		brief, ok := candidate.Briefs[child.Name]
		if !ok || brief.Round < 1 {
			return
		}
		if meta, ok := metas[child.ID]; ok && (meta.Round != brief.Round ||
			candidate.ServerStart != "" && meta.ServerStart != "" && candidate.ServerStart != meta.ServerStart) {
			return
		}
	}
	return candidate, name, file
}

func loadDelegateHandoff(root *os.Root, id string, parent delegateHandoffParent, oldest time.Time) (record delegateHandoff, filename string, info os.FileInfo) {
	if parent.ParentSocket == "" || !delegateRequestID(id) {
		return
	}
	name := delegateHandoffPrefix(parent) + id + ".json"
	data, file, err := readDelegateHandoff(root, name)
	var candidate delegateHandoff
	if err != nil || file.ModTime().Before(oldest) || json.Unmarshal(data, &candidate) != nil ||
		candidate.RequestID != id ||
		candidate.ParentSocket != parent.ParentSocket || candidate.Parent != parent.Parent || candidate.ServerPid != parent.ServerPid ||
		candidate.ServerStart != "" && parent.ServerStart != "" && candidate.ServerStart != parent.ServerStart {
		return
	}
	return candidate, name, file
}

func removeDelegateHandoff(root *os.Root, filename string, info os.FileInfo) {
	if current, err := root.Lstat(filename); err == nil && os.SameFile(info, current) {
		_ = root.Remove(filename)
	}
}

// readDelegateHandoff reads a record through one open file, so that what is read,
// its age and the file later removed are the same.
func readDelegateHandoff(root *os.Root, name string) ([]byte, os.FileInfo, error) {
	// A Root follows a link inside it whatever the flags: the entry itself has to
	// be the regular file opened.
	entry, err := root.Lstat(name)
	if err != nil || !entry.Mode().IsRegular() {
		return nil, nil, os.ErrInvalid
	}
	f, err := root.OpenFile(name, os.O_RDONLY|spawnNoFollow, 0)
	if err != nil {
		return nil, nil, err
	}
	defer f.Close()
	info, err := f.Stat()
	if err != nil || !os.SameFile(entry, info) || info.Size() > maxDelegateHandoffBytes {
		return nil, nil, os.ErrInvalid
	}
	data, err := io.ReadAll(io.LimitReader(f, maxDelegateHandoffBytes+1))
	if err != nil || len(data) > maxDelegateHandoffBytes {
		return nil, nil, os.ErrInvalid
	}
	return data, info, nil
}

func (c *cli) finishDelegateHandoff(id string, result proto.AgentSpawnResult, asJSON bool) (int, bool) {
	if len(result.Children) == 0 || len(result.Children) > proto.MaxSpawnChildren {
		return 0, false
	}
	metas := make(map[string]proto.SpawnMeta)
	parentSession := spawnCaller(c.env)
	allFailed := true
	for _, child := range result.Children {
		if child.Error != nil {
			continue
		}
		allFailed = false
		if !proto.ValidSpawnID(child.ID) {
			return c.fail(errBadAnswer), true
		}
		root, err := spawnDirectory(c.env, child.ID)
		if err != nil {
			continue
		}
		var m proto.SpawnMeta
		ok := spawnJSON(root, proto.SpawnMetaFile, &m)
		root.Close()
		// Only the parent that waits finishes the handoff: the receipt names it.
		if ok && m.ID == child.ID && m.Name == child.Name && m.Round > 0 && proto.ValidDelegationName(m.Name) && parentSession.isParentOf(c.env, m) {
			metas[child.ID] = m
		}
	}
	if len(metas) == 0 && !allFailed {
		return 0, false
	}
	var handoff delegateHandoff
	var filename string
	var info os.FileInfo
	root, err := openDelegateHandoffs(c.env, false)
	if err == nil {
		defer root.Close()
		handoff, filename, info = findDelegateHandoff(root, id, delegateHandoffParentOf(c.env), result.Children, metas, c.env.now().Add(-delegateHandoffMaxAge))
	}
	// A failed slot has only a name and error on the wire. When every slot
	// fails, only a matching handoff can identify the request as a delegation.
	if len(metas) == 0 && info == nil {
		return 0, false
	}
	defer c.captureSensitiveOutput()()
	caller := handoff.Caller
	if info == nil {
		caller = c.delegationCaller()
	}
	var launched []proto.SpawnMeta
	var failures []proto.DelegationEnvelope
	complete := true // every file the handoff had to write is there
	allMetas := true
	var review reviewRecord
	var launch delegation.ReviewLaunch
	var reviewFailed *reviewLaunchFailure
	if handoff.Review != nil && delegation.ValidReviewID(handoff.Review.ID) {
		for _, record := range reviewRecords(c.env) {
			if record.ID == handoff.Review.ID && !record.void && record.launched.PID > 0 {
				review = record
				launch, _ = delegation.ReadReviewLaunch(record.dir)
				break
			}
		}
	}
	for _, child := range result.Children {
		brief, hasBrief := handoff.Briefs[child.Name]
		if child.Error != nil {
			if review.ID != "" && review.Name == child.Name {
				reason := child.Error.Message
				if reason == "" {
					reason = child.Error.Reason
				}
				failure, saved := c.voidReview(review, launch.Integration, reason, proto.ExitError)
				failure.blocks = c.reviewHandoffBlockResults(launch, asJSON)
				complete = complete && saved
				reviewFailed = &failure
				continue
			}
			m := proto.SpawnMeta{Name: child.Name, Round: max(1, brief.Round), Kind: brief.Kind, Preset: brief.Preset, CWD: brief.CWD}
			failures = append(failures, c.delegateLaunchFailure(m, child.Error))
			continue
		}
		m, ok := metas[child.ID]
		if !ok { // launched, its round not read now: a later wait can still finish it
			allMetas, complete = false, false
			continue
		}
		if review.matches(m) && len(launch.Blocks) > 0 {
			complete = c.finishReviewLaunch(review, launch, m, result.Wait) && complete
		} else {
			if !c.saveDelegateReceipt(m, result.Wait, caller) {
				complete = false
			}
			if hasBrief && !c.saveDelegateBrief(m, brief.Body) {
				complete = false
			}
		}
		launched = append(launched, m)
	}
	var reviewName string
	if allMetas && handoff.Review != nil && handoff.Review.Registration != nil && len(launched) > 0 {
		reg := reviewBatchRegistration(*handoff.Review.Registration, launched)
		if _, code := c.registerReview(reg, usageDelegate); code != 0 {
			return code, true
		}
		reviewName = reg.Name
	}
	// A record kept for a write that failed lets the same wait finish it later.
	if complete {
		// The claims a killed command tied to this request: its
		// delegations now have metas, which protect their directories.
		c.releasePendingWorktreeClaims(id)
	}
	if info != nil && complete {
		removeDelegateHandoff(root, filename, info)
	}
	if reviewFailed != nil {
		c.printDelegationResults(nil, nil, nil, asJSON, *reviewFailed)
		return reviewFailed.exitCode(), true
	}
	return c.pollDelegationReceipt(launched, failures, asJSON, reviewName), true
}
