package helper

import (
	"bytes"

	"phroura/internal/proto"
)

var (
	errSecretEnvTooLarge = proto.Errorf(proto.CodeTooLarge, "env file exceeds size limit")
	errSecretEnvMissing  = proto.Errorf(proto.CodeNotFound, "env file has no value to keep")
)

// secretEnvAssignment splits one line into the prefix to preserve, the
// assignment name and the bytes after the first equals sign.
func secretEnvAssignment(line []byte) (prefix, name, value []byte) {
	assignment := bytes.TrimLeft(line, " \t")
	if rest, ok := bytes.CutPrefix(assignment, []byte("export")); ok && len(rest) > 0 && (rest[0] == ' ' || rest[0] == '\t') {
		assignment = bytes.TrimLeft(rest, " \t")
	}
	name, value, ok := bytes.Cut(assignment, []byte{'='})
	if !ok || len(name) == 0 || name[0] == '#' {
		return nil, nil, nil
	}
	return line[:len(line)-len(assignment)], bytes.TrimRight(name, " \t"), value
}

func presentSecretEnvNames(data []byte, names []string) []string {
	hasValue := make(map[string]bool, len(names))
	for _, name := range names {
		hasValue[name] = false
	}
	for line := range bytes.SplitSeq(data, []byte{'\n'}) {
		_, name, value := secretEnvAssignment(line)
		if present, requested := hasValue[string(name)]; requested && !present {
			value = bytes.Trim(value, " \t\r")
			if len(value) != 0 && !bytes.Equal(value, []byte(`""`)) && !bytes.Equal(value, []byte(`''`)) {
				hasValue[string(name)] = true
			}
		}
	}
	present := make([]string, 0, len(names))
	for _, name := range names {
		if hasValue[name] {
			present = append(present, name)
		}
	}
	return present
}

func mergeSecretEnv(data []byte, set []proto.SecretEnvEntry, keep []string) ([]byte, error) {
	if len(keep) > 0 && len(presentSecretEnvNames(data, keep)) != len(keep) {
		return nil, errSecretEnvMissing
	}
	if len(set) == 0 {
		return data, nil
	}
	values := make(map[string]string, len(set))
	for _, entry := range set {
		values[entry.Name] = entry.Value
	}
	replaced := make(map[string]bool, len(set))
	result := make([]byte, 0, len(data))
	for original := range bytes.Lines(data) {
		line, newline := bytes.CutSuffix(original, []byte{'\n'})
		prefix, name, _ := secretEnvAssignment(line)
		if value, ok := values[string(name)]; ok {
			replaced[string(name)] = true
			result = append(result, prefix...)
			result = append(result, name...)
			result = append(result, '=')
			result = append(result, value...)
			if line[len(line)-1] == '\r' {
				result = append(result, '\r')
			}
			if newline {
				result = append(result, '\n')
			}
		} else {
			result = append(result, original...)
		}
		if len(result) > proto.MaxSecretEnvFile {
			return nil, errSecretEnvTooLarge
		}
	}
	for _, entry := range set {
		if replaced[entry.Name] {
			continue
		}
		if len(result) > 0 && result[len(result)-1] != '\n' {
			result = append(result, '\n')
		}
		result = append(result, entry.Name...)
		result = append(result, '=')
		result = append(result, entry.Value...)
		result = append(result, '\n')
		if len(result) > proto.MaxSecretEnvFile {
			return nil, errSecretEnvTooLarge
		}
	}
	return result, nil
}
