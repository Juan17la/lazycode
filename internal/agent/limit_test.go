package agent

import (
	"strings"
	"testing"
)

// The reported crash: a test an agent ran filled the memory, and the kernel's kill took LazyCode with it.
// In its own capped group, only what ran away is stopped: the agent goes on and hears that it failed.
func TestRunawayChildIsStoppedAlone(t *testing.T) {
	if !canScope() {
		t.Skip("needs systemd-run and a user manager")
	}
	old := MemoryMax
	MemoryMax = 256 << 20
	defer func() { MemoryMax = old }()
	// tail keeps a line it hasn't ended in memory, and /dev/zero never ends one: like the test that grew
	// to 13 GB. The sh is the agent.
	out, err := command([]string{"sh", "-c", "timeout 60 tail -n 1 /dev/zero >/dev/null; echo child=$?; echo agent still here"}).CombinedOutput()
	if err != nil {
		t.Fatalf("%v: %s", err, out)
	}
	if !strings.Contains(string(out), "agent still here") || !strings.Contains(string(out), "child=137") {
		t.Fatalf("the child wasn't stopped alone: %s", out)
	}
}

func TestNoCapRunsTheToolItself(t *testing.T) {
	old := MemoryMax
	MemoryMax = 0
	defer func() { MemoryMax = old }()
	if cmd := command([]string{"sh", "-c", "true"}); !strings.HasSuffix(cmd.Path, "sh") {
		t.Fatalf("ran %s", cmd.Path)
	}
}
