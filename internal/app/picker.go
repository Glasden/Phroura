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
	picker.Dir, picker.Home = dir, a.serverHome
	picker.State, picker.Skeleton, picker.Dirs = view.BrowseLoading, false, nil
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
