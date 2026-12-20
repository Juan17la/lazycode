//go:build unix

package term

import (
	"context"
	"os/exec"
	"slices"
	"strconv"
	"strings"
	"syscall"
	"time"
)

// forcedWait is how long each step of stopping takes once it's forced.
const forcedWait = 200 * time.Millisecond

// groupAlive reports whether anything is left in the process group that the command leads. Each one
// is in its own session, so that's the command and everything it started that didn't leave the group.
func groupAlive(pid int) bool {
	err := syscall.Kill(-pid, 0)
	return err == nil || err == syscall.EPERM
}

func alive(pid int) bool { return syscall.Kill(pid, 0) == nil }

// stopTree interrupts the group, then tells it to end, then kills it. A process that moved to a group
// of its own, as a task runner's can, is told to end once the group has gone, if it's still there.
func (t *Tab) stopTree(grace time.Duration) {
	pid := t.Pid()
	if done, _ := t.Exited(); done && !t.left {
		return // Its number could be another process's by now.
	}
	outside := strays(pid)
	for _, step := range []struct {
		signal syscall.Signal
		wait   time.Duration
	}{{syscall.SIGINT, grace}, {syscall.SIGTERM, termWait}, {syscall.SIGKILL, termWait}} {
		syscall.Kill(-pid, step.signal) //nolint:errcheck // It may be gone already.
		if t.waitFor(step.wait, func() bool { return !groupAlive(pid) }) {
			break
		}
	}
	now := strays(0) // Only those that are still what they were.
	gone := func() bool {
		return !slices.ContainsFunc(outside, func(p process) bool { return slices.Contains(now, p) && alive(p.pid) })
	}
	for _, signal := range []syscall.Signal{syscall.SIGTERM, syscall.SIGKILL} {
		for _, p := range outside {
			if slices.Contains(now, p) {
				syscall.Kill(p.pid, signal) //nolint:errcheck // As above.
			}
		}
		if len(outside) == 0 || t.waitFor(termWait, gone) {
			break
		}
	}
	// What it printed last is still on its way.
	select {
	case <-t.exited:
		time.Sleep(50 * time.Millisecond)
	case <-time.After(stopWait):
	}
}

// waitFor waits for done, and no longer than wait or a Force.
func (t *Tab) waitFor(wait time.Duration, done func() bool) bool {
	start := time.Now()
	for !done() {
		select {
		case <-t.force: // It stays closed, and each step still gets a moment.
			wait = min(wait, forcedWait)
			time.Sleep(20 * time.Millisecond)
		case <-time.After(20 * time.Millisecond):
		}
		if time.Since(start) > wait {
			return done()
		}
	}
	return true
}

type process struct{ pid, group int }

// strays are the processes under root that aren't in its group, or with 0 every process.
func strays(root int) []process {
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	out, err := exec.CommandContext(ctx, "ps", "-A", "-o", "pid=,ppid=,pgid=").Output()
	if err != nil {
		return nil // The group is still stopped.
	}
	return straysIn(string(out), root)
}

func straysIn(table string, root int) (out []process) {
	parent, group := map[int]int{}, map[int]int{}
	for _, line := range strings.Split(table, "\n") {
		fields := strings.Fields(line)
		if len(fields) != 3 {
			continue
		}
		pid, err1 := strconv.Atoi(fields[0])
		ppid, err2 := strconv.Atoi(fields[1])
		pgid, err3 := strconv.Atoi(fields[2])
		if err1 == nil && err2 == nil && err3 == nil {
			parent[pid], group[pid] = ppid, pgid
		}
	}
	for pid := range parent {
		if root != 0 && group[pid] == root {
			continue
		}
		for at, steps := pid, 0; steps < 4096; at, steps = parent[at], steps+1 {
			if at == root {
				out = append(out, process{pid, group[pid]})
				break
			}
			if at == 0 {
				break
			}
		}
	}
	return out
}
