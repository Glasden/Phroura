package theme

import "github.com/egoist/mygo/ui"

// raw is the first layer of the tokens (docs/DESIGN.md §4.1): plain color
// values with no meaning. Only the semantic layer (colors.go) reads it.
//
// The number in a name is 1000 × (1 − OKLab lightness), rounded: it grows
// with darkness, orders a ramp, and tells close neighbors apart.
var raw = struct {
	// Warm grays, from white to near black.
	Gray0, Gray15, Gray18, Gray33, Gray40, Gray76, Gray87, Gray107, Gray193,
	Gray314, Gray398, Gray432, Gray530, Gray641, Gray688, Gray719, Gray732,
	Gray764, Gray786, Gray808, Gray859 ui.Color
	// Black casts the shadows of the dark mode.
	Black ui.Color
	// Umber tints the shadows and the scrim of the light mode.
	Umber678, Umber737 ui.Color

	// Kiln red, the accent.
	Kiln292, Kiln366, Kiln421, Kiln505 ui.Color

	// Status ramps.
	Red290, Red309, Red497       ui.Color
	Green232, Green268, Green526 ui.Color
	Yellow197, Yellow511         ui.Color
	Blue257, Blue512             ui.Color
	Magenta240, Magenta490       ui.Color
	Cyan233, Cyan491             ui.Color

	// The categorical colors of the usage page's charts, dark then light,
	// in the fixed order of theme.Series (ADR-0111, DESIGN §5.6).
	SeriesBlue349, SeriesMagenta350, SeriesGreen350, SeriesViolet354, SeriesGold334, SeriesTeal344 ui.Color
	SeriesBlue449, SeriesMagenta440, SeriesGreen449, SeriesViolet470, SeriesGold399, SeriesTeal399 ui.Color
}{
	Gray0:   ui.Hex("#FFFFFF"),
	Gray15:  ui.Hex("#FBFAF7"),
	Gray18:  ui.Hex("#FAF9F5"),
	Gray33:  ui.Hex("#F5F4EF"),
	Gray40:  ui.Hex("#F3F2EC"),
	Gray76:  ui.Hex("#E8E6DE"),
	Gray87:  ui.Hex("#E5E2D9"),
	Gray107: ui.Hex("#DEDCD1"),
	Gray193: ui.Hex("#C2C0B6"),
	Gray314: ui.Hex("#9C9A92"),
	Gray398: ui.Hex("#82817A"),
	Gray432: ui.Hex("#787770"),
	Gray530: ui.Hex("#5C5B56"),
	Gray641: ui.Hex("#3D3D3A"),
	Gray688: ui.Hex("#31312F"),
	Gray719: ui.Hex("#2A2926"),
	Gray732: ui.Hex("#262624"),
	Gray764: ui.Hex("#1F1E1D"),
	Gray786: ui.Hex("#1A1918"),
	Gray808: ui.Hex("#151413"),
	Gray859: ui.Hex("#0A0908"),

	Black:    ui.Hex("#000000"),
	Umber678: ui.Hex("#3C321E"),
	Umber737: ui.Hex("#28241E"),

	Kiln292: ui.Hex("#DF8570"),
	Kiln366: ui.Hex("#D3654C"),
	Kiln421: ui.Hex("#BA5943"),
	Kiln505: ui.Hex("#914B3B"),

	Red290:     ui.Hex("#E8806B"),
	Red309:     ui.Hex("#E27A64"),
	Red497:     ui.Hex("#A73B27"),
	Green232:   ui.Hex("#93C47D"),
	Green268:   ui.Hex("#86B96E"),
	Green526:   ui.Hex("#366B23"),
	Yellow197:  ui.Hex("#E3B860"),
	Yellow511:  ui.Hex("#7D5904"),
	Blue257:    ui.Hex("#86B0DD"),
	Blue512:    ui.Hex("#2B60A3"),
	Magenta240: ui.Hex("#C79FDC"),
	Magenta490: ui.Hex("#87479A"),
	Cyan233:    ui.Hex("#74C5B4"),
	Cyan491:    ui.Hex("#1D7568"),

	SeriesBlue349:    ui.Hex("#5593D6"),
	SeriesMagenta350: ui.Hex("#CC689E"),
	SeriesGreen350:   ui.Hex("#5DA356"),
	SeriesViolet354:  ui.Hex("#9D79CF"),
	SeriesGold334:    ui.Hex("#B88C2E"),
	SeriesTeal344:    ui.Hex("#24A5A1"),
	SeriesBlue449:    ui.Hex("#2F74BB"),
	SeriesMagenta440: ui.Hex("#B14984"),
	SeriesGreen449:   ui.Hex("#44833E"),
	SeriesViolet470:  ui.Hex("#7C54AE"),
	SeriesGold399:    ui.Hex("#A4780E"),
	SeriesTeal399:    ui.Hex("#129390"),
}
