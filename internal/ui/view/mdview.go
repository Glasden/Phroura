package view

import (
	"net/url"
	"path"
	"strings"

	"github.com/egoist/mygo/ui"
	"github.com/egoist/mygo/ui/markdown"

	"phroura/internal/textsafe/urltext"
	"phroura/internal/ui/icons"
	"phroura/internal/ui/locales"
	"phroura/internal/ui/theme"
	"phroura/internal/ui/widget"
)

// mdBlock says why a text shows only as its source (ADR-0107 §2).
type mdBlock int

const (
	mdOK      mdBlock = iota
	mdTooLong         // past chatMarkdownMost: Markdown builds every block each frame
	mdHides           // a character reference would turn into what textsafe takes out
)

// mdBlocked is why s cannot show as Markdown, mdOK when it can.
func mdBlocked(s string) mdBlock {
	switch {
	case len(s) > chatMarkdownMost:
		return mdTooLong
	case chatHidesInMarkdown(s):
		return mdHides
	}
	return mdOK
}

// mdWhy words why a text shows only as its source, "" for mdOK.
func mdWhy(tx locales.Messages, b mdBlock) string {
	switch b {
	case mdTooLong:
		return tx.MdTooLong()
	case mdHides:
		return tx.MdHides()
	}
	return ""
}

// mdText is what a place that can show a text as Markdown keeps of it (ADR-0107):
// the user's choice of the source, the options of its view, and why the text it
// last looked at cannot show as Markdown, looked at again only as it changes.
type mdText struct {
	// md is made as the text first shows: a pointer, for what holds an mdText to
	// copy (markdown.Options holds a sync.Map).
	md *markdown.Options
	// Source is the user's choice of the source over the preview.
	Source bool
	// seg is the segment mdSwitch shows chosen, at one address from frame to
	// frame for its indicator to slide.
	seg     int
	checked string
	looked  bool
	block   mdBlock
}

// opts is the options of the text's view, made as it first shows.
func (d *mdText) opts() *markdown.Options {
	if d.md == nil {
		d.md = &markdown.Options{}
	}
	return d.md
}

// blocked is why s cannot show as Markdown, worked out once for each text.
func (d *mdText) blocked(s string) mdBlock {
	if !d.looked || d.checked != s {
		d.checked, d.looked, d.block = s, true, mdBlocked(s)
	}
	return d.block
}

// mdSwitch builds the control choosing between the preview and the source of a
// text whose state is d (ADR-0107 §3): two icon segments, the preview one
// disabled with why while why says the text cannot show as Markdown.
func mdSwitch(c *ui.Context, d *mdText, why string) ui.Element {
	tx := locales.In(c.Locale())
	d.seg = 0
	if d.Source || why != "" {
		d.seg = 1
	}
	segs := []widget.IconSegment{
		{Icon: icons.Eye, Label: tx.MdPreview(), Why: why},
		{Icon: icons.CodeXml, Label: tx.MdSource()},
	}
	track := widget.IconSegmented(c, &d.seg, segs).Label(tx.MdView())
	if track.Changed() && (why == "" || d.seg == 1) {
		d.Source = d.seg == 1
	}
	return track
}

// mdFlip builds a button turning a text whose state is d between its preview and
// its source (ADR-0107 §3), where a message's buttons are: it names what a click
// shows, and is disabled with why while why says the text cannot show as Markdown.
func mdFlip(c *ui.Context, d *mdText, why string, o ...widget.Opt) ui.Element {
	tx := locales.In(c.Locale())
	glyph, label := icons.CodeXml, tx.MdShowSource()
	if d.Source || why != "" {
		glyph, label = icons.Eye, tx.MdShowPreview()
	}
	if why != "" {
		label = why
		o = append(o, widget.Disabled(true))
	}
	b := widget.IconButton(c, glyph, label, o...)
	if why == "" && b.Clicked() {
		d.Source = !d.Source
	}
	return b
}

// mdSource builds a text as it was written, the Markdown's marks and all, in the
// code font: what its copy button takes.
func mdSource(c *ui.Context, t *theme.Tokens, s string, col ui.Color) ui.Element {
	return monoBlock(c, t, s, col).Selectable()
}

// mdView builds s as Markdown in theme k, links going to link; or, for src, as its
// source in col.
func mdView(c *ui.Context, t *theme.Tokens, d *mdText, s string, src bool, k *markdown.Theme, col ui.Color, link func(string)) {
	if src {
		mdSource(c, t, s, col)
		return
	}
	o := d.opts()
	o.Theme, o.OnLink = k, link
	markdown.View(c, s, o)
}

// mdIsFile says whether a file named name is Markdown (ADR-0107 §1).
func mdIsFile(name string) bool {
	switch strings.ToLower(path.Ext(name)) {
	case ".md", ".markdown", ".mdx":
		return true
	}
	return false
}

// mdLinkKind is where a link of a file's Markdown goes (ADR-0107 §2).
type mdLinkKind int

const (
	mdLinkNone   mdLinkKind = iota // nowhere: another scheme, or not a link this reads
	mdLinkAnchor                   // a heading of the same text
	mdLinkWeb                      // a web address, which the system's browser opens
	mdLinkPath                     // a file or a folder of the server's
)

// mdFileLink is where a link in the Markdown of the server's file at file goes,
// and what to: the heading's anchor, the address, or the server's path, a
// relative one from the file's folder.
func mdFileLink(file, link string) (mdLinkKind, string) {
	link = strings.TrimSpace(link)
	switch {
	case link == "":
		return mdLinkNone, ""
	case strings.HasPrefix(link, "#"):
		return mdLinkAnchor, link[1:]
	}
	if i := strings.IndexByte(link, ':'); i > 0 && !strings.ContainsAny(link[:i], "/?#") {
		// A scheme: only the web's open, and only what the parser takes.
		scheme := strings.ToLower(link[:i])
		if scheme != "http" && scheme != "https" {
			return mdLinkNone, ""
		}
		if _, err := urltext.Parse(link); err != nil {
			return mdLinkNone, ""
		}
		return mdLinkWeb, link
	}
	if strings.HasPrefix(link, "//") {
		return mdLinkNone, ""
	}
	p, _, _ := strings.Cut(link, "#")
	p, _, _ = strings.Cut(p, "?")
	if q, err := url.PathUnescape(p); err == nil {
		p = q
	}
	if p == "" || strings.ContainsFunc(p, func(r rune) bool { return r < 0x20 || r == 0x7f }) {
		return mdLinkNone, ""
	}
	if !path.IsAbs(p) {
		p = path.Join(path.Dir(file), p)
	}
	return mdLinkPath, path.Clean(p)
}
