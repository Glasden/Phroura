package app

import (
	"fmt"
	"io/fs"
	"reflect"
	"testing"
	"time"

	"glaterm/internal/proto"
	"glaterm/internal/ui/view"
)

func TestPickerDirectoriesAndRecent(t *testing.T) {
	f := &browseServer{dirs: map[string]fileTestList{"/home/u": {
		fileTestInfo{name: "z", mode: fs.ModeDir}, fileTestInfo{name: "a", mode: fs.ModeDir},
		fileTestInfo{name: ".hidden", mode: fs.ModeDir}, fileTestInfo{name: "file"},
		fileTestInfo{name: "B", mode: fs.ModeSymlink},
	}}, targetDirs: map[string]bool{"/home/u/B": true}}
	a, p, _ := browseApp(t, f)
	a.history = []proto.AgentSession{{CWD: "/z"}, {CWD: "/a"}, {CWD: "/z"}, {CWD: "relative"}, {CWD: ""}}
	for i := range 10 {
		a.history = append(a.history, proto.AgentSession{CWD: fmt.Sprintf("/b%d", i)})
	}
	a.do(view.Action{Kind: view.DoPickerGo})
	picker := a.m.Picker
	until(t, p.drain, func() bool { return picker.State != view.BrowseLoading })
	if picker.State != view.BrowseLoaded || picker.Dir != "/home/u" || picker.Home != "/home/u" || !reflect.DeepEqual(picker.Dirs, []string{"a", "B", "z"}) {
		t.Fatalf("picker=%+v", picker)
	}
	if len(picker.Recent) != 8 || picker.Recent[0] != (view.RecentDir{Dir: "/z", Sessions: 2}) || picker.Recent[1].Dir != "/a" {
		t.Fatalf("recent=%+v", picker.Recent)
	}
}

func TestPickerLateResults(t *testing.T) {
	for _, mode := range []string{"directory", "nil", "pointer", "aba"} {
		t.Run(mode, func(t *testing.T) {
			f := &browseServer{dirs: map[string]fileTestList{"/old": {fileTestInfo{name: "old", mode: fs.ModeDir}}, "/new": {fileTestInfo{name: "new", mode: fs.ModeDir}}}}
			a, p, _ := browseApp(t, f)
			timers := browseTimers(a)
			a.pickerGo("/old")
			old := a.m.Picker
			oldPosts := holdBrowsePosts(a, p)
			(*timers)[0].fn()
			if !old.Skeleton {
				t.Fatal("slow picker did not show skeleton")
			}
			switch mode {
			case "directory":
				a.pickerGo("/new")
				until(t, p.drain, func() bool { return a.m.Picker.State == view.BrowseLoaded })
			case "nil":
				a.m.Picker = nil
			case "pointer":
				a.m.Picker = &view.DirPicker{Dir: "/old", State: view.BrowseFailed}
			case "aba":
				a.pickerGo("/new")
				a.pickerGo("/old")
			}
			a.workers.Wait()
			p.drain()
			for _, post := range oldPosts {
				post()
			}
			switch mode {
			case "directory":
				if a.m.Picker != old || old.Dir != "/new" || !reflect.DeepEqual(old.Dirs, []string{"new"}) || old.Skeleton {
					t.Fatal("late old directory replaced the new listing")
				}
			case "nil":
				if a.m.Picker != nil || old.State != view.BrowseLoading || len(old.Dirs) != 0 {
					t.Fatal("closed picker accepted late result")
				}
			case "pointer":
				if a.m.Picker == old || a.m.Picker.State != view.BrowseFailed || len(a.m.Picker.Dirs) != 0 {
					t.Fatal("new picker accepted old pointer's result")
				}
			case "aba":
				if a.m.Picker != old || old.Dir != "/old" || old.State != view.BrowseLoaded || !reflect.DeepEqual(old.Dirs, []string{"old"}) {
					t.Fatal("returning to directory did not accept current generation")
				}
			}
		})
	}
}

func TestPickerErrorStates(t *testing.T) {
	for _, tc := range []struct {
		dir   string
		state view.BrowseState
	}{{"/missing", view.BrowseNotFound}, {"/denied", view.BrowseNoPermission}, {"/unsafe", view.BrowseFailed}} {
		t.Run(tc.dir, func(t *testing.T) {
			a, p, _ := browseApp(t, &browseServer{})
			a.pickerGo(tc.dir)
			until(t, p.drain, func() bool { return a.m.Picker.State != view.BrowseLoading })
			if a.m.Picker.State != tc.state || a.m.Picker.Skeleton {
				t.Fatalf("picker=%+v", a.m.Picker)
			}
		})
	}
}

func TestPickerStaleSkeletonTimer(t *testing.T) {
	a, p, _ := browseApp(t, &browseServer{dirs: map[string]fileTestList{"/home/u": {}}})
	timers := browseTimers(a)
	a.pickerGo("")
	until(t, p.drain, func() bool { return a.m.Picker.State == view.BrowseLoaded })
	if (*timers)[0].d != 300*time.Millisecond || !(*timers)[0].stopped {
		t.Fatal("picker skeleton timer not stopped")
	}
	(*timers)[0].fn()
	if a.m.Picker.Skeleton {
		t.Fatal("late timer enabled skeleton after loading")
	}
}
