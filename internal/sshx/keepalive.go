package sshx

import (
	"time"

	"golang.org/x/crypto/ssh"
)

// keepAliveRequest is the global request OpenSSH uses for
// ServerAliveInterval; servers answer it (usually with a failure, which
// proves just as well that they are alive).
const keepAliveRequest = "keepalive@openssh.com"

// startKeepAlive sends a keepalive request every interval and closes the
// client once countMax consecutive intervals pass without the outstanding
// request being answered. It stops when the client is closed.
//
// x/crypto serializes global requests that want a reply, so at most one
// keepalive is outstanding: an interval that ends with it still unanswered
// counts as a miss.
func startKeepAlive(client *ssh.Client, interval time.Duration, countMax int) {
	countMax = max(countMax, 1)
	done := make(chan struct{})
	go func() {
		client.Wait()
		close(done)
	}()
	go func() {
		ticker := time.NewTicker(interval)
		defer ticker.Stop()
		replies := make(chan error, 1) // at most one request in flight
		inFlight := false
		missed := 0
		for {
			select {
			case <-done:
				return
			case err := <-replies:
				inFlight = false
				if err != nil {
					// The connection is gone.
					client.Close()
					return
				}
				missed = 0
			case <-ticker.C:
				if inFlight {
					missed++
					if missed >= countMax {
						client.Close()
						return
					}
					continue
				}
				inFlight = true
				go func() {
					_, _, err := client.SendRequest(keepAliveRequest, true, nil)
					replies <- err
				}()
			}
		}
	}()
}
