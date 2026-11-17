package proto

import (
	"os"
	"strings"
	"testing"
	"unicode/utf8"
)

func TestLaunchSessionNameProtocolTable(t *testing.T) {
	doc, err := os.ReadFile("../../docs/protocol.md")
	if err != nil {
		t.Fatal(err)
	}
	section := strings.Split(string(doc), "### 6.26 ")[1]
	count := 0
	for _, line := range strings.Split(section, "\n") {
		cols := strings.Split(line, "|")
		if len(cols) != 5 || !strings.Contains(cols[3], "`ph-") {
			continue
		}
		field := func(s string) string {
			a := strings.Index(s, "`")
			b := strings.LastIndex(s, "`")
			if a < 0 || b <= a {
				return ""
			}
			return s[a+1 : b]
		}
		cwd, taken, want := field(cols[1]), field(cols[2]), field(cols[3])
		got := SessionName(SessionFolder(cwd, "/home/u"), func(name string) bool { return name == taken })
		if got != want {
			t.Errorf("%q: got %q, want %q", cwd, got, want)
		}
		count++
	}
	if count != 5 {
		t.Fatalf("table rows = %d", count)
	}
}

func TestLaunchSessionNameRules(t *testing.T) {
	for project, want := range map[string]string{
		"/": "ph-root-1", "~": "ph-home-1", "...": "ph-home-1",
		"_a.b:c~d/e#f$g\\h i\tj\u202ek_": "ph-a_b_c_d_e_f_g_h_i_j_k-1",
		"项目":                             "ph-项目-1",
	} {
		if got := SessionName(project, func(string) bool { return false }); got != want {
			t.Errorf("%q: %q != %q", project, got, want)
		}
	}
	for _, project := range []string{"a\uFFFDb", "a\xffb", "a\u2066b\u200bc", "\x00\x7f\u0085", "\xff", "$\\", "a\u3000b", "～/#"} {
		if got := SessionName(project, func(string) bool { return false }); !ValidNewSessionName(got) || strings.ContainsAny(got, "~/#") {
			t.Errorf("%q: %q is not a new session's name", project, got)
		}
	}
	if got := SessionName("a\uFFFDb\xffc", func(string) bool { return false }); got != "ph-a_b_c-1" {
		t.Errorf("replacement characters: %q", got)
	}
	name := SessionName(strings.Repeat("中", 100), func(s string) bool { return strings.HasSuffix(s, "-1") })
	if utf8.RuneCountInString(name) != MaxSessionNameLen || !strings.HasSuffix(name, "-2") {
		t.Fatalf("long name = %q", name)
	}
	if SessionFolder("/home/u", "/home/u/") != "~" || SessionFolder("/home/u/proj", "/home/u") != "proj" {
		t.Fatal("folder rules changed")
	}
}
