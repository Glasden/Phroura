package localsettings

import (
	"context"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
	"testing/synctest"
	"time"
)

func closeStore(t *testing.T, s *Store) {
	t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	if err := s.Close(ctx); err != nil {
		t.Fatal(err)
	}
}
func openStore(t *testing.T, path string) *Store {
	t.Helper()
	s, err := Open(path)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { closeStore(t, s) })
	return s
}
func file(t *testing.T, path, data string) {
	t.Helper()
	if err := os.WriteFile(path, []byte(data), 0600); err != nil {
		t.Fatal(err)
	}
}
func disk(t *testing.T, path string) object {
	t.Helper()
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	var fields object
	if err := json.Unmarshal(data, &fields); err != nil {
		t.Fatal(err)
	}
	return fields
}
func TestMissingAndEmptyOverrides(t *testing.T) {
	path := filepath.Join(t.TempDir(), "new", "settings.json")
	s := openStore(t, path)
	if !s.Snapshot().Equal(Snapshot{}) {
		t.Fatal("missing file is not empty")
	}
	closeStore(t, s)
	if _, err := os.Stat(filepath.Dir(path)); !errors.Is(err, os.ErrNotExist) {
		t.Fatal("empty close created a directory")
	}
	s = openStore(t, path)
	s.Set(Snapshot{Agents: map[string]Agent{"claude": {}}})
	closeStore(t, s)
	if got := disk(t, path); len(got) != 1 || string(got["version"]) != "1" {
		t.Fatal("absent overrides must be omitted")
	}
}
func TestRoundTripAndOwnership(t *testing.T) {
	path := filepath.Join(t.TempDir(), "settings.json")
	s := openStore(t, path)
	v := Snapshot{Appearance: Appearance{Language: Of("en"), UIFontSize: Of(14), SystemAccent: Of(true), ChatFont: Of("Noto Sans SC"), Zoom: Of(125), TerminalZoom: Of(90), ChatZoom: Of(150)}, Agents: map[string]Agent{"claude": {Command: Of("custom"), Resume: Of("resume {id}"), Roots: []string{"one", "two"}}}, Quick: []string{"shell", "claude"}}
	s.Set(v)
	v.Quick[0] = "mutated"
	a := v.Agents["claude"]
	a.Roots[0] = "mutated"
	v.Agents["claude"] = Agent{}
	got := s.Snapshot()
	got.Quick[0] = "shell"
	got.Agents["claude"].Roots[0] = "one"
	closeStore(t, s)
	re := openStore(t, path)
	if !got.Equal(re.Snapshot()) {
		t.Fatal("round trip or snapshot ownership failed")
	}
	copy := re.Snapshot()
	copy.Quick[0] = "mutated"
	copy.Agents["claude"].Roots[0] = "mutated"
	if !got.Equal(re.Snapshot()) {
		t.Fatal("Snapshot exposed internal slices")
	}
}
func TestUnknownFieldsAndKinds(t *testing.T) {
	path := filepath.Join(t.TempDir(), "settings.json")
	file(t, path, `{"version":1,"future":{"x":[1,true]},"appearance":{"future":[2],"language":"en"},"agents":{"claude":{"command":"custom","future":{"on":true}},"future-kind":{"command":42,"other":[3]}}}`)
	s := openStore(t, path)
	original := disk(t, path)
	s.Set(Snapshot{Agents: map[string]Agent{"claude": {}}})
	closeStore(t, s)
	got := disk(t, path)
	if !sameJSON(got["future"], original["future"]) {
		t.Fatal("top-level field lost")
	}
	if !sameJSON(obj(got["appearance"])["future"], json.RawMessage("[2]")) {
		t.Fatal("appearance field lost")
	}
	agents := obj(got["agents"])
	if len(obj(agents["claude"])) != 1 || len(obj(agents["claude"])["future"]) == 0 {
		t.Fatal("agent unknown field lost or command not reset")
	}
	var before, after any
	_ = json.Unmarshal(obj(original["agents"])["future-kind"], &before)
	_ = json.Unmarshal(agents["future-kind"], &after)
	if !reflect.DeepEqual(before, after) {
		t.Fatal("unknown agent kind changed")
	}
}
func TestQuickAbsentVersusEmpty(t *testing.T) {
	for _, raw := range []string{`{}`, `{"quick":[]}`, `{"quick":["shell","claude"]}`} {
		path := filepath.Join(t.TempDir(), "settings.json")
		file(t, path, raw)
		s := openStore(t, path)
		want := s.Snapshot()
		s.Set(want)
		closeStore(t, s)
		got := openStore(t, path).Snapshot()
		if !want.Equal(got) {
			t.Fatal("quick presence lost")
		}
		if (want.Quick == nil) != (raw == `{}`) {
			t.Fatal("quick absence decoded incorrectly")
		}
	}
}

// TestStatusUsageItemsAbsentVersusEmpty: the status bar's windows keep
// absent apart from empty, drop what is not shaped as an item, and the old
// switch goes once nothing writes it (ADR-0114).
func TestStatusUsageItemsAbsentVersusEmpty(t *testing.T) {
	for _, tc := range []struct{ raw, want string }{
		{`{}`, "absent"},
		{`{"general":{"statusUsageItems":[]}}`, ""},
		{`{"general":{"statusUsageItems":["codex.7d","Bad Item",7,"claude.5h"]}}`, "codex.7d claude.5h"},
		{`{"general":{"statusUsageItems":"claude.5h"}}`, "absent"},
	} {
		path := filepath.Join(t.TempDir(), "settings.json")
		file(t, path, tc.raw)
		s := openStore(t, path)
		got := s.Snapshot()
		switch {
		case tc.want == "absent" && got.UsageItems != nil:
			t.Fatalf("%s: read %#v", tc.raw, got.UsageItems)
		case tc.want != "absent" && (got.UsageItems == nil || strings.Join(got.UsageItems, " ") != tc.want):
			t.Fatalf("%s: read %#v", tc.raw, got.UsageItems)
		}
		s.Set(got)
		closeStore(t, s)
		if again := openStore(t, path).Snapshot(); !got.Equal(again) {
			t.Fatalf("%s: presence lost", tc.raw)
		}
	}
	path := filepath.Join(t.TempDir(), "settings.json")
	file(t, path, `{"general":{"statusUsage":false}}`)
	s := openStore(t, path)
	v := s.Snapshot()
	if !v.General.StatusUsage.Present || v.General.StatusUsage.V {
		t.Fatalf("old switch read as %+v", v.General.StatusUsage)
	}
	v.General.StatusUsage, v.UsageItems = Value[bool]{}, []string{}
	s.Set(v)
	closeStore(t, s)
	var g map[string]json.RawMessage
	if err := json.Unmarshal(disk(t, path)["general"], &g); err != nil {
		t.Fatal(err)
	}
	if _, old := g["statusUsage"]; old || string(g["statusUsageItems"]) != "[]" {
		t.Fatalf("saved %v", g)
	}
}

// TestZoomBeforeItCameApart: a file saved with only the window's zoom reads it as
// the interface's, the terminal's and the Chat's, which it was, and is next saved
// with the three on their own and no "zoom"; one saved since keeps its own, the
// defaults absent (ADR-0029).
func TestZoomBeforeItCameApart(t *testing.T) {
	for _, tc := range []struct {
		raw      string
		ui, term Value[int]
		chat     Value[int]
		saved    string
	}{
		{`{"appearance":{"zoom":125}}`, Of(125), Of(125), Of(125), `{"uiZoom":125,"terminalZoom":125,"chatZoom":125}`},
		{`{"appearance":{"zoom":125,"uiZoom":150}}`, Of(150), Value[int]{}, Value[int]{}, `{"uiZoom":150}`},
		{`{"appearance":{"zoom":125,"chatZoom":110}}`, Value[int]{}, Value[int]{}, Of(110), `{"chatZoom":110}`},
		{`{"appearance":{"zoom":9}}`, Value[int]{}, Value[int]{}, Value[int]{}, `{}`},
	} {
		path := filepath.Join(t.TempDir(), "settings.json")
		file(t, path, tc.raw)
		s := openStore(t, path)
		v := s.Snapshot()
		a := v.Appearance
		if a.Zoom != tc.ui || a.TerminalZoom != tc.term || a.ChatZoom != tc.chat {
			t.Fatalf("%s read as %v, %v, %v", tc.raw, a.Zoom, a.TerminalZoom, a.ChatZoom)
		}
		v.Appearance.Language = Of("en") // a change, for the file to be saved
		s.Set(v)
		closeStore(t, s)
		got := obj(disk(t, path)["appearance"])
		delete(got, "language")
		if !sameJSON(raw(got), json.RawMessage(tc.saved)) {
			t.Fatalf("%s saved as %s, want %s", tc.raw, raw(got), tc.saved)
		}
	}
}

func TestBadValuesUseAbsence(t *testing.T) {
	path := filepath.Join(t.TempDir(), "settings.json")
	file(t, path, `{"appearance":{"colorMode":"other","motion":42,"language":"other","uiFont":[],"monoFont":null,"uiFontSize":19,"monoFontSize":9,"lineHeight":1.1,"systemAccent":"true","ligatures":1,"allMonoFonts":null,"chatFont":1,"uiZoom":10,"terminalZoom":600,"chatZoom":"150"},"agents":{"claude":{"command":42,"resume":[],"roots":["one",2]}},"quick":42}`)
	s := openStore(t, path)
	want := Snapshot{Agents: map[string]Agent{"claude": {}}}
	if !s.Snapshot().Equal(want) {
		t.Fatal("invalid values did not fall back independently")
	}
	s.Set(want)
	closeStore(t, s)
	if len(disk(t, path)) != 1 {
		t.Fatal("invalid known fields were retained")
	}
}
func TestCorruptBackup(t *testing.T) {
	for _, raw := range []string{`{"command":"sentinel-value",`, `null`, `[]`} {
		path := filepath.Join(t.TempDir(), "settings.json")
		file(t, path, raw)
		s, err := Open(path)
		if err == nil || strings.Contains(err.Error(), "sentinel-value") {
			t.Fatal("missing or unsafe decode error")
		}
		if _, err := os.Stat(path + ".corrupt"); !errors.Is(err, os.ErrNotExist) {
			t.Fatal("backup made before first save")
		}
		s.Set(Snapshot{})
		closeStore(t, s)
		backup, err := os.ReadFile(path + ".corrupt")
		if err != nil || string(backup) != raw {
			t.Fatal("backup differs")
		}
		if len(disk(t, path)) != 1 {
			t.Fatal("corrupt file not replaced with empty settings")
		}
	}
}
func TestFutureAndUnreadableNeverWritten(t *testing.T) {
	t.Run("future", func(t *testing.T) {
		path := filepath.Join(t.TempDir(), "settings.json")
		raw := `{"version":2,"appearance":{"language":"en"}}`
		file(t, path, raw)
		s := openStore(t, path)
		if s.Writable() {
			t.Fatal("future version is writable")
		}
		if s.Snapshot().Appearance.Language != Of("en") {
			t.Fatal("future version not readable")
		}
		s.Set(Snapshot{Quick: []string{}})
		closeStore(t, s)
		got, _ := os.ReadFile(path)
		if string(got) != raw {
			t.Fatal("future version overwritten")
		}
	})
	t.Run("large future version", func(t *testing.T) {
		path := filepath.Join(t.TempDir(), "settings.json")
		raw := `{"version":1e1000}`
		file(t, path, raw)
		s := openStore(t, path)
		if s.Writable() {
			t.Fatal("large future version is writable")
		}
		s.Set(Snapshot{})
		closeStore(t, s)
		got, _ := os.ReadFile(path)
		if string(got) != raw {
			t.Fatal("large future version overwritten")
		}
	})
	t.Run("read error", func(t *testing.T) {
		path := t.TempDir()
		calls := 0
		s, err := open(path, func(string, []byte) error { calls++; return nil }, 0)
		if err == nil {
			t.Fatal("expected directory read error")
		}
		s.Set(Snapshot{Quick: []string{}})
		closeStore(t, s)
		if calls != 0 || s.Snapshot().Quick == nil {
			t.Fatal("read error must allow memory changes only")
		}
	})
}
func TestDebounceAndChangesDuringWrite(t *testing.T) {
	path := filepath.Join(t.TempDir(), "settings.json")
	synctest.Test(t, func(t *testing.T) {
		writes := make(chan []byte, 4)
		release := make(chan struct{})
		s, err := open(path, func(_ string, b []byte) error { writes <- b; <-release; return nil }, 250*time.Millisecond)
		if err != nil {
			t.Fatal(err)
		}
		s.Set(Snapshot{Quick: []string{"first"}})
		synctest.Wait()
		time.Sleep(200 * time.Millisecond)
		s.Set(Snapshot{Quick: []string{"second"}})
		synctest.Wait()
		time.Sleep(200 * time.Millisecond)
		synctest.Wait()
		if len(writes) != 0 {
			t.Fatal("debounce did not restart")
		}
		time.Sleep(50 * time.Millisecond)
		synctest.Wait()
		if b := <-writes; !strings.Contains(string(b), "second") {
			t.Fatal("stale first snapshot written")
		}
		s.Set(Snapshot{Quick: []string{"third"}})
		s.Set(Snapshot{Quick: []string{"latest"}})
		release <- struct{}{}
		synctest.Wait()
		time.Sleep(249 * time.Millisecond)
		synctest.Wait()
		if len(writes) != 0 {
			t.Fatal("in-flight changes bypassed debounce")
		}
		time.Sleep(time.Millisecond)
		synctest.Wait()
		if b := <-writes; !strings.Contains(string(b), "latest") {
			t.Fatal("in-flight changes not coalesced")
		}
		release <- struct{}{}
		synctest.Wait()
		closeStore(t, s)
	})
}
func TestCloseFlushesAndStopsDiskChanges(t *testing.T) {
	path := filepath.Join(t.TempDir(), "settings.json")
	s, err := open(path, atomicWrite, time.Hour)
	if err != nil {
		t.Fatal(err)
	}
	s.Set(Snapshot{Quick: []string{}})
	closeStore(t, s)
	s.Set(Snapshot{Quick: []string{"after-close"}})
	closeStore(t, s)
	if string(disk(t, path)["quick"]) != "[]" || s.Snapshot().Quick[0] != "after-close" {
		t.Fatal("close did not freeze the pending snapshot")
	}
}
func TestCloseErrorAndCanceledWait(t *testing.T) {
	path := filepath.Join(t.TempDir(), "settings.json")
	entered, release := make(chan struct{}), make(chan struct{})
	s, err := open(path, func(string, []byte) error { close(entered); <-release; return errors.New("sentinel-value") }, 0)
	if err != nil {
		t.Fatal(err)
	}
	s.Set(Snapshot{})
	<-entered
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	if !errors.Is(s.Close(ctx), context.Canceled) {
		t.Fatal("close did not honor cancellation")
	}
	close(release)
	if err := s.Close(context.Background()); err == nil || strings.Contains(err.Error(), "sentinel-value") {
		t.Fatal("missing or unsafe save error")
	}
}
func TestAtomicWriteFailureCleansTemporaryFile(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "settings.json")
	if err := os.Mkdir(path, 0700); err != nil {
		t.Fatal(err)
	}
	if err := atomicWrite(path, []byte("data")); err == nil {
		t.Fatal("expected rename error")
	}
	entries, err := os.ReadDir(dir)
	if err != nil {
		t.Fatal(err)
	}
	if len(entries) != 1 || entries[0].Name() != "settings.json" {
		t.Fatal("temporary file left behind")
	}
}

func sameJSON(a, b json.RawMessage) bool {
	var x, y any
	return json.Unmarshal(a, &x) == nil && json.Unmarshal(b, &y) == nil && reflect.DeepEqual(x, y)
}

func TestCommandsAreWrittenAsTyped(t *testing.T) {
	path := filepath.Join(t.TempDir(), "settings.json")
	file(t, path, `{"version":1,"future":"a<b&c"}`)
	s := openStore(t, path)
	s.Set(Snapshot{Agents: map[string]Agent{"claude": {Command: Of("claude 2>&1 | tee <log>")}}})
	closeStore(t, s)
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{`"claude 2>&1 | tee <log>"`, `"a<b&c"`} {
		if !strings.Contains(string(data), want) {
			t.Errorf("settings.json lacks %s as typed:\n%s", want, data)
		}
	}
	if !strings.HasSuffix(string(data), "}\n") || strings.HasSuffix(string(data), "\n\n") {
		t.Errorf("settings.json should end in one newline:\n%q", data)
	}
}

func TestTerminalOverridesAndUnknownFields(t *testing.T) {
	name := filepath.Join(t.TempDir(), "settings.json")
	file(t, name, `{"version":1,"terminal":{"cursor":"bar","hoverHints":false,"future":{"keep":true}}}`)
	s := openStore(t, name)
	want := Terminal{Cursor: Of("bar"), HoverHints: Of(false)}
	if s.Snapshot().Terminal != want {
		t.Fatal(s.Snapshot().Terminal)
	}
	v := s.Snapshot()
	v.Terminal.Cursor = Of("underline")
	s.Set(v)
	closeStore(t, s)
	re := openStore(t, name)
	if re.Snapshot().Terminal != v.Terminal {
		t.Fatal("terminal round trip")
	}
	v.Terminal = Terminal{}
	re.Set(v)
	closeStore(t, re)
	terminal := obj(disk(t, name)["terminal"])
	if len(terminal) != 1 || !sameJSON(terminal["future"], json.RawMessage(`{"keep":true}`)) {
		t.Fatal("reset lost unknown terminal fields")
	}
	if (Snapshot{}).Equal(Snapshot{Terminal: want}) {
		t.Fatal("terminal changes ignored by equality")
	}
}

func TestInvalidTerminalValuesAreAbsent(t *testing.T) {
	for _, raw := range []string{`{}`, `{"terminal":null}`, `{"terminal":[]}`, `{"terminal":{"cursor":"other","hoverHints":"false"}}`, `{"terminal":{"cursor":1,"hoverHints":null}}`, `{"terminal":{"cursor":null,"hoverHints":[]}}`} {
		name := filepath.Join(t.TempDir(), "settings.json")
		file(t, name, raw)
		s := openStore(t, name)
		if s.Snapshot().Terminal != (Terminal{}) {
			t.Fatal("invalid terminal preference not absent")
		}
		s.Set(s.Snapshot())
		closeStore(t, s)
		if _, present := disk(t, name)["terminal"]; present {
			t.Fatal("invalid terminal values retained")
		}
	}
	for _, cursor := range []string{"block", "bar", "underline"} {
		name := filepath.Join(t.TempDir(), "settings.json")
		file(t, name, `{"terminal":{"cursor":"`+cursor+`","hoverHints":true}}`)
		s := openStore(t, name)
		if s.Snapshot().Terminal != (Terminal{Cursor: Of(cursor), HoverHints: Of(true)}) {
			t.Fatal(cursor)
		}
	}
}
