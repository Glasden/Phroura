package helper

import (
	"os"
	"path"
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
	if err := os.WriteFile(name, []byte("garbage"), 0600); err != nil {
		t.Fatal(err)
	}
	claimed, existing, err := c.claimSpawn(testClaimID, spawnClaimPhone, true)
	if err != nil || claimed || existing != nil {
		t.Fatalf("unreadable claim = %v %v %v", claimed, existing, err)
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
