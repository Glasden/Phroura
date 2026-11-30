package helper

import (
	"context"
	"time"
	"unicode/utf8"

	"phroura/internal/proto"
)

// Decode errors can quote JSON field names. Keep requests containing secret
// values out of error formatting, including maliciously malformed requests.
func decodeMethod(req *proto.Request, p interface{ Validate() *proto.Error }) error {
	if err := req.Decode(p); err != nil {
		return proto.Errorf(proto.CodeInvalidParams, "invalid method parameters")
	}
	if err := p.Validate(); err != nil {
		return err
	}
	return nil
}
func (s *serveState) handleMethods(ctx context.Context, req *proto.Request) (any, error, bool) {
	var result any
	var err error
	switch req.Method {
	case proto.MethodTurnsSubscribe:
		var p proto.TurnsSubscribeParams
		if err = decodeMethod(req, &p); err == nil {
			result = s.turnsSubscribe(ctx, req, p)
		}
	case proto.MethodTurnsUnsubscribe:
		var p proto.TurnsUnsubscribeParams
		if err = decodeMethod(req, &p); err == nil {
			result = s.turnsUnsubscribe()
		}
	case proto.MethodUsageRead:
		var p proto.UsageReadParams
		if err = decodeMethod(req, &p); err == nil {
			result = s.usageRead(ctx, p)
		}
	case proto.MethodUsageProbe:
		var p proto.UsageProbeParams
		if err = decodeMethod(req, &p); err == nil {
			result, err = s.usageProbe(ctx, req, p)
		}
	case proto.MethodChatSubscribe:
		var p proto.ChatSubscribeParams
		if err = decodeMethod(req, &p); err == nil {
			result, err = s.chatSubscribe(ctx, req, p)
		}
	case proto.MethodSubagentsSubscribe:
		var p proto.SubagentsSubscribeParams
		if err = decodeMethod(req, &p); err == nil {
			result, err = s.subagentsSubscribe(ctx, req, p)
		}
	case proto.MethodSubagentsUnsubscribe:
		var p proto.SubagentsUnsubscribeParams
		if err = decodeMethod(req, &p); err == nil {
			result, err = s.subagentsUnsubscribe(p.SubscriptionID)
		}
	case proto.MethodSwarmSubscribe:
		var p proto.SwarmSubscribeParams
		if err = decodeMethod(req, &p); err == nil {
			result, err = s.swarmSubscribe(ctx, req, p)
		}
	case proto.MethodSwarmUnsubscribe:
		var p proto.SwarmUnsubscribeParams
		if err = decodeMethod(req, &p); err == nil {
			result, err = s.swarmUnsubscribe(p.SubscriptionID)
		}
	case proto.MethodSwarmHistory:
		var p proto.SwarmHistoryParams
		if err = decodeSwarmHistory(req, &p); err == nil {
			result, err = s.swarmHistory(ctx, req, p)
		}
	case proto.MethodStatsSubscribe:
		var p proto.StatsSubscribeParams
		if err = decodeStatsSubscribe(req, &p); err == nil {
			result, err = s.statsSubscribe(ctx, req, p)
		}
	case proto.MethodStatsUnsubscribe:
		var p proto.StatsUnsubscribeParams
		if err = decodeMethod(req, &p); err == nil {
			result, err = s.statsUnsubscribe(p.SubscriptionID)
		}
	case proto.MethodStatsSummary:
		var p proto.StatsSummaryParams
		if err = decodeMethod(req, &p); err == nil {
			result, err = s.statsSummary(ctx, req, p)
		}
	case proto.MethodChatUnsubscribe:
		var p proto.ChatUnsubscribeParams
		if err = decodeMethod(req, &p); err == nil {
			result, err = s.chatUnsubscribe(p.SubscriptionID)
		}
	case proto.MethodChatPrompt:
		var p proto.ChatPromptParams
		if err = decodeMethod(req, &p); err == nil {
			result, err = s.chatPrompt(ctx, p)
		}
	case proto.MethodChatReady:
		var p proto.ChatReadyParams
		if err = decodeMethod(req, &p); err == nil {
			result, err = s.chatReady(ctx, p)
		}
	case proto.MethodChatSend:
		var p proto.ChatSendParams
		if err = decodeMethod(req, &p); err == nil {
			result, err = s.chatSend(ctx, p)
		}
	case proto.MethodChatSendNow:
		var p proto.ChatSendNowParams
		if err = decodeMethod(req, &p); err == nil {
			result, err = s.chatSendNow(ctx, p)
		}
	case proto.MethodChatWithdraw:
		var p proto.ChatWithdrawParams
		if err = decodeMethod(req, &p); err == nil {
			result, err = s.chatWithdraw(ctx, p)
		}
	case proto.MethodChatModel:
		var p proto.ChatModelParams
		if err = decodeMethod(req, &p); err == nil {
			result, err = s.chatModel(ctx, p)
		}
	case proto.MethodChatInterrupt:
		var p proto.ChatInterruptParams
		if err = decodeMethod(req, &p); err == nil {
			result, err = s.chatInterrupt(ctx, p)
		}
	case proto.MethodChatKeys:
		var p proto.ChatKeysParams
		if err = decodeMethod(req, &p); err == nil {
			result, err = s.chatKeys(ctx, p)
		}
	case proto.MethodChatFill:
		var p proto.ChatFillParams
		if !utf8.Valid(req.Params) {
			err = proto.Errorf(proto.CodeInvalidParams, "invalid method parameters")
		} else if err = decodeMethod(req, &p); err == nil {
			result, err = s.chatFill(ctx, p)
		}
	case proto.MethodChatModels:
		var p proto.ChatModelsParams
		if err = decodeMethod(req, &p); err == nil {
			result, err = s.chatModels(ctx, p)
		}
	case proto.MethodChatFiles:
		var p chatFilesRequest
		if !utf8.Valid(req.Params) {
			err = proto.Errorf(proto.CodeInvalidParams, "invalid method parameters")
		} else if err = decodeMethod(req, &p); err == nil {
			result, err = s.chatFiles(ctx, req, p.ChatFilesParams)
		}
	case proto.MethodShellRun:
		var p proto.ShellRunParams
		if !validShellJSON(req.Params) {
			err = proto.Errorf(proto.CodeInvalidParams, "invalid method parameters")
		} else if err = decodeMethod(req, &p); err == nil {
			result, err = s.shellRun(ctx, req, p)
		}
	case proto.MethodShellCancel:
		var p proto.ShellCancelParams
		if err = decodeMethod(req, &p); err == nil {
			result, err = s.shellCancel(ctx, req, p)
		}
	case proto.MethodShellComplete:
		var p shellCompleteRequest
		if !validShellJSON(req.Params) {
			err = proto.Errorf(proto.CodeInvalidParams, "invalid method parameters")
		} else if err = decodeMethod(req, &p); err == nil {
			result, err = s.shellComplete(ctx, req, p.ShellCompleteParams)
		}
	case proto.MethodShellForward:
		var p proto.ShellForwardParams
		if err = decodeMethod(req, &p); err == nil {
			result, err = s.shellForward(ctx, req, p)
		}
	case proto.MethodAgentModels:
		var p proto.AgentModelsParams
		if err = decodeMethod(req, &p); err == nil {
			result, err = s.agentModels(ctx, req, p)
		}
	case proto.MethodChatCommands:
		var p proto.ChatCommandsParams
		if err = decodeMethod(req, &p); err == nil {
			result, err = s.chatCommands(ctx, req, p)
		}
	case proto.MethodChatImage:
		var p proto.ChatImageParams
		if err = decodeMethod(req, &p); err == nil {
			result, err = s.chatImage(ctx, p)
		}
	case proto.MethodChatTurnChanges:
		var p proto.ChatTurnChangesParams
		if err = decodeMethod(req, &p); err == nil {
			result, err = s.chatTurnChanges(ctx, p)
		}
	case proto.MethodChatTurnFile:
		var p proto.ChatTurnFileParams
		if err = decodeMethod(req, &p); err == nil {
			result, err = s.chatTurnFile(ctx, p)
		}
	case proto.MethodChatHistory:
		var p proto.ChatHistoryParams
		if err = decodeMethod(req, &p); err == nil {
			result, err = s.chatHistory(ctx, p)
		}
	case proto.MethodChatSearch:
		var p proto.ChatSearchParams
		if err = decodeMethod(req, &p); err == nil {
			result, err = s.chatSearch(ctx, req, p)
		}
	case proto.MethodAgentCheckCwd:
		var p proto.AgentCheckCwdParams
		if err = decodeMethod(req, &p); err == nil {
			// Its git queries can take seconds on a loaded server: the queue
			// goes on meanwhile, up to maxCheckCwds of them (§6.12).
			if s.checkCwds.Add(1) > maxCheckCwds {
				s.checkCwds.Add(-1)
				err = proto.Errorf(proto.CodeRateLimited, "too many directory checks in progress")
			} else if reply := req.Defer(); !s.worker(ctx, func() {
				defer s.checkCwds.Add(-1)
				reply(s.checkSpawnCwd(ctx, p))
			}) {
				s.checkCwds.Add(-1)
				err = proto.ErrClosed
			}
		}
	case proto.MethodAgentLaunch:
		var p proto.AgentLaunchParams
		if err = decodeMethod(req, &p); err == nil {
			result, err = s.launchSpawn(ctx, p)
		}
	case proto.MethodPortsSubscribe:
		var p proto.PortsSubscribeParams
		if err = decodeMethod(req, &p); err != nil {
			break
		}
		if s.portsCancel != nil {
			s.portsCancel()
			<-s.portsDone
		}
		var snap proto.PortsSnapshot
		snap, err = s.portsSnapshot(ctx, s.portsSeen)
		if err != nil {
			break
		}
		s.portsSeen = snap.Ports
		req.AfterReply(func() { s.startPorts(ctx, req, p.Interval(), snap) })
		result = snap
	case proto.MethodPathResolve:
		var p proto.PathResolveParams
		if err = decodeMethod(req, &p); err == nil {
			result = s.resolvePath(ctx, p)
		}
	case proto.MethodSessionsList:
		var p proto.SessionsListParams
		if err = decodeMethod(req, &p); err == nil {
			result = s.sessionsList(ctx, p)
		}
	case proto.MethodSessionsSearch:
		var p proto.SessionsSearchParams
		if err = decodeMethod(req, &p); err == nil {
			result, err = s.sessionsSearch(ctx, req, p)
		}
	case proto.MethodGitRun:
		var p proto.GitRunParams
		if err = decodeMethod(req, &p); err == nil {
			result, err = s.gitRun(ctx, req, p)
		}
	case proto.MethodGitCancel:
		var p proto.GitCancelParams
		if err = decodeMethod(req, &p); err == nil {
			result, err = s.gitCancel(p)
		}
	case proto.MethodGitChanges:
		var p proto.GitChangesParams
		if err = decodeMethod(req, &p); err == nil {
			err = s.gitRead(ctx, req, func(readCtx context.Context) (any, error) { return s.gitChanges(readCtx, p) })
		}
	case proto.MethodGitLog:
		var p proto.GitLogParams
		if err = decodeMethod(req, &p); err == nil {
			result, err = s.gitLog(ctx, p)
		}
	case proto.MethodGitRefs:
		var p proto.GitRefsParams
		if err = decodeMethod(req, &p); err == nil {
			result, err = s.gitRefs(ctx, p)
		}
	case proto.MethodGitWorktrees:
		var p proto.GitWorktreesParams
		if err = decodeMethod(req, &p); err == nil {
			err = s.gitRead(ctx, req, func(readCtx context.Context) (any, error) { return s.gitWorktreesBy(readCtx, ctx, p) })
		}
	case proto.MethodGitIgnored:
		var p proto.GitIgnoredParams
		if err = decodeMethod(req, &p); err == nil {
			result, err = s.gitIgnored(ctx, p)
		}
	case proto.MethodGitFileVersions:
		var p proto.GitFileVersionsParams
		if err = decodeMethod(req, &p); err == nil {
			result, err = s.gitFileVersions(ctx, p)
		}
	case proto.MethodFSRun:
		var p proto.FSRunParams
		if err = decodeMethod(req, &p); err == nil {
			result, err = s.fsRun(ctx, req, p)
		}
	case proto.MethodFSCancel:
		var p proto.FSCancelParams
		if err = decodeMethod(req, &p); err == nil {
			result, err = s.fsCancel(p)
		}
	case proto.MethodFSWatch:
		var p proto.FSWatchParams
		if err = decodeMethod(req, &p); err == nil {
			result, err = s.watch(ctx, req, p)
		}
	case proto.MethodFSUnwatch:
		var p proto.FSUnwatchParams
		if err = decodeMethod(req, &p); err != nil {
			break
		}
		s.pruneWatches()
		w := s.watches[p.WatchID]
		if w == nil {
			err = proto.Errorf(proto.CodeNotFound, "watch does not exist")
			break
		}
		w.cancel()
		<-w.done
		delete(s.watches, p.WatchID)
	case proto.MethodSecretStore:
		var p proto.SecretStoreParams
		if err = decodeMethod(req, &p); err == nil {
			result, err = s.storeSecret(p)
		}
	case proto.MethodSecretDelete:
		var p proto.SecretDeleteParams
		if err = decodeMethod(req, &p); err == nil {
			result, err = s.deleteSecret(p)
		}
	case proto.MethodSecretList:
		var p proto.SecretListParams
		if err = decodeMethod(req, &p); err == nil {
			result, err = s.listSecrets()
		}
	case proto.MethodSecretEnvInspect:
		var p proto.SecretEnvInspectParams
		if err = decodeMethod(req, &p); err == nil {
			err = s.gitRead(ctx, req, func(readCtx context.Context) (any, error) { return s.inspectSecretEnv(readCtx, p) })
		}
	case proto.MethodSecretEnvWrite:
		var p proto.SecretEnvWriteParams
		if !utf8.Valid(req.Params) {
			err = proto.Errorf(proto.CodeInvalidParams, "invalid env file parameters")
		} else if err = decodeMethod(req, &p); err == nil {
			result, err = s.writeSecretEnv(p)
		}
	case proto.MethodPresetsSet:
		var p proto.PresetsSetParams
		if err = decodeMethod(req, &p); err == nil {
			result, err = s.presetsSet(ctx, req, p)
			if err == nil {
				s.scheduleUnattendedCheck()
			}
		}
	case proto.MethodTmuxLastInput:
		var p proto.TmuxLastInputParams
		if err = decodeMethod(req, &p); err == nil {
			result, err = s.tmuxLastInput(ctx, req, p)
		}
	case proto.MethodTmuxNoteInput:
		var p proto.TmuxNoteInputParams
		if err = decodeMethod(req, &p); err == nil {
			result, err = s.tmuxNoteInput(ctx, p)
		}
	case proto.MethodSpawnsAccept:
		var p proto.SpawnsAcceptParams
		if err = decodeMethod(req, &p); err == nil {
			result, err = s.spawnsAccept(ctx, req, p)
			if err == nil {
				s.scheduleUnattendedCheck()
			}
		}
	case proto.MethodSpawnsStop:
		var p proto.SpawnsStopParams
		if err = decodeMethod(req, &p); err == nil {
			result, err = s.spawnsStop(ctx, req, p)
		}
	case proto.MethodSpawnsAnswer:
		var p proto.SpawnsAnswerParams
		if err = decodeMethod(req, &p); err == nil {
			result, err = s.spawnsAnswer(ctx, req, p)
		}
	case proto.MethodSpawnsOffer:
		var p proto.SpawnsOfferParams
		if err = decodeMethod(req, &p); err == nil {
			result, err = s.spawnsOffer(ctx, req, p)
		}
	case proto.MethodSpawnsWait:
		var p proto.SpawnsWaitParams
		if err = decodeMethod(req, &p); err == nil {
			result, err = s.spawnsWait(ctx, req, p)
		}
	case proto.MethodSpawnsDecide:
		var p proto.SpawnsDecideParams
		if err = decodeMethod(req, &p); err == nil {
			result, err = s.spawnsDecide(ctx, req, p)
		}
	default:
		return nil, nil, false
	}
	return result, err, true
}

// maxCheckCwds bounds the agent.checkCwd requests in progress at once.
const maxCheckCwds = 16

// maxGitReads bounds the background requests that read git in progress at
// once; past it they are refused as rate_limited (§6.8).
const maxGitReads = 32

// gitRead answers a request in the background. Run hands it over as it reads
// it (Unqueued), so its time limit counts from now (§6.8).
func (s *serveState) gitRead(ctx context.Context, req *proto.Request, read func(context.Context) (any, error)) error {
	if s.gitReads.Add(1) > maxGitReads {
		s.gitReads.Add(-1)
		return proto.Errorf(proto.CodeRateLimited, "too many git reads in progress")
	}
	readCtx, cancel := context.WithTimeout(ctx, commandTimeout)
	reply := req.Defer()
	if !s.worker(ctx, func() {
		defer s.gitReads.Add(-1)
		defer cancel()
		reply(read(readCtx))
	}) {
		cancel()
		s.gitReads.Add(-1)
		return proto.ErrClosed
	}
	return nil
}

func (s *serveState) worker(ctx context.Context, fn func()) bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.closed || ctx.Err() != nil {
		return false
	}
	s.workers.Add(1)
	go func() { defer s.workers.Done(); fn() }()
	return true
}
func (s *serveState) startMaintenance(ctx context.Context) {
	if s.maintenance {
		return
	}
	s.maintenance = true
	s.worker(ctx, func() {
		s.updateClaudePlugin()
		s.cleanup(ctx)
		ticker := time.NewTicker(10 * time.Minute)
		defer ticker.Stop()
		for {
			select {
			case <-ctx.Done():
				return
			case <-ticker.C:
				s.cleanup(ctx)
			}
		}
	})
}
func (s *serveState) startPorts(ctx context.Context, req *proto.Request, interval int, initial proto.PortsSnapshot) {
	ctx, cancel := context.WithCancel(ctx)
	s.portsCancel = cancel
	done := make(chan struct{})
	s.portsDone = done
	if !s.worker(ctx, func() {
		defer close(done)
		last := initial.Ports
		ticker := time.NewTicker(time.Duration(interval) * time.Millisecond)
		defer ticker.Stop()
		for {
			select {
			case <-ctx.Done():
				return
			case <-ticker.C:
				snap, err := s.portsSnapshot(ctx, last)
				if ctx.Err() != nil {
					return
				}
				if err != nil {
					s.diagnostic("port scan failed")
					continue
				}
				change := portsDiff(last, snap.Ports)
				last = snap.Ports
				s.portsSeen = last
				if len(change.Added)+len(change.Removed) > 0 {
					if req.Notify(proto.NotifyPortsChanged, change) != nil {
						return
					}
				}
			}
		}
	}) {
		cancel()
		close(done)
	}
}
