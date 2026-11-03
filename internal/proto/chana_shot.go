package proto

import (
	"net/url"
	"strings"
)

// MethodPreviewScreenshot captures a preview to a PNG on the server (§5.5).
const MethodPreviewScreenshot = "preview.screenshot"

// Limits of preview.screenshot.
const (
	MaxScreenshotDelayMs     = 10000
	DefaultScreenshotDelayMs = 500
)

// PreviewScreenshotParams are the params of preview.screenshot: PreviewID,
// URL or neither, for the session's latest preview.
type PreviewScreenshotParams struct {
	PreviewID string `json:"previewId,omitempty"`
	URL       string `json:"url,omitempty"`
	DelayMs   *int   `json:"delayMs,omitempty"` // DefaultScreenshotDelayMs when nil
	Out       string `json:"out,omitempty"`
	Wait      int    `json:"wait"`
}

// Delay returns DelayMs, DefaultScreenshotDelayMs when unset.
func (p PreviewScreenshotParams) Delay() int {
	if p.DelayMs == nil {
		return DefaultScreenshotDelayMs
	}
	return *p.DelayMs
}

// Validate checks the params; a URL is checked as preview.open checks it
// again when it opens the page.
func (p PreviewScreenshotParams) Validate() *Error {
	switch {
	case p.PreviewID != "" && p.URL != "":
		return Errorf(CodeInvalidParams, "give previewId or url, not both")
	case p.PreviewID != "" && !ValidPreviewID(p.PreviewID):
		return Errorf(CodeInvalidParams, "previewId is not a preview ID")
	case p.Delay() < 0 || p.Delay() > MaxScreenshotDelayMs:
		return Errorf(CodeInvalidParams, "delayMs must be 0-%d", MaxScreenshotDelayMs)
	case p.Out != "" && (!validAbsolutePath(p.Out) || !strings.HasSuffix(strings.ToLower(p.Out), ".png") || strings.HasSuffix(p.Out, "/.png")):
		return Errorf(CodeInvalidParams, "out must be an absolute path ending in .png")
	case p.Wait < 0 || p.Wait > MaxWait:
		return Errorf(CodeInvalidParams, "wait must be 0-%d", MaxWait)
	}
	if p.URL != "" {
		u, err := url.Parse(p.URL)
		if err != nil || (u.Scheme != "http" && u.Scheme != "https") || u.Hostname() == "" {
			return Errorf(CodeInvalidParams, "url must be an http or https URL")
		}
	}
	return nil
}

// PreviewScreenshotResult is the result of preview.screenshot.
type PreviewScreenshotResult struct {
	Path   string  `json:"path"`
	Width  int     `json:"width"`  // device pixels
	Height int     `json:"height"` // device pixels
	Scale  float64 `json:"scale"`
	URL    string  `json:"url"` // the page's URL when captured
}
