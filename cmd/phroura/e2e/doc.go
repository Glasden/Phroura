// Package e2e holds the scenarios of the terminal on the Windows desktop
// (AGENTS.md verification level 4, level 5 but for the agents): Go tests
// that start phroura.exe built with -tags e2e, drive its window through
// mygo's automation socket with internal/drive, and look at the server over
// a connection of their own. They check what neither headless tests nor the
// in-process SSH server can: the real sshd, tmux and helper, a real WebView2
// loading through a real tunnel, and the connection dropping under the
// terminal.
//
// Build and run, in the desktop session (the scenarios open windows):
//
//	bash scripts/build-windows.sh -e2e      # dist/phroura: phroura.exe, e2e.exe, …
//	e2e.exe -test.v -config <ssh_config> -host <alias> [-test.run Reconnect] [-out dir]
//
// The test host needs an account of its own. Every scenario starts by
// killing that account's tmux server and removing its channel A files,
// overwrites its helper, and kills its connections: nothing there may be
// worth keeping. So the scenarios refuse to run on an account without the
// file ~/.phroura-e2e, which says that it is such an account:
//
//	sudo useradd -m -s /bin/bash phroura-e2e   # tmux on PATH, key login
//	sudo -u phroura-e2e touch /home/phroura-e2e/.phroura-e2e
//
// An account of its own is also what lets the terminal in daily use stay
// connected to the same server during a run: the helper, channel A's socket
// and the tmux server exist once per account. On this machine, a test build
// keeps its data under its own name, and each scenario gives it an empty
// directory with -data; the data of the terminal in daily use is never read
// or written.
//
// -config is an ssh config file of the test host alone, so that nothing
// here depends on the user's. The scenarios that drop the connection go
// through a relay on this machine: its host key has to be found without the
// host's port, so give the host a HostKeyAlias unless it is on port 22.
//
// Each scenario starts a window of its own and leaves it alone: keys reach
// the terminal, and the element tree tells the focus, only while the window
// has never lost the system's keyboard focus since it opened (see
// internal/drive). Using another window meanwhile is fine; clicking into a
// scenario's window, or away from it, spoils the run, and a scenario that
// finds the focus on nothing says so.
//
// Without phroura.exe next to the test binary (or -app), or without -config
// and -host, every scenario is skipped: `go test ./...` on Linux compiles
// them and runs none.
package e2e
