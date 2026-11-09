package view

import (
	"strconv"
	"time"

	"github.com/egoist/mygo/i18n"
	"github.com/egoist/mygo/ui"

	"phroura/internal/ui/icons"
	"phroura/internal/ui/theme"
)

// text builds a line of text in style and col.
func text(c *ui.Context, s string, style theme.TextStyle, col ui.Color) ui.Element {
	return ui.Text(c, s).SingleLine().FontSize(style.Size).FontWeight(style.Weight).TextColor(col)
}

// para builds text in style and col that wraps.
func para(c *ui.Context, s string, style theme.TextStyle, col ui.Color) ui.Element {
	return ui.Text(c, s).FontSize(style.Size).FontWeight(style.Weight).TextColor(col)
}

// mono builds a line of text in the monospace font, in style and col,
// with tabular figures and without ligatures: code, paths and addresses
// read as they were typed, as the terminal shows them by default (§4).
// It keeps its cells where the text around it is tracked, as the Chat's is.
func mono(c *ui.Context, t *theme.Tokens, s string, style theme.TextStyle, col ui.Color) ui.Element {
	return text(c, s, style, col).Font(t.Font.Mono).FontFeatures(monoFeatures(t)...).LetterSpacing(0)
}

// noLigatures turns ligatures off in an element's FontFeatures, which
// takes "calt=0", not the terminal plugin's "-calt" (§4).
var noLigatures = []string{"calt=0", "liga=0"}

// monoFeatures are mono text's font features.
func monoFeatures(t *theme.Tokens) []string {
	tab := t.Type.Tabular
	return append(tab[:len(tab):len(tab)], noLigatures...)
}

// icon builds icon n size DIPs large in col.
func icon(c *ui.Context, n icons.Name, size float32, col ui.Color) ui.Element {
	return ui.Box(c).Shrink(0).TextColor(col).Children(func() { icons.Icon(c, n, size) })
}

// dot builds a round dot d DIPs across.
func dot(c *ui.Context, d float32, col ui.Color) ui.Element {
	return ui.Box(c).Size(d, d).Shrink(0).Radius(d / 2).Background(col)
}

// ringDot builds a hollow dot d DIPs across, as an expired request's.
func ringDot(c *ui.Context, d float32, col ui.Color) ui.Element {
	return ui.Box(c).Size(d, d).Shrink(0).Radius(d/2).Border(1.5, col)
}

// rule builds a vertical line 1 DIP wide and h high between items of a bar.
func rule(c *ui.Context, t *theme.Tokens, h float32) {
	ui.Box(c).Size(1, h).Shrink(0).Background(t.Color.Border)
}

// grow builds a box that takes the room left in a row or a column.
func grow(c *ui.Context) {
	ui.Box(c).Grow(1).Shrink(1).MinWidth(0)
}

// chip builds a small chip of style (§9.7) and fills it with fn.
func chip(c *ui.Context, t *theme.Tokens, st theme.ChipStyle, fn func()) ui.Element {
	ch := t.Chip
	e := ui.Row(c).Height(ch.Height).Shrink(0).Padding(0, theme.Space(2)).Gap(theme.Space(1)).
		AlignItems(ui.Center).Radius(ch.Radius).Background(st.Background).TextColor(st.Text)
	if st.Border != ui.Transparent {
		e = e.Border(1, st.Border)
	}
	return e.Children(fn)
}

// chipText builds a chip of style showing s.
func chipText(c *ui.Context, t *theme.Tokens, st theme.ChipStyle, s string) ui.Element {
	return chip(c, t, st, func() { text(c, s, t.Type.Caption, st.Text) })
}

// clock writes the time of day of tm, in the locale's way.
func clock(locale string, tm time.Time) string {
	return i18n.FormatDate(locale, tm, i18n.DateOptions{Skeleton: "jm"})
}

// day writes the date of tm, month and day, in the locale's way.
func day(locale string, tm time.Time) string {
	return i18n.FormatDate(locale, tm, i18n.DateOptions{Skeleton: "MMMd"})
}

// dayClock writes the date and the time of day of tm together, in the
// locale's order and with its separator.
func dayClock(locale string, tm time.Time) string {
	return i18n.FormatDate(locale, tm, i18n.DateOptions{Skeleton: "MMMdjm"})
}

// countdown writes d as minutes and seconds, "9:52", never below 0:00.
func countdown(d time.Duration) string {
	s := max(int(d.Round(time.Second)/time.Second), 0)
	sec := strconv.Itoa(s % 60)
	if len(sec) < 2 {
		sec = "0" + sec
	}
	return strconv.Itoa(s/60) + ":" + sec
}

// Size writes n bytes as the window does, for the platform's own dialogs.
func Size(locale string, n int64) string { return size(locale, n) }

// size writes n bytes as people read sizes: "48.2 MB", "1.2 KB".
func size(locale string, n int64) string {
	units := []string{"B", "KB", "MB", "GB"}
	v, u := float64(n), 0
	for v >= 1000 && u < len(units)-1 {
		v /= 1000
		u++
	}
	o := i18n.NumberOptions{MaxFractionDigits: 1}
	if u == 0 || v >= 100 {
		o = i18n.NumberOptions{Integer: true}
	}
	return i18n.FormatNumber(locale, v, o) + " " + units[u]
}
