// Package locales holds the interface's messages in every language it
// ships (docs/DESIGN.md §10): en.json is the source, with a description
// of every message, and zh-Hans.json must translate all of them.
// catalog_gen.go is generated from the catalogs; run go generate after
// changing them and commit it with them.
//
// In a view, say messages through the window's locale, so that
// ui.Tester.SetLocale and a language switch take effect:
//
//	tx := locales.In(c.Locale())
//	ui.Text(c, tx.ConnDisconnected())
//
// The package-level functions say the app's language; use them only
// outside views (window titles, system notifications) and set those
// again in mygo.App.OnLocaleChanged.
//
// Only the Windows interface imports this package: the helper, the
// protocol and hook output stay in English.
package locales

//go:generate go run github.com/egoist/mygo/cmd/mygo generate ../../..
