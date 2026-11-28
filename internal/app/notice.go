package app

import "phroura/internal/ui/view"

// notify asks the view for a toast; UI thread only. The same notice asked
// for twice before the view's next frame shows once.
func (a *App) notify(level view.NoticeLevel, text view.NoticeText) {
	if a.shutdown {
		return
	}
	queueNotice(&a.m, level, text)
}

func queueNotice(m *view.Model, level view.NoticeLevel, text view.NoticeText) {
	n := view.Notice{Level: level, Text: text}
	for _, queued := range m.Notices {
		if queued == n {
			return
		}
	}
	m.Notices = append(m.Notices, n)
}
