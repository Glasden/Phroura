package locales

import (
	"bytes"
	"encoding/json"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"sort"
	"strings"
	"testing"
	"testing/fstest"

	"github.com/egoist/mygo/i18n"
	"github.com/egoist/mygo/ui"
)

// sourceLang and requiredLangs are the catalogs docs/DESIGN.md §10
// requires: English is the source, Simplified Chinese must be complete.
const sourceLang = "en"

var requiredLangs = []string{"en", "zh-Hans"}

// mygoPrefix starts the keys that change MyGo's own strings; their source
// is MyGo's catalog, which mygo generate checks them against.
const mygoPrefix = "mygo."

// A catalog is one <lang>.json file.
type catalog struct {
	lang     string
	locale   string                     // @@locale, "" when absent
	messages map[string]string          // key → message
	meta     map[string]json.RawMessage // key → the object under "@key"
}

func parseCatalog(lang string, data []byte) (*catalog, error) {
	var raw map[string]json.RawMessage
	if err := json.Unmarshal(data, &raw); err != nil {
		return nil, fmt.Errorf("%s.json: %v", lang, err)
	}
	c := &catalog{lang: lang, messages: map[string]string{}, meta: map[string]json.RawMessage{}}
	for k, v := range raw {
		switch {
		case k == "@@locale":
			if err := json.Unmarshal(v, &c.locale); err != nil {
				return nil, fmt.Errorf("%s.json: @@locale: %v", lang, err)
			}
		case strings.HasPrefix(k, "@@"):
			// Other global ARB attributes carry no message.
		case strings.HasPrefix(k, "@"):
			c.meta[k[1:]] = v
		default:
			var s string
			if err := json.Unmarshal(v, &s); err != nil {
				return nil, fmt.Errorf("%s.json: %s: not a string", lang, k)
			}
			c.messages[k] = s
		}
	}
	return c, nil
}

// checkCatalogs returns the problems of a set of catalogs, keyed by
// language, beyond what mygo generate rejects (§10, §12 level 1 ③): every
// source message has a description, every translation has every message
// with the same arguments, and every plural, selectordinal and select
// has the cases its language needs.
func checkCatalogs(cats map[string]*catalog, source string) []string {
	var problems []string
	add := func(format string, args ...any) { problems = append(problems, fmt.Sprintf(format, args...)) }

	src := cats[source]
	if src == nil {
		return []string{fmt.Sprintf("no %s.json, the source catalog", source)}
	}
	parsed := map[string]map[string]*i18n.Message{}
	for _, lang := range sortedKeys(cats) {
		c := cats[lang]
		if c.locale != "" && c.locale != lang {
			add("%s.json: @@locale is %q", lang, c.locale)
		}
		parsed[lang] = map[string]*i18n.Message{}
		for _, key := range sortedKeys(c.messages) {
			m, err := i18n.ParseMessage(c.messages[key])
			if err != nil {
				add("%s.json: %s: %v", lang, key, err)
				continue
			}
			parsed[lang][key] = m
			if !strings.HasPrefix(key, mygoPrefix) {
				checkCases(add, lang, key, m, nil)
			}
		}
	}

	for _, key := range sortedKeys(src.messages) {
		if strings.HasPrefix(key, mygoPrefix) {
			continue
		}
		var meta struct {
			Description string `json:"description"`
		}
		if strings.TrimSpace(src.messages[key]) == "" {
			add("%s.json: %s is empty", source, key)
		}
		if raw, ok := src.meta[key]; !ok {
			add("%s.json: %s has no @%s with a description for translators", source, key, key)
		} else if err := json.Unmarshal(raw, &meta); err != nil {
			add("%s.json: @%s: %v", source, key, err)
		} else if strings.TrimSpace(meta.Description) == "" {
			add("%s.json: @%s has an empty description", source, key)
		}
	}
	for _, key := range sortedKeys(src.meta) {
		if _, ok := src.messages[key]; !ok {
			add("%s.json: @%s describes no message", source, key)
		}
	}

	for _, lang := range sortedKeys(cats) {
		if lang == source {
			continue
		}
		c := cats[lang]
		for _, key := range sortedKeys(src.messages) {
			if strings.HasPrefix(key, mygoPrefix) {
				continue
			}
			if msg, ok := c.messages[key]; !ok {
				add("%s.json: missing %s", lang, key)
				continue
			} else if strings.TrimSpace(msg) == "" {
				add("%s.json: %s is empty", lang, key)
				continue
			}
			sm, tm := parsed[source][key], parsed[lang][key]
			if sm == nil || tm == nil {
				continue // reported as a parse error
			}
			if s, t := argNames(sm), argNames(tm); !slices.Equal(s, t) {
				add("%s.json: %s has arguments %v, the source has %v", lang, key, t, s)
			}
			checkCases(add, lang, key, tm, sm)
		}
		for _, key := range sortedKeys(c.messages) {
			if _, ok := src.messages[key]; !ok && !strings.HasPrefix(key, mygoPrefix) {
				add("%s.json: %s is not in the source catalog", lang, key)
			}
		}
	}
	return problems
}

// checkCases checks the cases of m's plural, selectordinal and select
// arguments in lang: every plural category of the language, and, for a
// translation, every select case of the source message src.
func checkCases(add func(string, ...any), lang, key string, m, src *i18n.Message) {
	srcKinds := map[string]string{}
	if src != nil {
		for _, a := range src.Args() {
			srcKinds[a.Name] = a.Kind
		}
	}
	for _, a := range m.Args() {
		cases := m.Cases(a.Name)
		var need []string
		switch a.Kind {
		case "plural":
			need = categoryNames(i18n.PluralCategories(lang))
		case "selectordinal":
			need = categoryNames(i18n.OrdinalCategories(lang))
		case "select":
			need = []string{"other"}
			if src != nil && srcKinds[a.Name] == "select" {
				need = append(need, src.Cases(a.Name)...)
			}
		default:
			continue
		}
		for _, n := range need {
			if !slices.Contains(cases, n) {
				add("%s.json: %s: {%s, %s} lacks the case %q", lang, key, a.Name, a.Kind, n)
			}
		}
	}
}

func categoryNames(ps []i18n.Plural) []string {
	out := make([]string, len(ps))
	for i, p := range ps {
		out[i] = p.String()
	}
	return out
}

func argNames(m *i18n.Message) []string {
	var out []string
	for _, a := range m.Args() {
		out = append(out, a.Name)
	}
	sort.Strings(out)
	return out
}

func sortedKeys[V any](m map[string]V) []string {
	keys := make([]string, 0, len(m))
	for k := range m {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	return keys
}

// readCatalogs reads every <lang>.json of this directory.
func readCatalogs(t *testing.T) map[string]*catalog {
	t.Helper()
	names, err := filepath.Glob("*.json")
	if err != nil {
		t.Fatal(err)
	}
	cats := map[string]*catalog{}
	for _, name := range names {
		data, err := os.ReadFile(name)
		if err != nil {
			t.Fatal(err)
		}
		lang := strings.TrimSuffix(name, ".json")
		c, err := parseCatalog(lang, data)
		if err != nil {
			t.Fatal(err)
		}
		cats[lang] = c
	}
	return cats
}

func TestCatalogs(t *testing.T) {
	cats := readCatalogs(t)
	for _, lang := range requiredLangs {
		if cats[lang] == nil {
			t.Errorf("no %s.json (docs/DESIGN.md §10)", lang)
		}
	}
	for _, p := range checkCatalogs(cats, sourceLang) {
		t.Error(p)
	}
	if got := Catalog.Languages(); !slices.Equal(got, requiredLangs) {
		t.Errorf("the embedded catalog has %v, want %v: run go generate ./internal/ui/locales", got, requiredLangs)
	}
}

// checkCatalogs must catch what §12 level 1 ③ lists; a check that cannot
// fail guards nothing.
func TestCheckCatalogsCatchesProblems(t *testing.T) {
	mustParse := func(lang, data string) *catalog {
		c, err := parseCatalog(lang, []byte(data))
		if err != nil {
			t.Fatal(err)
		}
		return c
	}
	good := `{
		"@@locale": "en",
		"hello": "Hello, {name}!", "@hello": {"description": "d"},
		"files": "{n, plural, one {# file} other {# files}}", "@files": {"description": "d"},
		"who": "{g, select, a {A} b {B} other {C}}", "@who": {"description": "d"}
	}`
	goodZh := `{"hello": "你好，{name}！", "files": "{n, plural, other {# 个文件}}", "who": "{g, select, a {甲} b {乙} other {丙}}", "mygo.ok": "确定"}`
	if p := checkCatalogs(map[string]*catalog{"en": mustParse("en", good), "zh-Hans": mustParse("zh-Hans", goodZh)}, "en"); len(p) > 0 {
		t.Fatalf("good catalogs: %v", p)
	}

	for _, tc := range []struct {
		name, en, zh, want string
	}{
		{"empty translation", good, strings.Replace(goodZh, `"你好，{name}！"`, `" "`, 1), "hello is empty"},
		{"empty source", strings.Replace(good, `"Hello, {name}!"`, `""`, 1), strings.Replace(goodZh, "，{name}", "", 1), "en.json: hello is empty"},
		{"missing translation", good, `{"hello": "你好，{name}！", "who": "{g, select, a {甲} b {乙} other {丙}}"}`, "missing files"},
		{"argument renamed", good, strings.Replace(goodZh, "{name}", "{who}", 1), "hello has arguments [who]"},
		{"argument dropped", good, strings.Replace(goodZh, "，{name}", "", 1), "hello has arguments []"},
		{"source without description", strings.Replace(good, `"@hello": {"description": "d"},`, "", 1), goodZh, "hello has no @hello"},
		{"empty description", strings.Replace(good, `"@hello": {"description": "d"}`, `"@hello": {"description": " "}`, 1), goodZh, "empty description"},
		{"plural lacks a category", strings.Replace(good, "one {# file} ", "", 1), goodZh, `lacks the case "one"`},
		{"exact cases are extra, not missing", good, strings.Replace(goodZh, "{n, plural, other {# 个文件}}", "{n, plural, =1 {一个文件} other {# 个文件}}", 1), ""},
		{"plural without other", good, strings.Replace(goodZh, "{n, plural, other {# 个文件}}", "{n, plural, =1 {一个文件}}", 1), "files:"},
		{"select case missing", good, strings.Replace(goodZh, "b {乙} ", "", 1), `lacks the case "b"`},
		{"extra key", good, strings.Replace(goodZh, `"mygo.ok"`, `"stray": "x", "mygo.ok"`, 1), "stray is not in the source"},
		{"wrong @@locale", good, `{"@@locale": "zh-Hant", ` + goodZh[1:], `@@locale is "zh-Hant"`},
		{"unparsable", good, strings.Replace(goodZh, "{name}", "{name", 1), "hello:"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			p := checkCatalogs(map[string]*catalog{"en": mustParse("en", tc.en), "zh-Hans": mustParse("zh-Hans", tc.zh)}, "en")
			if tc.want == "" {
				if len(p) > 0 {
					t.Errorf("want no problems, got %v", p)
				}
				return
			}
			if !slices.ContainsFunc(p, func(s string) bool { return strings.Contains(s, tc.want) }) {
				t.Errorf("want a problem containing %q, got %v", tc.want, p)
			}
		})
	}
}

// §10 rule 6: MyGo's "好" reads as "OK, got it" in a dialog; Windows says
// "确定". The override goes through the same lookup MyGo's own strings do.
func TestMygoStringsOverridden(t *testing.T) {
	lib, err := i18n.NewLibraryCatalog(fstest.MapFS{"en.json": {Data: []byte(`{"ok": "OK"}`)}}, "en", "mygo")
	if err != nil {
		t.Fatal(err)
	}
	for _, tc := range []struct{ locale, want string }{{"zh-Hans", "确定"}, {"zh-CN", "确定"}, {"en", "OK"}} {
		if got := lib.Format(tc.locale, "ok", nil); got != tc.want {
			t.Errorf("mygo.ok in %s = %q, want %q", tc.locale, got, tc.want)
		}
	}
}

// Windows reports zh-CN; it must resolve to the zh-Hans catalog (§10).
func TestWindowsChineseResolves(t *testing.T) {
	if got, want := In("zh-CN").ConnDisconnected(), "已断开"; got != want {
		t.Errorf("zh-CN says %q, want %q", got, want)
	}
	if got, want := In("zh-Hans-CN").ConnReconnecting(3, 8), "连接断开，正在重连（第 3 次，8 秒后）"; got != want {
		t.Errorf("zh-Hans-CN says %q, want %q", got, want)
	}
	if got, want := In("en-GB").ConnReconnecting(1, 1), "Disconnected. Reconnecting (attempt 1, in 1 second)…"; got != want {
		t.Errorf("en-GB says %q, want %q", got, want)
	}
}

// A view that says its messages through In(c.Locale()) follows the
// window's language, as ui.Tester.SetLocale sets it (§10 "在 view 里",
// §12 level 2 ②). Under en-XA every message is bracketed; text a view
// writes without the catalog stays plain, which is what the screenshot
// tests look for.
func TestViewFollowsWindowLocale(t *testing.T) {
	view := func(c *ui.Context) {
		tx := In(c.Locale())
		ui.Column(c).Children(func() {
			ui.Text(c, tx.ConnReconnecting(3, 8))
			ui.Button(c, tx.ConnRetryNow())
			ui.Text(c, tx.TerminalOffline())
		})
	}
	tt := ui.NewTester(view, 640, 200)
	for _, tc := range []struct {
		locale string
		want   []string
	}{
		{"", []string{"Disconnected. Reconnecting (attempt 3, in 8 seconds)…", "Retry now", "Disconnected. Input won't be sent."}},
		{"zh-Hans", []string{"连接断开，正在重连（第 3 次，8 秒后）", "立即重试", "连接断开，输入不会发送"}},
	} {
		tt.SetLocale(tc.locale)
		if got := tt.Texts(); !slices.Equal(got, tc.want) {
			t.Errorf("locale %q: texts %q, want %q", tc.locale, got, tc.want)
		}
	}

	tt.SetLocale(i18n.PseudoAccents)
	texts := tt.Texts()
	if len(texts) != 3 {
		t.Fatalf("en-XA: texts %q, want 3", texts)
	}
	for _, s := range texts {
		if !strings.HasPrefix(s, "[") || !strings.HasSuffix(s, "]") {
			t.Errorf("en-XA: %q is not pseudo-localized", s)
		}
	}
}

// §12 level 1 ③: catalog_gen.go is what mygo generate writes for the
// catalogs as they are. The catalogs are copied to a temporary directory
// and generated there, so the test writes nothing in the repository.
func TestGeneratedCodeIsCurrent(t *testing.T) {
	goBin, err := exec.LookPath("go")
	if err != nil {
		t.Skip("go not on PATH")
	}
	root := moduleRoot(t)
	var cfg struct {
		I18n struct {
			Dir    string `json:"dir"`
			Source string `json:"source"`
		} `json:"i18n"`
	}
	data, err := os.ReadFile(filepath.Join(root, "mygo.json"))
	if err != nil {
		t.Fatal(err)
	}
	if err := json.Unmarshal(data, &cfg); err != nil {
		t.Fatalf("mygo.json: %v", err)
	}
	here, err := os.Getwd()
	if err != nil {
		t.Fatal(err)
	}
	if rel, _ := filepath.Rel(root, here); filepath.ToSlash(rel) != cfg.I18n.Dir {
		t.Fatalf("mygo.json says the catalogs are in %q, this package is %q", cfg.I18n.Dir, rel)
	}

	tmp := t.TempDir()
	// main is left out: the accessors do not depend on it, and the
	// temporary directory has no application.
	tmpCfg, _ := json.Marshal(map[string]any{"i18n": cfg.I18n})
	if err := os.WriteFile(filepath.Join(tmp, "mygo.json"), tmpCfg, 0o644); err != nil {
		t.Fatal(err)
	}
	out := filepath.Join(tmp, filepath.FromSlash(cfg.I18n.Dir))
	if err := os.MkdirAll(out, 0o755); err != nil {
		t.Fatal(err)
	}
	files, _ := filepath.Glob("*.json")
	files = append(files, "doc.go") // names the package
	for _, name := range files {
		b, err := os.ReadFile(name)
		if err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(out, name), b, 0o644); err != nil {
			t.Fatal(err)
		}
	}

	// Run from the module root, so that go run takes mygo's version from
	// go.mod, the same that go generate uses.
	cmd := exec.Command(goBin, "run", "github.com/egoist/mygo/cmd/mygo", "generate", tmp)
	cmd.Dir = root
	if b, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("mygo generate: %v\n%s", err, b)
	}
	want, err := os.ReadFile(filepath.Join(out, "catalog_gen.go"))
	if err != nil {
		t.Fatal(err)
	}
	got, err := os.ReadFile("catalog_gen.go")
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.Equal(got, want) {
		t.Error("catalog_gen.go is out of date: run go generate ./internal/ui/locales and commit it")
	}
}

// moduleRoot finds the directory of go.mod above this package.
func moduleRoot(t *testing.T) string {
	t.Helper()
	dir, err := os.Getwd()
	if err != nil {
		t.Fatal(err)
	}
	for {
		if _, err := os.Stat(filepath.Join(dir, "go.mod")); err == nil {
			return dir
		}
		parent := filepath.Dir(dir)
		if parent == dir {
			t.Fatal("go.mod not found")
		}
		dir = parent
	}
}
