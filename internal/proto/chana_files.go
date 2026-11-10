package proto

import (
	"path"
	"strings"
)

const (
	MethodFileOpen            = "file.open"
	MethodDiffOpen            = "diff.open"
	MethodFileDownload        = "file.download"
	ExecutableDownloadWarning = "executable files are never opened automatically"
)

// FileOpenParams describes a server file or directory (protocol §5.5).
type FileOpenParams struct {
	Path   string `json:"path"`
	Line   *int   `json:"line,omitempty"`
	Column *int   `json:"column,omitempty"`
}

func (p FileOpenParams) Validate() *Error {
	if !validAbsolutePath(p.Path) {
		return Errorf(CodeInvalidParams, "path must be absolute without NUL")
	}
	if p.Line != nil && *p.Line < 1 || p.Column != nil && *p.Column < 1 {
		return Errorf(CodeInvalidParams, "line and column must be at least 1")
	}
	return nil
}

type FileOpenResult struct{}

// DiffOpenParams open the changes of a repository: the working tree's
// against Base, one Commit's against its first parent, or commit Head's
// against commit Base (§5.5, ADR-0031).
type DiffOpenParams struct {
	Repo   string `json:"repo"`
	Path   string `json:"path,omitempty"`
	Base   string `json:"base,omitempty"`
	Staged bool   `json:"staged"`
	Commit string `json:"commit,omitempty"`
	Head   string `json:"head,omitempty"`
}

func (p DiffOpenParams) Validate() *Error {
	b := p.Changes()
	if err := b.Validate(); err != nil {
		return err
	}
	if p.Commit != "" && (p.Base != "" || p.Head != "" || p.Staged) {
		return Errorf(CodeInvalidParams, "commit excludes base, head and staged")
	}
	if p.Head != "" && (p.Base == "" || p.Staged) {
		return Errorf(CodeInvalidParams, "head requires base and excludes staged")
	}
	if p.Path != "" && p.Path != "." {
		f := GitFileVersionsParams{Repo: p.Repo, Path: p.Path}
		return f.Validate()
	}
	return nil
}

func (p DiffOpenParams) Revision() string { b := GitChangesParams{Base: p.Base}; return b.Revision() }

// Changes are the params of the git.changes that lists what these open:
// a Commit is its Head with no Base.
func (p DiffOpenParams) Changes() GitChangesParams {
	if p.Commit != "" {
		return GitChangesParams{Repo: p.Repo, Base: p.Base, Head: p.Commit}
	}
	return GitChangesParams{Repo: p.Repo, Base: p.Base, Head: p.Head}
}

type DiffOpenResult struct {
	Files int `json:"files"`
}

type FileDownloadParams struct {
	Path string `json:"path"`
	Open bool   `json:"open"`
	Wait int    `json:"wait"`
}

func (p FileDownloadParams) Validate() *Error {
	if !validAbsolutePath(p.Path) {
		return Errorf(CodeInvalidParams, "path must be absolute without NUL")
	}
	if p.Wait < 0 || p.Wait > MaxWait {
		return Errorf(CodeInvalidParams, "wait must be 0-%d", MaxWait)
	}
	return nil
}

type FileDownloadResult struct {
	LocalPath string   `json:"localPath"`
	Size      int64    `json:"size"`
	Warnings  []string `json:"warnings,omitempty"`
}

// ExecutablePath uses the protocol blacklist, independently of the host OS.
// Windows strips trailing dots and spaces when interpreting a filename.
func ExecutablePath(p string) bool {
	ext := strings.ToLower(path.Ext(strings.TrimRight(path.Base(p), ". ")))
	return strings.Contains(" .exe .com .bat .cmd .ps1 .psm1 .vbs .vbe .js .jse .wsf .wsh .msi .msp .scr .hta .lnk .url .reg .cpl .jar .appx .msix .appinstaller ", " "+ext+" ") && ext != ""
}

// DownloadGrantKey never lets a directory grant authorize opening or executables.
func (p FileDownloadParams) DownloadGrantKey() string {
	if p.Open || ExecutablePath(p.Path) {
		return ""
	}
	return path.Dir(p.Path)
}
