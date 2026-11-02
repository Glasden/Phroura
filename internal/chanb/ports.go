package chanb

import (
	"cmp"
	"encoding/json"
	"slices"

	"phroura/internal/proto"
)

// portsSubscription belongs to one serve and is guarded by callbacks.
// Deltas can arrive before Call returns its initial snapshot. Deliver that
// baseline first, then replay the deltas; a delta cannot replace a snapshot.
type portsSubscription struct {
	onSnapshot func(proto.PortsSnapshot)
	ports      map[proto.PortAddress]proto.Port
	pending    []proto.PortsChangedParams
}

func (p *portsSubscription) changed(raw json.RawMessage) bool {
	var delta proto.PortsChangedParams
	if json.Unmarshal(raw, &delta) != nil || delta.Added == nil && delta.Removed == nil {
		return false
	}
	if p.ports == nil {
		p.pending = append(p.pending, delta)
	} else {
		p.apply(delta)
	}
	return true
}

func (p *portsSubscription) initial(s proto.PortsSnapshot) {
	p.ports = make(map[proto.PortAddress]proto.Port, len(s.Ports))
	for _, port := range s.Ports {
		p.ports[proto.PortAddress{Port: port.Port, Host: port.Host}] = port
	}
	p.emit()
	for _, delta := range p.pending {
		p.apply(delta)
	}
	p.pending = nil
}

func (p *portsSubscription) apply(delta proto.PortsChangedParams) {
	for _, address := range delta.Removed {
		delete(p.ports, address)
	}
	for _, port := range delta.Added {
		p.ports[proto.PortAddress{Port: port.Port, Host: port.Host}] = port
	}
	p.emit()
}

func (p *portsSubscription) emit() {
	s := proto.PortsSnapshot{Ports: make([]proto.Port, 0, len(p.ports))}
	for _, port := range p.ports {
		s.Ports = append(s.Ports, port)
	}
	slices.SortFunc(s.Ports, func(a, b proto.Port) int {
		if a.Port != b.Port {
			return a.Port - b.Port
		}
		return cmp.Compare(a.Host, b.Host)
	})
	p.onSnapshot(s)
}
