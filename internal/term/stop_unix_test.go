//go:build unix

package term

import (
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"syscall"
	"testing"
	"time"
)

func shell(t *testing.T, script string) *Tab {
	t.Helper()
	tab, err := Start(t.TempDir(), []string{"sh", "-c", script}, 80, 24, func() {})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(tab.Close)
	return tab
}

// pidIn waits for a script to write a process ID.
func pidIn(t *testing.T, path string) int {
	t.Helper()
	for range 500 {
		if data, err := os.ReadFile(path); err == nil && strings.HasSuffix(string(data), "\n") {
			pid, err := strconv.Atoi(strings.TrimSpace(string(data)))
			if err != nil {
				t.Fatal(err)
			}
			return pid
		}
		time.Sleep(10 * time.Millisecond)
	}
	t.Fatalf("no %s", path)
	return 0
}

func TestStopEndsTheWholeTree(t *testing.T) {
	if _, err := os.Stat("/bin/setsid"); err != nil {
		t.Skip("no setsid")
	}
	dir := t.TempDir()
	file := func(name string) string { return filepath.Join(dir, name) }
	// A child, one of its own that ignores being interrupted and hung up on, and one in a group of its own.
	tab := shell(t, fmt.Sprintf(`
		sh -c 'trap "" INT HUP; echo $$ > %s; while :; do sleep 1; done' &
		setsid sh -c 'echo $$ > %s; while :; do sleep 1; done' &
		sh -c 'echo $$ > %s; while :; do sleep 1; done'; true`, file("stubborn"), file("own"), file("child")))
	pids := []int{pidIn(t, file("stubborn")), pidIn(t, file("own")), pidIn(t, file("child"))}
	start := time.Now()
	tab.Stop(time.Second)
	for i, pid := range pids {
		if alive(pid) {
			syscall.Kill(pid, syscall.SIGKILL)
			t.Errorf("process %d is still running", i)
		}
	}
	if took := time.Since(start); took > 8*time.Second {
		t.Errorf("took %v", took)
	}
	if done, _ := tab.Exited(); !done {
		t.Error("not done")
	}
}

func TestStopIsGentleFirst(t *testing.T) {
	tab := shell(t, `trap 'sleep 0.3; echo stopped well; exit 0' INT; echo ready; while :; do sleep 0.1; done`)
	waitFor(t, tab, "ready")
	tab.Stop(10 * time.Second)
	if _, code := tab.Exited(); code != 0 || !strings.Contains(tab.Text(), "stopped well") {
		t.Fatalf("exited %d:\n%s", code, tab.Text())
	}
	tab.Stop(10 * time.Second) // Twice is fine.
}

func TestForceDoesntWait(t *testing.T) {
	tab := shell(t, `trap '' INT TERM HUP; echo ready; while :; do sleep 0.1; done`)
	waitFor(t, tab, "ready")
	stopped := make(chan struct{})
	go func() { tab.Stop(time.Minute); close(stopped) }()
	time.Sleep(100 * time.Millisecond)
	tab.Force()
	tab.Force()
	select {
	case <-stopped:
	case <-time.After(5 * time.Second):
		t.Fatal("still waiting")
	}
}

func TestStraysIn(t *testing.T) {
	table := "1 0 1\n100 1 100\n101 100 100\n102 101 102\n103 102 102\n200 1 200\nbad line\n"
	got := straysIn(table, 100)
	slices.SortFunc(got, func(x, y process) int { return x.pid - y.pid })
	if want := []process{{102, 102}, {103, 102}}; !slices.Equal(got, want) {
		t.Fatalf("got %v", got)
	}
	if got := straysIn(table, 0); len(got) != 6 {
		t.Fatalf("all: %v", got)
	}
}
