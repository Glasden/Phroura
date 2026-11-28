package helper

import (
	"encoding/json"
	"io"
	"os"
	"slices"
	"sync"
	"time"

	"phroura/internal/proto"
)

const (
	roleOption           = "@phroura-role"
	rolesFile            = "roles.json"
	maxRolesFile         = 128 << 10
	maxRoleConversations = 512
)

type roleKey struct {
	agent, id string
}

type roleConversation struct {
	Agent string `json:"agent"`
	ID    string `json:"id"`
	Role  string `json:"role"`
	At    string `json:"at"`
}

type roleRegistry struct {
	conversations []roleConversation
	byKey         map[roleKey]string
}

// The snapshot poller and request handler share the cache. Returned maps are
// immutable: updates publish a fresh registry instead of editing one in use.
type roleStore struct {
	mu     sync.Mutex
	info   os.FileInfo
	cached roleRegistry
}

func (s *roleStore) current(env Env) map[roleKey]string {
	s.mu.Lock()
	defer s.mu.Unlock()
	dir, err := openLaunchDirectory(env, false)
	if err != nil {
		s.info, s.cached = nil, roleRegistry{}
		return nil
	}
	defer dir.Close()
	return s.load(dir).byKey
}

// load checks the open file before using the cache, including after another
// serve has published a replacement with the same timestamp.
func (s *roleStore) load(dir *launchDirectory) roleRegistry {
	f, err := dir.open(rolesFile)
	if err != nil {
		s.info, s.cached = nil, roleRegistry{}
		return s.cached
	}
	defer f.Close()
	info, err := f.Stat()
	if err != nil || info.Size() > maxRolesFile {
		s.info, s.cached = nil, roleRegistry{}
		return s.cached
	}
	if s.info != nil && s.info.ModTime().Equal(info.ModTime()) && s.info.Size() == info.Size() && os.SameFile(s.info, info) {
		return s.cached
	}
	s.info, s.cached = info, readRoleRegistry(f)
	return s.cached
}

func readRoleRegistry(r io.Reader) roleRegistry {
	var record struct {
		Version       int               `json:"version"`
		Conversations []json.RawMessage `json:"conversations"`
	}
	b, err := io.ReadAll(io.LimitReader(r, maxRolesFile+1))
	if err != nil || len(b) > maxRolesFile || json.Unmarshal(b, &record) != nil || record.Version != 1 {
		return roleRegistry{}
	}
	registry := roleRegistry{byKey: make(map[roleKey]string)}
	for _, raw := range record.Conversations {
		var entry roleConversation
		if json.Unmarshal(raw, &entry) != nil || entry.Role != proto.RoleCoordinator || !proto.ValidAgentSessionID(entry.ID) {
			continue
		}
		if _, known := proto.LookupAgent(entry.Agent); !known {
			continue
		}
		key := roleKey{entry.Agent, entry.ID}
		if registry.byKey[key] == "" {
			registry.byKey[key] = entry.Role
			registry.conversations = append(registry.conversations, entry)
		}
	}
	if excess := len(registry.conversations) - maxRoleConversations; excess > 0 {
		slices.SortStableFunc(registry.conversations, func(a, b roleConversation) int {
			aTime, _ := time.Parse(time.RFC3339, a.At)
			bTime, _ := time.Parse(time.RFC3339, b.At)
			return aTime.Compare(bTime)
		})
		for _, entry := range registry.conversations[:excess] {
			delete(registry.byKey, roleKey{entry.Agent, entry.ID})
		}
		registry.conversations = registry.conversations[excess:]
	}
	return registry
}

func (s *roleStore) remember(env Env, keys []roleKey) {
	if len(keys) == 0 {
		return
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	dir, err := openLaunchDirectory(env, true)
	if err != nil {
		return
	}
	defer dir.Close()
	// Separate serve processes also share the registry. Load again under the
	// directory lock so concurrent snapshots cannot discard each other's IDs.
	if err := dir.lock(); err != nil {
		return
	}
	registry := s.load(dir)
	var added []roleConversation
	seen := make(map[roleKey]bool, len(keys))
	at := env.now().UTC().Format(time.RFC3339)
	for _, key := range keys {
		if !proto.ValidAgentSessionID(key.id) || registry.byKey[key] != "" || seen[key] {
			continue
		}
		seen[key] = true
		added = append(added, roleConversation{key.agent, key.id, proto.RoleCoordinator, at})
	}
	if len(added) == 0 {
		return
	}
	conversations := append(registry.conversations, added...)
	if len(conversations) > maxRoleConversations {
		conversations = conversations[len(conversations)-maxRoleConversations:]
	}
	record := struct {
		Version       int                `json:"version"`
		Conversations []roleConversation `json:"conversations"`
	}{1, conversations}
	b, err := json.Marshal(record)
	if err == nil && len(b)+1 <= maxRolesFile && dir.write(rolesFile, append(b, '\n')) == nil {
		s.info, s.cached = nil, roleRegistry{}
	}
}
