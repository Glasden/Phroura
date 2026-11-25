package helper

import (
	"cmp"
	"context"
	"math/bits"
	"slices"
	"strings"
	"time"

	"phroura/internal/proto"
)

type statsSummarySessionKey struct{ agent, id string }

func statsRolledSession(row *statsMergedRequest) statsSummarySessionKey {
	id := row.Session
	if row.Source == proto.StatsOriginSubagent && row.Parent != "" {
		id = row.Parent
	}
	return statsSummarySessionKey{row.Agent, id}
}

type statsSummarySessionInfo struct {
	proto.StatsSummarySession
	project   string
	delegated bool
}

func statsSummarySessions(ctx context.Context, merged []statsMergedRequest, projects []string) map[statsSummarySessionKey]statsSummarySessionInfo {
	sessions := make(map[statsSummarySessionKey]statsSummarySessionInfo)
	for i := range merged {
		if ctx.Err() != nil {
			break
		}
		row := &merged[i]
		key := statsRolledSession(row)
		info := sessions[key]
		// Merged rows are already in chronological order.
		if row.CWD != "" && info.CWD == "" {
			info.CWD = row.CWD
			info.project = statsSummaryProject(row.CWD, projects)
		}
		if row.Origin == proto.StatsOriginDelegated {
			info.delegated = true
			if info.DelegatedBy == "" {
				info.DelegatedBy = row.DelegatedBy
			}
		}
		sessions[key] = info
	}
	return sessions
}

func statsSummaryProject(cwd string, projects []string) string {
	best := ""
	for _, project := range projects {
		if len(project) > len(best) && (cwd == project || strings.HasPrefix(cwd, strings.TrimSuffix(project, "/")+"/")) {
			best = project
		}
	}
	return best
}

type statsSummaryGroupKey [proto.MaxStatsSummaryGroups]string

type statsSummaryGroup struct {
	totals      proto.StatsTotals
	sessions    map[statsSummarySessionKey]struct{}
	first, last time.Time
	firstKey    statsSummarySessionKey
}

func groupStatsSummary(ctx context.Context, merged []statsMergedRequest, p proto.StatsSummaryParams, addTotal func(*proto.StatsTotals, int, *statsMergedRequest) *proto.Error, result *proto.StatsSummaryResult) ([]statsSummaryTitleTarget, error) {
	bySession := slices.Contains(p.By, proto.StatsBySession)
	_, filterOrigin := p.Filter[proto.StatsByOrigin]
	var sessions map[statsSummarySessionKey]statsSummarySessionInfo
	if bySession || p.Projects != nil || filterOrigin || slices.Contains(p.By, proto.StatsByOrigin) {
		sessions = statsSummarySessions(ctx, merged, p.Projects)
		if err := ctx.Err(); err != nil {
			return nil, err
		}
	}
	groups := make(map[statsSummaryGroupKey]*statsSummaryGroup)
	if len(p.By) == 0 {
		groups[statsSummaryGroupKey{}] = &statsSummaryGroup{}
	}
	zone := time.FixedZone("", p.UTCOffset*60)
	for i := range merged {
		if err := ctx.Err(); err != nil {
			return nil, err
		}
		row := &merged[i]
		session := statsRolledSession(row)
		info := sessions[session]
		matches := true
		for field, value := range p.Filter {
			if statsGroupValue(row, field, zone, session, info) != value {
				matches = false
				break
			}
		}
		if !matches {
			continue
		}
		var key statsSummaryGroupKey
		for i, field := range p.By {
			key[i] = statsGroupValue(row, field, zone, session, info)
		}
		group := groups[key]
		if group == nil {
			if len(groups) == proto.MaxStatsSummaryRows {
				return nil, proto.Errorf(proto.CodeTooLarge, "too many stats summary rows")
			}
			group = &statsSummaryGroup{}
			groups[key] = group
		}
		if err := addTotal(&group.totals, i, row); err != nil {
			return nil, err
		}
		if row.Mismatched {
			result.Mismatched++
		}
		at := row.end
		if len(group.sessions) == 0 {
			group.sessions = make(map[statsSummarySessionKey]struct{})
			group.first, group.last, group.firstKey = at, at, session
		}
		if at.Before(group.first) || at.Equal(group.first) && session.agent < group.firstKey.agent {
			group.first, group.firstKey = at, session
		}
		if at.After(group.last) {
			group.last = at
		}
		group.sessions[session] = struct{}{}
	}
	keys := make([]statsSummaryGroupKey, 0, len(groups))
	for key := range groups {
		keys = append(keys, key)
	}
	slices.SortFunc(keys, func(a, b statsSummaryGroupKey) int {
		if order := compareStatsSummaryTotals(groups[a].totals, groups[b].totals, p.Order); order != 0 {
			return order
		}
		return slices.Compare(a[:], b[:])
	})
	if p.Limit != nil {
		result.Total = new(len(keys))
	}
	if p.Offset != nil {
		keys = keys[min(*p.Offset, len(keys)):]
	}
	if p.Limit != nil {
		keys = keys[:min(*p.Limit, len(keys))]
	}

	var titleTargets []statsSummaryTitleTarget
	result.Rows = make([]proto.StatsSummaryRow, 0, len(keys))
	for _, key := range keys {
		group := groups[key]
		values := make(map[string]string, len(p.By))
		for i, field := range p.By {
			values[field] = key[i]
		}
		row := proto.StatsSummaryRow{Key: values, StatsTotals: group.totals, Sessions: len(group.sessions)}
		if row.Sessions != 0 {
			row.First, row.Last = sessionStamp(group.first), sessionStamp(group.last)
		}
		if bySession {
			info := sessions[group.firstKey]
			row.Session = &info.StatsSummarySession
			titleTargets = append(titleTargets, statsSummaryTitleTarget{group.firstKey, info.delegated})
		}
		result.Rows = append(result.Rows, row)
	}
	return titleTargets, nil
}

func compareStatsSummaryTotals(a, b proto.StatsTotals, order string) int {
	switch order {
	case proto.StatsOrderRequests:
		return cmp.Compare(b.Requests, a.Requests)
	case proto.StatsOrderTokens:
		aHigh, aLow := statsSummaryTokenSum(a.StatsTokenCounts)
		bHigh, bLow := statsSummaryTokenSum(b.StatsTokenCounts)
		if aHigh != bHigh {
			return cmp.Compare(bHigh, aHigh)
		}
		return cmp.Compare(bLow, aLow)
	case proto.StatsOrderCost:
		switch {
		case a.Cost == nil && b.Cost != nil:
			return 1
		case a.Cost != nil && b.Cost == nil:
			return -1
		case a.Cost != nil:
			return cmp.Compare(*b.Cost, *a.Cost)
		}
	}
	return 0
}

// Each counter fits in int64, but their sum may overflow even uint64.
func statsSummaryTokenSum(t proto.StatsTokenCounts) (high, low uint64) {
	for _, count := range [...]int64{t.Input, t.CacheRead, t.CacheWrite5m, t.CacheWrite1h, t.CacheWrite, t.Output} {
		var carry uint64
		low, carry = bits.Add64(low, uint64(count), 0)
		high += carry
	}
	return high, low
}

func statsGroupValue(row *statsMergedRequest, group string, zone *time.Location, session statsSummarySessionKey, info statsSummarySessionInfo) string {
	switch group {
	case proto.StatsByDay:
		return row.end.In(zone).Format(time.DateOnly)
	case proto.StatsByMonth:
		return row.end.In(zone).Format(statsMonthLayout)
	case proto.StatsByAgent:
		return row.Agent
	case proto.StatsByModel:
		return row.Model
	case proto.StatsByCWD:
		return row.CWD
	case proto.StatsByAccount:
		return row.Account
	case proto.StatsBySource:
		return row.Source
	case proto.StatsBySession:
		return session.id
	case proto.StatsByProject:
		return info.project
	case proto.StatsByOrigin:
		if info.delegated {
			return proto.StatsOriginDelegated
		}
		switch row.Source {
		case "", "main", "sdk", "exec":
			return proto.StatsOriginDirect
		case "subagent":
			return proto.StatsOriginSubagent
		default:
			return proto.StatsOriginSide
		}
	}
	return ""
}
