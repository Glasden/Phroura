package helper

import (
	"context"
	"regexp"
	"slices"
	"strings"
	"time"

	"phroura/internal/proto"
)

const (
	agyPanelStep    = 40 * time.Millisecond
	agyPanelTimeout = 3 * time.Second
)

type agyModelPanel struct {
	s      *serveState
	target agyPickerTarget
}

type agyPanelRole struct {
	name, effort   string
	index, total   int
	focused, model bool
}

type agyPanelRoles struct {
	planner, executor agyPanelRole
}

var (
	agyPanelRoleLine = regexp.MustCompile(`^\s*(▸\s*)?(Planner|Executor)\s+(.+?)\s+([0-9]+) of ([0-9]+)(?:\s+Effort(?:\s+(.*))?)?\s*$`)
	agyPanelModel    = regexp.MustCompile(`^◂\s*\[([^\]]+)\]\s*▸$`)
)

func parseAgyPanelRole(row string) (label string, role agyPanelRole) {
	m := agyPanelRoleLine.FindStringSubmatch(row)
	if m == nil {
		return "", role
	}
	index, validIndex := chatReadyDecimal(m[4])
	total, validTotal := chatReadyDecimal(m[5])
	if !validIndex || !validTotal || index < 1 || index > total || total > proto.MaxLiveChatModels {
		return "", role
	}
	role = agyPanelRole{name: strings.TrimSpace(m[3]), index: index, total: total, focused: m[1] != ""}
	if name := agyPanelModel.FindStringSubmatch(role.name); name != nil {
		role.name, role.model = strings.TrimSpace(name[1]), true
		if !role.focused {
			return "", agyPanelRole{}
		}
	}
	if role.name == "" {
		return "", agyPanelRole{}
	}
	fields := strings.Fields(m[6])
	switch len(fields) {
	case 0:
	case 2:
		role.effort = strings.ToLower(fields[1])
		if role.focused && !role.model {
			return "", agyPanelRole{}
		}
	case 4:
		if !role.focused || role.model || fields[0] != "◂" || fields[2] != "▸" {
			return "", agyPanelRole{}
		}
		// 1.5.17 brackets the focused level as it does the focused model:
		// "◂ ●━━━◉──○ ▸ [medium]". 1.5.15 left it bare.
		level := fields[3]
		if inner, bracketed := strings.CutPrefix(level, "["); bracketed {
			if level, bracketed = strings.CutSuffix(inner, "]"); !bracketed {
				return "", agyPanelRole{}
			}
		}
		role.effort = strings.ToLower(level)
	default:
		return "", agyPanelRole{}
	}
	return m[2], role
}

func agyPanelSearch(rows []string) int {
	search := -1
	for i := len(rows) - 1; i >= 0; i-- {
		line := strings.TrimSpace(rows[i])
		if strings.HasPrefix(line, "Search:") {
			search = i
		}
		if line == "Switch Model" {
			return search
		}
	}
	return -1
}

func readAgyPanelRoles(rows []string) agyPanelRoles {
	var roles agyPanelRoles
	search := agyPanelSearch(rows)
	if search < 0 {
		return roles
	}
	active := false
	for _, row := range rows[search+1:] {
		trim := strings.TrimSpace(row)
		if trim == "> Orchestrator" || strings.TrimSpace(strings.TrimSuffix(trim, "(current)")) == "> Orchestrator" {
			active = true
			continue
		}
		if !active {
			continue
		}
		switch label, role := parseAgyPanelRole(row); label {
		case "Planner":
			if roles.planner.index != 0 {
				return agyPanelRoles{}
			}
			roles.planner = role
		case "Executor":
			if roles.executor.index != 0 {
				return agyPanelRoles{}
			}
			roles.executor = role
		}
	}
	if roles.planner.index == 0 || roles.executor.index == 0 || roles.planner.focused == roles.executor.focused {
		return agyPanelRoles{}
	}
	return roles
}

func (r agyPanelRoles) role(planner bool) agyPanelRole {
	if planner {
		return r.planner
	}
	return r.executor
}

func (p agyModelPanel) waitScreen(ctx context.Context, budget time.Duration, ready func(chatReadyPane) bool) (chatReadyPane, bool) {
	var found chatReadyPane
	ok := false
	p.s.pollAgyModel(ctx, budget, agyPanelStep, func() bool {
		pane, reason, err := p.target.capture(ctx, p.s, true)
		if err != nil || reason != "" {
			return true
		}
		if ready(pane) {
			found, ok = pane, true
		}
		return ok
	})
	return found, ok
}

func (p agyModelPanel) roles(ctx context.Context) agyPanelRoles {
	pane, reason, err := p.target.capture(ctx, p.s, true)
	if err != nil || reason != "" {
		return agyPanelRoles{}
	}
	if screen := pane.plainScreen(); screen != nil {
		return agyPanelRolesOf(screen)
	}
	return agyPanelRoles{}
}

// agyPanelRolesOf reads the panel only while no prompt shows below it: the next
// key would go to the prompt (§6.23).
func agyPanelRolesOf(screen *agentScreen) agyPanelRoles {
	if state, _ := (agyAgent{}).ReadScreenState(screen.rows, screen.cols, screen.cursorX, screen.cursorY, screen.cursorVisible); state == proto.StateWaiting {
		return agyPanelRoles{}
	}
	return readAgyPanelRoles(screen.rows)
}

func (p agyModelPanel) press(ctx context.Context, keys ...string) agyPanelRoles {
	if p.s.sendChatKeyTo(ctx, p.target.pane.paneID, keys...) != nil || p.s.waitChat(ctx, agyPanelStep) != nil {
		return agyPanelRoles{}
	}
	return p.roles(ctx)
}

func (p agyModelPanel) chooseName(ctx context.Context, roles agyPanelRoles, planner bool, want string, names *[]string) (agyPanelRoles, bool) {
	role := roles.role(planner)
	if !role.model || want == "" {
		return roles, false
	}
	seen := make([]string, role.total)
	defer func() { *names = slices.DeleteFunc(seen, func(name string) bool { return name == "" }) }()
	seen[role.index-1] = role.name
	move := func(key string, step int) bool {
		roles = p.press(ctx, key)
		next := roles.role(planner)
		if !next.model || next.total != role.total || next.index != role.index+step {
			return false
		}
		role = next
		seen[role.index-1] = role.name
		return true
	}
	for moves := 0; role.index > 1; moves++ {
		if moves == 16 || !move("Left", -1) {
			return roles, false
		}
	}
	for role.name != want {
		if role.index == role.total || !move("Right", 1) {
			return roles, false
		}
	}
	return roles, true
}

func (p agyModelPanel) chooseEffort(ctx context.Context, planner bool, want *proto.ChatModelRole) (agyPanelRoles, bool) {
	roles := p.press(ctx, "Tab")
	for moves := 0; ; moves++ {
		role := roles.role(planner)
		if !role.focused || role.model || role.name != want.Name {
			return roles, false
		}
		if role.effort == want.Effort {
			return roles, true
		}
		from, to := slices.Index(agyModelEfforts, role.effort), slices.Index(agyModelEfforts, want.Effort)
		if moves == 8 || from < 0 || to < 0 {
			return roles, false
		}
		key := "Left"
		if to > from {
			key = "Right"
		}
		roles = p.press(ctx, key)
	}
}

func (p agyModelPanel) selectRoles(ctx context.Context, want *proto.ChatModelSelection, names *agyPanelNames) bool {
	_, open := p.waitScreen(ctx, agyPanelTimeout, func(pane chatReadyPane) bool {
		screen := pane.plainScreen()
		return screen != nil && agyPanelSearch(screen.rows) >= 0
	})
	if !open || p.s.sendChatKeyTo(ctx, p.target.pane.paneID, "-l", "Orchestrator") != nil {
		return false
	}
	var roles agyPanelRoles
	_, selected := p.waitScreen(ctx, 2*time.Second, func(pane chatReadyPane) bool {
		if screen := pane.plainScreen(); screen != nil {
			roles = readAgyPanelRoles(screen.rows)
		}
		return roles.planner.model
	})
	if !selected {
		return false
	}
	if _, ok := p.chooseName(ctx, roles, true, want.Planner.Name, &names.planners); !ok {
		return false
	}
	if _, ok := p.chooseEffort(ctx, true, want.Planner); !ok {
		return false
	}
	if _, ok := p.chooseName(ctx, p.press(ctx, "Tab"), false, want.Executor.Name, &names.executors); !ok {
		return false
	}
	if _, ok := p.chooseEffort(ctx, false, want.Executor); !ok {
		return false
	}
	// A fresh capture also rechecks tmux copy mode, the foreground process and
	// conversation. Only this exact focused form can receive the commit key.
	roles = p.roles(ctx)
	return roles.executor.focused && !roles.executor.model &&
		roles.planner.name == want.Planner.Name && roles.planner.effort == want.Planner.Effort &&
		roles.executor.name == want.Executor.Name && roles.executor.effort == want.Executor.Effort
}

func (p agyModelPanel) waitComposer(ctx context.Context) (chatReadyPane, bool) {
	return p.waitScreen(ctx, agyPanelTimeout, func(pane chatReadyPane) bool {
		return pane.cursorVisible && (agyAgent{}).EmptyChatComposer(pane.rows, pane.cols, pane.cursorX, pane.cursorY)
	})
}

func (p agyModelPanel) abort(ctx context.Context) proto.ChatModelResult {
	for i := 0; i < 2; i++ {
		if i > 0 && p.s.waitChat(ctx, chatKeyInterval) != nil {
			break
		}
		if _, reason, err := p.target.capture(ctx, p.s, false); err != nil || reason != "" {
			break
		}
		_ = p.s.sendChatKeyTo(ctx, p.target.pane.paneID, "Escape")
	}
	_, back := p.waitComposer(ctx)
	return proto.ChatModelResult{Reason: proto.ChatReasonUnknown, Pasted: !back}
}

func (t agyPickerTarget) switchAgyOrchestrator(ctx context.Context, s *serveState, catalog agyPickerCatalog, entry *agyCatalogEntry, want *proto.ChatModelSelection) proto.ChatModelResult {
	panel := agyModelPanel{s: s, target: t}
	var names agyPanelNames
	ok := panel.selectRoles(ctx, want, &names)
	defer entry.rememberPanel(names)
	if !ok || s.sendChatKeyTo(ctx, t.pane.paneID, "Enter") != nil {
		return panel.abort(ctx)
	}
	result := proto.ChatModelResult{Sent: true}
	if _, back := panel.waitComposer(ctx); back {
		result.Current = t.readTook(ctx, s, catalog, want)
	}
	return result
}
