package chanb

import (
	"context"
	"fmt"
	"reflect"
	"testing"

	"phroura/internal/proto"
)

func TestUsageReadFiltersAndPreservesErrors(t *testing.T) {
	for _, code := range []int{0, proto.CodeMethodNotFound} {
		t.Run(fmt.Sprint(code), func(t *testing.T) {
			valid := proto.AgentUsage{Agent: proto.AgentCodex, Home: "/home/u/.codex", At: "2026-11-12T00:00:00Z", Limits: []proto.UsageLimit{{Window: 300, Used: 10, ResetsAt: "2026-11-13T00:00:00Z"}}}
			invalid := valid
			invalid.Home = "relative"
			duplicate := valid
			duplicate.At = "2026-11-12T01:00:00Z"
			// agy's come only from usage.probe.
			agy := valid
			agy.Agent, agy.Home = proto.AgentAgy, "/home/u/.gemini"
			agy.Groups = []proto.UsageGroup{{Name: "Gemini Models", Limits: agy.Limits}}
			usages := []proto.AgentUsage{invalid, agy, valid, duplicate}
			want := []proto.AgentUsage{valid}
			for i := 0; i < proto.MaxUsageEntries+3; i++ {
				u := valid
				u.Home = fmt.Sprintf("/account/%d", i)
				usages = append(usages, u)
				if len(want) < proto.MaxUsageEntries {
					want = append(want, u)
				}
			}
			params := proto.UsageReadParams{Records: []string{"/record"}}
			called := make(chan proto.UsageReadParams, 1)
			f := newFake(func(ctx context.Context, req *proto.Request) (any, error) {
				if req.Method == proto.MethodHello {
					return helloResult(false), nil
				}
				if req.Method != proto.MethodUsageRead {
					t.Errorf("unexpected method %s", req.Method)
				}
				var got proto.UsageReadParams
				if err := req.Decode(&got); err != nil {
					return nil, err
				}
				called <- got
				if code != 0 {
					return nil, proto.Errorf(code, "unavailable")
				}
				return proto.UsageReadResult{Usage: usages}, nil
			})
			ready := make(chan struct{}, 1)
			c := Start(testContext(t), nil, Options{Dial: f.dial, OnState: func(s State) {
				if s.Kind == Ready {
					ready <- struct{}{}
				}
			}})
			defer func() { c.Close(); f.stopped(t) }()
			receive(t, ready)
			got, err := c.UsageRead(testContext(t), params)
			if code == 0 {
				if err != nil || !reflect.DeepEqual(got, want) {
					t.Fatalf("result %v err=%v", got, err)
				}
			} else if e, ok := proto.AsError(err); !ok || e.Code != code {
				t.Fatalf("error changed: %v", err)
			}
			if got := receive(t, called); !reflect.DeepEqual(got, params) {
				t.Fatal(got)
			}
		})
	}
	if _, err := (&Client{}).UsageRead(context.Background(), proto.UsageReadParams{}); err == nil {
		t.Fatal("disconnected client succeeded")
	}
}

func TestUsageProbeValidatesTheResult(t *testing.T) {
	usage := proto.AgentUsage{Agent: proto.AgentAgy, Home: "/home/u/.gemini", At: "2026-11-22T10:04:25Z", Limits: []proto.UsageLimit{{Window: 300, Used: 0, ResetsAt: "2026-11-22T15:04:25Z"}}}
	bare := usage
	usage.Groups = []proto.UsageGroup{{Name: "Gemini Models", Limits: usage.Limits}}
	other := usage
	other.Agent = proto.AgentCodex
	bad := usage
	bad.Groups = []proto.UsageGroup{{Name: "x\u202e", Limits: usage.Limits}}
	for _, tc := range []struct {
		name string
		told proto.UsageProbeResult
		want proto.UsageProbeResult
	}{
		{"usage", proto.UsageProbeResult{Usage: &usage}, proto.UsageProbeResult{Usage: &usage}},
		{"reason", proto.UsageProbeResult{Reason: proto.UsageProbeAPIKey}, proto.UsageProbeResult{Reason: proto.UsageProbeAPIKey}},
		{"unknown reason", proto.UsageProbeResult{Reason: "later"}, proto.UsageProbeResult{Reason: proto.UsageProbeFailed}},
		{"both", proto.UsageProbeResult{Usage: &usage, Reason: proto.UsageProbeMissing}, proto.UsageProbeResult{Reason: proto.UsageProbeFailed}},
		{"another agent's", proto.UsageProbeResult{Usage: &other}, proto.UsageProbeResult{Reason: proto.UsageProbeFailed}},
		{"bad group", proto.UsageProbeResult{Usage: &bad}, proto.UsageProbeResult{Reason: proto.UsageProbeFailed}},
		{"no groups", proto.UsageProbeResult{Usage: &bare}, proto.UsageProbeResult{Reason: proto.UsageProbeFailed}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			f := newFake(func(ctx context.Context, req *proto.Request) (any, error) {
				if req.Method == proto.MethodHello {
					return helloResult(false), nil
				}
				var p proto.UsageProbeParams
				if req.Method != proto.MethodUsageProbe || req.Decode(&p) != nil || p.Agent != proto.AgentAgy {
					t.Errorf("unexpected call %s", req.Method)
				}
				return tc.told, nil
			})
			ready := make(chan struct{}, 1)
			c := Start(testContext(t), nil, Options{Dial: f.dial, OnState: func(s State) {
				if s.Kind == Ready {
					ready <- struct{}{}
				}
			}})
			defer func() { c.Close(); f.stopped(t) }()
			receive(t, ready)
			got, err := c.UsageProbe(testContext(t), proto.AgentAgy)
			if err != nil || !reflect.DeepEqual(got, tc.want) {
				t.Fatalf("result %+v err=%v", got, err)
			}
		})
	}
}
