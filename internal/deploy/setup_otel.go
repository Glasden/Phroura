package deploy

import (
	"encoding/json"
	"path"
	"strings"

	"phroura/internal/proto"
)

// Only the protocol templates can appear in OTel previews. In particular,
// reports must never carry the receiver's actual port or token.
func validOTelChange(file proto.SetupFile, c proto.SetupChange) bool {
	if c.Op == proto.SetupOpCreate {
		if c.Line != 0 || c.Lines != 0 || c.Pointer != "" {
			return false
		}
	} else if c.Line < 1 {
		return false
	}
	switch {
	case file.JSONPointers:
		return validOTelEnvChange(c)
	case path.Ext(file.Name) == ".toml":
		switch c.Op {
		case proto.SetupOpCreate:
			return c.Text == proto.CodexOTelBlock
		case proto.SetupOpInsert:
			return c.Lines == 0 && c.Text == proto.CodexOTelBlock
		case proto.SetupOpReplace:
			return c.Lines > 0 && c.Text == proto.CodexOTelBlock
		case proto.SetupOpDelete:
			return c.Lines > 0 && (c.Text == "" || c.Text == proto.CodexOTelBlock)
		}
	}
	return false
}

func validOTelEnvChange(c proto.SetupChange) bool {
	env := proto.ClaudeOTelEnv()
	if c.Op == proto.SetupOpCreate || c.Op == proto.SetupOpInsert && c.Pointer == "/env" {
		tokens := []json.Token{json.Delim('{')}
		if c.Op == proto.SetupOpCreate {
			tokens = append(tokens, "env", json.Delim('{'))
		}
		for _, entry := range env {
			tokens = append(tokens, entry.Key, entry.Value)
		}
		tokens = append(tokens, json.Delim('}'))
		if c.Op == proto.SetupOpCreate {
			tokens = append(tokens, json.Delim('}'))
		}
		return c.Lines == 0 && jsonTokens(c.Text, tokens)
	}
	for _, entry := range env {
		if c.Pointer != "/env/"+entry.Key {
			continue
		}
		want := []json.Token{entry.Value}
		switch c.Op {
		case proto.SetupOpInsert:
			return c.Lines == 0 && jsonTokens(c.Text, want)
		case proto.SetupOpReplace:
			endpoint := strings.Contains(entry.Value, proto.SetupOTelPortPlaceholder)
			header := strings.Contains(entry.Value, proto.SetupOTelTokenPlaceholder)
			return c.Lines > 0 && (endpoint || header) && jsonTokens(c.Text, want)
		case proto.SetupOpDelete:
			return c.Lines > 0 && (c.Text == "" || jsonTokens(c.Text, want))
		case proto.SetupOpKeep:
			return c.Lines > 0 && c.Reason == proto.SetupKeepModified
		}
	}
	return false
}
