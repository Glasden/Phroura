package delegation

import (
	"slices"

	"phroura/internal/proto"
)

// ReviewPlan gives the full roster order and its reviewed and carried subsets.
type ReviewPlan struct {
	Order    []string
	Reviewed []string
	Carried  []string
}

// Plan reconstructs the registration's roster and pre-launch plan.
func (r ReviewRegistration) Plan() ReviewPlan {
	var plan ReviewPlan
	for _, b := range r.Blocks {
		plan.Order = append(plan.Order, b.Name)
		if slices.Contains(r.Carried, b.Name) {
			plan.Carried = append(plan.Carried, b.Name)
		} else {
			plan.Reviewed = append(plan.Reviewed, b.Name)
		}
	}
	return plan
}

// PlanReview preserves the previous roster's order and appends newly named
// blocks in request order. currentRounds is keyed by block name.
func PlanReview(previous proto.DelegationReview, explicit []string, currentRounds map[string]int) ReviewPlan {
	plan := ReviewPlan{}
	named := make(map[string]bool, len(explicit))
	for _, name := range explicit {
		named[name] = true
	}
	for _, block := range previous.Blocks {
		excluded := block.Verdict == proto.ReviewExcluded
		needsReview := block.Verdict == proto.ReviewFix || block.Verdict == proto.ReviewEscalate || excluded
		chosen := named[block.Name] || len(explicit) == 0 && needsReview ||
			!excluded && currentRounds[block.Name] > block.Round
		delete(named, block.Name)
		if chosen {
			plan.Reviewed = append(plan.Reviewed, block.Name)
		} else if !excluded {
			plan.Carried = append(plan.Carried, block.Name)
		} else {
			continue
		}
		plan.Order = append(plan.Order, block.Name)
	}
	for _, name := range explicit {
		if named[name] {
			plan.Order = append(plan.Order, name)
			plan.Reviewed = append(plan.Reviewed, name)
			delete(named, name)
		}
	}
	return plan
}

// PromoteReviewBlocks moves any carried block with changed or unavailable
// fingerprints to Reviewed, preserving the roster order. Maps are by block name.
func PromoteReviewBlocks(plan ReviewPlan, previous, current map[string]string) ReviewPlan {
	carried := make(map[string]bool, len(plan.Carried))
	for _, name := range plan.Carried {
		carried[name] = !fingerprintChanged(previous[name], current[name])
	}
	updated := ReviewPlan{Order: slices.Clone(plan.Order)}
	for _, name := range updated.Order {
		if carried[name] {
			updated.Carried = append(updated.Carried, name)
		} else {
			updated.Reviewed = append(updated.Reviewed, name)
		}
	}
	return updated
}
