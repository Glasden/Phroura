package e2e

import (
	"bytes"
	"encoding/base64"
	"image"
	"image/color"
	"image/png"
	"os"
	"path/filepath"
	"testing"
	"time"

	"phroura/internal/drive"
)

// zoomSettle is how long what is to stay as it is has to change.
const zoomSettle = 2 * time.Second

// putImage writes a wide PNG on the server at file, a path the shell expands.
func (s *server) putImage(file string) {
	s.t.Helper()
	img := image.NewRGBA(image.Rect(0, 0, 1600, 400))
	for y := range 400 {
		for x := range 1600 {
			img.SetRGBA(x, y, color.RGBA{uint8(x / 8), uint8(y / 2), 160, 255})
		}
	}
	var b bytes.Buffer
	if err := png.Encode(&b, img); err != nil {
		s.t.Fatal(err)
	}
	s.must("printf %s " + base64.StdEncoding.EncodeToString(b.Bytes()) + " | base64 -d > " + file)
}

// TestImageEnlarges runs the setting that enlarges images against real files
// (DESIGN §9.11.4): an image the agent opens stays in the background, the
// terminal keeping the keys (AGENTS.md invariant 4), until the user first
// picks its tab; one the user opens in the folder enlarges at once. It copies
// nothing: the clipboard is the user's.
func TestImageEnlarges(t *testing.T) {
	r := newRig(t)
	r.srv.project()
	r.srv.putImage(projDir + "/agent.png")
	r.srv.putImage(projDir + "/user.png")
	if err := os.MkdirAll(r.data, 0o755); err != nil {
		t.Fatal(err)
	}
	settings := `{"version":1,"preview":{"autoChanges":false,"autoZoomImage":true}}`
	if err := os.WriteFile(filepath.Join(r.data, "settings.json"), []byte(settings), 0o644); err != nil {
		t.Fatal(err)
	}
	w := r.connect(projSession)
	folder := tabOf("proj")
	w.chosen("the project's folder", folder)
	w.FocusOn("the terminal", isTerm(projSession))
	view := drive.ByLabel(tx.ImageZoomClose())

	// The agent's image: a tab beside the folder, nothing else moves.
	r.srv.inPane(projSession, helper+" open agent.png").expect(0)
	agent := tabOf("agent.png")
	w.Shown("the agent's tab", agent)
	time.Sleep(zoomSettle)
	w.chosen("the folder, the agent's image open", folder)
	w.FocusOn("the terminal", isTerm(projSession))
	w.Gone("the view, for what the agent opened", view)

	// The user picks it: the first time it enlarges, with the image read.
	w.Click(agent)
	w.Shown("the view, the tab picked", view)
	w.Shown("the image in the view", drive.ByLabel(tx.ImageCopy()))
	w.Key("Escape")
	w.Gone("the view, closed", view)
	w.chosen("the agent's tab, under the view", agent)

	// The second time it stays in its tab.
	w.Click(folder)
	w.chosen("the folder", folder)
	w.Click(agent)
	w.chosen("the agent's tab again", agent)
	time.Sleep(zoomSettle)
	w.Gone("the view, the tab picked again", view)

	// What the user opens enlarges at once.
	w.Click(folder)
	w.Shown("the file in the folder", drive.ByKey("user.png"))
	w.Click(drive.ByKey("user.png"))
	w.Shown("the view, the file opened", view)
	w.Shown("the image in the view", drive.ByLabel(tx.ImageCopy()))
	w.Key("Escape")
	w.Gone("the view, closed", view)
	w.chosen("the file's tab", tabOf("user.png"))
}
