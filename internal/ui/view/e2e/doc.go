// Package e2e holds the scenarios of the reference screens' window on the
// Windows desktop (docs/DESIGN.md §12 level 4): Go tests that start
// view-e2e.exe, the test binary of internal/ui/view built with -tags e2e,
// drive it through mygo's automation socket with internal/drive, and read
// what it logs. They check what headless tests cannot: the focus and the
// keys with a real terminal and the platform's input path (§8 rule 6), and
// they capture every reference screen in both modes with the system's
// fonts and scaling, named as docs/screens names its, for a person to put
// side by side.
//
// Build and run, in the desktop session (the scenarios open windows):
//
//	bash scripts/build-view-e2e.sh           # dist/view-e2e: view-e2e.exe, e2e.exe, …
//	e2e.exe -test.v [-test.run Focus] [-out dir]
//
// Each scenario starts a window of its own and leaves it alone: keys reach
// the terminal, and the element tree tells the focus, only while the window
// has never lost the system's keyboard focus since it opened (see
// internal/drive). Clicking into the windows, or away from one, while the
// scenarios run spoils the run; a scenario that finds the focus on nothing
// says so.
//
// Without view-e2e.exe next to the test binary (or -app), every scenario
// is skipped: `go test ./...` on Linux compiles them and runs none.
package e2e
