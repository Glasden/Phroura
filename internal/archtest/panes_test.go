package archtest

import (
	"context"
	"os/exec"
	"strings"
	"testing"
	"time"
)

func TestPanesDependencies(t *testing.T) {
	goPath, err := exec.LookPath("go")
	if err != nil {
		t.Skip("go is not available on PATH")
	}
	root := moduleRoot(t)
	for _, goos := range []string{"linux", "windows"} {
		t.Run(goos, func(t *testing.T) {
			ctx, cancel := context.WithTimeout(context.Background(), time.Minute)
			defer cancel()
			cmd := exec.CommandContext(ctx, goPath, "list", "-deps", "./internal/panes")
			cmd.Dir = root
			cmd.Env = append(cmd.Environ(), "GOOS="+goos, "GOARCH=amd64", "CGO_ENABLED=0")
			output, err := cmd.CombinedOutput()
			if err != nil {
				t.Fatalf("go list panes dependencies: %v\n%s", err, output)
			}
			found := false
			for _, dependency := range strings.Fields(string(output)) {
				found = found || dependency == "phroura/internal/panes"
				if dependency == "github.com/egoist/mygo" || strings.HasPrefix(dependency, "github.com/egoist/mygo/") {
					t.Errorf("ADR-0015: panes depends on UI package %s", dependency)
				}
			}
			if !found {
				t.Fatal("go list did not include phroura/internal/panes")
			}
		})
	}
}
