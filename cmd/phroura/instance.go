package main

import (
	"log"
	"os"
	"path/filepath"
	"time"

	"github.com/egoist/mygo"
)

const (
	// instanceFile is the file in the user data directory an instance holds
	// open until its process ends (holdInstanceFile).
	instanceFile = "instance.lock"
	// lastInstanceTimeout bounds the wait for an instance that is ending: what
	// bounds its cleanup, and a moment. An instance that takes longer hangs,
	// and should not keep the terminal from starting.
	lastInstanceTimeout = teardownTimeout + windowStateTimeout + time.Second
	// lastInstancePoll is how often the wait looks. The usual cleanup takes
	// under a second, and nothing shows meanwhile.
	lastInstancePoll = 50 * time.Millisecond
)

// startInstance reports whether this process goes on as the one instance of
// its user data directory (ADR-0021). False means one runs, and was told to
// bring its window back: this process has nothing left to do.
func startInstance() bool {
	dir, err := mygo.App.Path(mygo.PathUserData)
	// mygo names the lock after the app, when asked. With the directory in
	// that name, a run with its own -data is an instance of its own, and the
	// scenarios can run beside a window left open for a test.
	mygo.App.SetName(appName + " " + dir)
	first := mygo.App.RequestSingleInstanceLock()
	mygo.App.SetName(appName)
	if !first {
		log.Print("already running: its window comes back")
		return false
	}
	if err == nil {
		waitForLastInstance(dir)
	}
	return true
}

// waitForLastInstance waits for an instance that is still ending, and holds
// instanceFile from then on. mygo gives up its lock as the window closes, and
// the cleanup comes after (main). An instance started in between would have the
// other delete its socket on the server, and read settings not saved yet.
//
// It blocks the main goroutine, which has no window to keep alive yet.
func waitForLastInstance(dir string) {
	if err := os.MkdirAll(dir, 0o700); err != nil {
		log.Printf("instance file unavailable (%T)", err)
		return
	}
	path := filepath.Join(dir, instanceFile)
	hold := func() (bool, error) { return holdInstanceFile(path) }
	switch held, waited, err := waitToHold(hold, lastInstanceTimeout, lastInstancePoll); {
	case err != nil:
		log.Printf("instance file unavailable (%T)", err)
	case !held:
		log.Printf("the last instance did not end within %v: going on", lastInstanceTimeout)
	case waited:
		log.Print("waited for the last instance to end")
	}
}

// waitToHold calls hold until it holds or fails, or timeout passed, and reports
// what came of it, and whether hold had to be called again.
func waitToHold(hold func() (bool, error), timeout, poll time.Duration) (held, waited bool, err error) {
	deadline := time.Now().Add(timeout)
	for {
		held, err = hold()
		if held || err != nil || !time.Now().Before(deadline) {
			return held, waited, err
		}
		waited = true
		time.Sleep(poll)
	}
}
