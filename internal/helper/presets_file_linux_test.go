package helper

import (
	"os"
	"path"
	"strings"
	"testing"

	"phroura/internal/proto"
)

func TestPresetsFileValidationAndSafety(t *testing.T) {
	env := testMethodEnv(t)
	home, _ := env.homeDir()
	base := path.Join(home, ".phroura")
	name := path.Join(base, publishedPresetsName)
	server := newServePeer(t, env)
	server.hello(t)
	preset := standinTestPreset("auto")
	valid := proto.PresetsSetParams{Presets: []proto.PublishedPreset{preset}}
	requireCode(t, server.call(proto.MethodPresetsSet, proto.PresetsSetParams{Presets: []proto.PublishedPreset{preset, preset}}, nil), proto.CodeInvalidParams)
	if _, err := os.Lstat(name); !os.IsNotExist(err) {
		t.Fatal("invalid publication wrote a file")
	}
	protected := "SYNTHETIC_DESKTOP_CHANNEL_TOKEN_FOR_TESTING"
	writeTestFile(t, path.Join(home, proto.RunDir, proto.TokenName), protected)
	withToken := preset
	withToken.SystemPayload = "do not store " + protected
	err := requireCode(t, server.call(proto.MethodPresetsSet, proto.PresetsSetParams{Presets: []proto.PublishedPreset{withToken}}, nil), proto.CodeInvalidParams)
	if strings.Contains(err.Error(), protected) {
		t.Fatal("protected token in error")
	}
	var status proto.PresetsSetResult
	if err := server.call(proto.MethodPresetsSet, valid, &status); err != nil || !status.Changed {
		t.Fatalf("publish %v, %v", status, err)
	}
	info, errStat := os.Lstat(name)
	if errStat != nil || info.Mode() != 0600 {
		t.Fatalf("preset mode %v, %v", info, errStat)
	}
	if err := server.call(proto.MethodPresetsSet, valid, &status); err != nil || status.Changed {
		t.Fatalf("unchanged %v, %v", status, err)
	}
	target := path.Join(home, "untouched")
	writeTestFile(t, target, "unrelated")
	if err := os.Remove(name); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(target, name); err != nil {
		t.Fatal(err)
	}
	requireCode(t, server.call(proto.MethodPresetsSet, valid, nil), proto.CodeInternalError)
	state := &serveState{cli: &cli{env: env}}
	if _, err := state.readPublishedPresets(); err == nil || err.Code != proto.CodeNotReady {
		t.Fatal("unsafe preset file was considered readable")
	}
	raw, errRead := os.ReadFile(target)
	if errRead != nil || string(raw) != "unrelated" {
		t.Fatal("publication touched symlink destination")
	}
}
