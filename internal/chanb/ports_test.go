package chanb

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net"
	"reflect"
	"strings"
	"testing"
	"time"

	"phroura/internal/proto"
)

func TestPortsSubscriptionAndRestart(t *testing.T) {
	initial := proto.Port{Port: 3000, Host: "127.0.0.1"}
	second := proto.Port{Port: 5173, Host: "::1"}
	intervals := make(chan int, 4)
	f := newFake(func(_ context.Context, req *proto.Request) (any, error) {
		switch req.Method {
		case proto.MethodHello:
			return helloResult(false), nil // ports do not depend on tmux
		case proto.MethodPortsSubscribe:
			var params proto.PortsSubscribeParams
			if err := req.Decode(&params); err != nil {
				return nil, err
			}
			intervals <- params.IntervalMs
			return proto.PortsSnapshot{Ports: []proto.Port{initial}}, nil
		}
		return nil, proto.Errorf(proto.CodeMethodNotFound, "unexpected method")
	})
	r := newRecorder()
	o := r.options()
	snapshots := make(chan proto.PortsSnapshot, 16)
	o.OnPorts = func(s proto.PortsSnapshot) {
		r.record(event{kind: "ports"})
		snapshots <- s
	}
	o.Dial, o.PortsIntervalMs = f.dial, 750
	o.Backoff = func(int) time.Duration { return 0 }
	c := Start(testContext(t), nil, o)
	defer func() { c.Close(); f.stopped(t) }()
	r.state(t, Ready)
	baseline := receive(t, snapshots)
	if !reflect.DeepEqual(baseline.Ports, []proto.Port{initial}) || receive(t, intervals) != 750 {
		t.Fatal("missing baseline or interval")
	}
	s := receive(t, f.servers)
	if err := s.Notify(proto.NotifyPortsChanged, proto.PortsChangedParams{Added: []proto.Port{second}}); err != nil {
		t.Fatal(err)
	}
	if got := receive(t, snapshots).Ports; !reflect.DeepEqual(got, []proto.Port{initial, second}) {
		t.Fatalf("addition lost baseline: %+v", got)
	}
	if err := s.Notify(proto.NotifyPortsChanged, proto.PortsChangedParams{Removed: []proto.PortAddress{{Port: initial.Port, Host: initial.Host}}}); err != nil {
		t.Fatal(err)
	}
	if got := receive(t, snapshots).Ports; !reflect.DeepEqual(got, []proto.Port{second}) {
		t.Fatalf("removal: %+v", got)
	}
	// Each emitted slice is owned by its recipient.
	if !reflect.DeepEqual(baseline.Ports, []proto.Port{initial}) {
		t.Fatal("previous snapshot mutated")
	}
	r.stateDrain()
	for _, bad := range []any{nil, map[string]any{}, map[string]any{"added": "sentinel-command"}} {
		if err := s.Notify(proto.NotifyPortsChanged, bad); err != nil {
			t.Fatal(err)
		}
		if e := receive(t, r.events); e.kind != "log" || strings.Contains(e.log, "sentinel") {
			t.Fatalf("malformed notification echoed or delivered: %+v", e)
		}
	}
	s.Close()
	r.state(t, Ready)
	if receive(t, intervals) != 750 || !reflect.DeepEqual(receive(t, snapshots).Ports, []proto.Port{initial}) || f.dials.Load() != 2 {
		t.Fatal("restart did not restore ports subscription")
	}
	if r.overlap.Load() {
		t.Fatal("callbacks overlapped")
	}
}

func (r *recorder) stateDrain() {
	for len(r.events) > 0 {
		<-r.events
	}
}

// Deltas read on either side of the subscribe response must follow the
// baseline, never overwrite it or turn new ports into baseline ports.
func TestPortsSnapshotOrdering(t *testing.T) {
	for _, before := range []bool{true, false} {
		t.Run(fmt.Sprint(before), func(t *testing.T) {
			for range 20 {
				client, server := net.Pipe()
				done := make(chan error, 1)
				go func() {
					defer server.Close()
					rd, wr := proto.NewReader(server), proto.NewWriter(server)
					for _, result := range []any{helloResult(false), proto.PortsSnapshot{Ports: []proto.Port{{Port: 3000, Host: "127.0.0.1"}}}} {
						req, err := rd.Read()
						if err != nil {
							done <- err
							return
						}
						raw, _ := json.Marshal(result)
						messages := []*proto.Message{{ID: req.ID, Result: raw}}
						if req.Method == proto.MethodPortsSubscribe {
							delta, _ := json.Marshal(proto.PortsChangedParams{Added: []proto.Port{{Port: 5173, Host: "::1"}}})
							notify := &proto.Message{Method: proto.NotifyPortsChanged, Params: delta}
							if before {
								messages = append([]*proto.Message{notify}, messages...)
							} else {
								messages = append(messages, notify)
							}
						}
						for _, message := range messages {
							if err := wr.Write(message); err != nil {
								done <- err
								return
							}
						}
					}
					_, err := io.Copy(io.Discard, server)
					done <- err
				}()
				snapshots := make(chan proto.PortsSnapshot, 4)
				c := Start(testContext(t), nil, Options{
					Dial:    func(context.Context) (io.ReadWriteCloser, error) { return client, nil },
					OnPorts: func(s proto.PortsSnapshot) { snapshots <- s },
				})
				baseline, latest := receive(t, snapshots), receive(t, snapshots)
				c.Close()
				receive(t, done)
				if len(baseline.Ports) != 1 || len(latest.Ports) != 2 || latest.Ports[0].Port != 3000 || latest.Ports[1].Port != 5173 {
					t.Fatalf("baseline %+v, latest %+v", baseline, latest)
				}
			}
		})
	}
}
