package view

import (
	"github.com/egoist/mygo/ui"

	"phroura/internal/textsafe"
	"phroura/internal/ui/icons"
	"phroura/internal/ui/locales"
	"phroura/internal/ui/theme"
	"phroura/internal/ui/widget"
)

// connDialogs are the connection's dialogs (§9.10): why it failed, with
// the unknown host key to trust in it (ADR-0012), and the private key's
// passphrase. Both are the user's: the connection is.
type connDialogs struct {
	details bool
	// pass mirrors Host.Passphrase != nil, for the dialog to close on Esc.
	pass bool
}

// connDialogsView builds the connection's dialogs. The details open from
// the status bar, or by themselves as the first connection meets an
// unknown host key; the passphrase dialog shows while the app asks.
func connDialogsView(c *ui.Context, t *theme.Tokens, m *Model) {
	d := &m.conn
	detail := m.Host.Detail
	if detail == nil || m.Host.State != ConnDisconnected {
		d.details = false
	} else if detail.Key != nil && detail.Key.Ask && (!m.behind || d.details) {
		// Another server's question waits till the user shows it, or
		// opens its details from its section (ADR-0088): no dialog comes
		// up over what they are doing. Asked once either way.
		detail.Key.Ask = false
		d.details = true
	}
	widget.Dialog(c, &d.details, detailTitle(locales.In(c.Locale()), m), func() ui.Element {
		if detail == nil {
			return ui.Element{}
		}
		return detailBody(c, t, m, detail)
	})

	p := m.Host.Passphrase
	if m.behind {
		// Its section says it waits; showing the server asks (§9.13).
		return
	}
	d.pass = p != nil
	tx := locales.In(c.Locale())
	widget.Dialog(c, &d.pass, tx.PassphraseTitle(), func() ui.Element {
		if p == nil {
			return ui.Element{}
		}
		return passphraseBody(c, t, m, p)
	})
	if p != nil && !d.pass {
		// Esc or the backdrop: no passphrase.
		m.do(Action{Kind: DoPassphraseCancel})
	}
}

// detailTitle is the details dialog's title: the host key's question, or
// the status bar's sentence.
func detailTitle(tx locales.Messages, m *Model) string {
	alias := textsafe.Line(m.Host.Alias, 64)
	if d := m.Host.Detail; d != nil && d.Key != nil {
		if d.Key.Changed {
			return tx.HostKeyChangedTitle(alias)
		}
		return tx.HostKeyTrustTitle(alias)
	}
	return problemText(tx, m.Host.Problem, alias)
}

// detailBody is the details dialog's content. It returns the element to
// focus: Cancel or Close, never the trust button, lest Enter trust a key
// nobody looked at.
func detailBody(c *ui.Context, t *theme.Tokens, m *Model, d *ConnDetail) ui.Element {
	tx := locales.In(c.Locale())
	k := d.Key
	switch {
	case k != nil && k.Changed:
		widget.DialogText(c, tx.HostKeyChangedBody())
	case k != nil:
		widget.DialogText(c, tx.HostKeyTrustBody())
	}
	if k != nil {
		// What the user compares, character by character, with what the
		// administrator reads out: whole, never elided, on a well of its own.
		ui.Column(c).Gap(theme.Space(1)).Radius(t.Radius.Md).Background(t.Color.Raised).Border(1, t.Color.Border).
			Padding(theme.Space(2.5), theme.Space(3)).Children(func() {
			ui.Row(c).Gap(theme.Space(2)).AlignItems(ui.Center).Children(func() {
				icon(c, icons.KeyRound, t.Icon.Small, t.Color.TextMuted)
				text(c, tx.HostKeyFingerprint(), t.Type.Caption, t.Color.TextMuted)
				grow(c)
				mono(c, t, textsafe.Line(k.KeyType, 48), t.Type.Caption, t.Color.TextMuted).Shrink(1).MinWidth(0)
			})
			para(c, textsafe.Line(k.Fingerprint, 96), t.Type.Small, t.Color.Text).Font(t.Font.Mono).
				FontFeatures(monoFeatures(t)...).FontWeight(theme.Medium).Selectable()
		})
	}
	ui.Column(c).Gap(theme.Space(1.5)).Children(func() {
		if k == nil {
			kv(c, t, tx.ConnDetailHost(), textsafe.Line(d.Target, 96), true)
			if d.Address != "" {
				kv(c, t, tx.ConnDetailAddress(), textsafe.Line(d.Address, 96), true)
			}
			if !d.At.IsZero() {
				kv(c, t, tx.ConnDetailTime(), dayClock(c.Locale(), d.At), false)
			}
			return
		}
		if k.Jump != "" {
			kv(c, t, tx.HostKeyJump(), textsafe.Line(k.Jump, 96), true)
		}
		kv(c, t, tx.HostKeyName(), textsafe.Line(k.Host, 96), true)
		switch {
		case k.Changed && k.File != "":
			kv(c, t, tx.HostKeyKnownAt(), tx.HostKeyKnownLine(localPath(k.File, kvPath-6), k.Line), true)
		case !k.Changed && k.File != "":
			kv(c, t, tx.HostKeyFile(), localPath(k.File, kvPath), true)
		}
	})
	if k != nil && !k.Changed {
		switch {
		case k.Strict:
			notice(c, t, icons.TriangleAlert, t.Color.Warning, tx.HostKeyStrict())
		case k.File == "":
			notice(c, t, icons.TriangleAlert, t.Color.Warning, tx.HostKeyNoFile())
		case k.TrustFailed:
			notice(c, t, icons.CircleX, t.Color.Danger, tx.HostKeyTrustFailed(localPath(k.File, 56)))
		}
	}
	if d.Message != "" && (k == nil || k.Changed) {
		// The SSH layer's own words, in English: to search for, or to
		// paste to someone who can help. The server may speak in them.
		ui.Column(c).Gap(theme.Space(1)).Children(func() {
			text(c, tx.ConnDetailTechnical(), t.Type.Caption, t.Color.TextMuted)
			ui.Box(c).Radius(t.Radius.Md).Background(t.Color.Raised).Border(1, t.Color.Border).
				Padding(theme.Space(2), theme.Space(2.5)).Children(func() {
				para(c, textsafe.Block(d.Message, 2000), t.Type.Caption, t.Color.TextSecondary).
					Font(t.Font.Mono).FontFeatures(monoFeatures(t)...).Selectable()
			})
		})
	}
	var first, trust ui.Element
	widget.DialogActions(c, func() {
		if k.Trustable() {
			first = widget.Button(c, widget.Secondary, tx.DialogCancel())
			label := tx.HostKeyTrust()
			if k.Trusting {
				label = tx.HostKeyTrusting()
			}
			trust = widget.Button(c, widget.Primary, label, widget.Disabled(k.Trusting))
			return
		}
		first = widget.Button(c, widget.Secondary, tx.ConnDetailClose())
	})
	if first.Clicked() {
		m.conn.details = false
	}
	if trust.Valid() && trust.Clicked() && !k.Trusting {
		m.do(Action{Kind: DoTrustHostKey})
	}
	return first
}

// kvPath is how many characters of a local path a kv value shows: the
// column holds about 40 monospace ones, and a longer path would lose its
// end, the file name, to the row's truncation.
const kvPath = 36

// kv is a labelled value of a connection dialog, the values lined up in a
// column: monospace for what the user may type or compare elsewhere.
func kv(c *ui.Context, t *theme.Tokens, label, value string, monoFont bool) {
	ui.Row(c).Gap(theme.Space(3)).AlignItems(ui.Center).Children(func() {
		text(c, label, t.Type.Small, t.Color.TextMuted).MinWidth(theme.Space(18)).Shrink(0)
		if monoFont {
			mono(c, t, value, t.Type.Small, t.Color.TextSecondary).Shrink(1).MinWidth(0).Selectable()
		} else {
			text(c, value, t.Type.Small, t.Color.TextSecondary).Shrink(1).MinWidth(0)
		}
	})
}

// passphraseBody is the passphrase dialog's content: which key, for which
// server, and the masked field, which it returns to focus.
func passphraseBody(c *ui.Context, t *theme.Tokens, m *Model, p *PassphrasePrompt) ui.Element {
	tx := locales.In(c.Locale())
	widget.DialogText(c, tx.PassphraseBody())
	ui.Column(c).Gap(theme.Space(1.5)).Children(func() {
		kv(c, t, tx.PassphraseKey(), localPath(p.File, kvPath), true)
		kv(c, t, tx.ConnDetailHost(), textsafe.Line(p.Target, 96), true)
	})
	var in ui.Element
	ui.Column(c).Gap(theme.Space(1.5)).Children(func() {
		ui.Row(c).Height(t.Height.Field).Radius(t.Radius.Md).Background(t.Color.Raised).Border(1, t.Color.Border).
			Padding(0, theme.Space(2.5)).AlignItems(ui.Center).Children(func() {
			in = ui.TextInputBase(c, &p.Value).Grow(1).Shrink(1).MinWidth(0).Font(t.Font.Mono).
				FontSize(t.Type.Body.Size).TextColor(t.Color.Text).Label(tx.PassphraseLabel()).Password()
		})
		if p.Retry && !p.Checking {
			hint(c, t, tx.PassphraseWrong())
		}
	})
	var cancel, ok ui.Element
	widget.DialogActions(c, func() {
		cancel = widget.Button(c, widget.Secondary, tx.DialogCancel())
		label := tx.PassphraseUnlock()
		if p.Checking {
			label = tx.PassphraseChecking()
		}
		ok = widget.Button(c, widget.Primary, label, widget.Disabled(p.Value == "" || p.Checking))
	})
	switch {
	case cancel.Clicked():
		m.do(Action{Kind: DoPassphraseCancel})
	case p.Value != "" && !p.Checking && (ok.Clicked() || in.Submitted()):
		m.do(Action{Kind: DoPassphrase})
	}
	return in
}
