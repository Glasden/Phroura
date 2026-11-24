package helper

import (
	"context"
	"encoding/json"
	"errors"
	"reflect"
	"time"

	"phroura/internal/proto"
)

type subagentsSubscription struct {
	cancel context.CancelFunc
	done   chan struct{}
}

// Only request handlers touch the map; workers publish their exit through done.
func (s *serveState) pruneSubagents() {
	for id, sub := range s.subagents {
		select {
		case <-sub.done:
			delete(s.subagents, id)
		default:
		}
	}
}

func (s *serveState) subagentsSubscribe(ctx context.Context, req *proto.Request, p proto.SubagentsSubscribeParams) (any, error) {
	s.pruneSubagents()
	if s.subagents[p.SubscriptionID] != nil {
		return nil, proto.Errorf(proto.CodeInvalidParams, "subagents subscription already exists")
	}
	spec, ok := proto.LookupAgent(p.Agent)
	a, supported := lookupAdapter(p.Agent).(chatReader)
	if !ok || !spec.Chat || !supported {
		return nil, proto.Errorf(proto.CodeUnsupported, "agent does not support chat")
	}
	if !a.ChatPath(p.Path) {
		return nil, chatNotFound()
	}
	if len(s.subagents) >= proto.MaxSubagentsSubscriptions {
		return nil, proto.Errorf(proto.CodeTooLarge, "too many subagents subscriptions")
	}
	f, _, _, err := openChatFile(p.Path, s.cli.env)
	if err != nil && !errors.Is(err, errChatMissing) {
		return nil, chatNotFound()
	}
	if f != nil {
		var child chatReader
		if selector, ok := a.(chatRecordSelector); ok {
			child, _ = selector.ChatSubagentRecord(f)
		}
		f.Close()
		if child != nil {
			return nil, chatNotFound()
		}
	}
	ctx, cancel := context.WithCancel(ctx)
	sub := &subagentsSubscription{cancel: cancel, done: make(chan struct{})}
	if s.subagents == nil {
		s.subagents = map[string]*subagentsSubscription{}
	}
	s.subagents[p.SubscriptionID] = sub
	ready := make(chan struct{})
	req.AfterReply(func() { close(ready) })
	if !s.worker(ctx, func() {
		defer close(sub.done)
		defer cancel()
		select {
		case <-ctx.Done():
			return
		case <-ready:
		}
		s.subagentsLoop(ctx, req, p, a)
	}) {
		cancel()
		close(sub.done)
		delete(s.subagents, p.SubscriptionID)
		return nil, proto.ErrClosed
	}
	return struct{}{}, nil
}

func (s *serveState) subagentsUnsubscribe(id string) (any, error) {
	s.pruneSubagents()
	sub := s.subagents[id]
	if sub == nil {
		return nil, proto.Errorf(proto.CodeNotFound, "subagents subscription does not exist")
	}
	sub.cancel()
	<-sub.done
	delete(s.subagents, id)
	return struct{}{}, nil
}

func (s *serveState) subagentsLoop(ctx context.Context, req *proto.Request, p proto.SubagentsSubscribeParams, a chatReader) {
	agentsCache := chatAgentsCache{ctx: ctx}
	var delegationsCache chatDelegationsCache
	conversation := ""
	if reader, ok := a.(chatConversationReader); ok {
		if id, main := reader.ChatConversation(p.Path); main {
			conversation = id
		}
	}
	var emitted proto.SubagentsChangedParams
	first := true
	for {
		if ctx.Err() != nil {
			return
		}
		next := proto.SubagentsChangedParams{SubscriptionID: p.SubscriptionID}
		if subagentsMainRecord(s.cli.env, p) {
			if reader, ok := a.(chatAgentsReader); ok {
				value := limitAgentsSnapshot(reader.ChatAgents(s.cli.env, p.Path, &agentsCache))
				if value.Valid() && !value.Empty() {
					next.Agents = &value
				}
			}
			if conversation != "" {
				value := readChatDelegations(s.cli.env, conversation, &delegationsCache)
				if value.Valid() && !value.Empty() {
					next.Delegations = &value
				}
			}
		}
		// Disk reads can outlive cancellation. Do not send what they returned.
		if ctx.Err() != nil {
			return
		}
		if first || !reflect.DeepEqual(next, emitted) {
			if raw, err := json.Marshal(next); err == nil {
				err = req.Notify(proto.NotifySubagentsChanged, json.RawMessage(raw))
				switch {
				case err == nil:
					emitted, first = next, false
				case !errors.Is(err, proto.ErrTooLarge):
					return
				}
			}
		}
		// Start the next interval after the read: even a slow disk cannot cause
		// a queued ticker tick to read again immediately.
		timer := time.NewTimer(time.Second)
		select {
		case <-ctx.Done():
			timer.Stop()
			return
		case <-timer.C:
		}
	}
}

// agy shares a path layout between main and child records. A missing
// transcript can still have delegations, but an unfinished head or a
// child transcript must not publish that conversation's snapshots.
func subagentsMainRecord(env Env, p proto.SubagentsSubscribeParams) bool {
	if p.Agent != proto.AgentAgy {
		return true
	}
	f, _, _, err := openChatFile(p.Path, env)
	if err != nil {
		return errors.Is(err, errChatMissing)
	}
	defer f.Close()
	child, ready := agySubagentHead(f)
	return ready && !child
}
