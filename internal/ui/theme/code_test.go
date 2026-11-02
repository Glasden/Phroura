package theme

import (
	"fmt"
	"reflect"
	"testing"

	"github.com/egoist/mygo/ui"

	"phroura/internal/ui/theme/colorx"
)

// The editor fills a zero color of its theme from its own default theme,
// GitHub's colors: every field must be set (AGENTS.md invariant 9).
func TestCodeThemeComplete(t *testing.T) {
	for _, v := range variants() {
		th := reflect.ValueOf(*v.tok.Code.Theme)
		for i := 0; i < th.NumField(); i++ {
			f := th.Type().Field(i)
			if f.Name == "Tokens" {
				continue
			}
			if c := th.Field(i).Interface().(ui.Color); c == (ui.Color{}) {
				t.Errorf("%s: Code.Theme.%s is unset", v.name, f.Name)
			}
		}
		for k, s := range v.tok.Code.Theme.Tokens {
			if s.Color == (ui.Color{}) {
				t.Errorf("%s: Code.Theme.Tokens[%d] is unset", v.name, k)
			}
		}
	}
}

// §9.11.3: code reads on the island, on the line under the caret, on the
// line a link went to as it rests, on selected text and on the
// placeholders of hidden characters.
func TestCodeContrast(t *testing.T) {
	for _, v := range variants() {
		code := v.tok.Code
		th := code.Theme
		bgs := []ui.Color{
			th.Background,
			colorx.Over(th.ActiveLine, th.Background),
			colorx.Over(code.TargetRest, th.Background),
		}
		for k, s := range th.Tokens {
			requireContrast(t, v, fmt.Sprintf("code token %d", k), s.Color, bgs, MinTextContrast)
		}
		requireContrast(t, v, "line numbers", th.LineNumber, bgs[:1], MinTextContrast)
		requireContrast(t, v, "active line number", th.ActiveLineNumber, bgs[1:2], MinTextContrast)
		requireContrast(t, v, "code on the target line", th.Text, []ui.Color{colorx.Over(code.Target, th.Background)}, MinTextContrast)
		requireContrast(t, v, "code on a selection", th.Text, []ui.Color{colorx.Over(th.Selection, th.Background)}, MinTextContrast)
		requireContrast(t, v, "hidden character placeholder", th.Text, []ui.Color{colorx.Over(code.Hidden, th.Background)}, MinTextContrast)
	}
}
