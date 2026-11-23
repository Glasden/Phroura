package helper

import (
	"cmp"
	"context"
	"os"
	"path"
	"slices"
	"strings"
	"sync"
	"time"

	"phroura/internal/proto"
)

const agyCatalogTTL = 10 * time.Minute

type agyPickerCatalog struct {
	models       []proto.ChatModelOption
	plannerTails []string
	hasRoles     bool
}

type agyPanelNames struct {
	planners, executors []string
}

type agyCatalogEntry struct {
	executable os.FileInfo
	expires    time.Time // zero while the background read is in flight
	catalog    agyPickerCatalog
	names      agyPanelNames
}

// A serve process owns one connection. Entries are shared by its panes with the
// same configuration root and executable, and published by the catalog worker.
var agyCatalogs = struct {
	sync.Mutex
	byRoot map[string][]*agyCatalogEntry
}{byRoot: make(map[string][]*agyCatalogEntry)}

func agyProcessHome(env Env, proc string) string {
	data := readSelfStateFile(env, path.Join(proc, "environ"), maxCmdlineSize)
	if len(data) == 0 || data[len(data)-1] != 0 {
		return ""
	}
	for field := range strings.SplitSeq(string(data), "\x00") {
		if home, ok := strings.CutPrefix(field, "HOME="); ok && path.IsAbs(home) {
			return path.Clean(home)
		}
	}
	return ""
}

func sameAgyExecutable(a, b os.FileInfo) bool {
	return os.SameFile(a, b) && a.Size() == b.Size() && a.ModTime().Equal(b.ModTime())
}

func (s *serveState) agyLiveCatalog(ctx context.Context, home, proc string) (agyPickerCatalog, agyPanelNames, *agyCatalogEntry) {
	var empty agyPickerCatalog
	var noNames agyPanelNames
	if home == "" {
		return empty, noNames, nil
	}
	live, err := os.Stat(path.Join(proc, "exe"))
	if err != nil || !live.Mode().IsRegular() {
		return empty, noNames, nil
	}
	root := path.Join(home, ".gemini")
	if entry := cachedAgyCatalog(root, live, s.chatTime()); entry != nil {
		agyCatalogs.Lock()
		defer agyCatalogs.Unlock()
		return entry.catalog, entry.names, entry
	}
	// The executable is looked up outside the lock: a slow file system holds up
	// this request only, not the others or a worker publishing its catalog.
	env := s.cli.env
	// Keep the normal catalog environment and executable search, but use this
	// pane's HOME both for the fallback path and for the CLI's configuration.
	catalogEnv := env
	catalogEnv.Getenv = func(key string) string {
		if key == "HOME" {
			return home
		}
		return env.getenv(key)
	}
	executable := agentCatalogExecutable(catalogEnv, "agy")
	if !path.IsAbs(executable) {
		return empty, noNames, nil
	}
	installed, err := os.Stat(executable)
	if err != nil || !sameAgyExecutable(live, installed) {
		return empty, noNames, nil
	}
	agyCatalogs.Lock()
	defer agyCatalogs.Unlock()
	for _, entry := range agyCatalogs.byRoot[root] {
		// Another request started one meanwhile.
		if sameAgyExecutable(entry.executable, live) {
			return entry.catalog, entry.names, entry
		}
	}
	entry := &agyCatalogEntry{executable: live}
	agyCatalogs.byRoot[root] = append(agyCatalogs.byRoot[root], entry)
	if !s.worker(ctx, func() {
		var catalog agyPickerCatalog
		if pinned := pinAgyPickerExecutable(proc, live); pinned != nil {
			defer pinned.Close()
			var environ []string
			if env.Environ != nil {
				for _, field := range env.Environ() {
					if !strings.HasPrefix(field, "HOME=") {
						environ = append(environ, field)
					}
				}
			}
			environ = append(environ, "HOME="+home)
			catalog = makeAgyPickerCatalog(runAgyModelCatalog(ctx, executable, home, environ, pinned))
		}
		agyCatalogs.Lock()
		defer agyCatalogs.Unlock()
		if len(catalog.models) == 0 {
			removeAgyCatalogEntry(root, entry)
			return
		}
		entry.catalog, entry.expires = catalog, s.chatTime().Add(agyCatalogTTL)
	}) {
		removeAgyCatalogEntry(root, entry)
	}
	return empty, noNames, nil
}

// cachedAgyCatalog drops the expired entries and finds this executable's.
func cachedAgyCatalog(root string, live os.FileInfo, now time.Time) *agyCatalogEntry {
	agyCatalogs.Lock()
	defer agyCatalogs.Unlock()
	for key, entries := range agyCatalogs.byRoot {
		entries = slices.DeleteFunc(entries, func(e *agyCatalogEntry) bool {
			return !e.expires.IsZero() && !now.Before(e.expires)
		})
		if len(entries) == 0 {
			delete(agyCatalogs.byRoot, key)
		} else {
			agyCatalogs.byRoot[key] = entries
		}
	}
	for _, entry := range agyCatalogs.byRoot[root] {
		if sameAgyExecutable(entry.executable, live) {
			return entry
		}
	}
	return nil
}

// The caller holds agyCatalogs.
func removeAgyCatalogEntry(root string, entry *agyCatalogEntry) {
	entries := slices.DeleteFunc(agyCatalogs.byRoot[root], func(e *agyCatalogEntry) bool { return e == entry })
	if len(entries) == 0 {
		delete(agyCatalogs.byRoot, root)
	} else {
		agyCatalogs.byRoot[root] = entries
	}
}

func (e *agyCatalogEntry) rememberPanel(names agyPanelNames) {
	agyCatalogs.Lock()
	defer agyCatalogs.Unlock()
	if len(names.planners) > 0 {
		e.names.planners = names.planners
	}
	if len(names.executors) > 0 {
		e.names.executors = names.executors
	}
}

func makeAgyPickerCatalog(raw []proto.AgentModelOption) agyPickerCatalog {
	var catalog agyPickerCatalog
	for _, m := range raw {
		if agyIsOrchestrator(m.Name) {
			if tail, ok := strings.CutPrefix(m.Name, "Orchestrator ("); ok {
				if tail, ok := strings.CutSuffix(tail, ")"); ok && tail != "" {
					catalog.plannerTails = append(catalog.plannerTails, " "+tail)
				}
			}
			if !catalog.hasRoles {
				catalog.hasRoles = true
				catalog.models = append(catalog.models, proto.ChatModelOption{
					ID: proto.ChatModelOrchestrator, Name: "Orchestrator", Efforts: []string{},
				})
			}
		} else if m.ID != proto.ChatModelOrchestrator && proto.ValidPlainChatModelID(m.ID) {
			catalog.models = append(catalog.models, proto.ChatModelOption{
				ID: m.ID, Name: m.Name, Efforts: append([]string{}, m.Efforts...),
			})
		}
	}
	return catalog
}

func (c agyPickerCatalog) byName(name string) proto.ChatModelOption {
	if name != "" {
		for _, m := range c.models {
			// A model named by its id alone has no separate name (§6.27).
			if cmp.Or(m.Name, m.ID) == name && m.ID != proto.ChatModelOrchestrator {
				return m
			}
		}
	}
	return proto.ChatModelOption{}
}

func (c agyPickerCatalog) roleOptions(names agyPanelNames, planner, executor proto.ChatModelRole, current *proto.ChatModelSelection) *proto.ChatModelRoleOptions {
	if !c.hasRoles {
		return nil
	}
	planners := c.roleCandidates(names.planners, func(m proto.ChatModelOption) bool {
		return strings.HasPrefix(m.ID, "claude-opus") || slices.ContainsFunc(c.plannerTails, func(tail string) bool {
			return strings.HasSuffix(m.Name, tail)
		})
	}, planner, roleOf(current, true))
	executors := c.roleCandidates(names.executors, func(m proto.ChatModelOption) bool {
		return strings.HasSuffix(m.ID, "-hydrogen") || strings.HasPrefix(m.ID, "claude-sonnet")
	}, executor, roleOf(current, false))
	return &proto.ChatModelRoleOptions{Planners: planners, Executors: executors}
}

func roleOf(current *proto.ChatModelSelection, planner bool) proto.ChatModelRole {
	if current != nil {
		if planner && current.Planner != nil {
			return *current.Planner
		}
		if !planner && current.Executor != nil {
			return *current.Executor
		}
	}
	return proto.ChatModelRole{}
}

func (c agyPickerCatalog) roleCandidates(names []string, infer func(proto.ChatModelOption) bool, configured, current proto.ChatModelRole) []proto.ChatModelOption {
	options := []proto.ChatModelOption{}
	seen := map[string]bool{}
	add := func(m proto.ChatModelOption) {
		if m.ID != "" && m.ID != proto.ChatModelOrchestrator && !seen[m.ID] {
			seen[m.ID] = true
			options = append(options, m)
		}
	}
	if names != nil {
		for _, name := range names {
			add(c.byName(name))
		}
	} else {
		for _, m := range c.models {
			if infer(m) {
				add(m)
			}
		}
	}
	add(c.byName(configured.Name))
	add(c.byName(current.Name))
	// Retain the configured and live roles even when the panel listed more
	// candidates than the protocol can send.
	for len(options) > proto.MaxChatModelRoleOptions {
		i := len(options) - 1
		for options[i].ID == configured.ID || options[i].ID == current.ID {
			i--
		}
		options = slices.Delete(options, i, i+1)
	}
	return options
}
