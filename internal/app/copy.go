package app

import (
	"encoding/json"
	"slices"
	"strings"
	"unicode/utf8"

	"phroura/internal/chana"
	"phroura/internal/proto"
	"phroura/internal/textsafe"
	"phroura/internal/ui/view"
)

// copySubject is the card of an agent's text offered for copying (DESIGN
// §9.5): its label, made safe by the channel, and the start of the text,
// which the card shows as untrusted text. The whole text stays in the
// request's parameters until the user clicks Copy.
func copySubject(r chana.PendingRequest) view.Request {
	var p proto.ClipboardWriteParams
	_ = json.Unmarshal(r.Params, &p)
	shown, count := p.Text, utf8.RuneCountInString(p.Text)
	if count > view.CopyPreviewRunes {
		shown = string([]rune(p.Text)[:view.CopyPreviewRunes])
	}
	// Invisible characters anywhere in it, past what the card shows too,
	// and the line breaks it ends with, as the card shows the text.
	pasted, hidden := textsafe.Pasted(p.Text)
	breaks := len(pasted) - len(strings.TrimRight(pasted, "\n"))
	return view.Request{Kind: view.ReqCopy, Copy: &view.Copy{Label: r.Target, Text: shown,
		Rest: count - utf8.RuneCountInString(shown), Count: count, Hidden: len(hidden), Breaks: breaks}}
}

func (a *App) pendingCopy(id string) *view.Copy {
	i := slices.IndexFunc(a.m.Pending, func(r view.Request) bool { return r.ID == id })
	if i < 0 {
		return nil
	}
	return a.m.Pending[i].Copy
}

// copyRequest puts the text of the copy card id on the clipboard, as the
// user clicked its Copy: nothing else writes it (protocol §5.5
// clipboard.write). A failed write keeps the card for another click.
// UI thread.
func (a *App) copyRequest(id string) {
	card := a.permissionCards[id]
	cp := a.pendingCopy(id)
	if card == nil || !a.live(card.connection) || cp == nil || cp.Copying {
		return
	}
	select {
	case <-card.request.Closed:
		return // it ended this frame; its card goes in the next post
	default:
	}
	var p proto.ClipboardWriteParams
	_ = json.Unmarshal(card.request.Params, &p)
	cp.Copying, cp.Failed = true, false
	c, r := card.connection, card.request
	label, count := cp.Label, cp.Count
	a.worker(func() {
		// Off the UI thread: another program may hold the clipboard a while.
		err := a.o.Platform.WriteClipboard(p.Text)
		a.o.Platform.Post(func() {
			card := a.permissionCards[id]
			cp := a.pendingCopy(id)
			live := card != nil && card.connection == c && a.live(c) && cp != nil
			if live {
				cp.Copying = false
			}
			if err != nil {
				// Never the platform's message: nothing of the text may
				// reach a log (AGENTS.md invariant 3).
				a.logf("clipboard: writing failed (%T)", err)
				if live {
					cp.Failed = true
				}
				return
			}
			// The clipboard holds the text whether or not the request is
			// still open to take the result: the toast says so either way.
			r.Submit(chana.ClipboardCopied{})
			a.copied(label, count)
		})
	})
}

// copied tells the user their click copied a text: its label and length,
// never the text, and no system notification, which Windows keeps in its
// notification center (DESIGN §9.6). UI thread.
func (a *App) copied(label string, count int) {
	if a.shutdown {
		return
	}
	n := view.Notice{Level: view.NoticeSuccess, Text: view.NoticeClipboard, Arg: label, Count: count}
	a.m.Notices = slices.DeleteFunc(a.m.Notices, func(q view.Notice) bool { return q.Text == n.Text })
	a.m.Notices = append(a.m.Notices, n)
}
