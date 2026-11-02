package helper

import (
	"strings"

	"phroura/internal/proto"
)

type geminiAgent struct{}

func (geminiAgent) Kind() string { return proto.AgentGemini }

func (geminiAgent) MatchProcess(comm, cmdline string) bool {
	return comm == "gemini" || strings.Contains(cmdline, "@google/gemini-cli")
}
