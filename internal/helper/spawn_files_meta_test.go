package helper

import (
	"strings"
	"testing"

	"phroura/internal/proto"
)

// TestSpawnJSONReadsAFullMeta: a delegation's meta.json with every write and check
// it may have, escaped by JSON, is read whole.
func TestSpawnJSONReadsAFullMeta(t *testing.T) {
	e := delegateCLIEnv(t)
	m := delegateCLIMeta(e, 912, "task")
	for range proto.MaxDelegationChecks {
		m.Checks = append(m.Checks, strings.Repeat("&", proto.MaxDelegationCheckBytes))
	}
	for range proto.MaxDelegationWrites {
		m.Writes = append(m.Writes, strings.Repeat("<", proto.MaxDelegationWritesBytes))
	}
	delegateCLIWriteMeta(t, e, m, "")
	root, err := spawnDirectory(e, m.ID)
	if err != nil {
		t.Fatal(err)
	}
	defer root.Close()
	var got proto.SpawnMeta
	if !spawnJSON(root, proto.SpawnMetaFile, &got) || len(got.Checks) != proto.MaxDelegationChecks || len(got.Writes) != proto.MaxDelegationWrites {
		t.Fatal("meta.json was not read")
	}
}
