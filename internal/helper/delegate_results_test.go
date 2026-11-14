package helper

import (
	"fmt"
	"os"
	"path"
	"reflect"
	"strings"
	"testing"
	"time"

	"phroura/internal/delegation"
	"phroura/internal/proto"
)

func TestDelegateResultsSharedDelegations(t *testing.T) {
	e := delegateCLIEnv(t)
	meta := delegateCLIMeta(e, 1200, "self")
	at := func(offset time.Duration) string { return e.now().Add(offset * time.Minute).Format(time.RFC3339Nano) }
	base := proto.FactsSnapshot{At: at(-10), Root: "/tree"}
	end := proto.FactsSnapshot{At: at(-5), Root: "/tree"}
	cases := []struct {
		name                        string
		edit                        func(*proto.SpawnMeta, *proto.FactsSnapshot, *proto.FactsSnapshot)
		missingEnd, badEnd, badBase bool
		want                        bool
	}{
		{name: "overlap", want: true},
		{name: "endpoint", edit: func(_ *proto.SpawnMeta, b, _ *proto.FactsSnapshot) { b.At = at(-5) }, want: true},
		{name: "active", missingEnd: true, want: true},
		{name: "foreign-parent", edit: func(m *proto.SpawnMeta, _, _ *proto.FactsSnapshot) { m.Parent = "$foreign" }, want: true},
		{name: "same-name-foreign", edit: func(m *proto.SpawnMeta, _, _ *proto.FactsSnapshot) { m.Name, m.Parent = meta.Name, "$foreign" }, want: true},
		{name: "own-round", edit: func(m *proto.SpawnMeta, _, _ *proto.FactsSnapshot) { m.Name, m.Round = meta.Name, 2 }},
		{name: "read-only", edit: func(m *proto.SpawnMeta, _, _ *proto.FactsSnapshot) { m.Writes = nil }},
		{name: "not-delegation", edit: func(m *proto.SpawnMeta, _, _ *proto.FactsSnapshot) { m.Round = 0 }},
		{name: "different-tree", edit: func(_ *proto.SpawnMeta, b, _ *proto.FactsSnapshot) { b.Root = "/other" }},
		{name: "before", edit: func(_ *proto.SpawnMeta, b, x *proto.FactsSnapshot) { b.At, x.At = at(-20), at(-11) }},
		{name: "after", edit: func(_ *proto.SpawnMeta, b, x *proto.FactsSnapshot) { b.At, x.At = at(-4), at(-1) }},
		{name: "bad-time", edit: func(_ *proto.SpawnMeta, b, _ *proto.FactsSnapshot) { b.At = "invalid" }},
		{name: "reversed", edit: func(_ *proto.SpawnMeta, b, x *proto.FactsSnapshot) { b.At, x.At = at(-5), at(-10) }},
		{name: "bad-end", badEnd: true},
		{name: "bad-base", badBase: true},
	}
	var wantNames []string
	for i, tc := range cases {
		m := delegateCLIMeta(e, 1201+i, tc.name)
		m.CWD, m.Writes = "/tree/dart", []string{"lib/"}
		b, x := base, end
		if tc.edit != nil {
			tc.edit(&m, &b, &x)
		}
		delegateCLIWriteMeta(t, e, m, "")
		root, err := spawnDirectory(e, m.ID)
		if err != nil {
			t.Fatal(err)
		}
		if tc.badBase {
			err = spawnAtomic(root, proto.SpawnBaseFile, []byte("bad JSON"))
		} else {
			err = spawnWriteJSON(root, proto.SpawnBaseFile, b)
		}
		if err != nil {
			t.Fatal(err)
		}
		if tc.badEnd {
			err = spawnAtomic(root, proto.SpawnEndFile, []byte("bad JSON"))
		} else if !tc.missingEnd {
			err = spawnWriteJSON(root, proto.SpawnEndFile, x)
		}
		if err != nil {
			t.Fatal(err)
		}
		root.Close()
		if tc.want {
			wantNames = append(wantNames, m.Name)
		}
	}
	others := sharedDelegations(e, meta, base, end)
	names := map[string]int{}
	for _, other := range others {
		names[other.Name]++
		if other.CWD != "/tree/dart" || !reflect.DeepEqual(other.Writes, []string{"lib/"}) {
			t.Fatal(other)
		}
	}
	if len(others) != len(wantNames) {
		t.Fatalf("others=%+v want=%v", others, wantNames)
	}
	for _, name := range wantNames {
		if names[name] != 1 {
			t.Fatalf("missing %s: %+v", name, others)
		}
	}
	base.At = "invalid"
	if len(sharedDelegations(e, meta, base, end)) != 0 {
		t.Fatal("invalid own interval")
	}
}

func TestDelegateResultsSameParent(t *testing.T) {
	base := proto.SpawnMeta{Parent: "$3", ParentSocket: "/socket", ServerPid: 10, ServerStart: "100"}
	for _, tc := range []struct {
		field string
		want  bool
	}{{"same", true}, {"pid", false}, {"start", false}, {"socket", false}, {"parent", false}, {"old-pid", true}, {"old-start", true}} {
		other := base
		switch tc.field {
		case "pid":
			other.ServerPid++
		case "start":
			other.ServerStart = "200"
		case "socket":
			other.ParentSocket = "/other"
		case "parent":
			other.Parent = "$4"
		case "old-pid":
			other.ServerPid = 0
		case "old-start":
			other.ServerStart = ""
		}
		if sameDelegationParent(base, other) != tc.want {
			t.Errorf("%s", tc.field)
		}
	}
}

func TestDelegateResultsInlineTextAndJSON(t *testing.T) {
	delegateCLIFast(t)
	for _, status := range []string{"done", "question", "partial", "failed", "no_report"} {
		for _, readOnly := range []bool{false, true} {
			t.Run(fmt.Sprintf("%s-readOnly=%v", status, readOnly), func(t *testing.T) {
				e := delegateCLIEnv(t)
				m := delegateCLIMeta(e, 1230, "task")
				if !readOnly {
					m.Writes = []string{"src/"}
				}
				reply := "STATUS: " + status + "\nShort claim.\n\nActual full report.\n"
				if status == "no_report" {
					reply = "No status\n\nActual full report.\n"
				}
				delegateCLIWriteMeta(t, e, m, reply)
				code, out, stderr := runCLI(t, e, "await", "task", "--timeout", "0")
				wantInline := readOnly || status != "done"
				if code != 0 || strings.Contains(out, "    Actual full report.") != wantInline || strings.Contains(out, "  report: phroura show task\n") == wantInline {
					t.Fatalf("%d %s %s", code, out, stderr)
				}
				code, out, stderr = runCLI(t, e, "await", "task", "--timeout", "0", "--json")
				result := delegateCLIResult(t, out)
				if code != 0 || len(result.Results) != 1 || result.Results[0].Claim.Reply != "" || result.Results[0].Claim.ReplyBytes != len(reply) {
					t.Fatalf("JSON: %d %s %s", code, out, stderr)
				}
				code, out, stderr = runCLI(t, e, "show", "task")
				if code != 0 || !strings.Contains(out, "  report: phroura show task\n\n"+reply) || strings.Contains(out, "  reply (untrusted,") {
					t.Fatalf("show changed: %d %s %s", code, out, stderr)
				}
			})
		}
	}
}

func TestDelegateResultsCloseAbsentBatch(t *testing.T) {
	e := delegateCLIEnv(t)
	diagnostic := "phroura: absent: nothing to close (no delegation of that name here; closed ones are cleaned up)\n"
	code, out, stderr := runCLI(t, e, "close", "absent")
	if code != 0 || out != "" || stderr != diagnostic {
		t.Fatalf("absent: %d %q %q", code, out, stderr)
	}
	foreign := delegateCLIMeta(e, 1240, "foreign")
	foreign.Parent = "$foreign"
	delegateCLIWriteMeta(t, e, foreign, "")
	for _, tc := range []struct {
		targets []string
		want    int
	}{
		{[]string{"absent", "sp_ffffffffffffffff"}, 6},
		{[]string{"foreign", "absent", "sp_ffffffffffffffff"}, 1},
		{[]string{"sp_ffffffffffffffff", "absent", "foreign"}, 6},
	} {
		code, _, stderr := runCLI(t, e, append([]string{"close"}, tc.targets...)...)
		if code != tc.want || !strings.Contains(stderr, diagnostic) {
			t.Fatalf("batch: %d want%d %s", code, tc.want, stderr)
		}
	}
	// A stored round failing the parent identity check remains an error.
	if code, _, _ := runCLI(t, e, "close", foreign.ID); code != 6 {
		t.Fatalf("foreign id=%d", code)
	}
}

// Exercise the complete CLI -> result.json -> Chat path with a read-only fake
// Git executable. No real repository or git mutations are needed.
func TestDelegateResultsSharedFactsReachChat(t *testing.T) {
	delegateCLIFast(t)
	for _, readOnly := range []bool{false, true} {
		t.Run(fmt.Sprintf("readOnly=%v", readOnly), func(t *testing.T) {
			e := delegateCLIEnv(t)
			tree := t.TempDir()
			tool := path.Join(t.TempDir(), "git")
			// Config has no filters; caller is deliberately outside the child's
			// tree, so shared=true must come from the other delegation.
			script := "#!/bin/sh\nfor arg do\n case \"$arg\" in\n config) exit 1;;\n rev-parse) printf '/caller-tree\\n'; exit 0;;\n esac\ndone\nexit 99\n"
			if err := os.WriteFile(tool, []byte(script), 0700); err != nil {
				t.Fatal(err)
			}
			e.LookPath = func(string) (string, error) { return tool, nil }
			m := delegateCLIMeta(e, 1250, "go")
			m.CWD = path.Join(tree, "go")
			if !readOnly {
				m.Writes = []string{"*.go"}
			}
			chatDelegationWrite(t, e, m, delegation.Caller{Conversation: "parent"}, delegation.Caller{}, "STATUS: done\nReport.")
			base := proto.FactsSnapshot{At: e.now().Add(-10 * time.Minute).Format(time.RFC3339Nano), Root: tree, Dirty: map[string]string{"go/self.go": "old", "dart/lib/a.dart": "old", "outside": "old"}}
			end := proto.FactsSnapshot{At: e.now().Add(-5 * time.Minute).Format(time.RFC3339Nano), Root: tree, Dirty: map[string]string{"go/self.go": "new", "dart/lib/a.dart": "new", "outside": "new"}}
			other := delegateCLIMeta(e, 1251, "dart")
			other.Parent, other.CWD, other.Writes = "$foreign", path.Join(tree, "dart"), []string{"lib/"}
			delegateCLIWriteMeta(t, e, other, "")
			for _, meta := range []proto.SpawnMeta{m, other} {
				root, err := spawnDirectory(e, meta.ID)
				if err != nil {
					t.Fatal(err)
				}
				if err := spawnWriteJSON(root, proto.SpawnBaseFile, base); err != nil {
					t.Fatal(err)
				}
				if err := spawnWriteJSON(root, proto.SpawnEndFile, end); err != nil {
					t.Fatal(err)
				}
				root.Close()
			}
			code, out, stderr := runCLI(t, e, "await", "go", "--timeout", "0", "--json")
			result := delegateCLIResult(t, out)
			if code != 0 || len(result.Results) != 1 || result.Results[0].Facts.Git == nil {
				t.Fatalf("%d %s %s", code, out, stderr)
			}
			git := result.Results[0].Facts.Git
			outside := []string{"outside"}
			if readOnly {
				outside = []string{"go/self.go", "outside"}
			}
			if !git.Shared || !reflect.DeepEqual(git.SharedWith, []string{"dart"}) || !reflect.DeepEqual(git.OthersWrites, []string{"dart/lib/a.dart"}) || !reflect.DeepEqual(git.OutsideWrites, outside) || len(git.Changed) != 3 {
				t.Fatalf("facts=%+v", git)
			}
			var cache chatDelegationsCache
			row := chatDelegationOne(t, e, "parent", &cache)
			if row.Changes == nil || !row.Changes.Shared || !reflect.DeepEqual(row.Changes.Outside, outside) {
				t.Fatalf("Chat=%+v", row.Changes)
			}
			code, out, stderr = runCLI(t, e, "await", "go", "--timeout", "0")
			if code != 0 || !strings.Contains(out, "; in others' writes: 1 files (dart); commits: none (shared tree)") {
				t.Fatalf("text: %d %s %s", code, out, stderr)
			}
		})
	}
}
