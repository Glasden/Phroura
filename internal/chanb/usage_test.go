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
			usages := []proto.AgentUsage{invalid, valid, duplicate}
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
