package view

import (
	"image"
	"testing"
	"time"

	"github.com/egoist/mygo/ui"

	"phroura/internal/proto"
	"phroura/internal/ui/locales"
	"phroura/internal/ui/widget"
)

// chatFixtureDesign is a design's mock-up as a designer exports one, an empty state:
// a bar on top, a picture in the middle, a title, a line under it and a button, light
// or dark. Its pixels are worked out, not a color of the UI's.
func chatFixtureDesign(t testing.TB, dark bool) *ui.Bitmap {
	const w, h = 960, 600
	img := image.NewRGBA(image.Rect(0, 0, w, h))
	shade := func(light, darkV int) int {
		if dark {
			return darkV
		}
		return light
	}
	for y := 0; y < h; y++ {
		for x := 0; x < w; x++ {
			v, tint := shade(248, 28), false
			dx, dy := x-w/2, y-230
			switch {
			case y < 44:
				v = shade(234, 40)
			case x < 180:
				v = shade(240, 34)
			case dx*dx+dy*dy < 72*72:
				v, tint = shade(214, 70), true
			case y >= 330 && y < 346 && dx > -120 && dx < 120:
				v = shade(70, 226)
			case y >= 362 && y < 372 && dx > -170 && dx < 170:
				v = shade(168, 120)
			case y >= 402 && y < 438 && dx > -70 && dx < 70:
				v, tint = shade(120, 150), true
			}
			i := img.PixOffset(x, y)
			img.Pix[i], img.Pix[i+1], img.Pix[i+2], img.Pix[i+3] = byte(v), byte(v), byte(v), 255
			if tint {
				img.Pix[i+2] = byte(min(v+90, 255))
				img.Pix[i] = byte(max(v-30, 0))
			}
		}
	}
	b := ui.NewBitmap(img)
	if b == nil {
		t.Fatal("no bitmap")
	}
	return b
}

// chatCardsRows is a turn that read a design's two mock-ups and changed five files
// for it, ended: what ADR-0039's cards show.
func chatCardsRows(l lang, now time.Time) []proto.ChatRow {
	at := func(d time.Duration) string { return now.Add(d).UTC().Format(time.RFC3339Nano) }
	return []proto.ChatRow{
		{Offset: 100, At: at(-3 * time.Minute), Kind: proto.ChatKindUser, Text: l.s(
			"搜索没有结果时的空状态按设计稿改一下，稿子在 docs/design 下面，浅色深色各一张。",
			"Make the empty search results match the design: it's in docs/design, one for light and one for dark.")},
		{Offset: 200, Kind: proto.ChatKindThinking, Text: l.s("先看设计稿，再找现在的空状态组件。", "The design first, then the empty state as it is."), DurationMs: chatFloat(4000)},
		{Offset: 300, Kind: proto.ChatKindToolUse, ToolID: "t11", Tool: "Read", Summary: "docs/design/empty-state.png", Text: "docs/design/empty-state.png"},
		{Offset: 310, Kind: proto.ChatKindToolResult, ToolID: "t11", Text: "[image]", Images: 1},
		{Offset: 400, Kind: proto.ChatKindToolUse, ToolID: "t12", Tool: "Read", Summary: "docs/design/empty-state-dark.png", Text: "docs/design/empty-state-dark.png"},
		{Offset: 410, Kind: proto.ChatKindToolResult, ToolID: "t12", Text: "[image]", Images: 1},
		{Offset: 500, Kind: proto.ChatKindToolUse, ToolID: "t13", Tool: "Read", Summary: "src/search/EmptyState.tsx", Text: "src/search/EmptyState.tsx"},
		{Offset: 510, Kind: proto.ChatKindToolResult, ToolID: "t13", Text: "export function EmptyState() {\n  return <p className=\"empty\">No results</p>\n}"},
		{Offset: 600, Kind: proto.ChatKindToolUse, ToolID: "t14", Tool: "Edit", Summary: "src/search/EmptyState.tsx", Text: "src/search/EmptyState.tsx"},
		{Offset: 610, Kind: proto.ChatKindToolResult, ToolID: "t14", Text: "The file src/search/EmptyState.tsx has been updated.", Added: chatInt(38), Removed: chatInt(12)},
		{Offset: 700, Kind: proto.ChatKindToolUse, ToolID: "t15", Tool: "Write", Summary: "src/search/EmptyState.css", Text: "src/search/EmptyState.css"},
		{Offset: 710, Kind: proto.ChatKindToolResult, ToolID: "t15", Text: "File created successfully at: src/search/EmptyState.css", Added: chatInt(56), Removed: chatInt(0)},
		{Offset: 800, Kind: proto.ChatKindToolUse, ToolID: "t16", Tool: "Edit", Summary: "src/search/SearchPage.tsx", Text: "src/search/SearchPage.tsx"},
		{Offset: 810, Kind: proto.ChatKindToolResult, ToolID: "t16", Text: "The file src/search/SearchPage.tsx has been updated.", Added: chatInt(3), Removed: chatInt(1)},
		{Offset: 900, Kind: proto.ChatKindToolUse, ToolID: "t17", Tool: "Edit", Summary: "src/locales/zh-Hans.json", Text: "src/locales/zh-Hans.json"},
		{Offset: 910, Kind: proto.ChatKindToolResult, ToolID: "t17", Text: "The file src/locales/zh-Hans.json has been updated.", Added: chatInt(4), Removed: chatInt(0)},
		{Offset: 1000, Kind: proto.ChatKindToolUse, ToolID: "t18", Tool: "Write", Summary: "src/search/EmptyState.test.tsx", Text: "src/search/EmptyState.test.tsx"},
		{Offset: 1010, Kind: proto.ChatKindToolResult, ToolID: "t18", Text: "File created successfully at: src/search/EmptyState.test.tsx", Added: chatInt(18), Removed: chatInt(0)},
		{Offset: 1100, Kind: proto.ChatKindToolUse, ToolID: "t19", Tool: "Bash", Title: l.s("运行搜索相关的测试", "Run the search tests"), Summary: "pnpm test search", Text: "pnpm test search"},
		{Offset: 1110, Kind: proto.ChatKindToolResult, ToolID: "t19", Text: "Tests  16 passed (16)"},
		{Offset: 1200, Kind: proto.ChatKindText, Text: l.s(
			"空状态已经按设计稿改好：插图居中，标题下面加了一行说明和「清除筛选」按钮，深色模式用设计稿里的配色。搜索相关的 16 个测试都通过。",
			"The empty state now matches the design: the picture centered, a line under the title and a Clear filters button, the dark mode in the design's colors. All 16 search tests pass.")},
		{Offset: 1300, Kind: proto.ChatKindNotice, Notice: proto.ChatNoticeTurnEnd, DurationMs: chatFloat(132000)},
	}
}

// chatCardsModel is the main window on a Chat whose agent waits, its last turn read
// two images and changed five files, the cards on as they are by default.
func chatCardsModel(t testing.TB, l lang, now time.Time) *Model {
	m := chatModel(t, l, now)
	m.Groups = groups(l, widget.SessionIdle)
	p := m.Chats[m.Shown]
	p.Send = ChatSendReady
	p.Reset(chatCardsRows(l, now))
	p.BarTurn = chatBarTurnOf(p.Rows())
	light, dark := chatFixtureDesign(t, false), chatFixtureDesign(t, true)
	p.Images = map[ChatImageKey]*ChatImage{
		{Offset: 310, ToolID: "t11"}: {State: ChatImageReady, Thumb: light, Width: 960, Height: 600, Format: "png", Size: 84 << 10},
		{Offset: 410, ToolID: "t12"}: {State: ChatImageReady, Thumb: dark, Width: 960, Height: 600, Format: "png", Size: 79 << 10},
	}
	return m
}

var chatCardScreens = []screen{
	// ADR-0039: the images the turn read under its line, and the card of the files it
	// changed at its end, the first three shown.
	{name: "main-chat-cards", w: 1440, h: 900, model: chatCardsModel,
		want: func(tx locales.Messages) []string {
			return []string{tx.ChatChangesTitle(5), tx.ChatChangesView(), tx.ChatChangesMore(2), "EmptyState.css"}
		}},
	// The work open: the images under the line of the segment that read them.
	{name: "main-chat-cards-open", w: 1440, h: 900,
		model: func(t testing.TB, l lang, now time.Time) *Model {
			m := chatCardsModel(t, l, now)
			m.Chats[m.Shown].work = map[ChatKey]bool{{Offset: 200}: true}
			return m
		},
		want: func(tx locales.Messages) []string { return []string{tx.ChatChangesTitle(5)} }},
	// An image read, filling the window: the segment's other a key away, or a click
	// on the side the pointer over the image shows.
	{name: "main-chat-image-zoom", w: 1440, h: 900,
		model: func(t testing.TB, l lang, now time.Time) *Model {
			m := chatCardsModel(t, l, now)
			p := m.Chats[m.Shown]
			im := p.Images[ChatImageKey{Offset: 310, ToolID: "t11"}]
			im.Full = im.Thumb
			p.laidOut()
			m.openChatZoom(m.Shown, p, p.segmentImages(0, len(p.items)), 0)
			return m
		},
		act: func(tt *ui.Tester) {
			tt.Move(720, 450)
			tt.Frame()
			tt.Advance(time.Second)
			tt.Frame()
		},
		want: func(tx locales.Messages) []string {
			return []string{"empty-state.png", tx.ChatZoomCount("1", "2"), tx.ImageCopy(), tx.ChatZoomHint()}
		}},
}
