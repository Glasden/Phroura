package delegation

import (
	"reflect"
	"testing"

	"phroura/internal/proto"
)

func TestReviewPlan(t *testing.T) {
	previous := proto.DelegationReview{Blocks: []proto.ReviewBlock{
		{Name: "stay", Round: 1, Verdict: proto.ReviewPass, Carried: true},
		{Name: "newer", Round: 1, Verdict: proto.ReviewPass},
		{Name: "fix", Round: 2, Verdict: proto.ReviewFix},
		{Name: "escalate", Round: 3, Verdict: proto.ReviewEscalate},
		{Name: "excluded", Round: 1, Verdict: proto.ReviewExcluded},
	}}
	rounds := map[string]int{"stay": 1, "newer": 2, "fix": 2, "escalate": 3, "excluded": 2}
	if got, want := PlanReview(previous, nil, rounds), (ReviewPlan{
		Order:    []string{"stay", "newer", "fix", "escalate", "excluded"},
		Reviewed: []string{"newer", "fix", "escalate", "excluded"},
		Carried:  []string{"stay"},
	}); !reflect.DeepEqual(got, want) {
		t.Errorf("default plan = %#v, want %#v", got, want)
	}
	plan := PlanReview(previous, []string{"new", "fix"}, rounds)
	if want := (ReviewPlan{
		Order:    []string{"stay", "newer", "fix", "escalate", "new"},
		Reviewed: []string{"newer", "fix", "new"},
		Carried:  []string{"stay", "escalate"},
	}); !reflect.DeepEqual(plan, want) {
		t.Errorf("explicit plan = %#v, want %#v", plan, want)
	}
	before := map[string]string{"stay": "same", "escalate": "before"}
	after := map[string]string{"stay": "same", "escalate": "after"}
	promoted := PromoteReviewBlocks(plan, before, after)
	if want := (ReviewPlan{
		Order:    []string{"stay", "newer", "fix", "escalate", "new"},
		Reviewed: []string{"newer", "fix", "escalate", "new"},
		Carried:  []string{"stay"},
	}); !reflect.DeepEqual(promoted, want) {
		t.Errorf("promoted plan = %#v, want %#v", promoted, want)
	}
	if plan.Carried[1] != "escalate" || plan.Reviewed[2] != "new" {
		t.Errorf("promotion mutated plan: %#v", plan)
	}
	if got := PromoteReviewBlocks(plan, nil, nil); len(got.Carried) != 0 || len(got.Reviewed) != len(got.Order) {
		t.Errorf("unavailable fingerprints carried: %#v", got)
	}
}

func TestReviewRegistrationPlan(t *testing.T) {
	reg := ReviewRegistration{Blocks: []ReviewRegistrationBlock{{Name: "a"}, {Name: "b"}, {Name: "c"}}, Carried: []string{"b"}}
	want := ReviewPlan{Order: []string{"a", "b", "c"}, Reviewed: []string{"a", "c"}, Carried: []string{"b"}}
	if got := reg.Plan(); !reflect.DeepEqual(got, want) {
		t.Errorf("registered plan = %#v, want %#v", got, want)
	}
}
