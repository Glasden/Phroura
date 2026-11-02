package deploy

import (
	"context"
	"fmt"
	"os"
	"os/exec"
	"os/user"
	"path"
	"runtime"
	"strings"
	"testing"
	"time"

	"github.com/pkg/sftp"

	"phroura/internal/proto"
	"phroura/internal/sshx"
	"phroura/internal/version"
)

// TestIntegration deploys only into its unique directory under home. The
// user's live ~/.phroura and shell configuration are never touched.
func TestIntegration(t *testing.T) {
	if os.Getenv("PHROURA_IT_SSH") != "1" {
		t.Skip("set PHROURA_IT_SSH=1")
	}
	home, err := os.UserHomeDir()
	if err != nil {
		t.Fatal(err)
	}
	u, err := user.Current()
	if err != nil {
		t.Fatal(err)
	}
	keyPath := os.Getenv("PHROURA_IT_KEY")
	if keyPath == "" {
		keyPath = path.Join(home, ".ssh", "phroura_test_ed25519")
	}
	cfg, err := sshx.ParseConfig(strings.NewReader(fmt.Sprintf("Host it\n HostName 127.0.0.1\n User %s\n IdentityFile %s\n", u.Username, keyPath)), home)
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithTimeout(context.Background(), time.Minute)
	defer cancel()
	client, err := sshx.Dial(ctx, cfg, cfg.Lookup("it"), sshx.DialOptions{})
	if err != nil {
		t.Fatal(err)
	}
	defer client.Close()
	bin := path.Join(t.TempDir(), "phroura-helper")
	build := exec.CommandContext(ctx, "go", "build", "-trimpath", "-o", bin, "./cmd/phroura-helper")
	build.Dir = "../.."
	build.Env = append(os.Environ(), "CGO_ENABLED=0", "GOOS=linux", "GOARCH="+runtime.GOARCH)
	if out, err := build.CombinedOutput(); err != nil {
		t.Fatalf("build helper: %v\n%s", err, out)
	}
	b, err := os.ReadFile(bin)
	if err != nil {
		t.Fatal(err)
	}
	base := fmt.Sprintf(".phroura-it-deploy-%d", time.Now().UnixNano())
	sc, err := sftp.NewClient(client)
	if err != nil {
		t.Fatal(err)
	}
	defer sc.Close()
	remoteHome, err := sc.RealPath(".")
	if err != nil {
		t.Fatal(err)
	}
	defer func() {
		s, err := client.NewSession()
		if err != nil {
			t.Error(err)
			return
		}
		defer s.Close()
		if err := s.Run("rm -rf -- " + shellQuote(path.Join(remoteHome, base))); err != nil {
			t.Errorf("remove isolated deployment: %v", err)
		}
	}()
	o := Options{Builds: map[string][]byte{runtime.GOARCH: b}, BinDir: path.Join(base, "bin")}
	first, err := Ensure(ctx, client, o)
	if err != nil || !first.Deployed || first.Version != version.Version || first.Protocol != proto.Version {
		t.Fatalf("first %+v: %v", first, err)
	}
	entries, err := sc.ReadDir(path.Dir(first.Path))
	if err != nil {
		t.Fatal(err)
	}
	if len(entries) != 1 || entries[0].Name() != proto.HelperName {
		t.Fatalf("unexpected deployment files: %v", entries)
	}
	second, err := Ensure(ctx, client, o)
	if err != nil || second.Deployed || second.Version != version.Version {
		t.Fatalf("second %+v: %v", second, err)
	}
	if err := sc.Truncate(first.Path, 16); err != nil {
		t.Fatal(err)
	}
	third, err := Ensure(ctx, client, o)
	if err != nil || !third.Deployed || third.Version != version.Version {
		t.Fatalf("repair %+v: %v", third, err)
	}
}
