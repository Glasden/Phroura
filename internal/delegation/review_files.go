package delegation

import (
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"errors"
	"io"
	"os"
	"path"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"time"
	"unicode/utf8"

	"phroura/internal/proto"
)

const (
	ReviewRegistrationsDir = "reviews"
	ReviewRegistrationFile = "registration.json"
	ReviewLaunchedFile     = "launched"
	ReviewLaunchFile       = "launch.json"
	ReviewFactsFile        = "facts.md"
	ReviewVoidFile         = "void.json"
	ReviewRoundFile        = "review.json"
	ReviewEndFile          = "review-end.json"

	MaxReviewRegistrationBytes = 256 << 10
	MaxReviewLaunchBytes       = 256 << 10
	MaxReviewFactsFileBytes    = 1 << 20
	maxReviewMarkerBytes       = 4 << 10
)

// ReviewRegistration identifies one pending review, including the exact rounds
// of its blocks at registration time. Nil Checks requests the union.
type ReviewRegistration struct {
	ID           string                    `json:"id"`
	Name         string                    `json:"name"`
	Round        int                       `json:"round"`
	Prev         string                    `json:"prev,omitempty"`
	MsgKey       string                    `json:"msgKey,omitempty"`
	Preset       string                    `json:"preset"`
	Kind         string                    `json:"kind"`
	ParentSocket string                    `json:"parentSocket"`
	Parent       string                    `json:"parent"`
	ServerPid    int                       `json:"serverPid"`
	ServerStart  string                    `json:"serverStart,omitempty"`
	Blocks       []ReviewRegistrationBlock `json:"blocks"`
	Carried      []string                  `json:"carried,omitempty"`
	Checks       []string                  `json:"checks"`
	Body         string                    `json:"body"`
	Caller       *Caller                   `json:"caller,omitempty"`
	Created      string                    `json:"created"`
}

type ReviewRegistrationBlock struct {
	Name string `json:"name"`
	// A batch item that failed to start has no spawn ID.
	ID string `json:"id"`
}

type ReviewLaunched struct {
	PID int    `json:"pid"`
	At  string `json:"at"`
}

type ReviewVoid struct {
	Reason string `json:"reason"`
	At     string `json:"at"`
}

// ReviewLaunch is the snapshot needed to launch the reviewer and later
// synthesize its verdict, independently of the registration directory.
type ReviewLaunch struct {
	Blocks      []ReviewLaunchBlock   `json:"blocks"`
	Excluded    []ReviewExcludedBlock `json:"excluded"`
	Integration ReviewLaunchTree      `json:"integration"`
	Reviewed    []string              `json:"reviewed"`
	// Order keeps excluded blocks in their original slots among reviewed ones.
	Order []string `json:"order,omitempty"`
}

type ReviewLaunchBlock struct {
	Name         string   `json:"name"`
	ID           string   `json:"id"`
	Round        int      `json:"round"`
	Root         string   `json:"root"`
	Start        string   `json:"start"`
	Verdict      string   `json:"verdict"`
	Shared       bool     `json:"shared"`
	OthersWrites []string `json:"othersWrites"`
	Fingerprint  string   `json:"fingerprint"`
	Carried      bool     `json:"carried,omitempty"`
	Since        int      `json:"since,omitempty"`
	Prior        string   `json:"prior,omitempty"`
}

type ReviewExcludedBlock struct {
	Name    string `json:"name"`
	ID      string `json:"id"`
	Reason  string `json:"reason"`
	Round   int    `json:"round,omitempty"`
	Verdict string `json:"verdict,omitempty"`
}

type ReviewLaunchTree struct {
	proto.ReviewIntegration
	Fingerprint string `json:"fingerprint"`
	Mark        string `json:"mark,omitempty"`
}

// CWD is the recorded directory in which the reviewer was started.
func (l ReviewLaunch) CWD() string {
	if l.Integration.Error == "" {
		return l.Integration.Path
	}
	if len(l.Blocks) > 0 {
		return l.Blocks[0].Root
	}
	return ""
}

// ReviewRound copies launch.json into the result directory.
type ReviewRound struct {
	Registration string `json:"registration"`
	ReviewLaunch
}

// ReviewEnd holds the fingerprints observed at settlement, before checks.
type ReviewEnd struct {
	At           string            `json:"at"`
	Fingerprints map[string]string `json:"fingerprints"`
}

var (
	reviewID       = regexp.MustCompile(`^rv_[0-9a-f]{16,64}$`)
	reviewCallerID = regexp.MustCompile(`^[0-9A-Za-z_-]{1,64}$`)
)

// NewReviewID returns a randomly generated registration ID.
func NewReviewID() (string, error) {
	var random [16]byte
	if _, err := rand.Read(random[:]); err != nil {
		return "", err
	}
	return "rv_" + hex.EncodeToString(random[:]), nil
}

func ValidReviewID(id string) bool { return reviewID.MatchString(id) }

// TreePaths returns the paths to fingerprint after a review, in launch order.
func (l ReviewLaunch) TreePaths() []string {
	paths := make([]string, 0, len(l.Blocks)+1)
	for _, b := range l.Blocks {
		paths = append(paths, b.Root)
	}
	if l.Integration.Error == "" && l.Integration.Path != "" {
		paths = append(paths, l.Integration.Path)
	}
	return paths
}

// WriteReviewRegistration creates a private registration directory and
// publishes the immutable registration. dir is the directory for reg.ID.
// The CLI supplies a body with channel A tokens redacted and omits an unsafe caller.
func WriteReviewRegistration(dir string, reg ReviewRegistration) (bool, error) {
	if !reg.valid() || path.Base(dir) != reg.ID {
		return false, invalidReviewFile(ReviewRegistrationFile)
	}
	if err := os.MkdirAll(path.Dir(dir), 0700); err != nil {
		return false, err
	}
	if err := os.Mkdir(dir, 0700); err != nil && !os.IsExist(err) {
		return false, err
	}
	if info, err := os.Lstat(dir); err != nil || !info.IsDir() || info.Mode().Perm()&0077 != 0 {
		return false, invalidReviewFile(ReviewRegistrationFile)
	}
	return writeReviewJSONOnce(dir, ReviewRegistrationFile, reg, MaxReviewRegistrationBytes, true)
}

func ReadReviewRegistration(dir string) (ReviewRegistration, bool) {
	return readReviewJSON(dir, ReviewRegistrationFile, MaxReviewRegistrationBytes, func(reg ReviewRegistration) bool {
		return reg.ID == path.Base(dir) && reg.valid()
	})
}

// PendingReview returns the registration if no launcher has claimed or voided
// it. The caller must still acquire launch rights with WriteReviewLaunched.
func PendingReview(dir string) (ReviewRegistration, bool) {
	reg, ok := ReadReviewRegistration(dir)
	if !ok {
		return ReviewRegistration{}, false
	}
	for _, marker := range []string{ReviewLaunchedFile, ReviewVoidFile} {
		if _, err := os.Lstat(path.Join(dir, marker)); !os.IsNotExist(err) {
			return ReviewRegistration{}, false
		}
	}
	return reg, true
}

func WriteReviewLaunched(dir string, value ReviewLaunched) (bool, error) {
	return writeReviewJSONOnce(dir, ReviewLaunchedFile, value, maxReviewMarkerBytes, value.valid())
}

func ReadReviewLaunched(dir string) (ReviewLaunched, bool) {
	return readReviewJSON(dir, ReviewLaunchedFile, maxReviewMarkerBytes, ReviewLaunched.valid)
}

func WriteReviewLaunch(dir string, value ReviewLaunch) error {
	return replaceReviewJSON(dir, ReviewLaunchFile, value, MaxReviewLaunchBytes, value.valid())
}

func ReadReviewLaunch(dir string) (ReviewLaunch, bool) {
	return readReviewJSON(dir, ReviewLaunchFile, MaxReviewLaunchBytes, ReviewLaunch.valid)
}

func WriteReviewFacts(dir, facts string) error {
	if len(facts) > MaxReviewFactsFileBytes || !utf8.ValidString(facts) {
		return invalidReviewFile(ReviewFactsFile)
	}
	return replaceReviewFile(dir, ReviewFactsFile, []byte(facts))
}

func ReadReviewFacts(dir string) (string, bool) {
	data, ok := readReviewFile(dir, ReviewFactsFile, MaxReviewFactsFileBytes)
	if !ok || !utf8.Valid(data) {
		return "", false
	}
	return string(data), true
}

func WriteReviewVoid(dir string, value ReviewVoid) (bool, error) {
	return writeReviewJSONOnce(dir, ReviewVoidFile, value, maxReviewMarkerBytes, value.valid())
}

func ReadReviewVoid(dir string) (ReviewVoid, bool) {
	return readReviewJSON(dir, ReviewVoidFile, maxReviewMarkerBytes, ReviewVoid.valid)
}

func WriteReviewRound(dir string, value ReviewRound) (bool, error) {
	return writeReviewJSONOnce(dir, ReviewRoundFile, value, MaxReviewLaunchBytes, value.valid())
}

func ReadReviewRound(dir string) (ReviewRound, bool) {
	return readReviewJSON(dir, ReviewRoundFile, MaxReviewLaunchBytes, ReviewRound.valid)
}

func WriteReviewEnd(dir string, value ReviewEnd) (bool, error) {
	return writeReviewJSONOnce(dir, ReviewEndFile, value, MaxReviewLaunchBytes, value.valid())
}

func ReadReviewEnd(dir string) (ReviewEnd, bool) {
	return readReviewJSON(dir, ReviewEndFile, MaxReviewLaunchBytes, ReviewEnd.valid)
}

func (r ReviewRegistration) valid() bool {
	if !ValidReviewID(r.ID) || !proto.ValidDelegationName(r.Name) || !proto.ValidSpawnName(r.Preset) ||
		!proto.ValidAgentKind(r.Kind) || !proto.ValidTmuxSessionID(r.Parent) || !reviewAbsolutePath(r.ParentSocket) ||
		r.ServerPid <= 0 || !validReviewTime(r.Created) || r.Round < 1 || len(r.Blocks) == 0 || len(r.Blocks) > proto.MaxReviewBlocks ||
		(r.Round == 1 && r.Prev != "") ||
		(r.Round > 1 && !proto.ValidSpawnID(r.Prev)) || (r.MsgKey != "" && !proto.ValidDelegationMsgKey(r.MsgKey)) {
		return false
	}
	if r.ServerStart != "" {
		if _, err := strconv.ParseUint(r.ServerStart, 10, 64); err != nil {
			return false
		}
	}
	if len(r.Checks) > proto.MaxDelegationChecks {
		return false
	}
	for _, check := range r.Checks {
		if !proto.ValidCheckCommand(check) {
			return false
		}
	}
	seen := make(map[string]bool, len(r.Blocks))
	for _, b := range r.Blocks {
		if !proto.ValidDelegationName(b.Name) || b.Name == r.Name || seen[b.Name] || (b.ID != "" && !proto.ValidSpawnID(b.ID)) {
			return false
		}
		seen[b.Name] = true
	}
	if r.Round == 1 && len(r.Carried) != 0 {
		return false
	}
	for _, name := range r.Carried {
		if !seen[name] {
			return false
		}
		delete(seen, name)
	}
	c := r.Caller
	return c == nil || (c.Review == "" &&
		(c.Conversation == "" || reviewCallerID.MatchString(c.Conversation)) &&
		(c.Task == "" || reviewCallerID.MatchString(c.Task)) &&
		(c.At == "" || (c.Conversation != "" && validReviewTime(c.At))))
}

func (m ReviewLaunched) valid() bool { return m.PID > 0 && validReviewTime(m.At) }

func (m ReviewVoid) valid() bool { return strings.TrimSpace(m.Reason) != "" && validReviewTime(m.At) }

func (m ReviewRound) valid() bool { return ValidReviewID(m.Registration) && m.ReviewLaunch.valid() }

func (m ReviewEnd) valid() bool {
	if !validReviewTime(m.At) || m.Fingerprints == nil {
		return false
	}
	for root, fingerprint := range m.Fingerprints {
		if !reviewAbsolutePath(root) || !validReviewFingerprint(fingerprint) {
			return false
		}
	}
	return true
}

func (l ReviewLaunch) valid() bool {
	if len(l.Blocks) == 0 || len(l.Blocks)+len(l.Excluded) > proto.MaxReviewBlocks {
		return false
	}
	names := make(map[string]bool, len(l.Blocks)+len(l.Excluded))
	roots := make(map[string]bool, len(l.Blocks))
	var reviewed []string
	for _, b := range l.Blocks {
		if !proto.ValidDelegationName(b.Name) || names[b.Name] || !proto.ValidSpawnID(b.ID) ||
			b.Round < 1 || !reviewAbsolutePath(b.Root) || roots[b.Root] || b.Start == "" ||
			!reviewAcceptsVerdict(b.Verdict) || !validReviewFingerprint(b.Fingerprint) {
			return false
		}
		if b.Carried {
			if b.Since < 1 || !validReviewOpinion(b.Prior) {
				return false
			}
		} else {
			if b.Since < 0 || (b.Prior != "" && !validReviewOpinion(b.Prior)) {
				return false
			}
			reviewed = append(reviewed, b.Name)
		}
		names[b.Name], roots[b.Root] = true, true
	}
	for _, b := range l.Excluded {
		if !proto.ValidDelegationName(b.Name) || names[b.Name] || strings.TrimSpace(b.Reason) == "" ||
			(b.ID != "" && !proto.ValidSpawnID(b.ID)) || b.Round < 0 ||
			(b.Verdict != "" && !validSettledReviewVerdict(b.Verdict)) {
			return false
		}
		names[b.Name] = true
	}
	if !slices.Equal(l.Reviewed, reviewed) || (len(l.Order) != 0 && !reviewNamesMatch(l.Order, names)) {
		return false
	}
	tree := l.Integration
	if (tree.Path != "" && (!reviewAbsolutePath(tree.Path) || roots[tree.Path])) ||
		!validReviewFingerprint(tree.Fingerprint) || (tree.Mark != "" && !validReviewMark(tree.Mark)) {
		return false
	}
	if tree.Error == "" && (tree.Path == "" || tree.Start == "") {
		return false
	}
	applied := make(map[string]bool, len(tree.Applied))
	for _, name := range tree.Applied {
		if applied[name] || !slices.ContainsFunc(l.Blocks, func(b ReviewLaunchBlock) bool { return b.Name == name }) {
			return false
		}
		applied[name] = true
	}
	return true
}

func reviewNamesMatch(order []string, names map[string]bool) bool {
	if len(order) != len(names) {
		return false
	}
	seen := make(map[string]bool, len(order))
	for _, name := range order {
		if !names[name] || seen[name] {
			return false
		}
		seen[name] = true
	}
	return true
}

func validSettledReviewVerdict(v string) bool {
	switch v {
	case proto.VerdictDone, proto.VerdictClaimed, proto.VerdictUnmet, proto.VerdictPartial,
		proto.VerdictQuestion, proto.VerdictFailed, proto.VerdictNoReport, proto.VerdictNoReply,
		proto.VerdictInterrupted, proto.VerdictCrashed, proto.VerdictClosed:
		return true
	}
	return false
}

func reviewAbsolutePath(p string) bool {
	return path.IsAbs(p) && path.Clean(p) == p && !strings.ContainsRune(p, 0)
}

func validReviewTime(s string) bool {
	_, err := time.Parse(time.RFC3339Nano, s)
	return err == nil
}

// The fingerprint is opaque across disk and synthesis. Empty means a failed
// observation and never compares equal for a gate.
func validReviewFingerprint(s string) bool {
	return len(s) <= 256 && !strings.ContainsAny(s, "\x00\r\n")
}

func invalidReviewFile(name string) error { return errors.New("invalid review file: " + name) }

func marshalReviewJSON(name string, value any, limit int, valid bool) ([]byte, error) {
	if !valid {
		return nil, invalidReviewFile(name)
	}
	data, err := json.Marshal(value)
	if err != nil {
		return nil, err
	}
	if len(data) > limit {
		return nil, invalidReviewFile(name)
	}
	return data, nil
}

func writeReviewJSONOnce(dir, name string, value any, limit int, valid bool) (bool, error) {
	data, err := marshalReviewJSON(name, value, limit, valid)
	if err != nil {
		return false, err
	}
	return WriteOnce(dir, name, data)
}

func replaceReviewJSON(dir, name string, value any, limit int, valid bool) error {
	data, err := marshalReviewJSON(name, value, limit, valid)
	if err != nil {
		return err
	}
	return replaceReviewFile(dir, name, data)
}

func replaceReviewFile(dir, name string, data []byte) error {
	root, err := os.OpenRoot(dir)
	if err != nil {
		return err
	}
	defer root.Close()
	return Replace(root, name, data)
}

func readReviewJSON[T any](dir, name string, limit int, valid func(T) bool) (T, bool) {
	var value T
	data, ok := readReviewFile(dir, name, limit)
	if !ok || !utf8.Valid(data) || json.Unmarshal(data, &value) != nil || !valid(value) {
		var zero T
		return zero, false
	}
	return value, true
}

func readReviewFile(dir, name string, limit int) ([]byte, bool) {
	directory, err := os.Lstat(dir)
	if err != nil || !directory.IsDir() {
		return nil, false
	}
	root, err := os.OpenRoot(dir)
	if err != nil {
		return nil, false
	}
	defer root.Close()
	opened, err := root.Stat(".")
	if err != nil || !os.SameFile(directory, opened) {
		return nil, false
	}
	before, err := root.Lstat(name)
	if err != nil || !before.Mode().IsRegular() || before.Size() > int64(limit) {
		return nil, false
	}
	f, err := openFactsFile(root, name)
	if err != nil {
		return nil, false
	}
	defer f.Close()
	info, err := f.Stat()
	if err != nil || !info.Mode().IsRegular() || !os.SameFile(before, info) {
		return nil, false
	}
	data, err := io.ReadAll(io.LimitReader(f, int64(limit)+1))
	if err != nil || len(data) > limit {
		return nil, false
	}
	return data, true
}
