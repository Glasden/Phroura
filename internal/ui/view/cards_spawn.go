package view

import (
	"strings"
	"unicode/utf8"

	"github.com/egoist/mygo/ui"

	"phroura/internal/proto"
	"phroura/internal/textsafe"
	"phroura/internal/ui/icons"
	"phroura/internal/ui/locales"
	"phroura/internal/ui/theme"
	"phroura/internal/ui/widget"
)

type spawnPromptKey struct{}

type spawnSystemKey struct{}

// spawnPrompt is a task as its card shows it, like a copy card's text (§9.5),
// worked out once: it may be 120 KiB and it does not change.
type spawnPrompt struct {
	collapsed, open     string
	cut                 bool
	count, rest, hidden int
}

func spawnPromptOf(prompt string) spawnPrompt {
	p := spawnPrompt{count: utf8.RuneCountInString(prompt)}
	shown := prompt
	if p.count > CopyPreviewRunes {
		shown = string([]rune(prompt)[:CopyPreviewRunes])
		p.rest = p.count - CopyPreviewRunes
	}
	// Invisible characters anywhere in it, past what the card shows too.
	_, hidden := textsafe.Pasted(prompt)
	p.hidden = len(hidden)
	p.open = copyPreview(shown)
	p.collapsed, p.cut = copyCollapse(p.open)
	if p.rest > 0 {
		p.open += "…"
	}
	return p
}

// spawnSystemOf is a system prompt as its card shows it. It comes from this
// computer's settings and it is what runs, so that open it is whole; its size is
// bounded where it is compiled (ADR-0018).
func spawnSystemOf(system string) spawnPrompt {
	p := spawnPrompt{count: utf8.RuneCountInString(system), open: copyPreview(system)}
	p.collapsed, p.cut = copyCollapse(p.open)
	return p
}

// spawnBody is agent.spawn's list on its card (§9.3, protocol §5.5): what
// each child would run and where, for the user to agree to. The buttons
// are the confirmation's own.
func spawnBody(c *ui.Context, t *theme.Tokens, q *Confirm, a arm) {
	tx := locales.In(c.Locale())
	// A batch of eight, each with its command and task, must leave the buttons
	// on the screen, and a floating card has no other scroll. So the list is
	// what the drawer's height leaves it, as a tall window shows more of it.
	_, wh := c.Size()
	room := (wh-t.Layout.TitleBar-t.Layout.StatusBar)*t.Drawer.ExpandedFraction - t.Card.ListChrome
	ui.Scroll(c.Key("spawn-rows")).MaxHeight(max(room, t.Card.ListMin)).Shrink(0).Children(func() {
		ui.Column(c).Gap(theme.Space(1.5)).Children(func() {
			for i := range q.Spawn {
				spawnChild(c.Key(i), t, &q.Spawn[i], a)
			}
		})
	})
	para(c, tx.CardSpawnNote(), t.Type.Small, t.Color.TextSecondary)
}

// spawnChild is one child: who it is, then its command and folder, whole,
// and its task, which comes from the agent and so shows as untrusted text.
func spawnChild(c *ui.Context, t *theme.Tokens, row *SpawnRow, a arm) {
	tx := locales.In(c.Locale())
	box := ui.Column(c).Radius(t.Radius.Md).Background(t.Card.Params).Padding(theme.Space(1.75), theme.Space(2.5)).Gap(theme.Space(1))
	prompt := ui.Local(box, spawnPromptKey{}, func() spawnPrompt { return spawnPromptOf(row.Prompt) })
	box.Children(func() {
		info := AgentInfoOf(row.Kind)
		ui.Row(c).Gap(theme.Space(1.5)).AlignItems(ui.Center).Padding(0, 0, theme.Space(.5), 0).Children(func() {
			icon(c, info.Icon, t.Icon.Small, t.Color.TextSecondary)
			mono(c, t, textsafe.Line(row.Name, 32), t.Type.Small, t.Color.Text).FontWeight(theme.Semibold).Shrink(0)
			if row.Round > 1 {
				text(c, tx.DelegationRound(row.Round), t.Type.Caption, t.Color.TextSecondary).FontWeight(theme.Medium).Shrink(0)
			}
			detail := info.Name + " · " + textsafe.Line(row.Preset, 32)
			if row.Mode != row.Preset {
				detail += " · " + textsafe.Line(row.Mode, 8)
			}
			text(c, detail, t.Type.Caption, t.Color.TextMuted).Shrink(1).MinWidth(0)
		})
		// A continuation closes its last round's session first (ADR-0027): the
		// user agrees to that too.
		if row.Replaces != "" {
			spawnParam(c, t, tx.CardSpawnReplaces(), func() {
				mono(c, t, textsafe.Line(row.Replaces, 64), t.Type.Small, t.Color.TextSecondary).MinWidth(0)
			})
		}
		spawnParam(c, t, tx.CardSpawnCommand(), func() {
			// Whole: what the user agrees to. A preset's is bounded where it is
			// compiled (ADR-0018).
			monoBlock(c, t, textsafe.Block(row.Command, proto.MaxSpawnLineBytes), t.Color.Text)
		})
		if row.System != "" {
			spawnParam(c, t, tx.CardSpawnSystem(), func() { spawnSystem(c, t, row, a) })
		}
		spawnParam(c, t, tx.CardSpawnDir(), func() {
			ui.Column(c).Gap(theme.Space(.5)).MinWidth(0).Children(func() {
				mono(c, t, textsafe.MiddlePath(row.CWD, 48), t.Type.Small, t.Color.TextSecondary).MinWidth(0)
				// Why the card asks, where it asks for the folder (ADR-0066).
				if row.Outside {
					text(c, tx.CardSpawnOutside(), t.Type.Caption, t.Color.TextMuted).MinWidth(0)
				}
			})
		})
		if row.Worktree != "" && row.Worktree != row.CWD {
			spawnParam(c, t, tx.CardSpawnWorktree(), func() {
				mono(c, t, textsafe.MiddlePath(row.Worktree, 48), t.Type.Small, t.Color.TextSecondary).MinWidth(0)
			})
		}
		if row.Resume != "" {
			spawnParam(c, t, tx.CardSpawnResume(), func() {
				mono(c, t, textsafe.Line(row.Resume, 64), t.Type.Small, t.Color.TextSecondary).MinWidth(0)
			})
		}
		// A delegation's contract, which the task may not show: the scope sits at the end
		// of a task that can be longer than the card shows, the checks are not in it
		// (ADR-0077).
		if row.Round > 0 {
			spawnParam(c, t, tx.CardSpawnWrites(), func() {
				if len(row.Writes) == 0 {
					text(c, tx.CardSpawnReadOnly(), t.Type.Small, t.Color.TextSecondary).MinWidth(0)
					return
				}
				lines := make([]string, len(row.Writes))
				for i, w := range row.Writes {
					lines[i] = spawnContractLine(w)
				}
				monoBlock(c, t, strings.Join(lines, "\n"), t.Color.TextSecondary)
			})
			if len(row.Checks) > 0 {
				spawnParam(c, t, tx.CardSpawnChecks(), func() {
					lines := make([]string, len(row.Checks))
					for i, check := range row.Checks {
						lines[i] = spawnContractLine(check)
					}
					monoBlock(c, t, strings.Join(lines, "\n"), t.Color.Text)
				})
			}
		}
		spawnParam(c, t, tx.CardSpawnPrompt(), func() { spawnTask(c, t, row, prompt, a) })
		if row.RecentInput && row.Replaces != "" {
			notice(c, t, icons.TriangleAlert, t.Color.Warning, tx.CardSpawnRecentInput(textsafe.Line(row.Replaces, 64)))
		}
		if len(row.Others) > 0 {
			notice(c, t, icons.TriangleAlert, t.Color.Warning, tx.CardSpawnOthers(textsafe.Line(strings.Join(row.Others, ", "), 120)))
		}
		if prompt.hidden > 0 {
			notice(c, t, icons.TriangleAlert, t.Color.Warning, tx.CardCopyHidden(prompt.hidden))
		}
	})
}

// spawnAllowLabel is the button allowing places for good (ADR-0066): a
// repository, a folder, or several.
func spawnAllowLabel(tx locales.Messages, places []SpawnPlace) string {
	switch {
	case len(places) > 1:
		return tx.CardSpawnAllowMany()
	case places[0].Repo != "":
		return tx.CardSpawnAllowRepo()
	}
	return tx.CardSpawnAllowDir()
}

// spawnPlaceText is one place that button keeps: a repository with its
// worktrees, by its main working tree, or a folder alone.
func spawnPlaceText(tx locales.Messages, p SpawnPlace) string {
	where := textsafe.MiddlePath(p.Path(), 48)
	if p.Repo != "" {
		return tx.CardSpawnPlaceRepo(where)
	}
	return tx.CardSpawnPlaceDir(where)
}

// spawnSystem shows a preset's system prompt, which comes from this computer's
// settings and not from the agent: where it is from and how long, then its first
// lines, the whole of it on request.
func spawnSystem(c *ui.Context, t *theme.Tokens, row *SpawnRow, a arm) {
	tx := locales.In(c.Locale())
	box := ui.Column(c).Gap(theme.Space(.5)).AlignItems(ui.Start)
	p := ui.Local(box, spawnSystemKey{}, func() spawnPrompt { return spawnSystemOf(row.System) })
	box.Children(func() {
		shown := p.collapsed
		if row.SystemOpen {
			shown = p.open
		}
		monoBlock(c, t, shown, t.Color.TextSecondary)
		ui.Row(c).Gap(theme.Space(2)).AlignItems(ui.Center).Children(func() {
			text(c, tx.CardSpawnSystemFrom(p.count), t.Type.Caption, t.Color.TextMuted).MinWidth(0)
			if !p.cut {
				return
			}
			label := tx.CardWhyMore()
			if row.SystemOpen {
				label = tx.CardWhyLess()
			}
			if widget.Button(c, widget.Ghost, label, widget.Compact(), a.opt()).Clicked() {
				row.SystemOpen = !row.SystemOpen
			}
		})
	})
}

// spawnParam is param with a label column as wide as this card's longest
// label, so that a child's values line up in each language.
func spawnParam(c *ui.Context, t *theme.Tokens, label string, value func()) {
	ui.Row(c).Gap(theme.Space(2)).AlignItems(ui.Start).Children(func() {
		text(c, label, t.Type.Small, t.Color.TextMuted).MinWidth(theme.Space(15)).Shrink(0)
		ui.Box(c).Grow(1).Shrink(1).MinWidth(0).Children(value)
	})
}

// spawnTask shows a task as a copy card shows its text: lines kept, wrapped
// so that nothing hides past a line's end, its invisible characters shown.
func spawnTask(c *ui.Context, t *theme.Tokens, row *SpawnRow, p *spawnPrompt, a arm) {
	tx := locales.In(c.Locale())
	ui.Column(c).Gap(theme.Space(.5)).AlignItems(ui.Start).Children(func() {
		shown := p.collapsed
		if row.Open {
			shown = p.open
		}
		monoBlock(c, t, shown, t.Color.TextSecondary)
		ui.Row(c).Gap(theme.Space(2)).AlignItems(ui.Center).Children(func() {
			text(c, tx.CardCopyChars(p.count), t.Type.Caption, t.Color.TextMuted).MinWidth(0)
			if row.Open && p.rest > 0 {
				text(c, tx.CardSpawnPromptRest(p.rest), t.Type.Caption, t.Color.TextMuted).MinWidth(0)
			}
			if !p.cut && p.rest == 0 {
				return
			}
			label := tx.CardWhyMore()
			if row.Open {
				label = tx.CardWhyLess()
			}
			if widget.Button(c, widget.Ghost, label, widget.Compact(), a.opt()).Clicked() {
				row.Open = !row.Open
			}
		})
	})
}

// monoBlock is wrapped text in the monospace font: a command or a task, whose
// end must not hide past the line's.
func monoBlock(c *ui.Context, t *theme.Tokens, s string, col ui.Color) ui.Element {
	return para(c, s, t.Type.Small, col).Font(t.Font.Mono).FontFeatures(monoFeatures(t)...)
}

// spawnContractLine is a writes pattern or a check as the card shows it, whole:
// every space kept, as the command runs with them, an invisible character as its
// code point, a line break or tab as a space.
func spawnContractLine(s string) string {
	shown, _ := textsafe.Pasted(strings.NewReplacer("\r\n", " ", "\n", " ", "\r", " ", "\t", " ").Replace(s))
	return shown
}
