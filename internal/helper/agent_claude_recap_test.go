package helper

import (
	"encoding/json"
	"testing"

	"phroura/internal/proto"
)

const claudeRecapRecord = `{"parentUuid":"fce078b9-d9bd-4d8f-898b-6f61545c8321","isSidechain":false,"type":"system","subtype":"away_summary","content":"商城现金交易 PRD v0.9 已写好。下一步等待六个问题的答复。 (disable recaps in /config)","timestamp":"2026-11-11T04:38:21.287Z","uuid":"6b4ac9af-7524-47c6-bad6-5327f207217b","isMeta":false}` + "\n"

func TestClaudeChatRecapRecord(t *testing.T) {
	for _, tc := range []struct {
		name, content string
		sidechain     bool
		want          string
	}{
		{"2.1.322", `"  商城现金交易 PRD v0.9 已写好。 (disable recaps in /config)  "`, false, "商城现金交易 PRD v0.9 已写好。"},
		{"2.1.329", `"六项改进（含验证）已完成 (未提交)。  (turn off recaps in /config)"`, false, "六项改进（含验证）已完成 (未提交)。"},
		{"without hint", `"  继续验证手机端。  "`, false, "继续验证手机端。"},
		{"nonterminal hint", `"说明 (disable recaps in /config) 后还有正文"`, false, "说明 (disable recaps in /config) 后还有正文"},
		{"empty", `"   "`, false, ""},
		{"object", `{"text":"没有正文"}`, false, ""},
		{"null", `null`, false, ""},
		{"sidechain", `"不会进入记录"`, true, ""},
	} {
		t.Run(tc.name, func(t *testing.T) {
			var line map[string]json.RawMessage
			if err := json.Unmarshal([]byte(claudeRecapRecord), &line); err != nil {
				t.Fatal(err)
			}
			line["content"] = json.RawMessage(tc.content)
			if tc.sidechain {
				line["isSidechain"] = json.RawMessage("true")
			}
			data, err := json.Marshal(line)
			if err != nil {
				t.Fatal(err)
			}
			rows, _, _ := (claudeAgent{}).ChatRecord(data)
			if tc.want == "" {
				if len(rows) != 0 {
					t.Fatalf("unexpected recap rows: %+v", rows)
				}
				return
			}
			if len(rows) != 1 || rows[0].Kind != proto.ChatKindNotice || rows[0].Notice != proto.ChatNoticeRecap ||
				rows[0].Text != tc.want || rows[0].At != "2026-11-11T04:38:21.287Z" {
				t.Fatalf("recap rows = %+v", rows)
			}
		})
	}
	rows := claudeChatUser("<local-command-stdout>Manual recap.</local-command-stdout>")
	if len(rows) != 1 || rows[0].Notice != proto.ChatNoticeCommand || rows[0].Text != "Manual recap." {
		t.Fatalf("manual recap rows = %+v", rows)
	}
}
