package theme

import "github.com/egoist/mygo/ui"

// SeriesCount is how many categorical colors theme.Series has; a chart's
// further series fold into "other", drawn in Stats.Ink3 (DESIGN §5.6).
const SeriesCount = 6

// Series are the categorical colors of the usage page's charts (ADR-0111,
// DESIGN §5.6): blue, magenta, green, violet, gold, teal, in this order, so
// that neighbours stay apart for red- and green-weak eyes. They tell which
// one a series is (a model, a project, an origin), never a state or an
// amount, and never stand in for text. No red or orange: kiln red is close.
type Series [SeriesCount]ui.Color

func series(dark bool) Series {
	if dark {
		return Series{raw.SeriesBlue349, raw.SeriesMagenta350, raw.SeriesGreen350, raw.SeriesViolet354, raw.SeriesGold334, raw.SeriesTeal344}
	}
	return Series{raw.SeriesBlue449, raw.SeriesMagenta440, raw.SeriesGreen449, raw.SeriesViolet470, raw.SeriesGold399, raw.SeriesTeal399}
}
