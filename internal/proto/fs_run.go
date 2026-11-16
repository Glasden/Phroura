package proto

import (
	"encoding/json"
	"path"
	"regexp"
	"strings"
	"unicode/utf8"
)

// Channel B filesystem writes, issued only by user actions (§6.24).
const (
	MethodFSRun      = "fs.run"
	MethodFSCancel   = "fs.cancel"
	NotifyFSJob      = "fs.job"
	FSRunRemove      = "remove"
	FSRunCopy        = "copy"
	FSKindFile       = "file"
	FSKindDir        = "dir"
	FSKindLink       = "link"
	FSJobRunning     = "running"
	FSJobDone        = "done"
	FSJobFailed      = "failed"
	FSJobCanceled    = "canceled"
	FSFailChanged    = "changed"
	FSFailMount      = "mount"
	FSFailProtected  = "protected"
	FSFailPermission = "permission"
	FSFailBusy       = "busy"
	FSFailIO         = "io"
	FSFailExists     = "exists"
	FSFailInside     = "inside"
	FSFailSpecial    = "special"
	FSFailSpace      = "space"
	FSJobTimeout     = "timeout"
	MaxFSRunItems    = 2000
	MaxFSJobs        = 4
	MaxFSJobFailures = 20
	FSJobTimeoutSecs = 600
)

type FSItem struct {
	Path string `json:"path"`
	Kind string `json:"kind"`
}

type FSRunParams struct {
	Op               string   `json:"op"`
	Items            []FSItem `json:"items"`
	To               string   `json:"to,omitempty"`
	Suffix           bool     `json:"suffix,omitempty"`
	hasTo, hasSuffix bool
}

// Remember explicit optional fields so remove rejects even to:""/suffix:false.
func (p *FSRunParams) UnmarshalJSON(data []byte) error {
	type plain FSRunParams
	var v plain
	if err := json.Unmarshal(data, &v); err != nil {
		return err
	}
	var fields map[string]json.RawMessage
	if err := json.Unmarshal(data, &fields); err != nil {
		return err
	}
	*p = FSRunParams(v)
	_, p.hasTo = fields["to"]
	_, p.hasSuffix = fields["suffix"]
	return nil
}

func fsValidPath(name string) bool {
	return path.IsAbs(name) && len(name) <= 16384 && !strings.ContainsRune(name, 0) && utf8.ValidString(name) && name == path.Clean(name)
}

func (p *FSRunParams) Validate() *Error {
	switch p.Op {
	case FSRunCopy:
		if !fsValidPath(p.To) {
			return Errorf(CodeInvalidParams, "invalid destination directory")
		}
	case FSRunRemove:
		if p.To != "" || p.Suffix || p.hasTo || p.hasSuffix {
			return Errorf(CodeInvalidParams, "remove does not accept to or suffix")
		}
	default:
		return Errorf(CodeInvalidParams, "unknown filesystem op")
	}

	if len(p.Items) == 0 || len(p.Items) > MaxFSRunItems {
		return Errorf(CodeInvalidParams, "items must be 1-%d", MaxFSRunItems)
	}
	for _, item := range p.Items {
		if !fsValidPath(item.Path) || item.Path == "/" {
			return Errorf(CodeInvalidParams, "invalid filesystem path")
		}
		switch item.Kind {
		case FSKindFile, FSKindDir, FSKindLink:
		default:
			return Errorf(CodeInvalidParams, "invalid filesystem kind")
		}
	}
	return nil
}

type FSRunResult struct {
	Job string `json:"job"`
}
type FSCancelParams struct {
	Job string `json:"job"`
}
type FSCancelResult struct{}

var fsJobID = regexp.MustCompile(`^fj_[0-9]+$`)

func ValidFSJobID(id string) bool { return len(id) <= 32 && fsJobID.MatchString(id) }

func (p *FSCancelParams) Validate() *Error {
	if !ValidFSJobID(p.Job) {
		return Errorf(CodeInvalidParams, "invalid job")
	}
	return nil
}

type FSFailure struct {
	Path   string `json:"path"`
	Reason string `json:"reason"`
}

// Paths in failures are untrusted display text and must never be logged.
type FSJob struct {
	Job       string      `json:"job"`
	Op        string      `json:"op"`
	State     string      `json:"state"`
	Entries   int64       `json:"entries"`
	ElapsedMs int64       `json:"elapsedMs,omitempty"`
	Failed    int         `json:"failed,omitempty"`
	Failures  []FSFailure `json:"failures,omitempty"`
	Reason    string      `json:"reason,omitempty"`
	Bytes     int64       `json:"bytes,omitempty"`
	Skipped   int         `json:"skipped,omitempty"`
	Made      []string    `json:"made,omitempty"`
}
