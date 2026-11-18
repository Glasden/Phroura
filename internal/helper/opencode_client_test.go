package helper

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"testing"

	"phroura/internal/proto"
)

func TestOpenCodeClientEndpoints(t *testing.T) {
	const sessionID = "ses_test"
	const password = "test-password"
	const nextCursor = "next+page:1="
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		username, supplied, ok := r.BasicAuth()
		if !ok || username != "opencode" || supplied != password {
			t.Error("expected OpenCode basic authentication")
			w.WriteHeader(http.StatusUnauthorized)
			return
		}
		w.Header().Set("Content-Type", "application/json")
		switch r.Method + " " + r.URL.Path {
		case "GET /api/info":
			fmt.Fprint(w, `{"version":"2.3.0","pid":4321}`)
		case "GET /api/session/" + sessionID:
			fmt.Fprint(w, `{"data":{"id":"ses_test","title":"Example","location":{"directory":"/home/u/project"},"model":{"providerID":"mock","id":"test","variant":"default"}}}`)
		case "POST /api/session/" + sessionID + "/model":
			var body struct{ Model map[string]string }
			if json.NewDecoder(r.Body).Decode(&body) != nil || len(body.Model) != 2 || body.Model["id"] != "test" || body.Model["providerID"] != "mock" {
				t.Error("expected a structured model reference with the default variant omitted")
			}
			w.WriteHeader(http.StatusNoContent)
		case "GET /api/session/active":
			fmt.Fprint(w, `{"data":{"ses_test":{"type":"running"}}}`)
		case "GET /api/session/" + sessionID + "/message":
			query := r.URL.Query()
			if query.Get("limit") != "2" {
				t.Errorf("page size = %q, want 2", query.Get("limit"))
			}
			if query.Get("cursor") == "" {
				if query.Get("order") != "desc" {
					t.Errorf("initial order = %q, want desc", query.Get("order"))
				}
				fmt.Fprint(w, `{"data":[{"id":"msg_answer","type":"assistant","time":{"created":1000},"content":[{"type":"reasoning","text":"Think"},{"type":"tool","id":"call_1","name":"shell","state":{"status":"completed","input":{"command":"pwd"},"content":[{"type":"text","text":"/home/u/project"}]}},{"type":"text","text":"Answer"}]},{"id":"msg_new_format","type":{"unexpected":"row"}},{"id":"msg_prompt","type":"user","text":"Question","time":{"created":900}}],"cursor":{"next":"next+page:1="}}`)
				return
			}
			if query.Get("cursor") != nextCursor || query.Has("order") {
				t.Errorf("continuation query = %v", query)
			}
			fmt.Fprint(w, `{"data":[{"id":"msg_earlier","type":"user","text":"Earlier"}],"cursor":{"next":null}}`)
		case "POST /api/session/" + sessionID + "/prompt":
			var input struct {
				ID       string `json:"id"`
				Text     string `json:"text"`
				Delivery string `json:"delivery"`
			}
			if json.NewDecoder(r.Body).Decode(&input) != nil || !strings.HasPrefix(input.ID, "msg_") ||
				input.Text != "A prompt\n第二行" || input.Delivery != "queue" {
				t.Error("expected a queued OpenCode prompt with a message ID")
				w.WriteHeader(http.StatusBadRequest)
				return
			}
			fmt.Fprintf(w, `{"data":{"id":%q,"sessionID":%q}}`, input.ID, sessionID)
		case "POST /api/session/" + sessionID + "/interrupt":
			if r.URL.Query().Get("resume") != "false" {
				t.Error("interrupt should leave queued prompts parked")
			}
			fmt.Fprint(w, `{"interrupted":true}`)
		default:
			t.Errorf("unexpected OpenCode request: %s %s", r.Method, r.URL)
			w.WriteHeader(http.StatusNotFound)
		}
	}))
	defer server.Close()

	ctx := t.Context()
	client, err := newOpenCodeClient(server.URL, password)
	if err != nil {
		t.Fatal(err)
	}
	info, err := client.info(ctx)
	if err != nil || info.Version != "2.3.0" || info.PID != 4321 {
		t.Fatalf("info = %+v, %v", info, err)
	}
	session, err := client.session(ctx, sessionID)
	if err != nil || session.ID != sessionID || session.Location.Directory != "/home/u/project" {
		t.Fatalf("session = %+v, %v", session, err)
	}
	if !session.Model.matches(&proto.ChatModelSelection{ID: "mock/test"}) ||
		session.Model.matches(&proto.ChatModelSelection{ID: "mock/test", Effort: "review-deep"}) {
		t.Fatal("OpenCode's stored default variant must match the TUI's empty selection")
	}
	if err := client.switchModel(ctx, sessionID, openCodeModelRef{ProviderID: "mock", ID: "test"}); err != nil {
		t.Fatal(err)
	}
	page, err := client.messages(ctx, sessionID, "", 2)
	if err != nil || page.NextCursor != nextCursor || len(page.Messages) != 2 ||
		page.Messages[0].ID != "msg_answer" || page.Messages[1].Text != "Question" {
		t.Fatalf("page = %+v, %v", page, err)
	}
	parts := page.Messages[0].Content
	if len(parts) != 3 || parts[0].Type != "reasoning" || parts[1].Name != "shell" ||
		len(parts[1].State.Content) != 1 || parts[1].State.Content[0].Text != "/home/u/project" || parts[2].Text != "Answer" {
		t.Fatalf("content = %+v", parts)
	}
	page, err = client.messages(ctx, sessionID, page.NextCursor, 2)
	if err != nil || page.NextCursor != "" || len(page.Messages) != 1 || page.Messages[0].Text != "Earlier" {
		t.Fatalf("older page = %+v, %v", page, err)
	}
	if err := client.prompt(ctx, sessionID, "A prompt\n第二行"); err != nil {
		t.Fatal(err)
	}
	active, err := client.active(ctx, sessionID)
	if err != nil || !active {
		t.Fatalf("active = %v, %v", active, err)
	}
	active, err = client.active(ctx, "ses_other")
	if err != nil || active {
		t.Fatalf("unlisted session active = %v, %v", active, err)
	}
	interrupted, err := client.interrupt(ctx, sessionID)
	if err != nil || !interrupted {
		t.Fatalf("interrupted = %v, %v", interrupted, err)
	}
}

func TestOpenCodeClientEvents(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/api/event" || r.Header.Get("Accept") != "text/event-stream" ||
			!slices.Contains(r.URL.Query()["types"], "session.text.delta") {
			t.Error("expected a filtered OpenCode SSE request")
		}
		w.Header().Set("Content-Type", "text/event-stream; charset=utf-8")
		fmt.Fprint(w, "data: {\"type\":\"server.connected\",\"id\":\"evt_ready\",\"data\":{}}\r\n\r\n")
		fmt.Fprint(w, ": heartbeat\n\n")
		fmt.Fprint(w, `data: {"type":"session.text.delta",
data: "data":{"sessionID":"ses_test","assistantMessageID":"msg_reply","ordinal":2,"delta":"第二段"}}

data: {"type":"session.instructions.updated","data":{"sessionID":"ses_test","delta":{"added":["AGENTS.md"]}}}

data: {"type":"session.text.ended","durable":{"seq":12},"data":{"sessionID":"ses_test","assistantMessageID":"msg_reply","ordinal":2,"text":"完整第二段"}}

`)
	}))
	defer server.Close()
	client, err := newOpenCodeClient(server.URL, "")
	if err != nil {
		t.Fatal(err)
	}
	var events []openCodeEvent
	err = client.events(t.Context(), func(event openCodeEvent) error {
		events = append(events, event)
		return nil
	})
	if !errors.Is(err, io.EOF) || len(events) != 3 || events[0].Type != "server.connected" ||
		events[1].Data.Ordinal != 2 || events[1].Data.Delta != "第二段" ||
		events[2].Data.Text != "完整第二段" || events[2].Durable.Sequence != 12 {
		t.Fatalf("events = %+v, %v", events, err)
	}
	stop := errors.New("stop consuming")
	if err := client.events(t.Context(), func(openCodeEvent) error { return stop }); !errors.Is(err, stop) {
		t.Fatalf("callback error = %v", err)
	}
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	if err := client.events(ctx, func(openCodeEvent) error { return nil }); !errors.Is(err, context.Canceled) {
		t.Fatalf("cancellation error = %v", err)
	}
}

func TestOpenCodeClientRestrictsCredentialDestination(t *testing.T) {
	for _, endpoint := range []string{
		"http://198.51.100.1:4096", "http://0.0.0.0:4096", "http://localhost.example.com:4096",
		"http://127.0.0.1", "http://127.0.0.1:0", "http://[::1]:65536",
		"http://user:password@127.0.0.1:4096", "http://127.0.0.1:4096/a",
		"http://127.0.0.1:4096/%2f", "http://127.0.0.1:4096?", "http://127.0.0.1:4096#",
	} {
		if _, err := newOpenCodeClient(endpoint, ""); err == nil {
			t.Errorf("accepted unsafe endpoint %q", endpoint)
		}
	}
	for _, endpoint := range []string{"http://localhost:4096", "http://127.0.0.1:4096/", "http://[::1]:4096"} {
		if _, err := newOpenCodeClient(endpoint, ""); err != nil {
			t.Errorf("rejected loopback endpoint %q: %v", endpoint, err)
		}
	}

	destination := httptest.NewServer(http.HandlerFunc(func(http.ResponseWriter, *http.Request) {
		t.Error("client followed OpenCode redirect")
	}))
	defer destination.Close()
	const sentinel = "test-secret-value"
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Location", destination.URL)
		w.WriteHeader(http.StatusTemporaryRedirect)
		fmt.Fprint(w, sentinel)
	}))
	defer server.Close()
	client, err := newOpenCodeClient(server.URL, sentinel)
	if err != nil {
		t.Fatal(err)
	}
	_, err = client.info(t.Context())
	var status *openCodeHTTPError
	if !errors.As(err, &status) || status.StatusCode != http.StatusTemporaryRedirect || strings.Contains(err.Error(), sentinel) {
		t.Fatalf("redirect error = %v", err)
	}
}
