package helper

import (
	"bytes"
	"context"
	"encoding/json"
	"net"
	"os"
	"strings"
	"sync"
	"testing"
	"time"
	"unicode/utf8"

	"phroura/internal/proto"
)

func TestChatRecordLimitsAndPositions(t *testing.T) {
	// Escaping changes the encoded size independently of the UTF-8 byte cap.
	for _, text := range []string{strings.Repeat("<", 2<<20), strings.Repeat("界", 200000), strings.Repeat("\x00", 500000)} {
		f, err := os.CreateTemp(t.TempDir(), "chat")
		if err != nil {
			t.Fatal(err)
		}
		line, _ := json.Marshal(map[string]any{"type": "assistant", "message": map[string]any{"content": []any{map[string]any{"type": "text", "text": text}}}})
		if _, err := f.Write(append(line, '\n')); err != nil {
			t.Fatal(err)
		}
		rows, err := chatRecord(f, claudeAgent{}, 0, int64(len(line)+1))
		f.Close()
		if err != nil || len(rows) != 1 || !rows[0].Truncated || !utf8.ValidString(rows[0].Text) {
			t.Fatal("invalid truncated record", err)
		}
		b, _ := json.Marshal(rows[0])
		if len(b) > proto.MaxChatRowBytes || len(rows[0].Text) > proto.MaxChatTextBytes {
			t.Fatal("record exceeds limit")
		}
	}
	f, err := os.CreateTemp(t.TempDir(), "chat")
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	line := `{"type":"assistant","message":{"content":[{"type":"text","text":"one"},{"type":"text","text":"two"},{"type":"text","text":"three"}]}}` + "\n"
	if _, err := f.WriteString(line); err != nil {
		t.Fatal(err)
	}
	page, _, _, _, err := chatBackward(context.Background(), f, claudeAgent{}, int64(len(line)), 1)
	if err != nil || page.Start != 0 || len(page.Rows) != 3 {
		t.Fatal(page, err)
	}
	for i, r := range page.Rows {
		if r.Offset != 0 || r.Index != i {
			t.Fatal(r)
		}
	}
}

func TestChatReadWindows(t *testing.T) {
	f, err := os.CreateTemp(t.TempDir(), "chat")
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	// Exercise every boundary around the reverse and forward read window.
	content := "\n" + strings.Repeat("x", chatWindow-2) + "\n" + strings.Repeat("y", chatWindow+2) + "\npartial"
	if _, err := f.WriteString(content); err != nil {
		t.Fatal(err)
	}
	end, err := chatLastComplete(context.Background(), f, int64(len(content)))
	if err != nil || end != int64(len(content)-len("partial")) {
		t.Fatal(end, err)
	}
	forward := chatForward{f: f}
	reverse := chatReverse{f: f}
	cursor := int64(0)
	boundaries := []int64{1, chatWindow, 2*chatWindow + 3}
	for _, want := range boundaries {
		next, err := forward.next(context.Background(), cursor, int64(len(content)))
		if err != nil || next != want {
			t.Fatal(next, want, err)
		}
		previous, err := reverse.previous(context.Background(), next)
		if err != nil || previous != cursor {
			t.Fatal(previous, cursor, err)
		}
		cursor = next
	}
	if next, err := forward.next(context.Background(), cursor, int64(len(content))); err != nil || next != cursor {
		t.Fatal(next, err)
	}
}

// Close the pinned file at a deterministic parsing boundary to exercise I/O
// failures after scanning succeeds, without racing filesystem timing.
type chatCloseReader struct {
	claudeAgent
	file *os.File
}

func (r *chatCloseReader) ChatRecord(line []byte) ([]proto.ChatRow, *proto.ChatMeta, *proto.ChatModel) {
	rows, meta, model := r.claudeAgent.ChatRecord(line)
	r.file.Close()
	return rows, meta, model
}
func TestChatLoopReadErrorsEndSubscription(t *testing.T) {
	for _, tc := range []struct {
		name                                              string
		reset, writeOnly, closeOnParse, canceled, oneLine bool
		events                                            int
	}{
		{name: "reset scan", reset: true, writeOnly: true, events: 1},
		{name: "reset history", reset: true, closeOnParse: true, events: 1},
		{name: "forward scan", writeOnly: true, events: 1},
		{name: "forward record", closeOnParse: true, events: 1},
		{name: "after reset", reset: true, closeOnParse: true, oneLine: true, events: 2},
		{name: "canceled reset", reset: true, writeOnly: true, canceled: true},
		{name: "canceled forward", writeOnly: true, canceled: true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			name := t.TempDir() + "/chat.jsonl"
			line := `{"type":"user","message":{"content":"one"}}` + "\n"
			content := line
			if !tc.oneLine {
				content += line
			}
			if err := os.WriteFile(name, []byte(content), 0600); err != nil {
				t.Fatal(err)
			}
			flags := os.O_RDONLY
			if tc.writeOnly {
				flags = os.O_WRONLY
			}
			f, err := os.OpenFile(name, flags, 0)
			if err != nil {
				t.Fatal(err)
			}
			defer f.Close()
			initial, err := f.Stat()
			if err != nil {
				t.Fatal(err)
			}
			var reader chatReader = claudeAgent{}
			if tc.closeOnParse {
				reader = &chatCloseReader{file: f}
			}
			loopCtx, cancelLoop := context.WithCancel(context.Background())
			defer cancelLoop()
			if tc.canceled {
				cancelLoop()
			}
			p := proto.ChatSubscribeParams{SubscriptionID: "cs_error", Agent: "claude", Path: name}
			if !tc.reset {
				zero := int64(0)
				p.After = &zero
				p.File = "test-file"
			}
			events := make(chan proto.ChatRowsParams, 4)
			loopDone, finished := make(chan struct{}), make(chan struct{})
			var finishOnce sync.Once
			finish := func() { finishOnce.Do(func() { f.Close(); close(finished) }) }
			a, b := net.Pipe()
			server := proto.NewConn(a, proto.ConnOptions{Handler: func(_ context.Context, req *proto.Request) (any, error) {
				req.AfterReply(func() {
					go func() {
						defer close(loopDone)
						(&serveState{}).chatLoop(loopCtx, req, p, &chatSubscription{file: f, reader: reader}, initial, "test-file", finish)
					}()
				})
				return struct{}{}, nil
			}})
			client := proto.NewConn(b, proto.ConnOptions{OnNotify: func(method string, raw json.RawMessage) {
				if method != proto.NotifyChatRows {
					return
				}
				var event proto.ChatRowsParams
				if json.Unmarshal(raw, &event) == nil {
					events <- event
				}
			}})
			serverDone, clientDone := make(chan struct{}), make(chan struct{})
			go func() { defer close(serverDone); server.Run() }()
			go func() { defer close(clientDone); client.Run() }()
			defer func() {
				cancelLoop()
				client.Close()
				server.Close()
				for _, done := range []chan struct{}{loopDone, serverDone, clientDone} {
					select {
					case <-done:
					case <-time.After(time.Second):
						t.Error("chat error test did not stop")
					}
				}
			}()
			callCtx, cancelCall := context.WithTimeout(context.Background(), 3*time.Second)
			defer cancelCall()
			if err := client.Call(callCtx, proto.MethodChatSubscribe, p, nil); err != nil {
				t.Fatal(err)
			}
			select {
			case <-loopDone:
			case <-callCtx.Done():
				t.Fatal("chat worker did not end")
			}
			select {
			case <-finished:
			default:
				t.Fatal("chat file was not released")
			}
			var lastEnd int64
			for i := 0; i < tc.events; i++ {
				select {
				case event := <-events:
					if i < tc.events-1 {
						if !event.Reset || event.Ended {
							t.Fatal(event)
						}
						lastEnd = event.End
						continue
					}
					if !event.Ended || event.Start != lastEnd || event.End != lastEnd || event.Rows == nil || len(event.Rows) > 0 {
						t.Fatal(event)
					}
				case <-callCtx.Done():
					t.Fatal("missing ended event after I/O failure")
				}
			}
			select {
			case event := <-events:
				t.Fatalf("unexpected event: %+v", event)
			case <-time.After(100 * time.Millisecond):
			}
		})
	}
}

func TestChatIncompleteForwardKeepsScanPosition(t *testing.T) {
	f, err := os.CreateTemp(t.TempDir(), "chat")
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	content := strings.Repeat("x", 3*chatWindow+73)
	if _, err := f.WriteString(content); err != nil {
		t.Fatal(err)
	}
	scan := chatForward{f: f}
	ctx := context.Background()
	size := int64(len(content))
	if end, err := scan.next(ctx, 0, size); err != nil || end != 0 || !scan.pending || scan.scanned != size {
		t.Fatal(end, err, scan.scanned)
	}
	// Replacing f with a closed file proves the same-size call does no I/O.
	closed, err := os.Open(f.Name())
	if err != nil {
		t.Fatal(err)
	}
	closed.Close()
	scan.f = closed
	if end, err := scan.next(ctx, 0, size); err != nil || end != 0 || scan.scanned != size {
		t.Fatal("rescanned an unchanged incomplete line", err)
	}
	scan.f = f
	if _, err := f.WriteString("tail\n"); err != nil {
		t.Fatal(err)
	}
	if end, err := scan.next(ctx, 0, size+5); err != nil || end != size+5 || scan.pending {
		t.Fatal(end, err)
	}
}
func TestChatReverseCancellationAndBufferReuse(t *testing.T) {
	f, err := os.CreateTemp(t.TempDir(), "chat")
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	content := strings.Repeat("x", chatWindow*3) + "\n"
	if _, err := f.WriteString(content); err != nil {
		t.Fatal(err)
	}
	reverse := chatReverse{f: f}
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	if _, err := reverse.previous(ctx, int64(len(content))); err != context.Canceled {
		t.Fatal(err)
	}
	if end, err := reverse.previous(context.Background(), int64(len(content))); err != nil || end != 0 {
		t.Fatal(end, err)
	}
	first := &reverse.buf[:cap(reverse.buf)][0]
	if _, err := reverse.previous(context.Background(), int64(len(content))); err != nil {
		t.Fatal(err)
	}
	if first != &reverse.buf[:cap(reverse.buf)][0] {
		t.Fatal("reverse window was reallocated")
	}
}
func TestChatInvalidUTF8ToolInputIsBounded(t *testing.T) {
	// Exactly 30,000 invalid bytes and 200,000 ASCII letters; separators make
	// normalization expand each invalid sequence rather than just one run.
	bad := append(bytes.Repeat([]byte{0xff, 'a'}, 30000), bytes.Repeat([]byte{'a'}, 170000)...)
	raw := append(append([]byte(`["`), bad...), []byte(`"]`)...)
	row := limitChatRow(claudeChatTool(claudeChatBlock{Name: "Other", Input: raw}))
	if !utf8.ValidString(row.Text) || !row.Truncated || len(row.Text) > proto.MaxChatTextBytes {
		t.Fatal("invalid UTF-8 escaped past the text budget")
	}
	encoded, err := json.Marshal(row)
	if err != nil {
		t.Fatal(err)
	}
	var decoded proto.ChatRow
	if json.Unmarshal(encoded, &decoded) != nil || len(decoded.Text) > proto.MaxChatTextBytes {
		t.Fatal("decoded text exceeds the budget")
	}
}
