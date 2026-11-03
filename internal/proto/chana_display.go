package proto

import (
	"strings"
	"unicode/utf8"
)

// Methods of channel A that tell the user something (§5.5).
const (
	MethodClipboardWrite = "clipboard.write"
	MethodNotify         = "notify"
)

// Limits of clipboard.write and notify, in UTF-8 bytes for the clipboard's
// text and in runes for the rest (§4.3).
const (
	MaxClipboardBytes = 256 << 10
	MaxClipboardLabel = 100
	MaxNotifyBody     = 1000
	MaxNotifyTitle    = 100
)

// ClipboardWriteParams are the params of clipboard.write, which offers Text
// on a copy card. Text never goes into a log, an Event, the activity stream
// or a notification (AGENTS.md invariant 3).
type ClipboardWriteParams struct {
	Text  string `json:"text"`
	Label string `json:"label,omitempty"`
	Wait  int    `json:"wait"`
}

func (p ClipboardWriteParams) Validate() *Error {
	switch {
	case p.Text == "":
		return Errorf(CodeInvalidParams, "text is required")
	case len(p.Text) > MaxClipboardBytes:
		return Errorf(CodeInvalidParams, "text is longer than %d bytes", MaxClipboardBytes)
	case !utf8.ValidString(p.Text):
		return Errorf(CodeInvalidParams, "text must be UTF-8")
	case !utf8.ValidString(p.Label) || utf8.RuneCountInString(p.Label) > MaxClipboardLabel:
		return Errorf(CodeInvalidParams, "label is longer than %d characters", MaxClipboardLabel)
	case p.Wait < 0 || p.Wait > MaxWait:
		return Errorf(CodeInvalidParams, "wait must be 0-%d", MaxWait)
	}
	return nil
}

// ClipboardWriteResult is the result of clipboard.write.
type ClipboardWriteResult struct{}

// Values of NotifyParams.Level.
const (
	NotifyInfo    = "info"
	NotifySuccess = "success"
	NotifyWarning = "warning"
	NotifyError   = "error"
)

// Values of NotifyResult.Shown.
const (
	ShownInApp      = "inapp"
	ShownSystem     = "system"
	ShownSuppressed = "suppressed"
)

// NotifyParams are the params of notify.
type NotifyParams struct {
	Body  string `json:"body"`
	Title string `json:"title,omitempty"`
	Level string `json:"level,omitempty"` // NotifyInfo when empty
}

// LevelOrDefault returns Level, NotifyInfo when empty.
func (p NotifyParams) LevelOrDefault() string {
	if p.Level == "" {
		return NotifyInfo
	}
	return p.Level
}

func (p NotifyParams) Validate() *Error {
	switch {
	case strings.TrimSpace(p.Body) == "":
		return Errorf(CodeInvalidParams, "body is required")
	case !utf8.ValidString(p.Body) || utf8.RuneCountInString(p.Body) > MaxNotifyBody:
		return Errorf(CodeInvalidParams, "body is longer than %d characters", MaxNotifyBody)
	case p.Title != "" && strings.TrimSpace(p.Title) == "":
		return Errorf(CodeInvalidParams, "title is blank")
	case !utf8.ValidString(p.Title) || utf8.RuneCountInString(p.Title) > MaxNotifyTitle:
		return Errorf(CodeInvalidParams, "title is longer than %d characters", MaxNotifyTitle)
	}
	switch p.Level {
	case "", NotifyInfo, NotifySuccess, NotifyWarning, NotifyError:
		return nil
	}
	return Errorf(CodeInvalidParams, "level must be info, success, warning or error")
}

// NotifyResult is the result of notify: where the terminal showed it.
type NotifyResult struct {
	Shown string `json:"shown"`
}
