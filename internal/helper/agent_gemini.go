package helper

import (
	"strings"

	"phroura/internal/proto"
)

type geminiAgent struct{}

func (geminiAgent) Kind() string { return proto.AgentGemini }

func (geminiAgent) MatchProcess(comm, target string) bool {
	return comm == "gemini" || strings.Contains(target, "@google/gemini-cli")
}
