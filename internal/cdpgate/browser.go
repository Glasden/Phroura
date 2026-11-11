package cdpgate

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/url"
	"strings"
	"time"
)

// BrowserURL asks the DevTools HTTP endpoint on a loopback port for the
// browser's WebSocket URL.
func BrowserURL(ctx context.Context, port int) (string, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, fmt.Sprintf("http://127.0.0.1:%d/json/version", port), nil)
	if err != nil {
		return "", err
	}
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		return "", err
	}
	defer resp.Body.Close()
	var v struct {
		URL string `json:"webSocketDebuggerUrl"`
	}
	if err := json.NewDecoder(http.MaxBytesReader(nil, resp.Body, 64<<10)).Decode(&v); err != nil {
		return "", err
	}
	u, err := url.Parse(v.URL)
	if err != nil || u.Scheme != "ws" || u.Hostname() != "127.0.0.1" {
		return "", errors.New("cdpgate: the DevTools port gave no loopback WebSocket URL")
	}
	return v.URL, nil
}

// FindTarget waits until the browser at upstream has a page whose URL is
// marker and returns its target ID: how the terminal learns which target a
// web view it made is (S19), by loading a unique marker into it first.
func FindTarget(ctx context.Context, upstream, marker string) (string, error) {
	c, err := dialWS(upstream, callTimeout)
	if err != nil {
		return "", err
	}
	defer c.Close()
	stop := context.AfterFunc(ctx, func() { c.Close() })
	defer stop()
	var id int64
	for {
		id++
		b, _ := json.Marshal(&message{ID: &id, Method: "Target.getTargets", Params: json.RawMessage(`{}`)})
		if err := c.Write(b); err != nil {
			return "", ctxErr(ctx, err)
		}
		for {
			b, err := c.Read()
			if err != nil {
				return "", ctxErr(ctx, err)
			}
			var m message
			if json.Unmarshal(b, &m) != nil || m.ID == nil || *m.ID != id {
				continue
			}
			var v struct {
				TargetInfos []struct {
					TargetID string `json:"targetId"`
					Type     string `json:"type"`
					URL      string `json:"url"`
				} `json:"targetInfos"`
			}
			json.Unmarshal(m.Result, &v)
			for _, t := range v.TargetInfos {
				if t.Type == "page" && t.URL == marker {
					return t.TargetID, nil
				}
			}
			break
		}
		select {
		case <-ctx.Done():
			return "", ctx.Err()
		case <-time.After(50 * time.Millisecond):
		}
	}
}

func ctxErr(ctx context.Context, err error) error {
	if ctx.Err() != nil {
		return ctx.Err()
	}
	return err
}

// schemeAllowed reports whether a command's URL may go on to the
// terminal's address rules at all: http, https and the blank page
// (protocol §5.7). file:, data:, javascript:, edge: and the rest are
// refused by the gateway itself.
func schemeAllowed(raw string) bool {
	if raw == "about:blank" {
		return true
	}
	u, err := url.Parse(raw)
	if err != nil {
		return false
	}
	s := strings.ToLower(u.Scheme)
	return (s == "http" || s == "https") && u.Host != ""
}
