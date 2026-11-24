package helper

import (
	"context"
	"encoding/json"
	"errors"
	"os"
	"path"
	"slices"
	"sync"
	"sync/atomic"
	"time"

	"phroura/internal/proto"
)

const swarmRetainedBytes = 4 << 20

// Only an adapter with a swarm on disk implements this optional capability.
type swarmBoardReader interface {
	swarmSystemDir(record string) string
}

func (a agyAgent) swarmSystemDir(record string) string {
	if !a.ChatPath(record) {
		return ""
	}
	return path.Dir(path.Dir(record))
}

type swarmBoardSubscription struct {
	ctx    context.Context
	cancel context.CancelFunc
	wire   sync.Mutex
	// The worker publishes completed polls, including the older posts needed
	// for history, as an immutable snapshot.
	posts atomic.Pointer[[]swarmBoardPost]
}

type swarmBoardPost struct {
	proto.SwarmPost
	bytes int
}

func (s *serveState) swarmSubscribe(ctx context.Context, req *proto.Request, p proto.SwarmSubscribeParams) (any, error) {
	for id, sub := range s.swarmBoards {
		if sub.ctx.Err() != nil {
			delete(s.swarmBoards, id)
		}
	}
	if s.swarmBoards[p.SubscriptionID] != nil {
		return nil, proto.Errorf(proto.CodeInvalidParams, "swarm subscription already exists")
	}
	reader, ok := lookupAdapter(p.Agent).(swarmBoardReader)
	if !ok {
		return nil, proto.Errorf(proto.CodeUnsupported, "agent does not support swarm")
	}
	sys := reader.swarmSystemDir(p.Path)
	if sys == "" {
		return nil, chatNotFound()
	}
	if len(s.swarmBoards) >= proto.MaxSwarmSubscriptions {
		return nil, proto.Errorf(proto.CodeTooLarge, "too many swarm subscriptions")
	}
	ctx, cancel := context.WithCancel(ctx)
	sub := &swarmBoardSubscription{ctx: ctx, cancel: cancel}
	if s.swarmBoards == nil {
		s.swarmBoards = make(map[string]*swarmBoardSubscription)
	}
	s.swarmBoards[p.SubscriptionID] = sub
	reply := req.Defer()
	if !s.worker(ctx, func() {
		defer cancel()
		env := s.cli.env
		var record swarmBoardRecord
		err := record.refresh(env, p.Path)
		sub.wire.Lock()
		switch {
		case ctx.Err() != nil:
			reply(nil, proto.Errorf(proto.CodeNotFound, "swarm subscription does not exist"))
		case err != nil && !errors.Is(err, errChatMissing):
			cancel()
			reply(nil, chatNotFound())
		default:
			reply(struct{}{}, nil)
		}
		sub.wire.Unlock()
		if ctx.Err() == nil {
			sub.watch(req, env, p, path.Join(sys, "swarm"), record)
		}
	}) {
		cancel()
		delete(s.swarmBoards, p.SubscriptionID)
		return nil, proto.ErrClosed
	}
	return nil, nil
}

func (s *serveState) swarmUnsubscribe(id string) (any, error) {
	sub := s.swarmBoards[id]
	delete(s.swarmBoards, id)
	if sub == nil || sub.ctx.Err() != nil {
		return nil, proto.Errorf(proto.CodeNotFound, "swarm subscription does not exist")
	}
	sub.cancel()
	// Drain any write already underway. The cancelled worker will skip every
	// subsequent notification even if its current disk operation is blocked.
	sub.wire.Lock()
	sub.wire.Unlock()
	return struct{}{}, nil
}

func decodeSwarmHistory(req *proto.Request, p *proto.SwarmHistoryParams) error {
	if err := decodeMethod(req, p); err != nil {
		return err
	}
	if p.Limit == 0 {
		var raw struct{ Limit json.RawMessage }
		if req.Decode(&raw) != nil || len(raw.Limit) != 0 {
			return proto.Errorf(proto.CodeInvalidParams, "invalid swarm history limit")
		}
		p.Limit = proto.DefaultSwarmHistoryLimit
	}
	return nil
}

func (s *serveState) swarmHistory(ctx context.Context, req *proto.Request, p proto.SwarmHistoryParams) (any, error) {
	sub := s.swarmBoards[p.SubscriptionID]
	if sub == nil || sub.ctx.Err() != nil {
		return nil, proto.Errorf(proto.CodeNotFound, "swarm subscription does not exist")
	}
	published := sub.posts.Load()
	if published == nil {
		return proto.SwarmHistoryResult{Posts: []proto.SwarmPost{}}, nil
	}
	reply := req.Defer()
	if !s.worker(ctx, func() {
		page := swarmBoardPage(*published, p.Before, p.Limit)
		reply(page, nil)
	}) {
		return nil, proto.ErrClosed
	}
	return nil, nil
}

type swarmBoardRecord struct {
	info os.FileInfo
	main bool
}

func (r *swarmBoardRecord) refresh(env Env, name string) error {
	info := agyOwnedFile(env, name)
	if info != nil && r.info != nil && sameSteerFile(r.info, info) {
		if r.main {
			return nil
		}
		return chatNotFound()
	}
	f, info, _, err := openChatFile(name, env)
	if err != nil {
		*r = swarmBoardRecord{}
		return err
	}
	defer f.Close()
	var head [256]byte
	n, _ := f.ReadAt(head[:], 0)
	r.info, r.main = info, agyUserPrefix.Match(head[:n])
	if !r.main {
		return chatNotFound()
	}
	return nil
}

type swarmBoardPoll struct {
	agyBoard
	configInfo os.FileInfo
	local      bool
	posts      []swarmBoardPost
	postBytes  int // encoded post sizes plus one separator per post
}

func (v *swarmBoardPoll) poll(ctx context.Context, env Env, dir string, main bool) (bool, int) {
	config := path.Join(dir, "swarm.json")
	var info os.FileInfo
	if main {
		info = agyOwnedFile(env, config)
	}
	wasLocal := v.local
	switch {
	case info == nil:
		v.local = false
	case v.configInfo == nil || !sameSteerFile(info, v.configInfo):
		v.local = agyReadObject[agySwarmConfig](env, config, agyAgentFileLimit).local()
	}
	v.configInfo = info
	reset, firstNew := wasLocal != v.local, len(v.posts)
	v.agyBoard.poll(ctx, env, path.Join(dir, "board.jsonl"), v.local, false, func() {
		reset, v.posts, v.postBytes = true, nil, 0
	}, func(post proto.SwarmPost) {
		data, _ := json.Marshal(post)
		v.posts = append(v.posts, swarmBoardPost{post, len(data)})
		v.postBytes += len(data) + 1
		for v.postBytes+1 > swarmRetainedBytes {
			v.postBytes -= v.posts[0].bytes + 1
			v.posts[0] = swarmBoardPost{}
			v.posts = v.posts[1:]
			if firstNew == 0 {
				reset = true // a new post was already evicted
			} else {
				firstNew--
			}
		}
	})
	if reset {
		return true, 0
	}
	return false, firstNew
}

func (sub *swarmBoardSubscription) watch(req *proto.Request, env Env, p proto.SwarmSubscribeParams, dir string, record swarmBoardRecord) {
	var view swarmBoardPoll
	first := true
	ctx := sub.ctx
	for ctx.Err() == nil {
		reset, firstNew := view.poll(ctx, env, dir, record.main)
		if first || reset || firstNew < len(view.posts) {
			published := slices.Clone(view.posts)
			sub.posts.Store(&published)
			event := swarmBoardEvent(p.SubscriptionID, view.posts, first || reset, firstNew)
			sub.wire.Lock()
			send := ctx.Err() == nil && req.Notify(proto.NotifySwarmPosts, event) == nil
			sub.wire.Unlock()
			if !send {
				return
			}
			first = false
		}
		timer := time.NewTimer(time.Second)
		select {
		case <-ctx.Done():
			timer.Stop()
			return
		case <-timer.C:
		}
		if ctx.Err() == nil {
			_ = record.refresh(env, p.Path)
		}
	}
}

func swarmBoardEvent(id string, posts []swarmBoardPost, reset bool, firstNew int) proto.SwarmPostsParams {
	event := proto.SwarmPostsParams{SubscriptionID: id}
	if !reset {
		delta := posts[firstNew:]
		if len(delta) <= proto.MaxSwarmResetPosts {
			page := swarmBoardPage(delta, 0, proto.MaxSwarmResetPosts)
			if page.More == 0 {
				event.Posts = page.Posts
				return event
			}
		}
	}
	page := swarmBoardPage(posts, 0, proto.MaxSwarmResetPosts)
	event.Reset, event.Posts, event.More = true, page.Posts, &page.More
	return event
}

// Take a suffix of the matching posts. After a count or byte limit is hit,
// earlier matching posts all contribute to More, even if a smaller one fits.
func swarmBoardPage(posts []swarmBoardPost, before int64, limit int) proto.SwarmHistoryResult {
	page := proto.SwarmHistoryResult{Posts: make([]proto.SwarmPost, 0, min(limit, len(posts)))}
	bytes := 2 // the array brackets
	for i := len(posts) - 1; i >= 0; i-- {
		item := posts[i]
		if before > 0 && item.Seq >= before {
			continue
		}
		next := bytes + item.bytes
		if len(page.Posts) != 0 {
			next++ // comma
		}
		if page.More > 0 || len(page.Posts) == limit || next > proto.MaxSwarmPostsBytes {
			if before == 0 {
				page.More = i + 1
				break
			}
			page.More++
			continue
		}
		bytes = next
		page.Posts = append(page.Posts, item.SwarmPost)
	}
	for i, j := 0, len(page.Posts)-1; i < j; i, j = i+1, j-1 {
		page.Posts[i], page.Posts[j] = page.Posts[j], page.Posts[i]
	}
	return page
}
