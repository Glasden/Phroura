package chana

import (
	"errors"
	"io"
	"net"
	"time"
)

// accept returns the next connection of l, going on after errors that leave
// l usable. It returns nil once l is closed or has ended.
func accept(l net.Listener, closed func() bool, logf func(string, ...any), name string) net.Conn {
	for {
		c, err := l.Accept()
		if err == nil {
			return c
		}
		if closed() {
			return nil
		}
		if errors.Is(err, net.ErrClosed) || errors.Is(err, io.EOF) {
			logf("%s: listener ended: %v", name, err)
			return nil
		}
		logf("%s: accept: %v", name, err)
		time.Sleep(100 * time.Millisecond)
	}
}
