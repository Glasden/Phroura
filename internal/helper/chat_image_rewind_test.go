package helper

import (
	"context"
	"os"
	"path"
	"testing"

	"phroura/internal/proto"
)

// A tool image on a line a later /rewind took back reads as not_found; before
// the rewind it reads (protocol §6.17, ADR-0106).
func TestAgyChatImageRewound(t *testing.T) {
	root := t.TempDir()
	record := agyTranscript(root, agyTestID)
	media := path.Join(path.Dir(record), "media")
	writeTestFile(t, path.Join(media, "picture.png"), "\x89PNG\r\n\x1a\npicture")
	result := chatImageJSON(t, map[string]any{
		"step_index": 3, "type": "GENERIC", "status": "DONE",
		"media": []any{map[string]any{"mime_type": "image/png", "uri": "file://" + path.Join(media, "picture.png")}},
	})
	again := chatImageJSON(t, map[string]any{"step_index": 2, "source": "USER_EXPLICIT", "type": "USER_INPUT", "content": "again"})
	for _, tc := range []struct {
		name  string
		lines [][]byte
		code  int
	}{
		{name: "before the rewind", lines: [][]byte{result}},
		{name: "after the rewind", lines: [][]byte{result, again}, code: proto.CodeNotFound},
	} {
		t.Run(tc.name, func(t *testing.T) {
			var data []byte
			for _, line := range tc.lines {
				data = append(append(data, line...), '\n')
			}
			s, subscription := imageTestState(t, agyAgent{}, data)
			subscription.path = record
			s.cli = &cli{env: Env{Getuid: os.Getuid}}
			_, err := s.chatImage(context.Background(), proto.ChatImageParams{SubscriptionID: "cs_image", ToolID: "s3"})
			if tc.code != 0 {
				requireCode(t, err, tc.code)
				return
			}
			if err != nil {
				t.Fatal(err)
			}
		})
	}
}
