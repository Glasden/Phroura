package helper

import (
	"context"
	"crypto/sha256"
	"fmt"
	"path"
	"slices"
	"strconv"
	"strings"
	"time"
	"unicode"

	"phroura/internal/proto"
)

type agyPickerTarget struct {
	pane              chatReadyPane
	session           string
	conversation      string
	start, proc, home string
}

func (s *serveState) readAgyPickerTarget(ctx context.Context, session, transcript string, pid int, locked *chatReadyPane) (agyPickerTarget, string, error) {
	var pane chatReadyPane
	var reason string
	var err error
	env := s.cli.env
	if locked == nil {
		pane, err = s.captureChatActionPane(ctx, session, true, true)
		if err == nil {
			pane.agentPID, reason, err = chatReadyForeground(env.ProcRoot, pane, proto.AgentAgy)
		}
	} else {
		pane, reason, err = s.captureChatAgent(ctx, session, proto.AgentAgy, *locked, true)
	}
	if err != nil || reason != "" {
		return agyPickerTarget{}, reason, chatActionMaybeError(err)
	}
	proc := path.Join(env.ProcRoot, strconv.Itoa(pane.agentPID))
	start := processStartTicks(env, proc, pane.agentPID)
	home := agyProcessHome(env, proc)
	_, conversation, record, _ := (agyAgent{}).ReadSelfState(env, pane.agentPID, &s.selfStates)
	if pid != 0 && pane.agentPID != pid || transcript != "" && !chatSameRecordFile(record, transcript) {
		return agyPickerTarget{}, proto.ChatReasonChanged, nil
	}
	if start == "" {
		return agyPickerTarget{}, proto.ChatReasonUnknown, nil
	}
	return agyPickerTarget{pane: pane, session: session, conversation: conversation, start: start, proc: proc, home: home}, "", nil
}

func (t agyPickerTarget) root() string {
	if t.home != "" {
		return path.Join(t.home, ".gemini")
	}
	return ""
}

func (t agyPickerTarget) binding(current *proto.ChatModelSelection) string {
	parts := []string{proto.AgentAgy, t.pane.paneID, strconv.Itoa(t.pane.agentPID), t.start, t.conversation, current.ID, current.Effort}
	if current.ID == proto.ChatModelOrchestrator {
		parts = append(parts, current.Planner.Name, current.Planner.Effort, current.Executor.Name, current.Executor.Effort)
	}
	return fmt.Sprintf("%x", sha256.Sum256([]byte(strings.Join(parts, "\n"))))
}

func (t agyPickerTarget) capture(ctx context.Context, s *serveState, screen bool) (chatReadyPane, string, error) {
	pane, reason, err := s.captureChatAgent(ctx, t.session, proto.AgentAgy, t.pane, screen)
	if err != nil || reason != "" {
		return pane, reason, err
	}
	env := s.cli.env
	if processStartTicks(env, t.proc, pane.agentPID) != t.start {
		return pane, proto.ChatReasonChanged, nil
	}
	_, conversation, _, _ := (agyAgent{}).ReadSelfState(env, pane.agentPID, &s.selfStates)
	// Before a first message agy starts its conversation with whatever comes
	// first, the model command included (S35): not another conversation.
	if conversation != t.conversation && t.conversation != "" {
		return pane, proto.ChatReasonConversation, nil
	}
	return pane, "", nil
}

func (agyAgent) liveChatModels(ctx context.Context, s *serveState, p proto.ChatModelsParams) (proto.ChatModelsResult, error) {
	result := proto.ChatModelsResult{Models: []proto.ChatModelOption{}}
	target, reason, err := s.readAgyPickerTarget(ctx, p.Session, p.TranscriptPath, p.AgentPID, nil)
	if err != nil {
		return result, err
	}
	if reason != "" {
		result.Reason = proto.ChatReasonChanged
		if reason == proto.ChatReasonUnknown {
			result.Reason = reason
		}
		return result, nil
	}
	catalog, names, _ := s.agyLiveCatalog(ctx, target.home, target.proc)
	return target.snapshot(s.cli.env, catalog, names, p.CurrentOnly), nil
}

func (t agyPickerTarget) snapshot(env Env, catalog agyPickerCatalog, names agyPanelNames, currentOnly bool) proto.ChatModelsResult {
	result := proto.ChatModelsResult{Models: []proto.ChatModelOption{}}
	if len(catalog.models) == 0 {
		result.Reason = proto.ChatReasonUnknown
		return result
	}
	var planner, executor proto.ChatModelRole
	name, effort, plannerName, mode := agyModelFooter(t.pane)
	if name == "Orchestrator" || catalog.hasRoles && !currentOnly {
		var savedPlanner, savedExecutor string
		readAgyOrchestrator(env, t.root(), &savedPlanner, &savedExecutor)
		planner = catalog.configuredRole(savedPlanner, agyDefaultPlanner)
		executor = catalog.configuredRole(savedExecutor, agyDefaultExecutor)
	}
	switch {
	case name == "Orchestrator":
		livePlanner := planner
		if proto.ValidChatModelName(plannerName) && plannerName != "" {
			livePlanner = catalog.role(plannerName, effort)
		}
		result.Current = &proto.ChatModelSelection{ID: proto.ChatModelOrchestrator, Name: name, Planner: &livePlanner, Executor: &executor}
	default:
		if option := catalog.byName(name); option.ID != "" && (effort == "" || slices.Contains(option.Efforts, effort)) {
			result.Current = &proto.ChatModelSelection{ID: option.ID, Name: option.Name, Effort: effort}
		}
	}
	if !currentOnly {
		result.Models = catalog.models
		result.Orchestrator = catalog.roleOptions(names, planner, executor, result.Current)
	}
	if mode == "" {
		mode = agyPlaceholderMode(t.pane)
	}
	result.Mode = mode
	if result.Current == nil {
		result.Reason = proto.ChatReasonUnknown
	} else {
		result.Binding = t.binding(result.Current)
	}
	return result
}

// agyModelFooter takes the right-hand segment of the last drawn row. tmux
// includes the blank rows below the TUI on screens that have not filled yet.
func agyModelFooter(pane chatReadyPane) (name, effort, planner, mode string) {
	line := ""
	for i := len(pane.rows) - 1; i >= 0; i-- {
		line = strings.TrimRightFunc(plainStyledRow(pane.rows[i]), unicode.IsSpace)
		if line != "" {
			break
		}
	}
	if at := strings.LastIndex(line, "  "); at >= 0 {
		line = line[at+2:]
	}
	parts := strings.Split(line, " · ")
	if _, ok := agyPickerModes[parts[0]]; ok {
		mode = parts[0]
		parts = parts[1:]
	}
	switch len(parts) {
	case 1:
		name = parts[0]
		if base, level := splitAgyModelEffort(name); slices.Contains(agyModelEfforts, level) {
			name, effort = base, level
		}
	case 2:
		name = parts[0]
		if name == "Orchestrator" {
			planner = parts[1]
		} else {
			effort = strings.ToLower(parts[1])
		}
	case 3:
		if parts[0] == "Orchestrator" {
			name, planner, effort = parts[0], parts[1], strings.ToLower(parts[2])
		}
	}
	return
}

var agyPickerModes = map[string]string{
	"auto": "Auto mode:", "plan": "Plan mode:", "accept-edits": "Accept-edits mode:",
}

func agyPlaceholderMode(pane chatReadyPane) string {
	if !pane.cursorVisible || pane.cursorX != 2 {
		return ""
	}
	screen := pane.plainScreen()
	if screen == nil {
		return ""
	}
	top, _, ok := agyComposerBox(screen.rows, pane.cols, pane.cursorX, pane.cursorY)
	if !ok || pane.cursorY != top+1 {
		return ""
	}
	text := strings.TrimPrefix(screen.rows[pane.cursorY], "> ")
	for mode, placeholder := range agyPickerModes {
		if strings.HasPrefix(text, placeholder) {
			var cell int
			valid := true
			walkStyledRow(pane.rows[pane.cursorY], func(r rune, style screenCellStyle) {
				if cell >= 2 && !unicode.IsSpace(r) && ((!style.colored && !style.dim) || style.bold) {
					valid = false
				}
				cell++
			})
			if valid {
				return mode
			}
		}
	}
	return ""
}

func (c agyPickerCatalog) configuredRole(value, fallback string) proto.ChatModelRole {
	name, effort := splitAgyModelEffort(value)
	if effort == "" || !proto.ValidChatModelName(name) || strings.ContainsAny(value, "\r\n") {
		name, effort = splitAgyModelEffort(fallback)
	}
	return c.role(name, effort)
}

func (c agyPickerCatalog) role(name, effort string) proto.ChatModelRole {
	if !slices.Contains(agyModelEfforts, effort) {
		effort = ""
	}
	return proto.ChatModelRole{ID: c.byName(name).ID, Name: name, Effort: effort}
}

// agyPickModel finds id among options at effort. A plain model given no level takes its
// series' own (protocol §6.23); a role must name one when its model has levels.
func agyPickModel(options []proto.ChatModelOption, id, effort string, seriesDefault bool) (proto.ChatModelOption, bool) {
	for _, option := range options {
		if option.ID == id {
			return option, effort == "" && (seriesDefault || len(option.Efforts) == 0) || slices.Contains(option.Efforts, effort)
		}
	}
	return proto.ChatModelOption{}, false
}

func agyRequestedModel(p proto.ChatModelParams, before proto.ChatModelsResult) (*proto.ChatModelSelection, bool) {
	option, ok := agyPickModel(before.Models, p.Model, p.Effort, p.Model != proto.ChatModelOrchestrator)
	if !ok {
		return nil, false
	}
	want := &proto.ChatModelSelection{ID: option.ID, Name: option.Name, Effort: p.Effort}
	if p.Model == proto.ChatModelOrchestrator {
		if before.Orchestrator == nil || p.Planner == nil || p.Executor == nil {
			return nil, false
		}
		planner, plannerOK := agyPickModel(before.Orchestrator.Planners, p.Planner.ID, p.Planner.Effort, false)
		executor, executorOK := agyPickModel(before.Orchestrator.Executors, p.Executor.ID, p.Executor.Effort, false)
		if !plannerOK || !executorOK {
			return nil, false
		}
		want.Planner = &proto.ChatModelRole{ID: planner.ID, Name: planner.Name, Effort: p.Planner.Effort}
		want.Executor = &proto.ChatModelRole{ID: executor.ID, Name: executor.Name, Effort: p.Executor.Effort}
	}
	return want, true
}

func agySelectionMatches(current, want *proto.ChatModelSelection) bool {
	if current == nil || current.ID != want.ID || current.Effort != want.Effort {
		return false
	}
	if want.ID == proto.ChatModelOrchestrator {
		return *current.Planner == *want.Planner && *current.Executor == *want.Executor
	}
	return true
}

// agyTook says that agy now runs the model asked for: one asked for with no level may
// run at any.
func agyTook(current, want *proto.ChatModelSelection) bool {
	if want.Effort == "" && want.ID != proto.ChatModelOrchestrator {
		return current != nil && current.ID == want.ID
	}
	return agySelectionMatches(current, want)
}

func (agyAgent) liveChatModel(ctx context.Context, s *serveState, p proto.ChatModelParams) (proto.ChatModelResult, error) {
	initial, lock, busy, err := s.beginChatAction(ctx, p.Session)
	if err != nil {
		return proto.ChatModelResult{}, err
	}
	if busy {
		return proto.ChatModelResult{Reason: proto.ChatReasonBusy}, nil
	}
	defer lock.Close()

	target, reason, err := s.readAgyPickerTarget(ctx, p.Session, p.TranscriptPath, p.AgentPID, &initial)
	if err != nil || reason != "" {
		return proto.ChatModelResult{Reason: reason}, err
	}
	if reason := agyModelDraftReason(target.pane); reason != "" {
		return proto.ChatModelResult{Reason: reason}, nil
	}
	catalog, names, entry := s.agyLiveCatalog(ctx, target.home, target.proc)
	before := target.snapshot(s.cli.env, catalog, names, false)
	if before.Reason != "" {
		return proto.ChatModelResult{Reason: before.Reason}, nil
	}
	if before.Binding != p.Binding {
		return proto.ChatModelResult{Reason: proto.ChatReasonChanged}, nil
	}
	want, ok := agyRequestedModel(p, before)
	if !ok {
		return proto.ChatModelResult{}, proto.Errorf(proto.CodeInvalidParams, "model or effort is unavailable")
	}
	if agySelectionMatches(before.Current, want) {
		return proto.ChatModelResult{Sent: true, Current: before.Current}, nil
	}

	command := "/model"
	if want.ID != proto.ChatModelOrchestrator {
		command += " " + want.ID
		if want.Effort != "" {
			command += "-" + want.Effort
		}
	}
	if err := s.pasteChatTo(ctx, target.pane.paneID, command, false); err != nil {
		return proto.ChatModelResult{}, err
	}
	if reason, err := target.enterAgyModel(ctx, s, command); err != nil || reason != "" {
		return proto.ChatModelResult{Reason: reason, Pasted: true}, err
	}
	if want.ID == proto.ChatModelOrchestrator {
		return target.switchAgyOrchestrator(ctx, s, catalog, entry, want), nil
	}
	return proto.ChatModelResult{Sent: true, Current: target.readTook(ctx, s, catalog, want)}, nil
}

// readTook reads the footer until it shows want, or the last one it read when the
// budget runs out: it can lag the command or the panel closing (S35).
func (t agyPickerTarget) readTook(ctx context.Context, s *serveState, catalog agyPickerCatalog, want *proto.ChatModelSelection) *proto.ChatModelSelection {
	var current *proto.ChatModelSelection
	s.pollAgyModel(ctx, chatModelStatusTimeout, chatModelStatusPoll, func() bool {
		pane, reason, err := t.capture(ctx, s, true)
		if err != nil || reason == proto.ChatReasonChanged {
			current = nil
			return true
		}
		if reason != "" && reason != proto.ChatReasonConversation {
			// A frame it cannot read: read on.
			return false
		}
		// The footer is this process's, whichever conversation it is on.
		read := t
		read.pane = pane
		current = read.snapshot(s.cli.env, catalog, agyPanelNames{}, true).Current
		return agyTook(current, want)
	})
	return current
}

func agyModelDraftReason(pane chatReadyPane) string {
	if _, reason := agyModelInput(pane); reason != "" {
		return reason
	}
	agent := agyAgent{}
	if !agent.EmptyChatComposer(pane.rows, pane.cols, pane.cursorX, pane.cursorY) || agent.ChatDraft(pane.rows, pane.cols, pane.cursorY) {
		return proto.ChatReadyDraft
	}
	return ""
}

// agyModelInput uses the same screen-state and composer bounds as chat.send.
// The pasted command must be a single line in the main composer before Enter.
func agyModelInput(pane chatReadyPane) (string, string) {
	screen := pane.plainScreen()
	if screen == nil {
		return "", proto.ChatReadyComposer
	}
	state, _ := (agyAgent{}).ReadScreenState(screen.rows, screen.cols, screen.cursorX, screen.cursorY, screen.cursorVisible)
	switch state {
	case proto.StateRunning, proto.StateWaiting:
		return "", state
	case proto.StateIdle:
		top, bottom, _ := agyComposerBox(screen.rows, screen.cols, screen.cursorX, screen.cursorY)
		var input strings.Builder
		input.WriteString(strings.TrimPrefix(screen.rows[top+1], "> "))
		for _, row := range screen.rows[top+2 : bottom] {
			continuation, ok := strings.CutPrefix(row, "  ")
			if !ok {
				return "", proto.ChatReadyDraft
			}
			input.WriteString(continuation)
		}
		return input.String(), ""
	default:
		return "", proto.ChatReadyComposer
	}
}

func (t agyPickerTarget) enterAgyModel(ctx context.Context, s *serveState, command string) (reason string, err error) {
	reason = proto.ChatReasonUnknown
	s.pollAgyModel(ctx, chatModelStatusTimeout, chatPasteWait, func() bool {
		var pane chatReadyPane
		pane, reason, err = t.capture(ctx, s, true)
		if err != nil || reason != "" {
			return true
		}
		input, refused := agyModelInput(pane)
		if refused != "" {
			reason = refused
			return true
		}
		if input == command {
			if (agyAgent{}).ChatDraft(pane.rows, pane.cols, pane.cursorY) {
				reason = proto.ChatReadyDraft
			} else {
				err = s.sendChatKeyTo(ctx, pane.paneID, "Enter")
			}
			return true
		}
		if (agyAgent{}).EmptyChatComposer(pane.rows, pane.cols, pane.cursorX, pane.cursorY) {
			reason = proto.ChatReasonUnknown
			return false
		}
		reason = proto.ChatReadyDraft
		return true
	})
	return
}

// Do not start a new capture after the poll budget. A capture already in
// progress retains the normal tmux timeout and can still supply its result.
func (s *serveState) pollAgyModel(ctx context.Context, budget, interval time.Duration, read func() bool) bool {
	deadline := s.chatTime().Add(budget)
	for s.chatTime().Add(interval).Before(deadline) {
		if s.waitChat(ctx, interval) != nil || !s.chatTime().Before(deadline) {
			break
		}
		if read() {
			return true
		}
	}
	return false
}
