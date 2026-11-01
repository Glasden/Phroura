package theme

import (
	"image/png"
	"os"
	"path/filepath"
	"testing"

	"github.com/egoist/mygo/ui"
)

// sheet draws the tokens as a small mock of the window: the sidebar's
// session rows on Base, the terminal island on Stage, the right island
// with a request card and the drawer. It is a visual check of the tokens
// (verification level 2), not a reference screen: components come later.
func sheet(c *ui.Context) {
	t := Apply(c, Settings{})
	col := t.Color
	text := func(s string, size float32, weight int, color ui.Color) ui.Element {
		return ui.Text(c, s).FontSize(size).FontWeight(weight).TextColor(color)
	}
	dot := func(color ui.Color) {
		ui.Box(c).Size(8, 8).Radius(4).Background(color)
	}
	row := func(title, sub string, subColor, dotColor, bg ui.Color) {
		ui.Row(c).Height(t.SessionRow.Height).Padding(0, 10).Gap(10).AlignItems(ui.Center).
			Radius(t.SessionRow.Radius).Background(bg).Children(func() {
			ui.Box(c).Size(t.SessionRow.IconBlock, t.SessionRow.IconBlock).Radius(t.Radius.Sm).
				Background(col.StateActive).Center().Children(func() { dot(dotColor) })
			ui.Column(c).Gap(2).Children(func() {
				text(title, t.Type.BodyStrong.Size, t.Type.BodyStrong.Weight, t.SessionRow.Title)
				text(sub, t.Type.Small.Size, t.Type.Small.Weight, subColor)
			})
		})
	}
	button := func(label string, s ButtonStyle, hovered bool) {
		bg, fg := s.Background, s.Text
		if hovered {
			bg, fg = s.Hover, s.HoverText
		}
		b := ui.Row(c).Height(t.Button.Height).Padding(0, 12).AlignItems(ui.Center).
			Radius(t.Button.Radius).Background(bg)
		if s.Border != ui.Transparent {
			b = b.Border(1, s.Border)
		}
		b.Children(func() { text(label, t.Type.Label.Size, t.Type.Label.Weight, fg) })
	}

	ui.Row(c).Fill().Background(col.Base).Padding(t.Layout.Gap).Gap(t.Layout.Gap).
		AlignItems(ui.Stretch).Children(func() {
		// Sidebar on Base.
		ui.Column(c).Width(t.Layout.Sidebar.Default).Gap(2).Padding(4, 0).Children(func() {
			text("SESSIONS", t.Type.Caption.Size, Semibold, col.TextMuted)
			row("api-server", "Waiting for you · open tunnel", t.SessionRow.SubtitlePending, t.SessionRow.PendingDot, ui.Transparent)
			row("web", "Running · npm test", t.SessionRow.Subtitle, col.Success, t.SessionRow.Hover)
			row("docs", "Claude Code · idle 4 min", t.SessionRow.SubtitleSelected, col.Idle, t.SessionRow.Selected)
			row("infra", "Error: exit status 1", col.Danger, col.Danger, t.SessionRow.Hover)
			row("scratch", "zsh · vim notes.md", t.SessionRow.Subtitle, col.Idle, ui.Transparent)
			ui.Row(c).Gap(6).Padding(8, 10).Wrap().Children(func() {
				for _, ch := range []struct {
					s    string
					kind ChipStyle
				}{{"3000", t.Chip.NewPort}, {"5173", t.Chip.Port}, {"10.0.3.12", t.Chip.NonLoopback}} {
					k := ui.Row(c).Height(t.Chip.Height).Padding(0, 8).AlignItems(ui.Center).
						Radius(t.Chip.Radius).Background(ch.kind.Background)
					if ch.kind.Border != ui.Transparent {
						k = k.Border(1, ch.kind.Border)
					}
					k.Children(func() { text(ch.s, t.Type.Caption.Size, Regular, ch.kind.Text).Font(t.Font.Mono) })
				}
			})
		})

		// Terminal island on Stage.
		t.Elevation.IslandFocus.Apply(ui.Column(c).Grow(1).Radius(t.TerminalIsland.Radius).
			Background(t.TerminalIsland.Background).Clip()).Children(func() {
			ui.Row(c).Height(t.Height.TabBar).Padding(0, 8).Gap(4).AlignItems(ui.Center).
				BorderWidth(0, 0, 1, 0).BorderColor(col.Hairline).Children(func() {
				ui.Row(c).Height(t.Height.Control).Padding(0, 10).Gap(6).AlignItems(ui.Center).
					Radius(t.Radius.Md).Background(col.StateActive).Children(func() {
					dot(col.AccentDot)
					text("api-server", t.Type.Label.Size, Medium, col.Text)
				})
				ui.Row(c).Height(t.Height.Control).Padding(0, 10).AlignItems(ui.Center).Children(func() {
					text("web", t.Type.Label.Size, Medium, col.TextSecondary)
				})
			})
			tc := t.Terminal.Colors
			ui.Column(c).Padding(t.Layout.TerminalPadding.Y, t.Layout.TerminalPadding.X).Gap(3).Children(func() {
				mono := func(s string, color ui.Color) { text(s, 13, Regular, color).Font(t.Font.Mono) }
				mono("~/atlas $ npm test", tc.Foreground)
				mono("  ✓ parses config (3 ms)", tc.Green)
				mono("  ✗ connects to db", tc.Red)
				mono("    warning: retrying in 2s", tc.Yellow)
				mono("    see https://localhost:3000/health", tc.Blue)
				mono("  ● agent: reading src/db.ts", tc.Magenta)
				mono("    cyan text · dim text follows", tc.Cyan)
				mono("    (dim) 12 files unchanged", tc.BrightBlack)
				ui.Row(c).Children(func() {
					ui.Box(c).Padding(0, 2).Background(tc.Selection).Children(func() { mono("selected text", tc.Foreground) })
				})
			})
		})

		// Right island on Raised, with a card and the drawer.
		t.Elevation.Island.Apply(ui.Column(c).Width(420).Radius(t.Radius.Lg).Background(col.Raised).Clip()).Children(func() {
			ui.Column(c).Grow(1).Padding(14).Gap(12).Children(func() {
				t.Card.Elevation.Apply(ui.Column(c).Padding(14).Gap(10).Radius(t.Card.Radius).
					Background(t.Card.Background)).Border(1, t.Card.Border).Children(func() {
					ui.Row(c).Gap(6).AlignItems(ui.Center).Children(func() {
						dot(col.AccentDot)
						text("Needs your confirmation", t.Type.Title.Size, t.Type.Title.Weight, t.Card.Title)
					})
					text("api-server · Claude Code · ~/atlas", t.Type.Small.Size, Regular, col.TextMuted)
					ui.Column(c).Padding(8).Radius(t.Radius.Md).Background(t.Card.Params).Children(func() {
						text("Open tunnel to 10.0.3.12:5432", t.Type.Body.Size, Medium, col.Text).Font(t.Font.Mono)
					})
					ui.Row(c).Gap(8).Children(func() {
						button("Allow", t.Button.Primary, false)
						button("Always this session", t.Button.Secondary, false)
						ui.Spacer(c)
						button("Deny", t.Button.Ghost, true)
					})
				})
				ui.Row(c).Gap(8).Children(func() {
					button("Primary", t.Button.Primary, true)
					button("Delete", t.Button.Danger, false)
					button("Delete (hover)", t.Button.Danger, true)
				})
				ui.Row(c).Gap(8).Children(func() {
					for _, l := range []NotifyLevel{t.Notify.Info, t.Notify.Success, t.Notify.Warning, t.Notify.Error} {
						ui.Box(c).Size(28, 28).Radius(t.Radius.Md).Background(l.Background).Center().Children(func() { dot(l.Icon) })
					}
					ui.Box(c).Width(80).Height(t.Progress.Height).Radius(t.Progress.Radius).Background(t.Progress.Track).Children(func() {
						ui.Box(c).Width(50).Height(t.Progress.Height).Radius(t.Progress.Radius).Background(t.Progress.Fill)
					})
				})
			})
			t.Drawer.Elevation.Apply(ui.Row(c).Height(t.Drawer.BarHeight).Padding(0, 14).Gap(10).AlignItems(ui.Center).
				Radius(t.Drawer.Radius, t.Drawer.Radius, 0, 0).Background(t.Drawer.Background)).Children(func() {
				text("Opened preview: Admin", t.Type.Body.Size, Regular, col.TextSecondary)
				ui.Spacer(c)
				text("2 pending", t.Type.Label.Size, Medium, t.Drawer.Count).FontFeatures(t.Type.Tabular...)
			})
		})
	})
}

// The sheet renders in both modes; with GLATERM_SHOTS set to a directory
// it writes theme-dark.png and theme-light.png there to look at.
func TestSheet(t *testing.T) {
	tt := ui.NewTester(sheet, 1280, 560)
	dir := os.Getenv("GLATERM_SHOTS")
	for _, dark := range []bool{true, false} {
		tt.SetDark(dark)
		tt.Frame()
		img := tt.Image()
		if img == nil || img.Bounds().Dx() == 0 {
			t.Fatal("no image")
		}
		if !tt.HasText("Needs your confirmation") {
			t.Error("card title not drawn")
		}
		if dir == "" {
			continue
		}
		name := map[bool]string{true: "theme-dark.png", false: "theme-light.png"}[dark]
		f, err := os.Create(filepath.Join(dir, name))
		if err != nil {
			t.Fatal(err)
		}
		if err := png.Encode(f, img); err != nil {
			t.Fatal(err)
		}
		f.Close()
	}
}
