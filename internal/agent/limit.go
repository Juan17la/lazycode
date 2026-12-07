package agent

import (
	"bufio"
	"fmt"
	"os"
	"os/exec"
	"runtime"
	"sync"
)

// MemoryMax caps the memory of each agent together with everything it runs, in bytes. 0 doesn't cap it.
//
// An agent runs commands such as tests, and one that runs away can fill the machine. On Linux the
// kernel then kills it, and systemd stops the whole group it ran in: the terminal, with LazyCode and
// every other agent in it. So where systemd can, each agent gets a group of its own, with a cap and no
// swap: what runs away is killed alone, the agent is told its command failed, and LazyCode goes on.
var MemoryMax int64

// AutoMemoryMax is the cap when the user hasn't set one: half of this machine's memory, or 0 if that
// can't be read.
func AutoMemoryMax() int64 {
	f, err := os.Open("/proc/meminfo")
	if err != nil {
		return 0
	}
	defer f.Close()
	lines := bufio.NewScanner(f)
	for lines.Scan() {
		var kb int64
		if _, err := fmt.Sscanf(lines.Text(), "MemTotal: %d kB", &kb); err == nil {
			return kb * 1024 / 2
		}
	}
	return 0
}

var (
	scopeOnce sync.Once
	scopeOK   bool
)

// canScope reports whether agents can be started in a systemd scope of their own: on Linux, with a
// user manager running. It's tried once.
func canScope() bool {
	scopeOnce.Do(func() {
		if runtime.GOOS != "linux" {
			return
		}
		if _, err := exec.LookPath("systemd-run"); err != nil {
			return
		}
		scopeOK = exec.Command("systemd-run", append(scopeArgs(64<<20), "true")...).Run() == nil
	})
	return scopeOK
}

func scopeArgs(limit int64) []string {
	return []string{"--user", "--scope", "--quiet", "--collect",
		fmt.Sprintf("--property=MemoryMax=%d", limit), "--property=MemorySwapMax=0", "--property=OOMPolicy=continue", "--"}
}

// command is the command for an agent's tool, in a scope with MemoryMax where it can be. systemd-run
// runs the tool in its own place, so the process, its PID, pipes and environment are the tool's.
func command(args []string) *exec.Cmd {
	if limit := MemoryMax; limit > 0 && canScope() {
		if path, err := exec.LookPath(args[0]); err == nil { // One that isn't found fails to start, as before.
			return exec.Command("systemd-run", append(scopeArgs(limit), append([]string{path}, args[1:]...)...)...)
		}
	}
	return exec.Command(args[0], args[1:]...)
}
