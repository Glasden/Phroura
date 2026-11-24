package helper

import (
	"encoding/json"
	"os"
	"path"
	"reflect"
	"testing"

	"phroura/internal/proto"
)

func TestCodexStatusScreenFixtures(t *testing.T) {
	const dir = "testdata/codex/screens"
	data, err := os.ReadFile(path.Join(dir, "screens.json"))
	if err != nil {
		t.Fatal(err)
	}
	var fixtures []struct {
		Name                         string
		Cols, Rows, CursorX, CursorY int
		CursorVisible, EmptyComposer bool
		Status                       *struct{ Name, Effort string }
	}
	if err := json.Unmarshal(data, &fixtures); err != nil {
		t.Fatal(err)
	}
	models := []proto.ChatModelOption{
		{ID: "gpt-6.1-sol", Name: "GPT-6.1-Sol"},
		{ID: "gpt-6.2-sol", Name: "GPT-6.2-Sol"},
	}
	for _, f := range fixtures {
		t.Run(f.Name, func(t *testing.T) {
			capture, err := os.ReadFile(path.Join(dir, f.Name+".ansi"))
			if err != nil {
				t.Fatal(err)
			}
			rows := chatReadyRows(string(capture), f.Rows)
			if rows == nil {
				t.Fatal("fixture has wrong row count")
			}
			empty := f.CursorVisible && (codexAgent{}).EmptyChatComposer(rows, f.Cols, f.CursorX, f.CursorY)
			if empty != f.EmptyComposer {
				t.Errorf("emptyComposer = %v, want %v", empty, f.EmptyComposer)
			}
			got := codexPaneModel(chatReadyPane{
				rows: rows, cols: f.Cols, cursorX: f.CursorX, cursorY: f.CursorY, cursorVisible: f.CursorVisible,
			}, models)
			if f.Status == nil {
				if got != nil {
					t.Errorf("current = %+v, want nil", got)
				}
			} else if got == nil || got.Name != f.Status.Name || got.Effort != f.Status.Effort || got.Speed != proto.ChatSpeedStandard || !got.ValidCodex() {
				t.Errorf("current = %+v, want %+v", got, f.Status)
			}
		})
	}
}

func TestCodexStatusModel(t *testing.T) {
	models := []proto.ChatModelOption{{ID: "gpt-5.5", Name: "GPT 5.5"}, {ID: "bad id", Name: "Invalid"}}
	wantHigh := &proto.ChatModelSelection{ID: "gpt-5.5", Name: "GPT 5.5", Effort: "high", Speed: proto.ChatSpeedStandard}
	for _, tc := range []struct {
		name  string
		below []string
		want  *proto.ChatModelSelection
	}{
		{"match ID", []string{"gpt-5.5 high · /project"}, wantHigh},
		{"exact match", []string{"gpt 5.5 high · /project"}, nil},
		{"unknown model", []string{"Other high · /project"}, nil},
		{"unknown effort", []string{"GPT 5.5 unknown · /project"}, nil},
		{"no separator with spaces in name", []string{"GPT 5.5 high"}, wantHigh},
		{"skip blank rows", []string{"", " \t", "  GPT 5.5 high · /project · Title  "}, wantHigh},
		{"stop at first nonblank", []string{"", "stats", "GPT 5.5 high"}, nil},
		{"only three rows", []string{"", "", "", "GPT 5.5 high"}, nil},
		{"no effort", []string{"gpt-5.5 · /project"}, nil},
		{"invalid selection", []string{"Invalid high"}, nil},
		{"cursor at bottom", nil, nil},
	} {
		t.Run(tc.name, func(t *testing.T) {
			rows := append([]string{"history", "composer"}, tc.below...)
			if got := codexStatusModel(rows, 1, models); !reflect.DeepEqual(got, tc.want) {
				t.Errorf("current = %+v, want %+v", got, tc.want)
			}
		})
	}
}

func TestCodexStatusModelSpeed(t *testing.T) {
	models := []proto.ChatModelOption{
		{ID: "gpt-6.1-sol", Name: "GPT-6.1-Sol", Tiers: []string{"priority"}},
		{ID: "gpt-6.2-sol", Name: "GPT-6.2-Sol", Tiers: []string{"priority", "ultrafast"}},
	}
	for _, tc := range []struct {
		line, id, speed string
	}{
		{"GPT-6.2-Sol high · /home/u/proj", "gpt-6.2-sol", "standard"},
		{"GPT-6.2-Sol high fast · /home/u/proj · hello there", "gpt-6.2-sol", "priority"},
		{"GPT-6.2-Sol high ultrafast · /home/u/proj", "gpt-6.2-sol", "ultrafast"},
		{"GPT-6.2-Sol high flex · /home/u/proj · hello there", "gpt-6.2-sol", ""},
		{"GPT-6.1-Sol high fast · /home/u/proj · hello there", "gpt-6.1-sol", "priority"},
	} {
		got := codexStatusModel([]string{"composer", "", tc.line}, 0, models)
		if got == nil || got.ID != tc.id || got.Effort != "high" || got.Speed != tc.speed {
			t.Errorf("%q: current = %+v, want %s high %q", tc.line, got, tc.id, tc.speed)
		}
	}
}
