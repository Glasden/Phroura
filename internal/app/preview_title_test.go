package app

import (
	"context"
	"errors"
	"strings"
	"testing"
	"unicode/utf8"

	"phroura/internal/chana"
	"phroura/internal/ui/view"
)

// titleOf returns the title of the tab id in the shown session's pane.
func titleOf(t *testing.T, h *harness, id string) string {
	t.Helper()
	for _, tb := range h.a.m.Right.Tabs {
		if tb.ID == id {
			return tb.Title
		}
	}
	t.Fatalf("no tab %s in %+v", id, h.a.m.Right.Tabs)
	return ""
}

// TestPreviewPageTitle checks the order of a preview's title (DESIGN
// §9.11.1): the agent's, the page's, then where it points; and that the page
// naming itself moves nothing else (AGENTS.md invariant 4).
func TestPreviewPageTitle(t *testing.T) {
	h := newHarness(t)
	h.a.m.Shown = "ph-app-1"
	raw := "http://localhost:39101/"
	id := openPreview(t, h, "pv", raw)
	if got := titleOf(t, h, id); got != "localhost:39101" {
		t.Fatalf("before the page names itself: %q", got)
	}
	page := h.p.pages[0]

	chosen, acts := h.a.m.Right.Chosen, len(h.a.m.Activity)
	page.title("Admin")
	if got := titleOf(t, h, id); got != "Admin" {
		t.Fatalf("the page's title: %q", got)
	}
	page.title("Admin · users")
	if got := titleOf(t, h, id); got != "Admin · users" {
		t.Fatalf("the page's new title: %q", got)
	}
	if h.a.m.Right.Chosen != chosen || len(h.a.m.Activity) != acts {
		t.Fatalf("the title moved something: chosen %d, activity %d", h.a.m.Right.Chosen, len(h.a.m.Activity))
	}

	// The agent's title wins, as long as it gives one.
	open := func(title string) {
		t.Helper()
		done := request(h, context.Background(), chana.Preview{ID: "pv", URL: raw, AgentURL: raw, Title: title})
		if r := result(t, h, done); r.err != nil {
			t.Fatal(r.err)
		}
	}
	open("given")
	if got := titleOf(t, h, id); got != "given" {
		t.Fatalf("the agent's title: %q", got)
	}
	page.title("Admin again")
	if got := titleOf(t, h, id); got != "given" {
		t.Fatalf("the page replaced the agent's title: %q", got)
	}
	open("")
	if got := titleOf(t, h, id); got != "Admin again" {
		t.Fatalf("the agent gave no title, the page's: %q", got)
	}
}

// TestPreviewMadeUpTitle checks that a title the web view made up from the
// URL does not show: it names the tunnel's local port, and the query may
// carry a token (DESIGN §3.2 rule 6). The tab goes back to where it points.
func TestPreviewMadeUpTitle(t *testing.T) {
	h := newHarness(t)
	h.a.m.Shown = "ph-app-1"
	id := openPreview(t, h, "pv", "http://localhost:39101/")
	page := h.p.pages[0]
	page.url = "http://127.0.0.1:51234/?token=secret"
	page.title("Admin")
	for _, made := range []string{"127.0.0.1:51234/?token=secret", "http://127.0.0.1:51234/?token=secret", "127.0.0.1", "about:blank"} {
		page.title("Admin")
		page.title(made)
		if got := titleOf(t, h, id); got != "localhost:39101" {
			t.Errorf("%q shows as %q", made, got)
		}
	}
}

// TestPreviewFailedTitle checks that a page that failed to load keeps no
// title, whatever the web view's error page calls itself, until it loads.
func TestPreviewFailedTitle(t *testing.T) {
	h := newHarness(t)
	h.a.m.Shown = "ph-app-1"
	id := openPreview(t, h, "pv", "http://localhost:39101/")
	page := h.p.pages[0]
	page.title("Admin")

	done := request(h, context.Background(), chana.Preview{ID: "pv", URL: "http://localhost:39101/", AgentURL: "http://localhost:39101/", Reload: true})
	until(t, h.frame, func() bool { return len(page.urls) == 2 })
	page.load(page.url, errors.New("connection refused"))
	if r := result(t, h, done); errorReason(r.err) != "load_failed" {
		t.Fatalf("failure %+v", r)
	}
	if got := titleOf(t, h, id); got != "localhost:39101" {
		t.Fatalf("after the failure: %q", got)
	}
	page.title("This site can't be reached")
	if got := titleOf(t, h, id); got != "localhost:39101" {
		t.Fatalf("the error page's title shows: %q", got)
	}

	done = request(h, context.Background(), chana.Preview{ID: "pv", URL: "http://localhost:39101/", AgentURL: "http://localhost:39101/", Reload: true})
	until(t, h.frame, func() bool { return len(page.urls) == 3 })
	page.load("", nil)
	if r := result(t, h, done); r.err != nil {
		t.Fatal(r.err)
	}
	page.title("Admin")
	if got := titleOf(t, h, id); got != "Admin" {
		t.Fatalf("loaded again: %q", got)
	}
}

// TestPreviewTitleLateAndElsewhere checks a title for a closed tab, and the
// Unassigned tab's list following its page's.
func TestPreviewTitleLateAndElsewhere(t *testing.T) {
	h := newHarness(t)
	h.a.m.Shown = "ph-app-1"
	h.frame()
	done := unownedPreview(h, context.Background(), chana.Preview{ID: "pv", URL: "http://localhost:39101/", AgentURL: "http://localhost:39101/"})
	until(t, h.frame, func() bool { return h.a.previewIDs["pv"] != "" })
	id := h.a.previewIDs["pv"]
	page := h.p.pages[0]
	page.load("", nil)
	if r := result(t, h, done); r.err != nil {
		t.Fatal(r.err)
	}
	if u := h.a.m.Unowned; len(u) != 1 || u[0].Title != "localhost:39101" {
		t.Fatalf("unowned %+v", u)
	}
	page.title("Admin")
	if u := h.a.m.Unowned; len(u) != 1 || u[0].Title != "Admin" {
		t.Fatalf("unowned %+v", u)
	}

	tab := h.a.previewTab(id)
	h.a.do(view.Action{Kind: view.DoCloseTab, Tab: id})
	h.frame()
	// Closed: its page is destroyed and is not asked for its URL.
	page.title("late")
	if u := h.a.m.Unowned; len(u) != 0 || tab.pageTitle != "Admin" {
		t.Fatalf("unowned %+v, title %q", u, tab.pageTitle)
	}
}

// TestPageTitleOf checks the cleaning of what a page wrote (DESIGN §3.2
// rule 7), and what counts as only naming the page.
func TestPageTitleOf(t *testing.T) {
	const page = "http://127.0.0.1:51234/app?token=secret"
	for _, tc := range []struct{ raw, want string }{
		{"Admin", "Admin"},
		{"  Admin\n\tusers ", "Admin users"},
		{"a\u202eb", "ab"},
		{"HTTP://127.0.0.1:51234/", ""},
		{"https://elsewhere.example/", ""},
		{"127.0.0.1:51234/app?token=secret", ""},
		{"about:blank", ""},
		{"   ", ""},
	} {
		if got := pageTitleOf(tc.raw, page); got != tc.want {
			t.Errorf("pageTitleOf(%q) = %q, want %q", tc.raw, got, tc.want)
		}
	}
	long := pageTitleOf(strings.Repeat("字", 500), page)
	if n := utf8.RuneCountInString(long); n > maxPageTitle {
		t.Errorf("%d runes kept", n)
	}
	if got := pageTitleOf("localhost", "::not a url"); got != "localhost" {
		t.Errorf("for a URL that does not parse: %q", got)
	}
}
