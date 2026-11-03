package proto

import (
	"regexp"
	"strings"
	"unicode/utf8"
)

// MethodFilePick asks the user for local files to upload (§5.5).
const MethodFilePick = "file.pick"

// Limits of file.pick.
const (
	MaxPickWhy    = 500
	MaxPickAccept = 20
	// PickConfirmBytes is the total size past which the terminal asks the
	// user once more before uploading.
	PickConfirmBytes = 200 << 20
)

var pickExtension = regexp.MustCompile(`^\.[A-Za-z0-9_+-]{1,16}$`)

// ValidPickExtension reports whether s is one entry of file.pick's accept.
func ValidPickExtension(s string) bool { return pickExtension.MatchString(s) }

// FilePickParams are the params of file.pick.
type FilePickParams struct {
	Why      string   `json:"why"`
	Multiple bool     `json:"multiple"`
	Accept   []string `json:"accept,omitempty"`
	Dest     string   `json:"dest,omitempty"` // ~/.phroura/uploads/<YYYYMMDD>/ when empty
	Wait     int      `json:"wait"`
}

func (p FilePickParams) Validate() *Error {
	switch {
	case strings.TrimSpace(p.Why) == "" || !utf8.ValidString(p.Why) || utf8.RuneCountInString(p.Why) > MaxPickWhy:
		return Errorf(CodeInvalidParams, "why is required, at most %d characters", MaxPickWhy)
	case len(p.Accept) > MaxPickAccept:
		return Errorf(CodeInvalidParams, "accept has more than %d extensions", MaxPickAccept)
	case p.Dest != "" && !validAbsolutePath(p.Dest):
		return Errorf(CodeInvalidParams, "dest must be an absolute path without NUL")
	case p.Wait < 0 || p.Wait > MaxWait:
		return Errorf(CodeInvalidParams, "wait must be 0-%d", MaxWait)
	}
	for _, ext := range p.Accept {
		if !ValidPickExtension(ext) {
			return Errorf(CodeInvalidParams, "accept entries are extensions such as .png")
		}
	}
	return nil
}

// FilePickResult is the result of file.pick once the files are uploaded.
type FilePickResult struct {
	RequestID string       `json:"requestId"`
	Files     []PickedFile `json:"files"`
}

// PickedFile is one uploaded file: its name and path on the server.
type PickedFile struct {
	Name string `json:"name"`
	Path string `json:"path"`
	Size int64  `json:"size"`
}
