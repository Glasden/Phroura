package proto

import (
	"encoding/json"
	"regexp"
	"strings"
	"unicode"
	"unicode/utf8"
)

// Limits of the Chat quick shell (§6.41).
const (
	MaxShellCommandBytes = 16384
	MaxShellTextBytes    = 4096
	DefaultShellLimit    = 20
	MaxShellLimit        = 50
	MaxShellJobs         = 4
	ShellHeadBytes       = 256 << 10
	ShellTailBytes       = 64 << 10
	ShellEventBytes      = 64 << 10
	ShellTimeoutSeconds  = 600
)

const (
	ShellJobRunning  = "running"
	ShellJobDone     = "done"
	ShellJobFailed   = "failed"
	ShellJobCanceled = "canceled"
	ShellJobTimeout  = "timeout"
	ShellJobStart    = "start"
	ShellEnvLogin    = GitEnvLogin
	ShellEnvServe    = GitEnvServe
)

type ShellRunParams struct {
	Session string `json:"session"`
	Agent   string `json:"agent"`
	Command string `json:"command"`
}

func (p *ShellRunParams) Validate() *Error {
	if err := validateShellAgent(p.Session, p.Agent); err != nil {
		return err
	}
	p.Command = normalizeShellText(p.Command)
	if !validShellText(p.Command, MaxShellCommandBytes) || strings.TrimSpace(p.Command) == "" {
		return Errorf(CodeInvalidParams, "invalid shell command")
	}
	return nil
}

type ShellRunResult struct {
	Job    string `json:"job,omitempty"`
	CWD    string `json:"cwd,omitempty"`
	Reason string `json:"reason,omitempty"`
}

type ShellCancelParams struct {
	Job string `json:"job"`
}

var shellJobID = regexp.MustCompile(`^sj_[0-9]+$`)

func (p *ShellCancelParams) Validate() *Error { return validateShellJob(p.Job) }

type ShellCancelResult struct{}

type ShellCompleteParams struct {
	Session string `json:"session"`
	Agent   string `json:"agent"`
	Text    string `json:"text"`
	Limit   int    `json:"limit,omitempty"`
}

func (p *ShellCompleteParams) Validate() *Error {
	if err := validateShellAgent(p.Session, p.Agent); err != nil {
		return err
	}
	p.Text = normalizeShellText(p.Text)
	if !validShellText(p.Text, MaxShellTextBytes) || p.Limit < 0 || p.Limit > MaxShellLimit {
		return Errorf(CodeInvalidParams, "invalid shell completion parameters")
	}
	return nil
}

func (p ShellCompleteParams) EffectiveLimit() int {
	if p.Limit == 0 {
		return DefaultShellLimit
	}
	return p.Limit
}

type ShellHistoryMatch struct {
	Command string `json:"command"`
	Match   []int  `json:"match,omitempty"`
}

type ShellCompleteResult struct {
	CWD      string              `json:"cwd,omitempty"`
	Env      string              `json:"env,omitempty"`
	History  []ShellHistoryMatch `json:"history"`
	Commands []string            `json:"commands"`
	Reason   string              `json:"reason,omitempty"`
}

func (r ShellCompleteResult) MarshalJSON() ([]byte, error) {
	if r.Reason != "" {
		return json.Marshal(struct {
			Reason string `json:"reason"`
		}{r.Reason})
	}
	if r.History == nil {
		r.History = []ShellHistoryMatch{}
	}
	if r.Commands == nil {
		r.Commands = []string{}
	}
	type wire ShellCompleteResult
	return json.Marshal(wire(r))
}

type ShellForwardParams struct {
	Job string `json:"job"`
}

func (p *ShellForwardParams) Validate() *Error { return validateShellJob(p.Job) }

type ShellForwardResult struct {
	Text string `json:"text"`
	File string `json:"file,omitempty"`
}

// ShellJob is a shell.job notification. Terminal states always carry bytes,
// elapsedMs and env; exit zero and an empty gap are distinguishable from omission.
type ShellJob struct {
	Job          string `json:"job"`
	State        string `json:"state"`
	Output       string `json:"output,omitempty"`
	Tail         string `json:"tail,omitempty"`
	OmittedBytes *int64 `json:"omittedBytes,omitempty"`
	Exit         *int   `json:"exit,omitempty"`
	Signal       string `json:"signal,omitempty"`
	Reason       string `json:"reason,omitempty"`
	Env          string `json:"env,omitempty"`
	ElapsedMs    *int64 `json:"elapsedMs,omitempty"`
	Bytes        *int64 `json:"bytes,omitempty"`
}

func validateShellAgent(session, agent string) *Error {
	if err := (&ChatReadyParams{Session: session}).Validate(); err != nil {
		return err
	}
	if _, ok := LookupAgent(agent); !ok {
		return Errorf(CodeInvalidParams, "invalid shell agent")
	}
	return nil
}

func validateShellJob(job string) *Error {
	if !shellJobID.MatchString(job) {
		return Errorf(CodeInvalidParams, "invalid shell job ID")
	}
	return nil
}

var shellNewlines = strings.NewReplacer("\r\n", "\n", "\r", "\n")

func normalizeShellText(text string) string { return shellNewlines.Replace(text) }

func validShellText(text string, maxBytes int) bool {
	return len(text) <= maxBytes && utf8.ValidString(text) && !strings.ContainsFunc(text, func(r rune) bool {
		return r != '\n' && r != '\t' && unicode.IsControl(r)
	})
}
