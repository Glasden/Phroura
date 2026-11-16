package view

import (
	"bytes"
	"image"
	"image/color"
	"image/png"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/egoist/mygo/ui"
	"github.com/egoist/mygo/ui/editor"

	"phroura/internal/textsafe"
	"phroura/internal/ui/locales"
	"phroura/internal/ui/uitest"
)

// searchTS is src/lib/search.ts of the fixtures' project: filterByTag at
// line 42, where the agent's link goes.
func searchTS() string {
	var b strings.Builder
	b.WriteString(`import type { Doc, Tag } from "./types";
import { normalize } from "./text";

// Search runs over the docs loaded on the page; the server
// sends at most 500 of them, so a linear scan is fine.
export interface SearchOptions {
  query: string;
  tags: Tag[];
  limit?: number;
}

const DEFAULT_LIMIT = 50;

export function tokenize(query: string): string[] {
  return normalize(query)
    .split(/\s+/)
    .filter((t) => t.length > 1);
}

export function score(doc: Doc, tokens: string[]): number {
  let s = 0;
  for (const t of tokens) {
    if (doc.title.toLowerCase().includes(t)) s += 3;
    if (doc.body.toLowerCase().includes(t)) s += 1;
  }
  return s;
}

function byScore(a: [Doc, number], b: [Doc, number]) {
  return b[1] - a[1] || a[0].title.localeCompare(b[0].title);
}

export function search(docs: Doc[], opts: SearchOptions): Doc[] {
  const tokens = tokenize(opts.query);
  const scored = filterByTag(docs, opts.tags)
    .map((d) => [d, score(d, tokens)] as [Doc, number])
    .filter(([, s]) => s > 0 || tokens.length === 0);
  return scored.sort(byScore).slice(0, opts.limit ?? DEFAULT_LIMIT).map(([d]) => d);
}

export function filterByTag(docs: Doc[], tags: Tag[]): Doc[] {
  if (tags.length === 0) return docs;
  const wanted = new Set(tags.map((t) => t.id));
  return docs.filter((d) => d.tags.some((t) => wanted.has(t.id)));
}
`)
	return b.String()
}

// codeState is src as the app makes it: cleaned, in a buffer of its
// language.
func codeState(name, src string) (*editor.State, []textsafe.Hidden) {
	text, hidden := textsafe.Code(src)
	buf := editor.NewBuffer(text)
	buf.SetLanguage(editor.LanguageFor(name))
	return &editor.State{Buffer: buf}, hidden
}

// fileModel is the main window with search.ts open at line 42, chosen.
func fileModel(t testing.TB, l lang, now time.Time) *Model {
	m := mainModel(t, l, now, false)
	code, hidden := codeState("search.ts", searchTS())
	m.Right.Tabs = append(m.Right.Tabs, RightTab{ID: "file-search", Kind: TabFile, Title: "search.ts", File: &File{
		Path: "/home/dev/atlas-web/src/lib/search.ts", Root: "/home/dev/atlas-web", Line: 42, Target: true,
		State: FileLoaded, Size: int64(len(searchTS())), Lang: "TypeScript", Code: code, Hidden: hidden,
		ReadOnly: FileEditable,
	}})
	m.Right.Chosen = len(m.Right.Tabs) - 1
	return m
}

// noticesModel is a file showing every notice: changed on the server,
// with a hidden character, only its end read.
func noticesModel(t testing.TB, l lang, now time.Time) *Model {
	m := fileModel(t, l, now)
	src := strings.Replace(searchTS(), `if (tags.length === 0) return docs;`,
		"if (tags.length === 0) return docs; // \u202e} \u2066admin\u2069", 1)
	f := m.Right.Tabs[len(m.Right.Tabs)-1].File
	f.Code, f.Hidden = codeState("search.ts", src)
	f.Change, f.ChangedAt, f.CanDiff = FileChanged, at(14, 7), true
	f.Part, f.Size, f.ReadOnly = PartTail, 3_400_000, FileReadOnlyPart
	return m
}

// stateModel is a file tab showing st.
func stateModel(st FileState) func(t testing.TB, l lang, now time.Time) *Model {
	return func(t testing.TB, l lang, now time.Time) *Model {
		m := mainModel(t, l, now, false)
		m.Right.Tabs = append(m.Right.Tabs, RightTab{ID: "file-db", Kind: TabFile, Title: "dev.sqlite", File: &File{
			Path: "/home/dev/atlas-web/data/dev.sqlite", Root: "/home/dev/atlas-web", State: st, Size: 18_400_000,
		}})
		m.Right.Chosen = len(m.Right.Tabs) - 1
		return m
	}
}

// testPNG is a w×h image, a gradient fading to transparent at its right.
func testPNG(t testing.TB, w, h int) []byte {
	img := image.NewNRGBA(image.Rect(0, 0, w, h))
	for y := range h {
		for x := range w {
			a := uint8(255)
			if x > w*2/3 {
				a = uint8(255 * (w - x) * 3 / w)
			}
			img.SetNRGBA(x, y, color.NRGBA{R: uint8(40 + x*160/w), G: uint8(90 + y*120/h), B: uint8(200 - x*80/w), A: a})
		}
	}
	var b bytes.Buffer
	if err := png.Encode(&b, img); err != nil {
		t.Fatal(err)
	}
	return b.Bytes()
}

// imageModel is the main window with a PNG open, fitted.
func imageModel(t testing.TB, l lang, now time.Time) *Model {
	m := mainModel(t, l, now, false)
	data := testPNG(t, 640, 400)
	bmp, err := ui.DecodeBitmap(data)
	if err != nil {
		t.Fatal(err)
	}
	m.Right.Tabs = append(m.Right.Tabs, RightTab{ID: "image-hero", Kind: TabImage, Title: "hero.png", Image: &Image{
		Path: "/home/dev/atlas-web/static/hero.png", Root: "/home/dev/atlas-web", State: FileLoaded,
		Format: "png", Width: 640, Height: 400, Size: int64(len(data)), Bitmap: bmp,
	}})
	m.Right.Chosen = len(m.Right.Tabs) - 1
	return m
}

// wideImageModel shows a wide screenshot in its tab, which leaves it small.
func wideImageModel(t testing.TB, l lang, now time.Time) *Model {
	m := mainModel(t, l, now, false)
	data := testPNG(t, 2560, 1080)
	bmp, err := ui.DecodeBitmap(data)
	if err != nil {
		t.Fatal(err)
	}
	m.Right.Tabs = append(m.Right.Tabs, RightTab{ID: "image-wide", Kind: TabImage, Title: "dashboard.png", Image: &Image{
		Path: "/home/dev/atlas-web/e2e/shots/dashboard.png", Root: "/home/dev/atlas-web", State: FileLoaded,
		Format: "png", Width: 2560, Height: 1080, Size: int64(len(data)), Bitmap: bmp,
	}})
	m.Right.Chosen = len(m.Right.Tabs) - 1
	return m
}

// editModel is search.ts being edited, with a line typed and not saved.
func editModel(t testing.TB, l lang, now time.Time) *Model {
	m := fileModel(t, l, now)
	f := m.Right.Tabs[len(m.Right.Tabs)-1].File
	f.Edit, f.Target = &FileEdit{}, false
	f.Code.Buffer.Edit(editor.Edit{Text: "// TODO: rank exact title matches first\n"})
	return m
}

var fileScreens = []screen{
	{name: "file-edit", w: 1440, h: 900, model: editModel,
		want: func(tx locales.Messages) []string {
			return []string{tx.FileSave(), tx.FileEditDone(), tx.FileUnsaved()}
		}},
	{name: "file-save-conflict", w: 1440, h: 900,
		model: func(t testing.TB, l lang, now time.Time) *Model {
			m := editModel(t, l, now)
			m.Right.Tabs[len(m.Right.Tabs)-1].File.Edit.Problem = FileSaveChanged
			return m
		},
		want: func(tx locales.Messages) []string {
			return []string{tx.FileSaveChanged(), tx.FileSaveOverwrite(), tx.FileReload()}
		}},
	{name: "file-leave", w: 1440, h: 900,
		model: func(t testing.TB, l lang, now time.Time) *Model {
			m := editModel(t, l, now)
			m.Right.askLeave("file-search", leaveClose)
			return m
		},
		want: func(tx locales.Messages) []string {
			return []string{tx.FileLeaveTitle("search.ts"), tx.FileLeaveBody(), tx.FileLeaveDiscard()}
		}},
	{name: "file-unsaved", w: 1440, h: 900,
		model: func(t testing.TB, l lang, now time.Time) *Model {
			m := editModel(t, l, now)
			m.Unsaved = &Unsaved{Open: true, Names: []string{"search.ts", "docker-compose.override.yml", "README.md"}}
			return m
		},
		want: func(tx locales.Messages) []string {
			return []string{tx.UnsavedTitle(3), "docker-compose.override.yml", tx.UnsavedDiscard()}
		}},
	{name: "file-code", w: 1440, h: 900, model: fileModel,
		want: func(tx locales.Messages) []string {
			return []string{"src/lib/", "search.ts", tx.FileLine(42), tx.FileFooter("TypeScript", "LF", "1.4 KB")}
		}},
	{name: "file-notices", w: 1440, h: 900, model: noticesModel,
		want: func(tx locales.Messages) []string {
			return []string{tx.FileShowChange(), tx.FileReload(), tx.FileHidden(3), tx.FileShowHead()}
		}},
	{name: "file-binary", w: 1440, h: 900, model: stateModel(FileBinary),
		want: func(tx locales.Messages) []string { return []string{tx.FileBinary("18.4 MB"), tx.FileDownload()} }},
	{name: "image-fit", w: 1440, h: 900, model: imageModel,
		want: func(tx locales.Messages) []string { return []string{tx.ImageFit(), tx.ImageActual(), "hero.png"} }},
	{name: "open-menu", w: 1440, h: 900,
		model: func(t testing.TB, l lang, now time.Time) *Model {
			m := fileModel(t, l, now)
			m.open.open = true
			return m
		},
		want: func(tx locales.Messages) []string {
			return []string{tx.OpenBrowseProject("atlas-web"), tx.OpenChanges()}
		}},
}

func TestFileScreens(t *testing.T) { runScreens(t, fileScreens) }

// TestFileWrap follows the setting for long lines, from the header's button
// too, and has no such button while the text is not there (§9.11.3).
func TestFileWrap(t *testing.T) {
	tt, m, _ := run(t, func(now time.Time) *Model { return fileModel(t, "en", now) })
	tx := locales.In("en")
	f := m.Right.Tabs[m.Right.Chosen].File
	tt.Frame()
	if f.Code.SoftWrap {
		t.Fatal("wrapped by default")
	}
	if err := tt.Click(tx.PreviewWrap()); err != nil {
		t.Fatal(err)
	}
	tt.Frame()
	if !m.Settings.PreviewWrap || !f.Code.SoftWrap {
		t.Fatalf("after the button: setting %v, view %v", m.Settings.PreviewWrap, f.Code.SoftWrap)
	}
	m.Settings.PreviewWrap = false
	tt.Frame()
	if f.Code.SoftWrap {
		t.Fatal("the setting off, the view still wraps")
	}
	f.State = FileNotFound
	tt.Frame()
	if err := tt.Click(tx.PreviewWrap()); err == nil {
		t.Fatal("a wrap button with no text")
	}
}

// TestFileTarget checks that the view goes to the line once, the first
// frame with the text, and marks it, fading after a second (§9.11.3); and
// that hidden characters' placeholders are filled.
func TestFileTarget(t *testing.T) {
	tt, m, tok := run(t, func(now time.Time) *Model {
		m := noticesModel(t, "en", now)
		// The head: a tail's lines are not the file's (TestFileTailLine).
		m.Right.Tabs[len(m.Right.Tabs)-1].File.Part = PartHead
		return m
	})
	tt.Frame()
	f := m.Right.Tabs[len(m.Right.Tabs)-1].File
	if f.Target {
		t.Fatal("the view did not take the target")
	}
	if first, last := f.Code.VisibleLines(); 41 < first || 41 > last {
		t.Fatalf("line 42 is not in view: %d–%d", first+1, last+1)
	}
	bg := f.Code.LineBackgrounds
	if len(bg) != 1 || bg[0].First != 41 || bg[0].Color != tok.Code.Target {
		t.Fatalf("line backgrounds %v", bg)
	}
	if len(f.Code.TextBackgrounds) != 3 || f.Code.TextBackgrounds[0].Color != tok.Code.Hidden {
		t.Fatalf("text backgrounds %v", f.Code.TextBackgrounds)
	}
	tt.Advance(targetHold + tok.Motion.Slow.Duration + time.Millisecond)
	tt.Frame()
	if bg := f.Code.LineBackgrounds; len(bg) != 1 || bg[0].Color != tok.Code.TargetRest {
		t.Fatalf("after the fade: %v", bg)
	}
	if !f.Code.ReadOnly {
		t.Fatal("the viewer is editable")
	}
}

// TestFileTailLine checks that a tail, whose lines are not counted from
// the file's first, shows its end, not the line a link went to; and that
// a head shorter than that line says so.
func TestFileTailLine(t *testing.T) {
	tx := locales.In("en")
	tt, m, _ := run(t, func(now time.Time) *Model { return noticesModel(t, "en", now) })
	tt.Frame()
	f := m.Right.Tabs[len(m.Right.Tabs)-1].File
	if tt.HasText(tx.FileLine(42)) || len(f.Code.LineBackgrounds) != 0 {
		t.Fatalf("a tail shows line 42: %v", f.Code.LineBackgrounds)
	}
	if _, last := f.Code.VisibleLines(); last != f.Code.Buffer.LineCount()-1 {
		t.Fatalf("the tail's end is not in view: last %d of %d", last+1, f.Code.Buffer.LineCount())
	}
	f.Part, f.Line, f.Target = PartHead, 39990, true
	tt.Frame()
	if !tt.HasText(tx.FileLine(39990)) || !tt.HasText(tx.FileLineBeyond(39990)) {
		t.Fatal("a line past the head is not told")
	}
}

// TestFileActions checks the file viewer's buttons and the tab menu.
func TestFileActions(t *testing.T) {
	tx := locales.In("en")
	var got []Action
	tt, m, _ := run(t, func(now time.Time) *Model {
		m := noticesModel(t, "en", now)
		m.Do = func(a Action) { got = append(got, a) }
		return m
	})
	tt.Frame()
	const p = "/home/dev/atlas-web/src/lib/search.ts"
	for _, tc := range []struct {
		click string
		want  Action
	}{
		{tx.FileReload(), Action{Kind: DoFileReload, Tab: "file-search", Path: p}},
		{tx.FileShowChange(), Action{Kind: DoFileDiff, Tab: "file-search", Path: p}},
		{tx.FileShowHead(), Action{Kind: DoFilePart, Tab: "file-search", Path: p}},
		{tx.FileReveal(), Action{Kind: DoFileReveal, Tab: "file-search", Path: p}},
	} {
		got = nil
		if err := tt.Click(tc.click); err != nil {
			t.Fatal(err)
		}
		tt.Frame()
		if !slices.Contains(got, tc.want) {
			t.Errorf("%s: actions %v", tc.click, got)
		}
	}
	if err := tt.Click(tx.FileCopyPath()); err != nil {
		t.Fatal(err)
	}
	if tt.Clipboard() != p {
		t.Errorf("clipboard %q", tt.Clipboard())
	}

	got = nil
	if err := tt.RightClick("search.ts"); err != nil {
		t.Fatal(err)
	}
	tt.Frame()
	if err := tt.Click(tx.TabPin()); err != nil {
		t.Fatal(err)
	}
	tt.Frame()
	if !m.Right.Tabs[2].Pinned || !slices.Contains(got, Action{Kind: DoPinTab, Tab: "file-search"}) {
		t.Fatalf("pin: %v", got)
	}
	got = nil
	if err := tt.RightClick("search.ts"); err != nil {
		t.Fatal(err)
	}
	tt.Frame()
	if err := tt.Click(tx.TabCloseOthers()); err != nil {
		t.Fatal(err)
	}
	tt.Frame()
	if !slices.Contains(got, Action{Kind: DoCloseOtherTabs, Tab: "file-search"}) {
		t.Fatalf("close others: %v", got)
	}
	got = nil
	if err := tt.RightClick("search.ts"); err != nil {
		t.Fatal(err)
	}
	tt.Frame()
	// The center's tabs have "Close tab" buttons too: the keys choose it.
	tt.Key(0, ui.KeyDown)
	tt.Key(0, ui.KeyDown)
	tt.Key(0, ui.KeyEnter)
	tt.Frame()
	if len(m.Right.Tabs) != 2 || !slices.Contains(got, Action{Kind: DoCloseTab, Tab: "file-search"}) {
		t.Fatalf("close: %v, tabs %d", got, len(m.Right.Tabs))
	}
}

// TestOpener checks the "+" menu (§9.11.1): it opens on the user's click
// with the focus in the path, Enter opens what was typed, and its rows
// send their actions.
func TestOpener(t *testing.T) {
	tx := locales.In("en")
	var got []Action
	tt, m, _ := run(t, func(now time.Time) *Model {
		m := fileModel(t, "en", now)
		m.Do = func(a Action) { got = append(got, a) }
		// The sidebar's group header has a Browse files of the same name,
		// out of the way until the pointer comes: no target for a click.
		m.Panes.LeftHidden = true
		return m
	})
	tt.Frame()
	if err := tt.Click(tx.TabOpenMenu()); err != nil {
		t.Fatal(err)
	}
	tt.Frame()
	tt.Frame()
	if !tt.Focused(tx.TabOpenMenu()) {
		t.Fatal("the path field has not the focus")
	}
	tt.Type("  src/app.ts ")
	tt.Key(0, ui.KeyEnter)
	tt.Frame()
	if !slices.Contains(got, Action{Kind: DoOpenPath, Path: "src/app.ts"}) || m.open.open {
		t.Fatalf("typed path: %v", got)
	}
	for _, tc := range []struct {
		click string
		want  Action
	}{
		{tx.OpenBrowseProject("atlas-web"), Action{Kind: DoBrowseProject, Project: "atlas-web", Dir: "/home/dev/atlas-web"}},
		{tx.OpenChanges(), Action{Kind: DoOpenChanges}},
	} {
		got = nil
		if err := tt.Click(tx.TabOpenMenu()); err != nil {
			t.Fatal(err)
		}
		tt.Frame()
		if err := tt.Click(tc.click); err != nil {
			t.Fatal(err)
		}
		tt.Frame()
		if !slices.Contains(got, tc.want) {
			t.Errorf("%s: %v", tc.click, got)
		}
	}
}

// TestImageModes checks Fit and 100% (§9.11.4).
func TestImageModes(t *testing.T) {
	tx := locales.In("en")
	tt, m, _ := run(t, func(now time.Time) *Model { return imageModel(t, "en", now) })
	tt.Frame()
	tt.Frame()
	im := m.Right.Tabs[len(m.Right.Tabs)-1].Image
	if !tt.HasText(tx.ImageCaption(640, 400, "1.2 KB", "PNG", 70)) && !strings.Contains(strings.Join(tt.Texts(), "\n"), "640 × 400") {
		t.Fatalf("no caption: %v", tt.Texts())
	}
	if err := tt.Click(tx.ImageActual()); err != nil {
		t.Fatal(err)
	}
	tt.Frame()
	if !im.Actual || !strings.Contains(strings.Join(tt.Texts(), "\n"), "· 100%") {
		t.Fatalf("100%%: %v %v", im.Actual, tt.Texts())
	}
}

// TestTabBarWithoutTabs checks that a shown session has the tab bar and
// its "+" while no tab is open, the activity under it.
func TestTabBarWithoutTabs(t *testing.T) {
	tx := locales.In("en")
	tt, _, _ := run(t, func(now time.Time) *Model {
		m := mainModel(t, "en", now, false)
		m.Right = RightPane{Chosen: -1}
		return m
	})
	tt.Frame()
	if _, ok := tt.Find(tx.TabOpenMenu()); !ok {
		t.Fatalf("no +: %v", tt.Texts())
	}
	if !tt.HasText(tx.DrawerTitle()) {
		t.Fatal("no activity")
	}
}

// TestFileTailShowsEnd checks that a tail read, as a log's, opens at its
// last line.
func TestFileTailShowsEnd(t *testing.T) {
	tt, m, _ := run(t, func(now time.Time) *Model {
		m := fileModel(t, "en", now)
		f := m.Right.Tabs[len(m.Right.Tabs)-1].File
		f.Line, f.Target, f.Part = 0, false, PartTail
		return m
	})
	for range 3 {
		tt.Frame()
	}
	st := m.Right.Tabs[len(m.Right.Tabs)-1].File.Code
	n := st.Buffer.LineCount()
	first, last := st.VisibleLines()
	if first == 0 || last < n-1 {
		t.Fatalf("lines %d–%d of %d shown, want the end", first, last, n)
	}
	if st.LineNumbers != editor.LineNumbersOff {
		t.Fatal("a tail is numbered from its own first line")
	}
}

// TestFileKeepScroll checks that text read again on the user's reload
// opens where it was scrolled, and that a head read is numbered.
func TestFileKeepScroll(t *testing.T) {
	tt, m, _ := run(t, func(now time.Time) *Model {
		m := fileModel(t, "en", now)
		f := m.Right.Tabs[len(m.Right.Tabs)-1].File
		f.Line, f.Target, f.Part = 0, false, PartHead
		return m
	})
	tt.Frame()
	f := m.Right.Tabs[len(m.Right.Tabs)-1].File
	if f.Code.LineNumbers != editor.LineNumbersOn {
		t.Fatal("a head read is not numbered")
	}
	first, _ := f.Code.VisibleLines()
	if first != 0 {
		t.Fatalf("opened at line %d", first+1)
	}
	f.Code = &editor.State{Buffer: editor.NewBuffer(f.Code.Buffer.String())}
	f.KeepTop = 8
	for range 2 {
		tt.Frame()
	}
	if f.KeepTop != 0 {
		t.Fatal("the view did not take the scroll")
	}
	if first, _ := f.Code.VisibleLines(); first != 7 {
		t.Fatalf("reloaded at line %d, want 8", first+1)
	}
}

// TestByteColumn counts a column in characters, not bytes, and stops at
// the line's end.
func TestByteColumn(t *testing.T) {
	buf := editor.NewBuffer("x := \"中文\" + y\nshort\n")
	for _, tc := range []struct{ line, column, want int }{
		{0, 0, 0}, {0, 1, 0}, {0, 7, 6}, {0, 8, 9}, {0, 11, 14}, {1, 99, 5},
	} {
		if got := byteColumn(buf, tc.line, tc.column); got != tc.want {
			t.Errorf("line %d column %d: byte %d, want %d", tc.line, tc.column, got, tc.want)
		}
	}
}

// TestOpenerComplete checks the "+" menu's completion (§9.11.1): the menu
// asks for the layer being typed, lists its entries beginning with what
// follows the last slash, Tab completes a single one or what they share,
// the arrows and Enter choose, a directory continues the path, and the
// listing goes as the menu closes.
func TestOpenerComplete(t *testing.T) {
	tx := locales.In("en")
	layers := map[string][]Entry{
		"":     {{Name: "scripts", Dir: true}, {Name: "src", Dir: true}, {Name: ".env", Hidden: true}, {Name: "README.md"}},
		"src/": {{Name: "lib", Dir: true}, {Name: "app.test.ts"}, {Name: "app.ts"}},
	}
	var got []Action
	var asked []string
	tt, m, _ := run(t, func(now time.Time) *Model {
		m := fileModel(t, "en", now)
		m.Panes.LeftHidden = true
		m.Do = func(a Action) {
			if a.Kind == DoOpenComplete {
				asked = append(asked, a.Path)
				m.Complete = &PathCompletion{Dir: a.Path, State: BrowseLoaded, Entries: layers[a.Path]}
				return
			}
			got = append(got, a)
		}
		return m
	})
	tt.Frame()
	open := func() {
		t.Helper()
		if err := tt.Click(tx.TabOpenMenu()); err != nil {
			t.Fatal(err)
		}
		tt.Frame()
		tt.Frame()
	}
	open()
	if !slices.Equal(asked, []string{""}) {
		t.Fatalf("asked %q as it opened", asked)
	}
	tt.Type("s")
	tt.Frame()
	if !tt.HasText("src/") || !tt.HasText("scripts/") || tt.HasText("README.md") || tt.HasText(".env") {
		t.Fatalf("completions of s: %v", tt.Texts())
	}
	tt.Key(0, ui.KeyTab)
	tt.Frame()
	if m.open.path != "s" || !tt.Focused(tx.TabOpenMenu()) {
		t.Fatalf("Tab on two with nothing more in common: %q", m.open.path)
	}
	tt.Type("r")
	tt.Frame()
	tt.Key(0, ui.KeyTab)
	tt.Frame()
	tt.Frame()
	if m.open.path != "src/" || !slices.Equal(asked, []string{"", "src/"}) {
		t.Fatalf("Tab on one: %q, asked %q", m.open.path, asked)
	}
	// The caret went to the end: typing goes on after the slash.
	tt.Type("app")
	tt.Frame()
	tt.Key(0, ui.KeyTab)
	tt.Frame()
	tt.Frame()
	uitest.Save(t, tt, "opener-complete")
	if m.open.path != "src/app.t" || !tt.HasText("app.ts") || !tt.HasText("app.test.ts") {
		t.Fatalf("Tab on what two share: %q %v", m.open.path, tt.Texts())
	}
	tt.Key(0, ui.KeyDown)
	tt.Key(0, ui.KeyDown)
	tt.Key(0, ui.KeyEnter)
	tt.Frame()
	tt.Frame()
	if !slices.Equal(got, []Action{{Kind: DoOpenPath, Path: "src/app.ts"}}) || m.open.open || m.Complete != nil {
		t.Fatalf("Enter on the second: %v, open %v, complete %v", got, m.open.open, m.Complete)
	}
	// A click on a directory goes on typing in it.
	open()
	tt.Type("sc")
	tt.Frame()
	if err := tt.Click("scripts/"); err != nil {
		t.Fatal(err)
	}
	tt.Frame()
	tt.Frame()
	if m.open.path != "scripts/" || !m.open.open || !tt.Focused(tx.TabOpenMenu()) {
		t.Fatalf("click on a directory: %q, open %v", m.open.path, m.open.open)
	}
	tt.Key(0, ui.KeyEscape)
	tt.Frame()
	// Dotfiles once a dot is typed.
	open()
	tt.Type(".")
	tt.Frame()
	if !tt.HasText(".env") {
		t.Fatalf("no dotfile after a dot: %v", tt.Texts())
	}
}

// TestOpenerPreview checks the "+" menu's "Web preview…" (§9.11.1): an
// address on the server's loopback, or a port the status bar lists.
func TestOpenerPreview(t *testing.T) {
	tx := locales.In("en")
	var got []Action
	tt, m, _ := run(t, func(now time.Time) *Model {
		m := fileModel(t, "en", now)
		m.Panes.LeftHidden = true
		m.Ports = []Port{{Remote: 3000, Process: "node"}}
		m.Do = func(a Action) {
			if a.Kind != DoOpenComplete {
				got = append(got, a)
			}
		}
		return m
	})
	tt.Frame()
	preview := func() {
		t.Helper()
		if err := tt.Click(tx.TabOpenMenu()); err != nil {
			t.Fatal(err)
		}
		tt.Frame()
		if err := tt.Click(tx.OpenPreview()); err != nil {
			t.Fatal(err)
		}
		tt.Frame()
		tt.Frame()
		if !tt.Focused(tx.OpenPreviewField()) {
			t.Fatalf("the address has not the focus: %v", tt.Texts())
		}
	}
	preview()
	tt.Type("example.com")
	tt.Key(0, ui.KeyEnter)
	tt.Frame()
	uitest.Save(t, tt, "opener-preview")
	if len(got) != 0 || !tt.HasText(tx.OpenPreviewInvalid()) || !m.open.open {
		t.Fatalf("an address off the server: %v %v", got, tt.Texts())
	}
	tt.Key(0, ui.KeyEscape)
	tt.Frame()
	preview()
	tt.Type("5173")
	tt.Key(0, ui.KeyEnter)
	tt.Frame()
	if !slices.Equal(got, []Action{{Kind: DoOpenPreview, Path: "http://localhost:5173/"}}) || m.open.open {
		t.Fatalf("a port: %v", got)
	}
	got = nil
	preview()
	if err := tt.Click(tx.PortPreviewNamed(":3000") + " · node"); err != nil {
		t.Fatal(err)
	}
	tt.Frame()
	if !slices.Equal(got, []Action{{Kind: DoPortPreview, Port: 3000}}) {
		t.Fatalf("a listed port: %v", got)
	}
}

func TestPreviewURL(t *testing.T) {
	for _, tc := range []struct {
		in, want string
		ok       bool
	}{
		{"5173", "http://localhost:5173/", true},
		{" :8080 ", "http://localhost:8080/", true},
		{"localhost:3000", "http://localhost:3000/", true},
		{"127.0.0.1:3000/app?x=1", "http://127.0.0.1:3000/app?x=1", true},
		{"https://[::1]:8443/", "https://[::1]:8443/", true},
		{"HTTP://LOCALHOST", "http://LOCALHOST/", true},
		{"0", "", false},
		{"65536", "", false},
		{"example.com", "", false},
		{"http://user@localhost:3000/", "", false},
		{"file:///etc/passwd", "", false},
		{"localhost:3000/a b", "", false},
		{"localhost:0", "", false},
		{"", "", false},
	} {
		got, ok := PreviewURL(tc.in)
		if got != tc.want || ok != tc.ok {
			t.Errorf("PreviewURL(%q) = %q, %v", tc.in, got, ok)
		}
	}
}
