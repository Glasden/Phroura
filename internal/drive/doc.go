// Package drive drives local applications through mygo's automation plugin.
// The application must import the plugin and enable it with MYGO_AUTOMATION.
// Client speaks its newline-delimited JSON protocol; App starts an isolated
// process, collects its output and owns its shutdown.
//
// Start a new process for each scenario. The mygo engine initially considers a
// window focused and changes that state only on system focus events
// (WM_SETFOCUS/WM_KILLFOCUS on Windows). A new window launched by a scheduled
// task that has never been activated retains that initial state: keyboard
// input reaches the terminal and the tree reports focus. Once the window has
// lost system focus, input no longer reaches focusHandler and the tree omits
// focus until system focus is restored.
package drive
