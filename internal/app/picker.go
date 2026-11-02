package app

import (
	"context"
	"path"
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
	picker.Dir, picker.Home = dir, a.serverHome
	picker.State, picker.Skeleton, picker.Dirs = view.BrowseLoading, false, nil
	picker.Recent = a.pickerRecent()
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
			picker.Home, picker.Recent = a.serverHome, a.pickerRecent()
		})
	})
}

func (a *App) pickerRecent() []view.RecentDir {
	counts := make(map[string]int)
	for _, session := range a.history {
		if serverPath(session.CWD) {
			counts[path.Clean(session.CWD)]++
		}
	}
	recent := make([]view.RecentDir, 0, len(counts))
	for dir, n := range counts {
		recent = append(recent, view.RecentDir{Dir: dir, Sessions: n})
	}
	slices.SortFunc(recent, func(a, b view.RecentDir) int {
		if a.Sessions != b.Sessions {
			return b.Sessions - a.Sessions
		}
		return strings.Compare(a.Dir, b.Dir)
	})
	return recent[:min(8, len(recent))]
}
