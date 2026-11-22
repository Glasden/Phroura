package app

import (
	"io/fs"
	"os"
	"path"
	"reflect"
	"testing"
	"time"

	"phroura/internal/ui/view"
)

func TestPickerDirectories(t *testing.T) {
	f := &browseServer{dirs: map[string]fileTestList{"/home/u": {
		fileTestInfo{name: "z", mode: fs.ModeDir}, fileTestInfo{name: "a", mode: fs.ModeDir},
		fileTestInfo{name: ".hidden", mode: fs.ModeDir}, fileTestInfo{name: "file"},
		fileTestInfo{name: "B", mode: fs.ModeSymlink},
	}}, targetDirs: map[string]bool{"/home/u/B": true}}
	a, p, _ := browseApp(t, f)
	a.do(view.Action{Kind: view.DoPickerGo})
	picker := a.m.Picker
	until(t, p.drain, func() bool { return picker.State != view.BrowseLoading })
	if picker.State != view.BrowseLoaded || picker.Dir != "/home/u" || picker.Home != "/home/u" || !reflect.DeepEqual(picker.Dirs, []string{"a", "B", "z"}) {
		t.Fatalf("picker=%+v", picker)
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

// TestPickerMkdir makes the folder the picker shows missing, with the ones
// above it, as the user confirmed (§9.13), and lists it; it makes nothing
// the picker does not show missing, and tells why it could not make one.
func TestPickerMkdir(t *testing.T) {
	a, p, _, _, root := writeFixture(t, nil)
	dir := path.Join(root, "new", "game")
	made := func() bool {
		fi, err := os.Stat(dir)
		return err == nil && fi.IsDir()
	}
	// No picker, or one elsewhere: nothing is made.
	a.m.Picker = nil
	a.do(view.Action{Kind: view.DoPickerMkdir, Path: dir})
	a.pickerGo(root)
	until(t, p.drain, func() bool { return a.m.Picker.State != view.BrowseLoading })
	a.do(view.Action{Kind: view.DoPickerMkdir, Path: dir})
	a.workers.Wait()
	p.drain()
	if made() || a.m.Picker.Dir != root || a.m.Picker.State != view.BrowseLoaded {
		t.Fatalf("made unasked: picker %+v", a.m.Picker)
	}
	a.pickerGo(dir)
	until(t, p.drain, func() bool { return a.m.Picker.State != view.BrowseLoading })
	if a.m.Picker.State != view.BrowseNotFound {
		t.Fatalf("missing: %+v", a.m.Picker)
	}
	a.do(view.Action{Kind: view.DoPickerMkdir, Path: dir})
	if a.m.Picker.State != view.BrowseLoading {
		t.Fatalf("while made: %+v", a.m.Picker)
	}
	until(t, p.drain, func() bool { return a.m.Picker.State != view.BrowseLoading })
	if !made() || a.m.Picker.Dir != dir || a.m.Picker.State != view.BrowseLoaded || a.m.Picker.Problem != view.BrowseOK {
		t.Fatalf("made: %v, picker %+v", made(), a.m.Picker)
	}

	if os.Geteuid() == 0 {
		t.Skip("root writes anywhere")
	}
	locked := path.Join(root, "locked")
	if err := os.Mkdir(locked, 0o555); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.Chmod(locked, 0o755) })
	denied := path.Join(locked, "x")
	a.pickerGo(denied)
	until(t, p.drain, func() bool { return a.m.Picker.State != view.BrowseLoading })
	a.do(view.Action{Kind: view.DoPickerMkdir, Path: denied})
	until(t, p.drain, func() bool { return a.m.Picker.State != view.BrowseLoading })
	if a.m.Picker.State != view.BrowseNotFound || a.m.Picker.Problem != view.BrowseDenied {
		t.Fatalf("denied: %+v", a.m.Picker)
	}
	// Going on clears it.
	a.pickerGo(root)
	if a.m.Picker.Problem != view.BrowseOK {
		t.Fatalf("problem stayed: %+v", a.m.Picker)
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
