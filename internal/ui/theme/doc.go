// Package theme holds every color, size, shadow, motion and type size the
// interface draws with (docs/DESIGN.md §4–§7), in three layers:
//
//  1. raw: color values without meaning (raw.go);
//  2. semantic: one set per mode, named for use (Colors, TerminalColors);
//  3. component: values grouped by component (Buttons, SessionRow, Card…).
//
// Components read only the semantic and component layers. Code outside
// this package writes no color literals (ui.Hex, ui.RGB, ui.RGBA,
// ui.Color{…}); a test scans the repository for them.
//
// Every frame, the root view calls Apply, which resolves the tokens for
// the mode, the desktop's preferences and the user's settings, and sets
// their ui.Theme: mygo resets the theme each frame. Components get the
// tokens with Of(c). Resolved tokens are cached, so their pointers stay
// the same between frames.
package theme
