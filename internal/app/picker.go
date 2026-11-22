package app

import (
	"context"
	"slices"
	"strings"
	"time"

	"phroura/internal/ui/view"
)

func (a *App) pickerGo(dir string) {
	if dir == "" {
		dir = a.serverHome
	}
	picker := a.m.Picker
	if picker == nil {
		picker = &view.DirPicker{}
		a.m.Picker = picker
	}
	a.pickerGeneration++
	generation := a.pickerGeneration
	picker.Seq = generation
	picker.Dir, picker.Home = dir, a.serverHome
	picker.State, picker.Skeleton, picker.Dirs, picker.Problem = view.BrowseLoading, false, nil, view.BrowseOK
	current := func() bool {
		return !a.shutdown && a.m.Picker == picker && picker.Dir == dir && a.pickerGeneration == generation
	}
	c := a.current
	if !serverPath(dir) || c == nil || !a.live(c) || c.files == nil {
		picker.State = view.BrowseFailed
		return
	}
	// Keep dir exactly as assigned for the identity check; ReadDir cleans it.
	slow := a.after(300*time.Millisecond, func() {
		if current() && a.live(c) && picker.State == view.BrowseLoading {
			picker.Skeleton = true
		}
	})
	a.worker(func() {
		ctx, cancel := context.WithTimeout(c.ctx, fileReadTimeout)
		defer cancel()
		infos, _, err := c.files.ReadDir(ctx, dir, 2000)
		dirs := make([]string, 0, len(infos))
		for _, info := range infos {
			if directory(info) && !strings.HasPrefix(info.Name, ".") {
				dirs = append(dirs, info.Name)
			}
		}
		slices.SortFunc(dirs, compareBrowseNames)
		a.o.Platform.Post(func() {
			slow()
			if !current() || !a.live(c) {
				return
			}
			picker.Skeleton = false
			if err != nil {
				picker.State = browseError(err)
				return
			}
			picker.Dirs, picker.State = dirs, view.BrowseLoaded
			picker.Home = a.serverHome
		})
	})
}

// pickerMkdir makes dir, the folder the picker shows missing, and the
// missing ones above it, with the server's umask, as the user confirmed in
// the picker (§9.13); then the picker lists it, for the view to choose it.
// Only that confirmation reaches it, from App.do: nothing an agent sends
// makes a folder this way (AGENTS.md invariant 4,
// TestBrowseWritesOnlyFromTheUser).
func (a *App) pickerMkdir(dir string) {
	picker := a.m.Picker
	if picker == nil || picker.Dir != dir || picker.State != view.BrowseNotFound || !serverPath(dir) {
		return
	}
	c := a.current
	if c == nil || !a.live(c) || c.files == nil {
		a.pickerGeneration++
		picker.Seq, picker.Problem = a.pickerGeneration, view.BrowseOffline
		return
	}
	a.pickerGeneration++
	generation := a.pickerGeneration
	picker.Seq = generation
	picker.State, picker.Skeleton, picker.Dirs, picker.Problem = view.BrowseLoading, false, nil, view.BrowseOK
	a.worker(func() {
		ctx, cancel := context.WithTimeout(c.ctx, fileReadTimeout)
		defer cancel()
		err := c.files.MkdirParents(ctx, dir)
		a.o.Platform.Post(func() {
			if a.shutdown || a.m.Picker != picker || picker.Dir != dir || a.pickerGeneration != generation || !a.live(c) {
				return
			}
			if err != nil {
				a.logf("picker mkdir failed (%s)", codeReason(err))
				problem := browseProblem(err)
				if problem == view.BrowseGone {
					// What is in the way is not something that went.
					problem = view.BrowseOtherProblem
				}
				picker.State, picker.Problem = view.BrowseNotFound, problem
				return
			}
			a.pickerGo(dir)
		})
	})
}
