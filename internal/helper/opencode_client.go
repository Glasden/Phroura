package helper

import (
	"bufio"
	"bytes"
	"context"
	"crypto/rand"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"mime"
	"net"
	"net/http"
	"net/netip"
	"net/url"
	"strconv"
	"strings"
	"time"

	"phroura/internal/proto"
)

const (
	openCodeResponseLimit = 16 << 20
	openCodeEventLimit    = 16 << 20
	openCodeTimeout       = 8 * time.Second
	openCodeEventIdle     = 45 * time.Second // The server sends comments every 15 seconds.
)

// OpenCode's credentials stay on the SSH host. The transport has no proxy,
// and the client never follows redirects, including ones to another local port.
var openCodeHTTPClient = &http.Client{
	Transport: &http.Transport{
		DialContext:           (&net.Dialer{Timeout: 3 * time.Second}).DialContext,
		TLSHandshakeTimeout:   3 * time.Second,
		ResponseHeaderTimeout: 5 * time.Second,
		MaxIdleConns:          8,
		MaxIdleConnsPerHost:   2,
		IdleConnTimeout:       30 * time.Second,
	},
	CheckRedirect: func(*http.Request, []*http.Request) error {
		return http.ErrUseLastResponse
	},
}

type openCodeClient struct {
	baseURL  string
	password string
}

func newOpenCodeClient(serverURL, password string) (*openCodeClient, error) {
	parsed, err := url.Parse(serverURL)
	// Do not include input in errors. A malformed URL can contain credentials.
	if err != nil || (parsed.Scheme != "http" && parsed.Scheme != "https") ||
		parsed.User != nil || parsed.Opaque != "" || parsed.ForceQuery ||
		parsed.RawQuery != "" || strings.Contains(serverURL, "#") ||
		(parsed.EscapedPath() != "" && parsed.EscapedPath() != "/") {
		return nil, errors.New("invalid OpenCode server URL")
	}
	port, err := strconv.ParseUint(parsed.Port(), 10, 16)
	if err != nil || port == 0 {
		return nil, errors.New("invalid OpenCode server port")
	}
	host := parsed.Hostname()
	if strings.EqualFold(host, "localhost") {
		host = "127.0.0.1"
	}
	ip, err := netip.ParseAddr(host)
	if err != nil || ip.Zone() != "" || !ip.IsLoopback() {
		return nil, errors.New("OpenCode server must use a loopback address")
	}
	return &openCodeClient{
		baseURL:  parsed.Scheme + "://" + net.JoinHostPort(ip.String(), strconv.FormatUint(port, 10)),
		password: password,
	}, nil
}

type openCodeHTTPError struct {
	StatusCode int
}

func (e *openCodeHTTPError) Error() string {
	return fmt.Sprintf("OpenCode returned HTTP %d", e.StatusCode)
}

type openCodeInfo struct {
	Version string `json:"version"`
	PID     int    `json:"pid"`
}

type openCodeSession struct {
	ID        string           `json:"id"`
	Model     openCodeModelRef `json:"model"`
	Title     string           `json:"title"`
	ProjectID string           `json:"projectID"`
	Location  struct {
		Directory string `json:"directory"`
	} `json:"location"`
}

type openCodeMessage struct {
	ID      string `json:"id"`
	Type    string `json:"type"`
	Text    string `json:"text"`
	Outcome string `json:"outcome"`
	Time    struct {
		Created   int64 `json:"created"`
		Completed int64 `json:"completed"`
	} `json:"time"`
	Content []openCodeContent `json:"content"`
}

type openCodeContent struct {
	Type  string `json:"type"`
	Text  string `json:"text"`
	ID    string `json:"id"`
	Name  string `json:"name"`
	State struct {
		Status  string                `json:"status"`
		Input   json.RawMessage       `json:"input"`
		Content []openCodeToolContent `json:"content"`
		Error   struct {
			Message string `json:"message"`
		} `json:"error"`
	} `json:"state"`
}

type openCodeMessagePage struct {
	Messages   []openCodeMessage
	NextCursor string
}

type openCodeToolContent struct {
	Type string `json:"type"`
	Text string `json:"text"`
}

type openCodeEvent struct {
	Type    string `json:"type"`
	ID      string `json:"id"`
	Created int64  `json:"created"`
	Durable struct {
		Sequence int64 `json:"seq"`
	} `json:"durable"`
	Data struct {
		SessionID          string `json:"sessionID"`
		AssistantMessageID string `json:"assistantMessageID"`
		Ordinal            int    `json:"ordinal"`
		Delta              string `json:"delta"`
		Text               string `json:"text"`
		Status             struct {
			Type string `json:"type"`
		} `json:"status"`
		Form struct {
			SessionID string `json:"sessionID"`
		} `json:"form"`
	} `json:"data"`
}

type openCodeEnvelope[T any] struct {
	Data T `json:"data"`
}

func (c *openCodeClient) request(ctx context.Context, method, route string, query url.Values, body io.Reader, accept string, status int) (*http.Response, error) {
	endpoint := c.baseURL + route
	if len(query) > 0 {
		endpoint += "?" + query.Encode()
	}
	req, err := http.NewRequestWithContext(ctx, method, endpoint, body)
	if err != nil {
		return nil, errors.New("invalid OpenCode request")
	}
	if c.password != "" {
		req.SetBasicAuth("opencode", c.password)
	}
	req.Header.Set("Accept", accept)
	if body != nil {
		req.Header.Set("Content-Type", "application/json")
	}
	resp, err := openCodeHTTPClient.Do(req)
	if err != nil {
		if ctx.Err() != nil {
			return nil, ctx.Err()
		}
		return nil, errors.New("OpenCode request failed")
	}
	if resp.StatusCode != status {
		resp.Body.Close()
		return nil, &openCodeHTTPError{StatusCode: resp.StatusCode}
	}
	return resp, nil
}

func (c *openCodeClient) requestJSON(ctx context.Context, method, route string, query url.Values, body []byte, result any) error {
	ctx, cancel := context.WithTimeout(ctx, openCodeTimeout)
	defer cancel()
	var reader io.Reader
	if body != nil {
		reader = bytes.NewReader(body)
	}
	resp, err := c.request(ctx, method, route, query, reader, "application/json", http.StatusOK)
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	raw, err := io.ReadAll(io.LimitReader(resp.Body, openCodeResponseLimit+1))
	if err != nil {
		if ctx.Err() != nil {
			return ctx.Err()
		}
		return errors.New("could not read OpenCode response")
	}
	if len(raw) > openCodeResponseLimit {
		return errors.New("OpenCode response exceeded size limit")
	}
	if err := json.Unmarshal(raw, result); err != nil {
		// Decode errors can quote a fragment of the untrusted response.
		return errors.New("invalid OpenCode response")
	}
	return nil
}

func openCodeSessionRoute(sessionID string) (string, error) {
	if !strings.HasPrefix(sessionID, "ses") || !proto.ValidAgentSessionID(sessionID) {
		return "", errors.New("invalid OpenCode session ID")
	}
	return "/api/session/" + sessionID, nil
}

func (c *openCodeClient) info(ctx context.Context) (openCodeInfo, error) {
	var result openCodeInfo
	err := c.requestJSON(ctx, http.MethodGet, "/api/info", nil, nil, &result)
	if err == nil && (result.Version == "" || result.PID <= 0) {
		err = errors.New("invalid OpenCode server info")
	}
	return result, err
}

func (c *openCodeClient) session(ctx context.Context, sessionID string) (openCodeSession, error) {
	var result openCodeEnvelope[openCodeSession]
	route, err := openCodeSessionRoute(sessionID)
	if err != nil {
		return result.Data, err
	}
	err = c.requestJSON(ctx, http.MethodGet, route, nil, nil, &result)
	if err == nil && result.Data.ID != sessionID {
		err = errors.New("invalid OpenCode session response")
	}
	return result.Data, err
}

func (c *openCodeClient) messages(ctx context.Context, sessionID, cursor string, limit int) (openCodeMessagePage, error) {
	var page openCodeMessagePage
	route, err := openCodeSessionRoute(sessionID)
	if err != nil {
		return page, err
	}
	query := url.Values{"limit": {strconv.Itoa(limit)}}
	if cursor != "" {
		query.Set("cursor", cursor)
	} else {
		query.Set("order", "desc")
	}
	var result struct {
		Data   []json.RawMessage `json:"data"`
		Cursor struct {
			Next string `json:"next"`
		} `json:"cursor"`
	}
	if err := c.requestJSON(ctx, http.MethodGet, route+"/message", query, nil, &result); err != nil {
		return page, err
	}
	if result.Data == nil {
		return page, errors.New("invalid OpenCode message page")
	}
	page.Messages = make([]openCodeMessage, 0, len(result.Data))
	for _, raw := range result.Data {
		var message openCodeMessage
		if json.Unmarshal(raw, &message) == nil && message.ID != "" && message.Type != "" {
			page.Messages = append(page.Messages, message)
		}
	}
	page.NextCursor = result.Cursor.Next
	return page, nil
}

func (c *openCodeClient) prompt(ctx context.Context, sessionID, text string) error {
	route, err := openCodeSessionRoute(sessionID)
	if err != nil {
		return err
	}
	payload := struct {
		ID       string `json:"id"`
		Text     string `json:"text"`
		Delivery string `json:"delivery"`
	}{
		ID:       "msg_" + rand.Text(),
		Text:     text,
		Delivery: "queue",
	}
	body, err := json.Marshal(payload)
	if err != nil {
		return err
	}
	var result openCodeEnvelope[struct {
		ID        string `json:"id"`
		SessionID string `json:"sessionID"`
	}]
	if err := c.requestJSON(ctx, http.MethodPost, route+"/prompt", nil, body, &result); err != nil {
		return err
	}
	if result.Data.ID != payload.ID || result.Data.SessionID != sessionID {
		return errors.New("invalid OpenCode prompt response")
	}
	return nil
}

func (c *openCodeClient) interrupt(ctx context.Context, sessionID string) (bool, error) {
	route, err := openCodeSessionRoute(sessionID)
	if err != nil {
		return false, err
	}
	var result struct {
		Interrupted *bool `json:"interrupted"`
	}
	if err := c.requestJSON(ctx, http.MethodPost, route+"/interrupt", url.Values{"resume": {"false"}}, nil, &result); err != nil {
		return false, err
	}
	if result.Interrupted == nil {
		return false, errors.New("invalid OpenCode interrupt response")
	}
	return *result.Interrupted, nil
}

func (c *openCodeClient) active(ctx context.Context, sessionID string) (bool, error) {
	var result openCodeEnvelope[map[string]struct {
		Type string `json:"type"`
	}]
	if err := c.requestJSON(ctx, http.MethodGet, "/api/session/active", nil, nil, &result); err != nil {
		return false, err
	}
	if result.Data == nil {
		return false, errors.New("invalid OpenCode session activity")
	}
	return result.Data[sessionID].Type == "running", nil
}

var openCodeEventTypes = []string{
	"session.created", "session.renamed", "session.moved", "session.deleted",
	"session.inbox.enqueued", "session.inbox.delivered", "session.inbox.cancelled", "session.inbox.delivery.changed",
	"session.execution.started", "session.execution.succeeded", "session.execution.failed", "session.execution.interrupted",
	"session.status", "session.idle",
	"session.step.started", "session.step.ended", "session.step.failed",
	"session.text.started", "session.text.delta", "session.text.ended",
	"session.reasoning.started", "session.reasoning.delta", "session.reasoning.ended",
	"session.tool.input.started", "session.tool.input.ended", "session.tool.called", "session.tool.success", "session.tool.failed",
	"session.shell.started", "session.shell.ended",
	"session.compaction.started", "session.compaction.ended", "session.compaction.failed",
	"session.revert.staged", "session.revert.cleared", "session.revert.committed",
	"permission.asked", "permission.replied",
	"form.created", "form.replied", "form.cancelled",
}

// events forwards the initial server.connected frame and subsequent live
// events synchronously. The caller reconnects and refreshes its snapshot on
// failure since OpenCode does not replay this feed.
func (c *openCodeClient) events(ctx context.Context, onEvent func(openCodeEvent) error) error {
	ctx, cancel := context.WithCancelCause(ctx)
	defer cancel(nil)

	resp, err := c.request(ctx, http.MethodGet, "/api/event", url.Values{"types": openCodeEventTypes}, nil, "text/event-stream", http.StatusOK)
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	contentType, _, err := mime.ParseMediaType(resp.Header.Get("Content-Type"))
	if err != nil || contentType != "text/event-stream" {
		return errors.New("invalid OpenCode event stream")
	}

	idle := time.AfterFunc(openCodeEventIdle, func() {
		cancel(errors.New("OpenCode event stream stalled"))
	})
	defer idle.Stop()
	scanner := bufio.NewScanner(resp.Body)
	scanner.Buffer(make([]byte, 32<<10), openCodeEventLimit+64)
	var data bytes.Buffer
	for scanner.Scan() {
		idle.Reset(openCodeEventIdle)
		line := scanner.Bytes()
		if len(line) == 0 {
			if data.Len() == 0 {
				continue
			}
			var event openCodeEvent
			if err := json.Unmarshal(data.Bytes(), &event); err != nil {
				var shape *json.UnmarshalTypeError
				if !errors.As(err, &shape) {
					return errors.New("invalid OpenCode event")
				}
				// OpenCode gives one field name different shapes in different
				// events (2.3's session.instructions.updated has an object delta).
				// An event this client can't read is skipped, not the whole feed.
				data.Reset()
				continue
			}
			if event.Type == "" {
				return errors.New("invalid OpenCode event")
			}
			data.Reset()
			if err := onEvent(event); err != nil {
				return err
			}
			continue
		}
		value, ok := bytes.CutPrefix(line, []byte("data:"))
		if !ok {
			continue // Includes keepalive comments.
		}
		value, _ = bytes.CutPrefix(value, []byte(" "))
		if data.Len()+len(value)+1 > openCodeEventLimit {
			return errors.New("OpenCode event exceeded size limit")
		}
		data.Write(value)
		data.WriteByte('\n')
	}
	if err := context.Cause(ctx); err != nil {
		return err
	}
	if scanner.Err() != nil || data.Len() != 0 {
		return errors.New("incomplete OpenCode event stream")
	}
	return io.EOF
}
