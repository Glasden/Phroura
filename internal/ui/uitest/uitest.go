// Package uitest runs glaterm's interface headless, for the interface
// tests of verification level 2 (docs/DESIGN.md §12): a view runs inside
// widget.Frame, as the app's root view does, with the embedded fonts, in
// the modes and locales the reference screens are taken in.
package uitest

import (
	"image/png"
	"os"
	"path/filepath"
	"testing"

	"github.com/egoist/mygo/ui"

	"glaterm/internal/ui/fonts"
	"glaterm/internal/ui/theme"
	"glaterm/internal/ui/widget"
)

// Env is a mode and a locale.
type Env struct {
	Dark   bool
	Locale string // "zh-Hans", "en" or "en-XA"
}

func (e Env) String() string {
	if e.Dark {
		return "dark-" + e.Locale
	}
	return "light-" + e.Locale
}

// Envs are the modes and locales reference screens are taken in (§12
// level 2): en-XA lengthens text by about 40% to show what it cuts off.
var Envs = []Env{
	{true, "zh-Hans"}, {true, "en"}, {true, "en-XA"},
	{false, "zh-Hans"}, {false, "en"}, {false, "en-XA"},
}

// Option changes how New runs a view.
type Option func(*config)

type config struct {
	settings theme.Settings
	animate  bool
}

// Settings runs the view with the user's settings s in place of the
// defaults.
func Settings(s theme.Settings) Option {
	return func(c *config) { c.settings = s }
}

// Animated keeps animations on. Without it they are off, as the
// "Animations: Reduced" setting turns them off, so that screenshots show
// where things settle.
func Animated() Option {
	return func(c *config) { c.animate = true }
}

// New returns a tester w×h DIPs large that draws view inside widget.Frame,
// in env, after its first frame.
func New(t testing.TB, env Env, w, h int, view func(c *ui.Context, tok *theme.Tokens), opts ...Option) *ui.Tester {
	t.Helper()
	if err := fonts.Register(); err != nil {
		t.Fatalf("register fonts: %v", err)
	}
	var cfg config
	for _, o := range opts {
		o(&cfg)
	}
	s := cfg.settings
	if !cfg.animate {
		s.Motion = theme.MotionReduced
	}
	// The tester draws a first frame as it is made, before the mode and the
	// locale are set: the view starts once they are, so that what it does
	// once (a toast, a field's focus) happens in env.
	ready := false
	tt := ui.NewTester(func(c *ui.Context) {
		if ready {
			widget.Frame(c, s, func(tok *theme.Tokens) { view(c, tok) })
		}
	}, w, h)
	tt.SetDark(env.Dark)
	tt.SetLocale(env.Locale)
	ready = true
	tt.Frame()
	return tt
}

// Save writes the tester's last frame as name.png into the directory
// GLATERM_SHOTS names, to look at, and returns its path; without
// GLATERM_SHOTS it writes nothing and returns "".
func Save(t testing.TB, tt *ui.Tester, name string) string {
	t.Helper()
	dir := os.Getenv("GLATERM_SHOTS")
	if dir == "" {
		return ""
	}
	img := tt.Image()
	if img == nil {
		t.Fatalf("%s: no frame to save", name)
	}
	path := filepath.Join(dir, name+".png")
	f, err := os.Create(path)
	if err != nil {
		t.Fatal(err)
	}
	if err := png.Encode(f, img); err != nil {
		f.Close()
		t.Fatal(err)
	}
	if err := f.Close(); err != nil {
		t.Fatal(err)
	}
	return path
}
