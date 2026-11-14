package delegation

import (
	"reflect"
	"testing"

	"phroura/internal/proto"
)

func TestAttributeWrites(t *testing.T) {
	changes := []proto.DelegationChange{{Path: "go/self.go"}, {Path: "dart/lib/a.dart"}, {Path: "dart/test/x.dart"}, {Path: "elsewhere"}}
	others := []WritesScope{{Name: "dart", CWD: "/tree/dart", Writes: []string{"lib/**/*.dart", "test/"}}, {Name: "dart", CWD: "/tree", Writes: []string{"no-match"}}, {Name: "alpha", CWD: "/another", Writes: []string{"**"}}}
	for _, readOnly := range []bool{false, true} {
		git := &proto.DelegationGit{Changed: changes}
		writes := []string{"*.go"}
		wantOutside := []string{"elsewhere"}
		if readOnly {
			writes = nil
			wantOutside = []string{"go/self.go", "elsewhere"}
		}
		AttributeWrites(git, "/tree", "/tree/go", writes, others)
		if !git.Shared || !reflect.DeepEqual(git.SharedWith, []string{"alpha", "dart"}) || !reflect.DeepEqual(git.OthersWrites, []string{"dart/lib/a.dart", "dart/test/x.dart"}) || !reflect.DeepEqual(git.OutsideWrites, wantOutside) || !reflect.DeepEqual(git.Changed, changes) {
			t.Fatalf("readOnly=%v facts=%+v", readOnly, git)
		}
		// Reclassification is idempotent, including when another scope disappears.
		AttributeWrites(git, "/tree", "/tree/go", writes, nil)
		if git.SharedWith == nil || git.OthersWrites == nil || len(git.OthersWrites) != 0 {
			t.Fatal("empty fields must be []")
		}
	}
	// The round's own scope wins even if another writer covers the same path.
	git := &proto.DelegationGit{Changed: changes}
	AttributeWrites(git, "/tree", "/tree", []string{"**"}, others)
	if len(git.OthersWrites) != 0 || len(git.OutsideWrites) != 0 {
		t.Fatal("own writes were attributed to others")
	}
}
