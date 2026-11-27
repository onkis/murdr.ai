package sandboxd

import (
	"bytes"
	"os"
	"path/filepath"
	"strconv"
)

// descendants returns every process below root in the process tree, found by
// reading /proc. It returns nil where /proc does not exist.
//
// kill needs it because a process group does not hold everything a command
// started: a program can put a child in a group or session of its own. The pi
// agent does that for each shell command it runs, so killing only the group
// stops the agent and leaves its command running.
//
// The list is a snapshot. A process that was orphaned before the call has
// already left the tree and is not found.
func descendants(root int) []int {
	entries, err := os.ReadDir("/proc")
	if err != nil {
		return nil
	}
	children := map[int][]int{}
	for _, e := range entries {
		pid, err := strconv.Atoi(e.Name())
		if err != nil {
			continue
		}
		stat, err := os.ReadFile(filepath.Join("/proc", e.Name(), "stat"))
		if err != nil {
			continue // The process ended between the listing and the read.
		}
		if ppid, ok := statParent(stat); ok {
			children[ppid] = append(children[ppid], pid)
		}
	}
	var out []int
	seen := map[int]bool{root: true}
	queue := []int{root}
	for len(queue) > 0 {
		next := queue[0]
		queue = queue[1:]
		for _, c := range children[next] {
			if !seen[c] {
				seen[c] = true
				out = append(out, c)
				queue = append(queue, c)
			}
		}
	}
	return out
}

// statParent reads the parent PID from the contents of /proc/<pid>/stat:
//
//	1234 (some name) S 1200 ...
//
// The name is in parentheses and can itself hold spaces and parentheses, so
// the fields are counted from the last ")".
func statParent(stat []byte) (int, bool) {
	end := bytes.LastIndexByte(stat, ')')
	if end < 0 {
		return 0, false
	}
	fields := bytes.Fields(stat[end+1:])
	if len(fields) < 2 {
		return 0, false
	}
	ppid, err := strconv.Atoi(string(fields[1]))
	return ppid, err == nil
}
