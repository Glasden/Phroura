package helper

import (
	"os"
	"path"
	"sort"
	"strconv"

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

func scanProcesses(root string) processTree {
	tree := processTree{root: root, processes: map[int]*paneProcess{}}
	if root == "" {
		return tree
	}
	entries, err := os.ReadDir(root)
	if err != nil {
		return tree
	}
	parents := map[int]int{}
	for _, entry := range entries {
		name := entry.Name()
		pid, err := strconv.Atoi(name)
		if err != nil || pid <= 0 || name != strconv.Itoa(pid) || !entry.IsDir() {
			continue
		}
		comm, ppid, ok := readStat(path.Join(root, name, "stat"))
		if !ok {
			continue
		}
		tree.processes[pid] = &paneProcess{comm: comm, parent: ppid}
		parents[pid] = ppid
	}
	for pid, ppid := range parents {
		if parent := tree.processes[ppid]; parent != nil {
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
			kind := agentKind(process.comm, "")
			if kind == "" {
				kind = agentKind(process.comm, readCmdline(path.Join(tree.root, strconv.Itoa(pid), "cmdline")))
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
