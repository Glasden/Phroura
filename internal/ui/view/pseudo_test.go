package view

import (
	"reflect"
	"regexp"
	"strings"
	"testing"

	"github.com/egoist/mygo/i18n"
	"github.com/egoist/mygo/ui"

	"phroura/internal/ui/theme"
	"phroura/internal/ui/uitest"
)

// TestPseudoLocalized checks that every text of the reference screens in
// en-XA is pseudo-localized, so came from the catalog, unless it is data
// (DESIGN.md §12 level 2 ②): what the model holds, the fake terminal's
// lines, numbers and times, and the few names that are never translated.
func TestPseudoLocalized(t *testing.T) {
	env := uitest.Env{Dark: true, Locale: "en-XA"}
	for _, sc := range screens {
		t.Run(sc.name, func(t *testing.T) {
			var m *Model
			tt := uitest.New(t, env, sc.w, sc.h, func(c *ui.Context, tok *theme.Tokens) {
				if m == nil {
					m = sc.model(t, lang(env.Locale), c.Now())
				}
				if sc.draw != nil {
					sc.draw(c, tok, m)
					return
				}
				Window(c, m)
			})
			tt.Frame()
			if sc.act != nil {
				sc.act(tt)
			}
			data := modelText(m)
			for _, state := range []string{"pending", "allowed"} {
				for _, ln := range claudeSession(lang(env.Locale), state) {
					var b strings.Builder
					for _, s := range ln {
						b.WriteString(s.text)
					}
					data = append(data, b.String())
				}
			}
			for _, lines := range stackScreens(lang(env.Locale)) {
				for _, ln := range lines {
					var b strings.Builder
					for _, s := range ln {
						b.WriteString(s.text)
					}
					data = append(data, b.String())
				}
			}
			// The context ring's sample line is what an agent's record says, and so
			// are the agents' own words in the cards' sample.
			for _, w := range chatRingSampleWhere {
				data = append(data, w.words)
			}
			data = append(data, chatCardsSampleData...)
			// The terminal font's sample is what a terminal shows.
			for _, ln := range monoLines {
				var b strings.Builder
				for _, s := range ln {
					b.WriteString(s.text)
				}
				data = append(data, b.String())
			}
			for _, s := range tt.Texts() {
				if !strings.Contains(s, "[") && !isData(s, data) {
					t.Errorf("%q is neither pseudo-localized nor data", s)
				}
			}
		})
	}
}

// neverTranslated are texts Phroura shows as they are in every language
// (§10): its name, key names, and language names in their own language.
var neverTranslated = []string{"Phroura", "Esc", "Enter", i18n.Autonym("zh-Hans"), i18n.Autonym("en")}

var (
	noLetters = regexp.MustCompile(`^[^\pL]*$`)
	timeOfDay = regexp.MustCompile(`^\d{1,2}:\d{2}(\s?[AP]M)?$`)
	monthDay  = regexp.MustCompile(`^[A-Z][a-z]{2,3}\.? \d{1,2}$`)                           // CLDR's MMMd, as "Oct 31"
	dayTime   = regexp.MustCompile(`^[A-Z][a-z]{2,3}\.? \d{1,2}, \d{1,2}:\d{2}(\s?[AP]M)?$`) // MMMdjm, as "Oct 31, 3:21 PM"
	fileSize  = regexp.MustCompile(`^[\d.,]+\s?(B|KB|MB|GB)$`)
	gitStatus = regexp.MustCompile(`^[MADR?]$`)
	version   = regexp.MustCompile(`^helper \d+\.\d+\.\d+$`)
	keyChord  = regexp.MustCompile(`^(Ctrl\+|Shift\+|Alt\+)+\S+$`)
)

// isData reports whether s is data rather than Phroura's own text: in the
// model, or made of parts of it joined by " · ", or with no letters.
func isData(s string, data []string) bool {
	s = strings.TrimPrefix(strings.TrimSpace(s), "· ")
	switch {
	case noLetters.MatchString(s), timeOfDay.MatchString(s), monthDay.MatchString(s), dayTime.MatchString(s), fileSize.MatchString(s),
		gitStatus.MatchString(s), version.MatchString(s), keyChord.MatchString(s):
		return true
	}
	for _, w := range neverTranslated {
		if s == w {
			return true
		}
	}
	for _, part := range strings.Split(s, " · ") {
		found := false
		for _, d := range data {
			// A shortened value keeps pieces of it around an ellipsis:
			// its start, or its start and end (a path's middle).
			found = true
			for _, piece := range strings.Split(part, "…") {
				if !strings.Contains(d, piece) {
					found = false
					break
				}
			}
			if found {
				break
			}
		}
		if !found {
			return false
		}
	}
	return true
}

// modelText returns every string the model holds.
func modelText(m *Model) []string {
	var out []string
	var walk func(v reflect.Value)
	walk = func(v reflect.Value) {
		switch v.Kind() {
		case reflect.String:
			if v.String() != "" {
				out = append(out, v.String())
			}
		case reflect.Pointer, reflect.Interface:
			if !v.IsNil() {
				walk(v.Elem())
			}
		case reflect.Struct:
			for i := range v.NumField() {
				if v.Type().Field(i).IsExported() {
					walk(v.Field(i))
				}
			}
		case reflect.Slice, reflect.Array:
			for i := range v.Len() {
				walk(v.Index(i))
			}
		case reflect.Map:
			for _, k := range v.MapKeys() {
				walk(k)
				walk(v.MapIndex(k))
			}
		}
	}
	walk(reflect.ValueOf(m))
	return out
}
