package helper

import "net"

// listenLoopback is the helper's only TCP listener (invariant 5): the OTel
// receiver of the stats process (protocol §6.35) and setup's probe for a free
// receiver port (§7.6). The address is fixed to 127.0.0.1; callers choose only
// the port.
func listenLoopback(port int) (*net.TCPListener, error) {
	return net.ListenTCP("tcp4", &net.TCPAddr{IP: net.IPv4(127, 0, 0, 1), Port: port})
}
