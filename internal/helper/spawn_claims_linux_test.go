package helper

import (
	"errors"
	"io"
	"os"
	"path"
	"slices"
	"testing"
	"time"
)

const testClaimID = "rq_9f2c4e1a7b3d5f60819a2b3c4d5e6f70"

func TestSpawnClaimFirstWins(t *testing.T) {
	env := testMethodEnv(t)
	c := &cli{env: env}
	claimed, existing, err := c.claimSpawn(testClaimID, spawnClaimPhone, true)
	if err != nil || !claimed || existing != nil {
		t.Fatalf("first claim = %v %v %v", claimed, existing, err)
	}
	claimed, existing, err = c.claimSpawn(testClaimID, spawnClaimDesktop, false)
	if err != nil || claimed || existing == nil || existing.By != spawnClaimPhone || !existing.Allow {
		t.Fatalf("second claim = %v %+v %v", claimed, existing, err)
	}
	home, _ := env.homeDir()
	info, err := os.Lstat(path.Join(home, ".phroura/run/claims", testClaimID))
	if err != nil || info.Mode().Perm() != 0600 {
		t.Fatalf("claim file %v %v", info, err)
	}
	dir, err := os.Lstat(path.Join(home, ".phroura/run/claims"))
	if err != nil || dir.Mode().Perm() != 0700 {
		t.Fatalf("claims dir %v %v", dir, err)
	}
}

type failingSpawnClaimFile struct {
	fail string
	err  error
	ops  []string
}

func (f *failingSpawnClaimFile) operation(name string) error {
	f.ops = append(f.ops, name)
	if f.fail == name {
		return f.err
	}
	return nil
}

func (f *failingSpawnClaimFile) Chmod(os.FileMode) error { return f.operation("chmod") }
func (f *failingSpawnClaimFile) Close() error            { return f.operation("close") }
func (f *failingSpawnClaimFile) Write(p []byte) (int, error) {
	if err := f.operation("write"); err != nil {
		return 0, err
	}
	if f.fail == "short write" {
		return len(p) - 1, nil
	}
	return len(p), nil
}

func TestSpawnClaimFileOperationFailures(t *testing.T) {
	for _, stage := range []string{"chmod", "write", "short write", "close"} {
		t.Run(stage, func(t *testing.T) {
			failure := errors.New("claim operation failed")
			if stage == "short write" {
				failure = io.ErrShortWrite
			}
			f := &failingSpawnClaimFile{fail: stage, err: failure}
			if err := writeSpawnClaim(f, spawnClaim{By: spawnClaimPhone, At: "2026-11-22T08:01:12Z"}); !errors.Is(err, failure) {
				t.Fatalf("claim file error = %v", err)
			}
			want := []string{"chmod", "write", "close"}
			if stage == "chmod" {
				want = []string{"chmod", "close"}
			}
			if !slices.Equal(f.ops, want) {
				t.Fatalf("operations = %v, want %v", f.ops, want)
			}
		})
	}
}

func TestSpawnClaimFailsClosed(t *testing.T) {
	for _, mode := range []string{"bad id", "bad side", "symlinked dir", "open dir"} {
		t.Run(mode, func(t *testing.T) {
			env := testMethodEnv(t)
			c := &cli{env: env}
			home, _ := env.homeDir()
			run := path.Join(home, ".phroura/run")
			if err := os.MkdirAll(run, 0700); err != nil {
				t.Fatal(err)
			}
			os.Chmod(path.Join(home, ".phroura"), 0700)
			id, by := testClaimID, spawnClaimPhone
			switch mode {
			case "bad id":
				id = "rq_7"
			case "bad side":
				by = "agent"
			case "symlinked dir":
				target := t.TempDir()
				os.Chmod(target, 0700)
				if err := os.Symlink(target, path.Join(run, "claims")); err != nil {
					t.Fatal(err)
				}
			case "open dir":
				if err := os.Mkdir(path.Join(run, "claims"), 0755); err != nil {
					t.Fatal(err)
				}
				os.Chmod(path.Join(run, "claims"), 0755)
			}
			if claimed, _, err := c.claimSpawn(id, by, true); err == nil || claimed {
				t.Fatalf("claim = %v %v", claimed, err)
			}
		})
	}
}

func TestSpawnClaimUnreadableAndCleanup(t *testing.T) {
	env := testMethodEnv(t)
	c := &cli{env: env}
	if _, _, err := c.claimSpawn(testClaimID, spawnClaimDesktop, true); err != nil {
		t.Fatal(err)
	}
	home, _ := env.homeDir()
	name := path.Join(home, ".phroura/run/claims", testClaimID)
	for _, data := range []string{
		"garbage\n",
		`{"allow":false,"at":"2026-11-22T08:01:12Z"}` + "\n",
		`{"by":"agent","allow":false,"at":"2026-11-22T08:01:12Z"}` + "\n",
		`{"by":"desktop","at":"2026-11-22T08:01:12Z"}` + "\n",
		`{"by":"desktop","allow":null,"at":"2026-11-22T08:01:12Z"}` + "\n",
		`{"by":"desktop","allow":false}` + "\n",
		`{"by":"desktop","allow":false,"at":"yesterday"}` + "\n",
		`{"by":"desktop","allow":false,"at":"2026-11-22T08:01:12Z"}`,
	} {
		if err := os.WriteFile(name, []byte(data), 0600); err != nil {
			t.Fatal(err)
		}
		claimed, existing, err := c.claimSpawn(testClaimID, spawnClaimPhone, true)
		if err != nil || claimed || existing != nil {
			t.Fatalf("read %q as a valid claim: %v %+v %v", data, claimed, existing, err)
		}
		if _, err := c.standinClaim(testClaimID); err == nil {
			t.Fatalf("stand-in accepted unreadable claim %q", data)
		}
	}
	other := "rq_00000000000000000000000000000001"
	if _, _, err := c.claimSpawn(other, spawnClaimPhone, false); err != nil {
		t.Fatal(err)
	}
	old := env.now().Add(-2 * time.Hour)
	if err := os.Chtimes(name, old, old); err != nil {
		t.Fatal(err)
	}
	c.cleanSpawnClaims()
	if _, err := os.Lstat(name); !os.IsNotExist(err) {
		t.Fatalf("old claim kept: %v", err)
	}
	if _, err := os.Lstat(path.Join(home, ".phroura/run/claims", other)); err != nil {
		t.Fatalf("new claim removed: %v", err)
	}
}
