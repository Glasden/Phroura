package helper

import (
	"context"
	"path"
	"sort"
	"strconv"
	"strings"

	"phroura/internal/proto"
)

type paneProcess struct {
	comm     string
	parent   int
	children []int
}

// processTree is one scan per snapshot, shared by all panes.
type processTree struct {
	root      string
	processes map[int]*paneProcess
}

func scanProcesses(ctx context.Context, root string) processTree {
	tree := processTree{root: root, processes: map[int]*paneProcess{}}
	if root == "" || ctx.Err() != nil {
		return tree
	}
	dir, err := openDirectory(root)
	if err != nil {
		return tree
	}
	defer dir.Close()
	for ctx.Err() == nil {
		entries, err := dir.ReadDir(64)
		for _, entry := range entries {
			name := entry.Name()
			pid, err := strconv.Atoi(name)
			if err != nil || pid <= 0 || name != strconv.Itoa(pid) || !entry.IsDir() {
				continue
			}
			comm, ppid, ok := readStat(path.Join(root, name, "stat"))
			if ok {
				tree.processes[pid] = &paneProcess{comm: comm, parent: ppid}
			}
		}
		if err != nil || len(entries) == 0 {
			break
		}
	}
	for pid, proc := range tree.processes {
		if parent := tree.processes[proc.parent]; parent != nil {
			parent.children = append(parent.children, pid)
		}
	}
	return tree
}

// agent searches at most 32 levels, including the pane process at level 0.
// Sorting each entire level gives a stable lowest-PID tie break.
func (tree processTree) agent(pid int) *proto.PaneAgent {
	level := []int{pid}
	visited := map[int]bool{}
	for depth := 0; depth < maxAncestors && len(level) != 0; depth++ {
		sort.Ints(level)
		var next []int
		for _, pid := range level {
			process := tree.processes[pid]
			if process == nil || visited[pid] {
				continue
			}
			visited[pid] = true
			kind := agentKind(process.comm, nil)
			if kind == "" {
				kind = agentKind(process.comm, readArgv(path.Join(tree.root, strconv.Itoa(pid), "cmdline")))
			}
			if kind != "" {
				return &proto.PaneAgent{Kind: kind, PID: pid}
			}
			next = append(next, process.children...)
		}
		level = next
	}
	return nil
}

func processStartTicks(env Env, proc string, pid int) string {
	data := readSelfStateFile(env, path.Join(proc, "stat"), maxStatSize)
	return parseProcessStartTicks(data, pid)
}

func parseProcessStartTicks(data []byte, pid int) string {
	s := string(data)
	begin, end := strings.IndexByte(s, '('), strings.LastIndexByte(s, ')')
	if begin < 0 || end <= begin || s[:begin] != strconv.Itoa(pid)+" " || end+1 >= len(s) || s[end+1] != ' ' {
		return ""
	}
	fields := strings.Fields(s[end+1:])
	// Field 3 (state) follows comm; starttime is field 22, index 19 here.
	if len(fields) < 20 || fields[19] == "" || strings.Trim(fields[19], "0123456789") != "" {
		return ""
	}
	return fields[19]
}
