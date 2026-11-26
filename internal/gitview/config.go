package gitview

import (
	"bytes"
	"strings"
)

var configValueEscapes = strings.NewReplacer("\\", "\\\\", "\"", "\\\"", "\n", "\\n", "\t", "\\t", "\b", "\\b")
var subsectionEscapes = strings.NewReplacer("\\", "\\\\", "\"", "\\\"")

func splitSubsection(key, section string) (subsection, variable string, ok bool) {
	rest, ok := strings.CutPrefix(key, section+".")
	if !ok {
		return "", "", false
	}
	last := strings.LastIndexByte(rest, '.')
	if last < 0 {
		return "", "", false
	}
	return rest[:last], rest[last+1:], true
}

func filterConfig(input []byte) ([]byte, bool, error) {
	var config bytes.Buffer
	var worktreeConfig bool
	for record := range strings.SplitSeq(string(input), "\x00") {
		key, value, hasValue := strings.Cut(record, "\n")
		section, variable, ok := strings.Cut(key, ".")
		if !ok {
			continue
		}
		subsection, subvariable, hasSubsection := splitSubsection(key, section)
		if hasSubsection {
			variable = subvariable
		}
		allowed := allowedKey(key, section, variable, hasSubsection)
		switch {
		case key == "extensions.worktreeconfig":
			worktreeConfig = !falseBool(value, hasValue)
			continue
		case partialClone(key, value, hasValue):
			return nil, false, ErrPartialClone
		case key == "extensions.partialclone":
			continue
		case section == "extensions" && !allowed:
			return nil, false, errView
		case !allowed || strings.ContainsAny(subsection, "\r\n\x00"):
			continue
		}
		if section == "remote" && variable == "url" {
			value, hasValue = "phroura-view-redacted", true
		}
		config.WriteByte('[')
		config.WriteString(section)
		if hasSubsection {
			config.WriteString(" \"")
			config.WriteString(subsectionEscapes.Replace(subsection))
			config.WriteByte('"')
		}
		config.WriteString("]\n\t")
		config.WriteString(variable)
		if hasValue {
			config.WriteString(" = \"")
			config.WriteString(configValueEscapes.Replace(value))
			config.WriteByte('"')
		}
		config.WriteByte('\n')
	}
	return config.Bytes(), worktreeConfig, nil
}

func allowedKey(key, section, variable string, hasSubsection bool) bool {
	if hasSubsection {
		switch section {
		case "remote":
			return variable == "url" || variable == "fetch"
		case "branch":
			return variable == "remote" || variable == "merge"
		case "submodule":
			return variable == "url" || variable == "path" || variable == "active" || variable == "ignore"
		}
		return false
	}
	switch key {
	case "core.repositoryformatversion", "core.bare",
		"core.ignorecase", "core.precomposeunicode", "core.protectntfs", "core.protecthfs",
		"core.filemode", "core.symlinks", "core.trustctime", "core.checkstat",
		"core.autocrlf", "core.eol", "core.safecrlf", "core.checkroundtripencoding",
		"core.excludesfile", "core.attributesfile", "core.sparsecheckout", "core.sparsecheckoutcone",
		"core.splitindex", "core.sharedrepository", "core.commitgraph", "core.multipackindex", "core.abbrev",
		"extensions.objectformat", "extensions.refstorage", "extensions.compatobjectformat", "extensions.preciousobjects", "extensions.noop",
		"index.sparse", "index.skiphash", "index.version", "feature.manyfiles",
		"status.renames", "status.renamelimit", "diff.renames", "diff.renamelimit", "submodule.active":
		return true
	}
	return false
}

func partialClone(key, value string, hasValue bool) bool {
	if key == "extensions.partialclone" {
		return value != ""
	}
	_, variable, ok := splitSubsection(key, "remote")
	return ok && variable == "promisor" && !falseBool(value, hasValue)
}

// falseBool accepts only explicit false spellings and integer zero,
// optionally signed, hexadecimal or scaled by Git's k/m/g suffixes.
func falseBool(value string, hasValue bool) bool {
	if !hasValue {
		return false
	}
	value = strings.ToLower(strings.TrimSpace(value))
	switch value {
	case "", "false", "no", "off":
		return true
	}
	if strings.HasSuffix(value, "k") || strings.HasSuffix(value, "m") || strings.HasSuffix(value, "g") {
		value = value[:len(value)-1]
	}
	if strings.HasPrefix(value, "+") || strings.HasPrefix(value, "-") {
		value = value[1:]
	}
	value = strings.TrimPrefix(value, "0x")
	if value == "" {
		return false
	}
	for _, digit := range value {
		if digit != '0' {
			return false
		}
	}
	return true
}
