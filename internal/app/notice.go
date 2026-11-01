package app

import "glaterm/internal/ui/view"

// notify asks the view for a toast; UI thread only. The same notice asked
// for twice before the view's next frame shows once.
func (a *App) notify(level view.NoticeLevel, text view.NoticeText) {
	if a.shutdown {
		return
	}
	n := view.Notice{Level: level, Text: text}
	for _, queued := range a.m.Notices {
		if queued == n {
			return
		}
	}
	a.m.Notices = append(a.m.Notices, n)
}
