package helper

import (
	"bytes"
	_ "embed"
	"strconv"
	"strings"

	"phroura/internal/proto"
)

// Only implemented commands that talk to the terminal over its socket belong
// here, and their results must not execute agent-selected content outside
// the sandbox. secret, spawn, close and __spawn must never be allowed, nor
// delegate, send and await, which run the brief's checks where they run, nor
// browser, which runs agent-browser and with it whatever the agent asks it to
// evaluate (ADR-0035).
var codexAllowedCommands = []string{"ping", "preview", "open", "diff", "download", "screenshot", "tunnel", "pick", "copy", "notify", "wait", "cancel", "status", "presets", "handoff"}

//go:embed setup_codex_rules.rules
var codexRulesTemplate []byte

func codexRules() []byte {
	commands := make([]string, 0, len(codexAllowedCommands))
	for _, command := range codexAllowedCommands {
		commands = append(commands, strconv.Quote(command))
	}
	return bytes.Replace(codexRulesTemplate, []byte("/*COMMANDS*/"), []byte(strings.Join(commands, ", ")), 1)
}

func codexRulesManaged(old []byte) bool {
	first, _, _ := bytes.Cut(old, []byte("\n"))
	return bytes.HasPrefix(bytes.TrimSuffix(first, []byte("\r")), []byte("# phroura:managed"))
}

func setupCodexRules(old []byte) ([]byte, error) {
	if !codexRulesManaged(old) {
		return nil, setupConflict(proto.SetupMessageCodexRulesConflict)
	}
	return codexRules(), nil
}
