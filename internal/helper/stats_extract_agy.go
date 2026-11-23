package helper

import (
	"encoding/json"
	"path"
	"strconv"
	"time"

	"phroura/internal/proto"
)

func statsAgyTranscript(name, cwd string) statsTranscript {
	return statsTranscript{
		Agent: (agyAgent{}).Kind(), Session: path.Base(path.Dir(path.Dir(path.Dir(name)))), CWD: cwd,
	}
}

func (c *statsExtractor) agyLine(line []byte) {
	var l struct {
		Type, Source, Model string
		Step                *int64 `json:"step_index"`
		At                  string `json:"created_at"`
		Content             string
		Input               int64 `json:"input_tokens"`
		CacheRead           int64 `json:"cache_read_tokens"`
		Output              int64 `json:"output_tokens"`
	}
	if json.Unmarshal(line, &l) != nil || l.Type == "" {
		return
	}
	if !c.cursor.AgyRead {
		c.cursor.AgyRead = true
		c.cursor.AgyChild = l.Type == "SYSTEM_MESSAGE"
	}
	at := statsRecordStamp(l.At, time.Second)
	c.observe(at)
	switch l.Type {
	case "PLANNER_RESPONSE":
		if l.Step == nil || *l.Step < 0 {
			return
		}
		r := c.base(c.record.Session+":"+strconv.FormatInt(*l.Step, 10), at)
		r.Model = statsModel(l.Model)
		r.StatsTokenCounts = proto.StatsTokenCounts{Input: l.Input, CacheRead: l.CacheRead, Output: l.Output}
		if c.cursor.AgyChild {
			r.Source = "subagent"
		}
		c.request(r)
	case "USER_INPUT":
		c.turn(at, agyEnvelope(l.Content, "USER_REQUEST"))
	}
}
