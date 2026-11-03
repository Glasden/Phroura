package proto

import (
	"strings"
	"unicode/utf8"
)

const MethodGitIgnored = "git.ignored"
const MaxGitIgnoredNames = 2000

type GitIgnoredParams struct {
	Dir   string   `json:"dir"`
	Names []string `json:"names"`
}

func (p *GitIgnoredParams) Validate() *Error {
	if !validAbsolutePath(p.Dir) || len(p.Names) < 1 || len(p.Names) > MaxGitIgnoredNames {
		return Errorf(CodeInvalidParams, "invalid dir or names count")
	}
	for _, name := range p.Names {
		if name == "" || name == "." || name == ".." || strings.ContainsAny(name, "/\x00") || !utf8.ValidString(name) {
			return Errorf(CodeInvalidParams, "names must contain single path segments")
		}
	}
	return nil
}

type GitIgnoredResult struct {
	Ignored []string `json:"ignored"`
}
